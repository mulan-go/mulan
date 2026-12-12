package ws

import (
	"context"
	"encoding/json"
	"maps"
	"net/url"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/mulan-go/mulan/heartbeat/core"
)

// ClientConfig WebSocket 客户端配置
type ClientConfig struct {
	ServerURL       string            `json:"server_url" yaml:"server_url"`
	Path            string            `json:"path" yaml:"path"`
	ClientID        string            `json:"client_id" yaml:"client_id"`
	ClientName      string            `json:"client_name" yaml:"client_name"`
	Metadata        map[string]string `json:"metadata" yaml:"metadata"`
	HeartbeatPeriod time.Duration     `json:"heartbeat_period" yaml:"heartbeat_period"`
	ReconnectDelay  time.Duration     `json:"reconnect_delay" yaml:"reconnect_delay"`
	MaxReconnects   int               `json:"max_reconnects" yaml:"max_reconnects"`
}

// DefaultClientConfig 默认配置
func DefaultClientConfig() *ClientConfig {
	return &ClientConfig{
		ServerURL:       "ws://localhost:8081",
		Path:            "/ws",
		HeartbeatPeriod: 10 * time.Second,
		ReconnectDelay:  5 * time.Second,
		MaxReconnects:   -1, // -1 表示无限重连
	}
}

// Client WebSocket 客户端
type Client struct {
	cfg        *ClientConfig
	clientID   string
	serverInfo *core.ServerInfo
	conn       *websocket.Conn
	log        *zap.Logger

	mu     sync.RWMutex
	cancel context.CancelFunc
	done   chan struct{}
	sendCh chan []byte

	// 回调函数
	onConnected    func(*core.ServerInfo)
	onDisconnected func(error)
	onMessage      func(*core.WSMessage)
	onBroadcast    func(*core.WSMessage)
}

// NewClient 创建 WebSocket 客户端
func NewClient(cfg *ClientConfig) *Client {
	if cfg == nil {
		cfg = DefaultClientConfig()
	}
	config := *cfg
	cfg = &config
	cfg.Metadata = maps.Clone(cfg.Metadata)
	defaults := DefaultClientConfig()
	if cfg.Path == "" {
		cfg.Path = defaults.Path
	}
	if cfg.HeartbeatPeriod <= 0 {
		cfg.HeartbeatPeriod = defaults.HeartbeatPeriod
	}
	if cfg.ReconnectDelay <= 0 {
		cfg.ReconnectDelay = defaults.ReconnectDelay
	}
	if cfg.ClientID == "" {
		cfg.ClientID = uuid.New().String()
	}

	return &Client{
		cfg:      cfg,
		clientID: cfg.ClientID,
		log:      zap.L().Named("ws-client"),
	}
}

// SetLogger 设置日志
func (c *Client) SetLogger(log *zap.Logger) *Client {
	c.log = log.Named("ws-client")
	return c
}

// OnConnected 设置连接成功回调
func (c *Client) OnConnected(fn func(*core.ServerInfo)) *Client {
	c.onConnected = fn
	return c
}

// OnDisconnected 设置断开连接回调
func (c *Client) OnDisconnected(fn func(error)) *Client {
	c.onDisconnected = fn
	return c
}

// OnMessage 设置消息回调
func (c *Client) OnMessage(fn func(*core.WSMessage)) *Client {
	c.onMessage = fn
	return c
}

// OnBroadcast 设置广播消息回调
func (c *Client) OnBroadcast(fn func(*core.WSMessage)) *Client {
	c.onBroadcast = fn
	return c
}

// ClientID 获取客户端 ID
func (c *Client) ClientID() string {
	return c.clientID
}

// ServerInfo 获取服务端信息
func (c *Client) ServerInfo() *core.ServerInfo {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.serverInfo == nil {
		return nil
	}
	info := *c.serverInfo
	info.Metadata = maps.Clone(info.Metadata)
	return &info
}

// IsConnected 检查是否已连接
func (c *Client) IsConnected() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.conn != nil
}

// Connect 连接到服务器
func (c *Client) Connect(ctx context.Context) error {
	c.mu.RLock()
	active := c.conn != nil || c.done != nil
	c.mu.RUnlock()
	if active {
		return nil
	}
	return c.connect(ctx)
}

func (c *Client) connect(ctx context.Context) error {
	u, err := url.Parse(c.cfg.ServerURL)
	if err != nil {
		return err
	}

	u.Path = c.cfg.Path
	q := u.Query()
	q.Set("client_id", c.clientID)
	if c.cfg.ClientName != "" {
		q.Set("client_name", c.cfg.ClientName)
	}
	u.RawQuery = q.Encode()

	c.log.Debug("Connecting to WebSocket server", zap.String("url", u.String()))

	conn, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), nil)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn != nil || ctx.Err() != nil {
		conn.Close()
		return ctx.Err()
	}
	c.conn = conn
	return nil
}

// Start 启动客户端
func (c *Client) Start(ctx context.Context) error {
	c.mu.Lock()
	if c.done != nil {
		c.mu.Unlock()
		return nil
	}
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	c.done, c.cancel = done, cancel
	c.sendCh = make(chan []byte, 256)
	connected := c.conn != nil
	c.mu.Unlock()

	if !connected {
		if err := c.connect(ctx); err != nil {
			c.finish()
			return err
		}
	}
	go c.run(ctx)
	return nil
}

func (c *Client) finish() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cancel()
	c.cancel = nil
	close(c.done)
	c.done = nil
	c.sendCh = nil
}

func (c *Client) run(ctx context.Context) {
	defer c.finish()
	for {
		c.mu.RLock()
		conn := c.conn
		c.mu.RUnlock()

		// A connection always has exactly one reader and one writer.
		connCtx, cancel := context.WithCancel(ctx)
		written := make(chan struct{})
		go func() {
			defer close(written)
			defer conn.Close()
			c.writeLoop(connCtx, conn)
		}()
		err := c.readLoop(conn)
		cancel()
		conn.Close()
		<-written
		c.mu.Lock()
		c.conn = nil
		c.mu.Unlock()
		if ctx.Err() != nil {
			return
		}
		if c.onDisconnected != nil {
			c.onDisconnected(err)
		}
		if !c.reconnect(ctx) {
			return
		}
	}
}

func (c *Client) readLoop(conn *websocket.Conn) error {
	for {
		_, data, err := conn.ReadMessage()
		if err != nil {
			return err
		}
		var msg core.WSMessage
		if err := json.Unmarshal(data, &msg); err != nil {
			c.log.Warn("Failed to parse message", zap.Error(err))
			continue
		}
		c.handleMessage(&msg)
	}
}

func (c *Client) writeLoop(ctx context.Context, conn *websocket.Conn) {
	ticker := time.NewTicker(c.cfg.HeartbeatPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			c.SendHeartbeat(c.cfg.Metadata)
		case data := <-c.sendCh:
			conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := conn.WriteMessage(websocket.TextMessage, data); err != nil {
				c.log.Warn("WebSocket write error", zap.Error(err))
				return
			}
		}
	}
}

// handleMessage 处理消息
func (c *Client) handleMessage(msg *core.WSMessage) {
	switch msg.Type {
	case core.MsgTypeRegister:
		data, err := json.Marshal(msg.Payload)
		var rsp core.RegisterRsp
		if err != nil || json.Unmarshal(data, &rsp) != nil || rsp.Server == nil {
			return
		}
		c.mu.Lock()
		c.serverInfo = rsp.Server
		c.mu.Unlock()
		if c.onConnected != nil {
			c.onConnected(c.ServerInfo())
		}
	case core.MsgTypePong:
		// 心跳响应
		c.log.Debug("Received pong")
	case core.MsgTypeBroadcast:
		// 广播消息
		if c.onBroadcast != nil {
			c.onBroadcast(msg)
		}
	default:
		if c.onMessage != nil {
			c.onMessage(msg)
		}
	}
}

func (c *Client) reconnect(ctx context.Context) bool {
	for attempt := 0; c.cfg.MaxReconnects < 0 || attempt < c.cfg.MaxReconnects; attempt++ {
		select {
		case <-ctx.Done():
			return false
		case <-time.After(c.cfg.ReconnectDelay):
		}
		dialCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		err := c.connect(dialCtx)
		cancel()
		if err == nil {
			return true
		}
		c.log.Warn("Reconnect failed", zap.Int("attempt", attempt+1), zap.Error(err))
	}
	return false
}

// Send 发送消息
func (c *Client) Send(msg *core.WSMessage) {
	data, err := json.Marshal(msg)
	if err != nil {
		c.log.Warn("Failed to encode message", zap.Error(err))
		return
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.conn == nil || c.sendCh == nil {
		return
	}
	select {
	case c.sendCh <- data:
	default:
		c.log.Warn("Send buffer full, dropping message")
	}
}

// SendHeartbeat 发送心跳
func (c *Client) SendHeartbeat(metadata map[string]string) {
	c.Send(&core.WSMessage{
		Type: core.MsgTypeHeartbeat,
		Payload: &core.HeartbeatReq{
			ID:       c.clientID,
			Metadata: metadata,
		},
	})
}

// Stop 停止客户端
func (c *Client) Stop() error {
	c.mu.Lock()
	done, conn := c.done, c.conn
	if c.cancel != nil {
		c.cancel()
	} else {
		c.conn = nil
	}
	c.mu.Unlock()
	if conn != nil {
		_ = conn.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.CloseNormalClosure, ""), time.Now().Add(time.Second))
		_ = conn.Close()
	}
	if done != nil {
		<-done
	}
	return nil
}

func (c *Client) Close() error { return c.Stop() }

func (c *Client) IsRunning() bool {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return c.done != nil
}
