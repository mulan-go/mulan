package ws

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/gorilla/websocket"
	"github.com/mulan-go/mulan/heartbeat/core"
	"github.com/mulan-go/mulan/heartbeat/store"
)

func TestShutdownCanceledAfterClose(t *testing.T) {
	s := NewServer(nil, nil, nil)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	// Both the hub completion channel and ctx.Done are already closed.
	for range 32 {
		if err := s.Shutdown(ctx); !errors.Is(err, context.Canceled) {
			t.Fatalf("Shutdown = %v, want context.Canceled", err)
		}
	}
}

func TestShutdownHonorsContextWhileDetaching(t *testing.T) {
	s := NewServer(nil, nil, nil)
	release := make(chan struct{})
	defer s.Close()
	defer close(release)
	h := s.Hub()
	h.OnClientLeave(func(string) { <-release })
	if !h.attach(t.Context(), NewConn("agent", nil, h), nil) {
		t.Fatal("attach failed")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	result := make(chan error, 1)
	go func() { result <- s.Shutdown(ctx) }()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("Shutdown = %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Shutdown blocked after cancellation")
	}
}

func TestServerLoadsConfigAtBuild(t *testing.T) {
	cfg := &ServerConfig{}
	s := NewServer(cfg, nil, nil)
	// app.Execute loads the configuration after the services are constructed.
	cfg.Host, cfg.Port, cfg.Path = "127.0.0.1", 8555, "/events"
	s.Build()
	if s.httpServer.Addr != "127.0.0.1:8555" {
		t.Fatal(s.httpServer.Addr)
	}
	rec := httptest.NewRecorder()
	s.engine.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/events", nil))
	if rec.Code != http.StatusBadRequest {
		t.Fatalf("expected a websocket handshake error, got %d", rec.Code)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedWebSocket(t *testing.T) {
	memory := store.NewMemoryStore(core.WithAutoCleanup(false))
	defer memory.Close()
	server := NewServer(&ServerConfig{Path: "/ws"}, memory, nil)
	router := gin.New()
	server.RegisterRoutes(router)
	ts := httptest.NewServer(router)
	defer ts.Close()
	defer server.Close()
	connect := func() *websocket.Conn {
		t.Helper()
		c, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(ts.URL, "http")+"/ws?client_id=same", nil)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		var welcome core.WSMessage
		if err := c.ReadJSON(&welcome); err != nil || welcome.Type != core.MsgTypeRegister {
			t.Fatal(welcome, err)
		}
		return c
	}
	first := connect()
	current := connect()
	if _, _, err := first.ReadMessage(); err == nil {
		t.Fatal("old connection still open")
	}
	if err := current.WriteJSON(core.WSMessage{Type: core.MsgTypeHeartbeat, Payload: core.HeartbeatReq{ID: "same", Metadata: map[string]string{"zone": "east", "id": "custom"}}}); err != nil {
		t.Fatal(err)
	}
	var pong core.WSMessage
	if err := current.ReadJSON(&pong); err != nil || pong.Type != core.MsgTypePong {
		t.Fatal(pong, err)
	}
	info, err := memory.Get(t.Context(), "same")
	if err != nil || info.Metadata["zone"] != "east" || info.Metadata["id"] != "custom" || server.ClientCount() != 1 {
		t.Fatal(info, err)
	}
	server.Broadcast(&core.WSMessage{Type: core.MsgTypeBroadcast})
	if err := current.ReadJSON(&pong); err != nil || pong.Type != core.MsgTypeBroadcast {
		t.Fatal(pong, err)
	}
	if err := server.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := memory.Get(t.Context(), "same"); !errors.Is(err, core.ErrClientNotFound) {
		t.Fatal(err)
	}
}

func TestClientRetriesDroppedConnection(t *testing.T) {
	var attempts atomic.Int32
	received := make(chan core.HeartbeatReq, 1)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempt := attempts.Add(1)
		if attempt == 2 {
			w.WriteHeader(503)
			return
		}
		conn, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		defer conn.Close()
		if attempt == 1 {
			return
		}
		if err := conn.WriteJSON(core.WSMessage{Type: core.MsgTypeRegister, Payload: core.RegisterRsp{Server: &core.ServerInfo{ID: "test"}}}); err != nil {
			t.Error(err)
			return
		}
		var msg struct {
			Payload core.HeartbeatReq `json:"payload"`
		}
		if err := conn.ReadJSON(&msg); err != nil {
			t.Error(err)
			return
		}
		received <- msg.Payload
		for {
			if _, _, err := conn.ReadMessage(); err != nil {
				return
			}
		}
	}))
	defer s.Close()
	c := NewClient(&ClientConfig{ServerURL: "ws" + strings.TrimPrefix(s.URL, "http"), MaxReconnects: 2, ReconnectDelay: time.Millisecond, HeartbeatPeriod: 10 * time.Millisecond, Metadata: map[string]string{"zone": "east"}})
	defer c.Stop()
	if err := c.Start(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-received:
		if got.Metadata["zone"] != "east" || attempts.Load() != 3 {
			t.Fatal(got, attempts.Load())
		}
	case <-time.After(3 * time.Second):
		t.Fatalf("reconnect attempts: %d", attempts.Load())
	}
	if err := c.Stop(); err != nil || c.IsConnected() || c.IsRunning() {
		t.Fatal("client still active", err)
	}
}
