package ws

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/mulan-go/mulan/heartbeat/core"
)

// ServerConfig WebSocket 服务配置
type ServerConfig struct {
	Host              string        `json:"host" yaml:"host"`
	Port              int           `json:"port" yaml:"port"`
	Debug             bool          `json:"debug" yaml:"debug"`
	Path              string        `json:"path" yaml:"path"`
	BroadcastInterval time.Duration `json:"broadcast_interval" yaml:"broadcast_interval"`
}

// DefaultServerConfig 默认配置
func DefaultServerConfig() *ServerConfig {
	return &ServerConfig{
		Host:              "0.0.0.0",
		Port:              8081,
		Debug:             false,
		Path:              "/ws",
		BroadcastInterval: 30 * time.Second,
	}
}

var upgrader = websocket.Upgrader{
	ReadBufferSize:  1024,
	WriteBufferSize: 1024,
	CheckOrigin: func(r *http.Request) bool {
		return true // 允许所有来源，生产环境需要限制
	},
}

// Server WebSocket 心跳服务端
type Server struct {
	cfg        *ServerConfig
	serverInfo *core.ServerInfo
	hub        *Hub
	engine     *gin.Engine
	httpServer *http.Server
	log        *zap.Logger
	buildOnce  sync.Once
	startOnce  sync.Once
}

// NewServer 创建 WebSocket 服务
func NewServer(cfg *ServerConfig, store core.Store, serverInfo *core.ServerInfo) *Server {
	if cfg == nil {
		cfg = DefaultServerConfig()
	}
	if serverInfo == nil {
		serverInfo = &core.ServerInfo{
			ID:   uuid.New().String(),
			Name: "heartbeat-ws-server",
		}
	}
	if serverInfo.ID == "" {
		serverInfo.ID = uuid.New().String()
	}

	hub := NewHub(store, serverInfo)

	return &Server{
		cfg:        cfg,
		serverInfo: serverInfo,
		hub:        hub,
		log:        zap.L().Named("heartbeat-ws"),
		httpServer: &http.Server{
			ReadTimeout:  30 * time.Second,
			WriteTimeout: 30 * time.Second,
			IdleTimeout:  120 * time.Second,
		},
	}
}

// SetLogger 设置日志
func (s *Server) SetLogger(log *zap.Logger) *Server {
	s.log = log.Named("heartbeat-ws")
	s.hub.SetLogger(log)
	return s
}

// Hub 获取 Hub
func (s *Server) Hub() *Hub {
	return s.hub
}

// Build 构建 WebSocket 服务
func (s *Server) Build() *Server {
	s.buildOnce.Do(s.build)
	return s
}

func (s *Server) build() {
	if s.cfg.Debug {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}

	s.engine = gin.New()
	s.engine.Use(gin.Recovery())

	// 注册路由
	s.registerRoutes()

	s.httpServer.Addr = net.JoinHostPort(s.cfg.Host, strconv.Itoa(s.cfg.Port))
	s.httpServer.Handler = s.engine
}

func (s *Server) path() string {
	if s.cfg.Path == "" {
		return "/ws"
	}
	return s.cfg.Path
}

// registerRoutes 注册路由
func (s *Server) registerRoutes() {
	s.RegisterRoutes(s.engine)
	s.engine.GET("/health", func(c *gin.Context) {
		c.JSON(http.StatusOK, gin.H{
			"status":    "ok",
			"clients":   s.hub.ClientCount(),
			"timestamp": time.Now(),
		})
	})
}

// RegisterRoutes 注册路由到外部 Gin 引擎
func (s *Server) RegisterRoutes(r gin.IRouter) {
	r.GET(s.path(), s.handleWebSocket)
}

// handleWebSocket 处理 WebSocket 连接
func (s *Server) handleWebSocket(c *gin.Context) {
	s.start()
	select {
	case <-s.hub.stopCh:
		c.AbortWithStatus(http.StatusServiceUnavailable)
		return
	default:
	}
	// 升级连接
	conn, err := upgrader.Upgrade(c.Writer, c.Request, nil)
	if err != nil {
		s.log.Error("Failed to upgrade connection", zap.Error(err))
		return
	}

	// 获取或生成客户端 ID
	clientID := c.Query("client_id")
	if clientID == "" {
		clientID = uuid.New().String()
	}

	// 获取客户端名称
	clientName := c.Query("client_name")
	if clientName == "" {
		clientName = "ws-client"
	}

	wsConn := NewConn(clientID, conn, s.hub)
	info := &core.ClientInfo{ID: clientID, Name: clientName, IP: c.ClientIP(), Metadata: make(map[string]string)}
	if !s.hub.attach(c.Request.Context(), wsConn, info) {
		wsConn.Close()
		return
	}

	// 发送欢迎消息
	welcomeMsg := &core.WSMessage{
		Type: core.MsgTypeRegister,
		Payload: &core.RegisterRsp{
			ClientID: clientID,
			Server:   s.serverInfo,
		},
	}
	wsConn.Send(welcomeMsg)

	// 启动读写协程
	go wsConn.writePump()
	wsConn.readPump()
}

func (s *Server) start() {
	s.startOnce.Do(func() {
		s.hub.Run()
		if s.cfg.BroadcastInterval > 0 {
			go s.broadcastLoop()
		}
	})
}

// Serve 启动服务，直到服务关闭或监听失败。
func (s *Server) Serve() error {
	s.Build()
	s.start()
	defer s.hub.Stop()
	s.log.Info("WebSocket Heartbeat Server starting",
		zap.String("host", s.cfg.Host),
		zap.Int("port", s.cfg.Port),
		zap.String("path", s.path()),
	)

	err := s.httpServer.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

// broadcastLoop 定时广播
func (s *Server) broadcastLoop() {
	ticker := time.NewTicker(s.cfg.BroadcastInterval)
	defer ticker.Stop()

	for {
		select {
		case <-ticker.C:
			s.hub.BroadcastServerInfo()
		case <-s.hub.stopCh:
			return
		}
	}
}

// Shutdown 优雅关闭
func (s *Server) Shutdown(ctx context.Context) error {
	s.hub.requestStop()
	if err := s.httpServer.Shutdown(ctx); err != nil {
		return err
	}
	select {
	case <-s.hub.done:
	case <-ctx.Done():
	}
	// Cancellation wins if cleanup and cancellation are both complete.
	return ctx.Err()
}

// Close 关闭服务
func (s *Server) Close() error {
	s.hub.Stop()
	return s.httpServer.Close()
}

// Broadcast 广播消息
func (s *Server) Broadcast(msg *core.WSMessage) {
	s.hub.Broadcast(msg)
}

// SendTo 发送给指定客户端
func (s *Server) SendTo(clientID string, msg *core.WSMessage) bool {
	return s.hub.SendTo(clientID, msg)
}

// ClientCount 获取连接数
func (s *Server) ClientCount() int {
	return s.hub.ClientCount()
}
