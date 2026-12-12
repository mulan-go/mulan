package rdb

import (
	"context"
	"net"
	"os"
	"strconv"
	"testing"

	"github.com/redis/go-redis/v9"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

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

func TestRedis(t *testing.T) {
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
	defer client.Close()
	if result, err := client.Ping(t.Context()).Result(); err != nil || result != "PONG" {
		t.Fatal(result, err)
	}
}
