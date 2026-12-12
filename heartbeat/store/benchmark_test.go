package store

import (
	"os"
	"strconv"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mulan-go/mulan/heartbeat/core"
	"github.com/redis/go-redis/v9"
)

func benchmarkClient(id string) *core.ClientInfo {
	return &core.ClientInfo{
		ID: id, Name: "service", IP: "127.0.0.1", Port: 8080,
		Metadata: map[string]string{"zone": "east", "node": id, "status": "ready", "version": "1"},
	}
}

func BenchmarkMemoryHeartbeat(b *testing.B) {
	s := newTestStore()
	defer s.Close()
	ctx := b.Context()
	if err := s.Register(ctx, benchmarkClient("agent")); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if err := s.Heartbeat(ctx, "agent", nil); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkCountOnline(b *testing.B) {
	b.Run("Memory", func(b *testing.B) {
		s := NewMemoryStore(core.WithAutoCleanup(false), core.WithDefaultTimeout(time.Hour))
		defer s.Close()
		benchmarkCountOnline(b, s)
	})
	b.Run("Redis", func(b *testing.B) {
		addr := os.Getenv("REDIS_ADDR")
		if addr == "" {
			b.Skip("REDIS_ADDR is unset")
		}
		r := redis.NewClient(&redis.Options{Addr: addr})
		defer r.Close()
		s := NewRedisStore(r, core.WithAutoCleanup(false), core.WithDefaultTimeout(time.Hour),
			core.WithKeyPrefix("heartbeat:bench:"+uuid.NewString()+":"))
		defer s.Close()
		benchmarkCountOnline(b, s)
	})
}

func benchmarkCountOnline(b *testing.B, s core.Store) {
	ctx := b.Context()
	const clients = 256
	for i := range clients {
		id := strconv.Itoa(i)
		if err := s.Register(ctx, benchmarkClient(id)); err != nil {
			b.Fatal(err)
		}
		defer s.Unregister(ctx, id)
	}
	b.ReportAllocs()
	for b.Loop() {
		if n, err := s.CountOnline(ctx); err != nil || n != clients {
			b.Fatalf("count = %d, err = %v", n, err)
		}
	}
}
