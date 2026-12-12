package ws

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"go.uber.org/zap"

	"github.com/mulan-go/mulan/heartbeat/core"
)

// Conn WebSocket 连接包装
type Conn struct {
	ID       string          // 客户端 ID
	conn     *websocket.Conn // WebSocket 连接
	hub      *Hub            // 所属 Hub
	sendCh   chan []byte     // 发送通道
	closeCh  chan struct{}   // 关闭通道
	closed   bool
	closeMu  sync.Mutex
	lastPing time.Time
}

// NewConn 创建连接
func NewConn(id string, conn *websocket.Conn, hub *Hub) *Conn {
	return &Conn{
		ID:       id,
		conn:     conn,
		hub:      hub,
		sendCh:   make(chan []byte, 256),
		closeCh:  make(chan struct{}),
		lastPing: time.Now(),
	}
}

// Send 发送消息
func (c *Conn) Send(msg *core.WSMessage) error {
	data, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	c.enqueue(data)
	return nil
}

func (c *Conn) enqueue(data []byte) bool {
	c.closeMu.Lock()
	defer c.closeMu.Unlock()
	if c.closed {
		return false
	}

	select {
	case c.sendCh <- data:
		return true
	default:
		return false
	}
}

// Close 关闭连接
func (c *Conn) Close() {
	c.closeMu.Lock()
	if c.closed {
		c.closeMu.Unlock()
		return
	}
	c.closed = true
	close(c.closeCh)
	c.closeMu.Unlock()
	if c.conn != nil {
		c.conn.Close()
	}
}

// writePump 写入协程
func (c *Conn) writePump() {
	ticker := time.NewTicker(30 * time.Second)
	defer func() {
		ticker.Stop()
		c.Close()
	}()

	for {
		select {
		case msg := <-c.sendCh:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.TextMessage, msg); err != nil {
				return
			}
		case <-ticker.C:
			c.conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
			if err := c.conn.WriteMessage(websocket.PingMessage, nil); err != nil {
				return
			}
		case <-c.closeCh:
			return
		}
	}
}

// readPump 读取协程
func (c *Conn) readPump() {
	defer func() {
		c.hub.detach(c)
		c.Close()
	}()

	c.conn.SetReadLimit(65536)
	c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
	c.conn.SetPongHandler(func(string) error {
		c.conn.SetReadDeadline(time.Now().Add(60 * time.Second))
		c.lastPing = time.Now()
		return nil
	})

	for {
		_, msg, err := c.conn.ReadMessage()
		if err != nil {
			if websocket.IsUnexpectedCloseError(err, websocket.CloseGoingAway, websocket.CloseAbnormalClosure) {
				c.hub.log.Warn("WebSocket read error", zap.Error(err))
			}
			break
		}
		c.hub.handleMessage(c, msg)
	}
}

// Hub WebSocket 连接管理器
type Hub struct {
	clients    map[string]*Conn // clientID -> Conn
	clientsMu  sync.RWMutex
	runOnce    sync.Once
	stopOnce   sync.Once
	broadcast  chan []byte // 已序列化的广播消息
	store      core.Store
	serverInfo *core.ServerInfo
	log        *zap.Logger
	stopCh     chan struct{}
	done       chan struct{}

	// 回调
	onClientJoin  func(clientID string)
	onClientLeave func(clientID string)
}

// NewHub 创建 Hub
func NewHub(store core.Store, serverInfo *core.ServerInfo) *Hub {
	return &Hub{
		clients:    make(map[string]*Conn),
		broadcast:  make(chan []byte, 256),
		store:      store,
		serverInfo: serverInfo,
		log:        zap.L().Named("ws-hub"),
		stopCh:     make(chan struct{}),
		done:       make(chan struct{}),
	}
}

// SetLogger 设置日志
func (h *Hub) SetLogger(log *zap.Logger) *Hub {
	h.log = log.Named("ws-hub")
	return h
}

// OnClientJoin 设置客户端加入回调
func (h *Hub) OnClientJoin(fn func(clientID string)) *Hub {
	h.onClientJoin = fn
	return h
}

// OnClientLeave 设置客户端离开回调
func (h *Hub) OnClientLeave(fn func(clientID string)) *Hub {
	h.onClientLeave = fn
	return h
}

// Run 运行 Hub
func (h *Hub) Run() {
	h.runOnce.Do(func() { go h.runLoop() })
}

// runLoop 主循环
func (h *Hub) runLoop() {
	defer close(h.done)
	for {
		select {
		case msg := <-h.broadcast:
			h.broadcastToAll(msg)

		case <-h.stopCh:
			h.closeAllClients()
			return
		}
	}
}

// Keep the store and the current connection for an ID in the same order.
// The old reader may finish after its replacement has already joined.
func (h *Hub) attach(ctx context.Context, conn *Conn, info *core.ClientInfo) bool {
	h.clientsMu.Lock()
	select {
	case <-h.stopCh:
		h.clientsMu.Unlock()
		return false
	default:
	}
	if h.store != nil {
		if err := h.store.Register(ctx, info); err != nil {
			h.clientsMu.Unlock()
			h.log.Warn("Failed to register client", zap.Error(err))
			return false
		}
	}
	old := h.clients[conn.ID]
	h.clients[conn.ID] = conn
	h.clientsMu.Unlock()
	if old != nil {
		old.Close()
	}
	if h.onClientJoin != nil {
		h.onClientJoin(conn.ID)
	}
	return true
}

func (h *Hub) detach(conn *Conn) {
	h.clientsMu.Lock()
	if h.clients[conn.ID] != conn {
		h.clientsMu.Unlock()
		return
	}
	delete(h.clients, conn.ID)
	if h.store != nil {
		if err := h.store.Unregister(context.Background(), conn.ID); err != nil {
			h.log.Warn("Failed to unregister client", zap.Error(err))
		}
	}
	h.clientsMu.Unlock()
	if h.onClientLeave != nil {
		h.onClientLeave(conn.ID)
	}
}

// handleMessage 处理收到的消息
func (h *Hub) handleMessage(conn *Conn, data []byte) {
	var msg core.WSMessage
	if err := json.Unmarshal(data, &msg); err != nil {
		h.log.Warn("Failed to parse message", zap.Error(err))
		return
	}

	switch msg.Type {
	case core.MsgTypeHeartbeat:
		h.handleHeartbeat(conn, msg.Payload)
	case core.MsgTypePing:
		h.handlePing(conn)
	default:
		h.log.Debug("Unknown message type", zap.String("type", msg.Type))
	}
}

// handleHeartbeat 处理心跳消息
func (h *Hub) handleHeartbeat(conn *Conn, payload interface{}) {
	var metadata map[string]string
	if m, ok := payload.(map[string]interface{}); ok {
		nested, wrapped := m["metadata"].(map[string]any)
		if wrapped {
			m = nested
		}
		metadata = make(map[string]string)
		for k, v := range m {
			if s, ok := v.(string); ok && (wrapped || k != "id") {
				metadata[k] = s
			}
		}
	}

	h.clientsMu.RLock()
	if h.clients[conn.ID] != conn {
		h.clientsMu.RUnlock()
		return
	}
	var err error
	if h.store != nil {
		err = h.store.Heartbeat(context.Background(), conn.ID, metadata)
	}
	h.clientsMu.RUnlock()
	if err != nil {
		h.log.Warn("Failed to record heartbeat", zap.Error(err))
	}

	// 回复 pong
	rsp := &core.WSMessage{
		Type: core.MsgTypePong,
		Payload: &core.HeartbeatRsp{
			OK:        err == nil,
			Server:    h.serverInfo,
			Timestamp: time.Now(),
		},
	}
	conn.Send(rsp)
}

// handlePing 处理 ping 消息
func (h *Hub) handlePing(conn *Conn) {
	rsp := &core.WSMessage{
		Type: core.MsgTypePong,
		Payload: map[string]interface{}{
			"timestamp": time.Now(),
		},
	}
	conn.Send(rsp)
}

// broadcastToAll 广播到所有客户端
func (h *Hub) broadcastToAll(data []byte) {
	h.clientsMu.RLock()
	defer h.clientsMu.RUnlock()

	for _, conn := range h.clients {
		conn.enqueue(data)
	}
}

// Broadcast 广播消息
func (h *Hub) Broadcast(msg *core.WSMessage) {
	select {
	case <-h.stopCh:
		return
	default:
	}
	// Take the snapshot before returning. Callers can reuse the payload
	// while the hub delivers the same bytes to all subscribers.
	data, err := json.Marshal(msg)
	if err != nil {
		h.log.Warn("Failed to encode broadcast", zap.Error(err))
		return
	}
	select {
	case h.broadcast <- data:
	default:
	}
}

// BroadcastServerInfo 广播服务端信息
func (h *Hub) BroadcastServerInfo() {
	h.Broadcast(&core.WSMessage{
		Type: core.MsgTypeBroadcast,
		Payload: map[string]interface{}{
			"server":    h.serverInfo,
			"timestamp": time.Now(),
		},
	})
}

// BroadcastClients 广播客户端列表
func (h *Hub) BroadcastClients() {
	if h.store == nil {
		return
	}

	clients, err := h.store.ListOnline(context.Background())
	if err != nil {
		return
	}

	h.Broadcast(&core.WSMessage{
		Type: core.MsgTypeBroadcast,
		Payload: &core.ClientListRsp{
			Total:   len(clients),
			Clients: clients,
		},
	})
}

// SendTo 将消息加入指定客户端的发送队列。连接不可用或队列已满时返回 false。
func (h *Hub) SendTo(clientID string, msg *core.WSMessage) bool {
	h.clientsMu.RLock()
	conn, ok := h.clients[clientID]
	h.clientsMu.RUnlock()

	if !ok {
		return false
	}

	data, err := json.Marshal(msg)
	return err == nil && conn.enqueue(data)
}

// ClientCount 获取连接数
func (h *Hub) ClientCount() int {
	h.clientsMu.RLock()
	defer h.clientsMu.RUnlock()
	return len(h.clients)
}

// ClientIDs 获取所有客户端 ID
func (h *Hub) ClientIDs() []string {
	h.clientsMu.RLock()
	defer h.clientsMu.RUnlock()

	ids := make([]string, 0, len(h.clients))
	for id := range h.clients {
		ids = append(ids, id)
	}
	return ids
}

// closeAllClients 关闭所有客户端
func (h *Hub) closeAllClients() {
	h.clientsMu.RLock()
	clients := make([]*Conn, 0, len(h.clients))
	for _, conn := range h.clients {
		clients = append(clients, conn)
	}
	h.clientsMu.RUnlock()
	for _, conn := range clients {
		h.detach(conn)
		conn.Close()
	}
}

func (h *Hub) requestStop() {
	h.Run()
	h.stopOnce.Do(func() { close(h.stopCh) })
}

// Stop 停止 Hub
func (h *Hub) Stop() {
	h.requestStop()
	<-h.done
}
