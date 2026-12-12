package http

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"sync"
	"time"

	"github.com/google/uuid"
	"go.uber.org/zap"
	"resty.dev/v3"

	"github.com/mulan-go/mulan/heartbeat/core"
)

// ClientConfig HTTP 客户端配置
type ClientConfig struct {
	ServerURL       string            `json:"server_url" yaml:"server_url"`
	ClientID        string            `json:"client_id" yaml:"client_id"`
	ClientName      string            `json:"client_name" yaml:"client_name"`
	ClientIP        string            `json:"client_ip" yaml:"client_ip"`
	ClientPort      int               `json:"client_port" yaml:"client_port"`
	Metadata        map[string]string `json:"metadata" yaml:"metadata"`
	HeartbeatPeriod time.Duration     `json:"heartbeat_period" yaml:"heartbeat_period"`
	Timeout         time.Duration     `json:"timeout" yaml:"timeout"`
	RetryCount      int               `json:"retry_count" yaml:"retry_count"`
	AutoRegister    bool              `json:"auto_register" yaml:"auto_register"`
}

// DefaultClientConfig 默认客户端配置
func DefaultClientConfig() *ClientConfig {
	return &ClientConfig{
		ServerURL:       "http://localhost:8080",
		HeartbeatPeriod: 10 * time.Second,
		Timeout:         5 * time.Second,
		RetryCount:      3,
		AutoRegister:    true,
	}
}

// Client HTTP 心跳客户端
type Client struct {
	cfg        *ClientConfig
	clientID   string
	serverInfo *core.ServerInfo
	resty      *resty.Client
	log        *zap.Logger

	running   bool
	runningMu sync.RWMutex
	cancel    context.CancelFunc
	done      chan struct{}

	// 回调函数
	onConnected    func(*core.ServerInfo)
	onDisconnected func(error)
	onHeartbeat    func(*core.HeartbeatRsp)
}

// NewClient 创建 HTTP 客户端
func NewClient(cfg *ClientConfig) *Client {
	if cfg == nil {
		cfg = DefaultClientConfig()
	}
	opts := *cfg
	opts.Metadata = maps.Clone(cfg.Metadata)
	cfg = &opts
	if cfg.HeartbeatPeriod <= 0 {
		cfg.HeartbeatPeriod = DefaultClientConfig().HeartbeatPeriod
	}
	if cfg.Timeout <= 0 {
		cfg.Timeout = DefaultClientConfig().Timeout
	}
	if cfg.ClientID == "" {
		cfg.ClientID = uuid.New().String()
	}
	client := &Client{
		cfg:      cfg,
		clientID: cfg.ClientID,
		log:      zap.L().Named("heartbeat-client"),
		resty: resty.New().
			SetBaseURL(cfg.ServerURL).
			SetTimeout(cfg.Timeout).
			SetRetryCount(cfg.RetryCount),
	}
	return client
}

// SetLogger 设置日志
func (c *Client) SetLogger(log *zap.Logger) *Client {
	c.log = log.Named("heartbeat-client")
	return c
}

// OnConnected 设置连接成功回调
func (c *Client) OnConnected(fn func(*core.ServerInfo)) *Client { c.onConnected = fn; return c }

// OnDisconnected 设置断开连接回调
func (c *Client) OnDisconnected(fn func(error)) *Client { c.onDisconnected = fn; return c }

// OnHeartbeat 设置心跳响应回调
func (c *Client) OnHeartbeat(fn func(*core.HeartbeatRsp)) *Client { c.onHeartbeat = fn; return c }

// ClientID 获取客户端 ID
func (c *Client) ClientID() string {
	c.runningMu.RLock()
	defer c.runningMu.RUnlock()
	return c.clientID
}

// ServerInfo 获取服务端信息
func (c *Client) ServerInfo() *core.ServerInfo {
	c.runningMu.RLock()
	defer c.runningMu.RUnlock()
	if c.serverInfo == nil {
		return nil
	}
	info := *c.serverInfo
	info.Metadata = maps.Clone(info.Metadata)
	return &info
}

// post 兼容 Mulan 统一响应和直接返回业务对象的旧服务。
func (c *Client) post(ctx context.Context, path string, req, dst any) error {
	resp, err := c.resty.R().SetContext(ctx).SetBody(req).Post("/heartbeat/" + path)
	if err != nil {
		return err
	}
	if !resp.IsStatusSuccess() {
		return &ClientError{StatusCode: resp.StatusCode(), Message: resp.String()}
	}
	body := resp.Bytes()
	if dst == nil && len(body) == 0 {
		return nil
	}
	var envelope struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return err
	}
	if envelope.Code != 0 {
		return &ClientError{StatusCode: resp.StatusCode(), Message: envelope.Msg}
	}
	if dst == nil {
		return nil
	}
	if envelope.Data != nil {
		body = envelope.Data
	}
	return json.Unmarshal(body, dst)
}

// Register 注册到服务端
func (c *Client) Register(ctx context.Context) error {
	req := &core.RegisterReq{
		ID:       c.cfg.ClientID,
		Name:     c.cfg.ClientName,
		IP:       c.cfg.ClientIP,
		Port:     c.cfg.ClientPort,
		Metadata: c.cfg.Metadata,
	}
	var rsp core.RegisterRsp
	if err := c.post(ctx, "register", req, &rsp); err != nil {
		return err
	}
	if rsp.ClientID == "" || rsp.Server == nil {
		return errors.New("heartbeat: incomplete registration response")
	}
	c.runningMu.Lock()
	c.clientID = rsp.ClientID
	c.serverInfo = rsp.Server
	c.runningMu.Unlock()
	c.log.Info("Registered to server",
		zap.String("client_id", rsp.ClientID),
		zap.String("server_id", rsp.Server.ID),
	)
	if c.onConnected != nil {
		c.onConnected(c.ServerInfo())
	}
	return nil
}

// Heartbeat 发送心跳
func (c *Client) Heartbeat(ctx context.Context, metadata map[string]string) (*core.HeartbeatRsp, error) {
	req := &core.HeartbeatReq{
		ID:       c.ClientID(),
		Metadata: metadata,
	}
	var rsp core.HeartbeatRsp
	if err := c.post(ctx, "heartbeat", req, &rsp); err != nil {
		return nil, err
	}
	if !rsp.OK {
		return nil, errors.New("heartbeat: unsuccessful heartbeat response")
	}
	if c.onHeartbeat != nil {
		c.onHeartbeat(&rsp)
	}
	return &rsp, nil
}

// Unregister 注销
func (c *Client) Unregister(ctx context.Context) error {
	return c.post(ctx, "unregister", &core.UnregisterReq{ID: c.ClientID()}, nil)
}

// Start 启动心跳循环。每次启动独立管理取消和完成通知。
func (c *Client) Start(ctx context.Context) error {
	c.runningMu.Lock()
	if c.done != nil {
		c.runningMu.Unlock()
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	c.cancel, c.done, c.running = cancel, done, true
	c.runningMu.Unlock()

	finish := func() {
		cancel()
		c.runningMu.Lock()
		if c.done == done {
			c.running = false
			if c.cancel != nil {
				c.done, c.cancel = nil, nil
			}
		}
		close(done)
		c.runningMu.Unlock()
	}
	if c.cfg.AutoRegister {
		if err := c.Register(runCtx); err != nil {
			finish()
			return err
		}
	}
	go func() {
		defer finish()
		c.heartbeatLoop(runCtx)
	}()
	return nil
}

func (c *Client) heartbeatLoop(ctx context.Context) {
	ticker := time.NewTicker(c.cfg.HeartbeatPeriod)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			reqCtx, cancel := context.WithTimeout(ctx, c.cfg.Timeout)
			_, err := c.Heartbeat(reqCtx, nil)
			// Expiry or a server restart can remove our registration. Recover
			// only in automatic mode, using the same request deadline.
			var clientErr *ClientError
			if c.cfg.AutoRegister && errors.As(err, &clientErr) && clientErr.StatusCode == http.StatusNotFound {
				err = c.Register(reqCtx)
			}
			cancel()
			if err != nil && ctx.Err() == nil {
				c.log.Warn("Heartbeat failed", zap.Error(err))
				if c.onDisconnected != nil {
					c.onDisconnected(err)
				}
			}
		case <-ctx.Done():
			return
		}
	}
}

// Stop 停止心跳循环
func (c *Client) Stop(ctx context.Context) error {
	c.runningMu.Lock()
	if c.cancel == nil {
		c.runningMu.Unlock()
		return nil
	}
	done := c.done
	c.cancel()
	c.cancel = nil
	c.runningMu.Unlock()
	defer func() {
		c.runningMu.Lock()
		c.done = nil
		c.running = false
		c.runningMu.Unlock()
	}()
	select {
	case <-done:
		return c.Unregister(ctx)
	case <-ctx.Done():
		return ctx.Err()
	}
}

// IsRunning 检查是否运行中
func (c *Client) IsRunning() bool {
	c.runningMu.RLock()
	defer c.runningMu.RUnlock()
	return c.running
}

// Close 关闭客户端
func (c *Client) Close() error {
	defer c.resty.Client().CloseIdleConnections()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return c.Stop(ctx)
}

// ClientError 客户端错误
type ClientError struct {
	StatusCode int
	Message    string
}

func (e *ClientError) Error() string { return e.Message }
