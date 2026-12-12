package rdb

import (
	"context"
	"errors"
	"net"
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func BenchmarkDebugHookDisabled(b *testing.B) {
	defer zap.ReplaceGlobals(zap.NewNop())()
	process := DebugHook{}.ProcessHook(func(context.Context, redis.Cmder) error { return nil })
	ctx := b.Context()
	cmd := redis.NewCmd(ctx, "get", "key")
	b.ReportAllocs()
	for b.Loop() {
		if err := process(ctx, cmd); err != nil {
			b.Fatal(err)
		}
	}
}

func TestRedisCommandDeadline(t *testing.T) {
	client := newTestClient(t)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	// A blocking read should stop at the caller's deadline, before Redis
	// returns its own nil result. Use a unique key on the test instance.
	err := client.BLPop(ctx, time.Second, "mulan:rdb:test:"+strconv.FormatInt(time.Now().UnixNano(), 10)).Err()
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("BLPop returned %v, want context deadline", err)
	}
	if err := client.Ping(t.Context()).Err(); err != nil {
		t.Fatalf("client unusable after timeout: %v", err)
	}
}

func TestAddr(t *testing.T) {
	for _, host := range []string{"::1", "[::1]"} {
		if got := (&Config{Host: host, Port: 6379}).Addr(); got != "[::1]:6379" {
			t.Fatal(got)
		}
	}
	if _, err := New(nil); err == nil {
		t.Fatal("missing config accepted")
	}
}

func TestNewContextChecksBeforeDial(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, cfg := range []Config{{Port: 0}, {Port: -1}, {Port: 65536}, {Port: 6379, DB: -1}} {
		if client, err := NewContext(ctx, &cfg); client != nil || err == nil || errors.Is(err, context.Canceled) {
			t.Fatalf("expected configuration error for port %d, DB %d, got %v", cfg.Port, cfg.DB, err)
		}
	}
	if client, err := NewContext(ctx, &Config{Port: 6379}); client != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation before dial, got %v", err)
	}
}

func TestNewContextHandshakeDeadline(t *testing.T) {
	// Accept TCP at the kernel level without replying to the Redis handshake.
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	addr := listener.Addr().(*net.TCPAddr)
	client, err := NewContext(ctx, &Config{Host: addr.IP.String(), Port: addr.Port})
	if client != nil || !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("expected initialization deadline, got %v", err)
	}
}

func TestDebugHookLogsOnlyCommand(t *testing.T) {
	core, entries := observer.New(zap.DebugLevel)
	defer zap.ReplaceGlobals(zap.New(core))()
	process := DebugHook{}.ProcessHook(func(context.Context, redis.Cmder) error { return nil })
	for _, cmd := range []*redis.Cmd{
		redis.NewCmd(t.Context(), "set", []byte("key"), "value"),
		redis.NewCmd(t.Context(), "auth", "value"),
		redis.NewCmd(t.Context(), "get", "key"),
	} {
		cmd.SetVal("value")
		if err := process(t.Context(), cmd); err != nil {
			t.Fatal(err)
		}
	}
	logs := entries.All()
	if len(logs) != 3 {
		t.Fatal(len(logs))
	}
	for i, want := range []string{"set", "auth", "get"} {
		if logs[i].ContextMap()["cmd"] != want {
			t.Error("unexpected command field", i)
		}
	}
}

func newTestClient(t *testing.T) *redis.Client {
	t.Helper()
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		t.Skip("REDIS_ADDR is unset")
	}
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	p, err := strconv.Atoi(port)
	if err != nil {
		t.Fatal(err)
	}
	client, err := New(&Config{Host: host, Port: p, Debug: true})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func TestRedis(t *testing.T) {
	client := newTestClient(t)
	if result, err := client.Ping(t.Context()).Result(); err != nil || result != "PONG" {
		t.Fatal(result, err)
	}
}
