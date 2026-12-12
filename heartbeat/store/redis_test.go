package store

import (
	"encoding/json"
	"errors"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/mulan-go/mulan/heartbeat/core"
	"github.com/redis/go-redis/v9"
)

func TestRedisStoreLifecycle(t *testing.T) {
	addr := os.Getenv("REDIS_ADDR")
	if addr == "" {
		t.Skip("REDIS_ADDR is unset")
	}
	r := redis.NewClient(&redis.Options{Addr: addr})
	defer r.Close()
	ctx := t.Context()
	s := NewRedisStore(r, core.WithKeyPrefix("heartbeat:test:"+uuid.NewString()+":"), core.WithCleanupInterval(0))
	defer s.Close()
	defer r.Del(ctx, s.indexKey(), s.key("index"), s.key("~index"), s.key("ordinary"))
	for _, id := range []string{"index", "~index", "ordinary"} {
		if err := s.Register(ctx, &core.ClientInfo{ID: id}); err != nil {
			t.Fatal(err)
		}
	}
	if list, err := s.List(ctx); err != nil || len(list) != 3 {
		t.Fatal(list, err)
	}
	expired, err := s.Get(ctx, "ordinary")
	if err != nil {
		t.Fatal(err)
	}
	expired.LastHeartbeat = time.Now().Add(-time.Minute)
	encoded, err := json.Marshal(expired)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Set(ctx, s.key("ordinary"), encoded, 0).Err(); err != nil {
		t.Fatal(err)
	}
	if online, err := s.ListOnline(ctx); err != nil || len(online) != 2 {
		t.Fatal(online, err)
	}
	if n, err := s.CountOnline(ctx); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	var wg sync.WaitGroup
	for _, k := range []string{"a", "b", "c", "d"} {
		wg.Go(func() {
			if err := s.Heartbeat(ctx, "index", map[string]string{k: k}); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got, err := s.Get(ctx, "index"); err != nil || len(got.Metadata) != 4 {
		t.Fatal(got, err)
	}
	if err := s.Unregister(ctx, "index"); err != nil {
		t.Fatal(err)
	}
	if err := s.Heartbeat(ctx, "index", nil); !errors.Is(err, core.ErrClientNotFound) {
		t.Fatal(err)
	}
	if n, err := s.Cleanup(ctx, time.Hour); err != nil || n != 0 {
		t.Fatal(n, err)
	}
	if n, err := s.Cleanup(ctx, 0); err != nil || n != 2 {
		t.Fatal(n, err)
	}
	if n, err := s.Count(ctx); err != nil || n != 0 {
		t.Fatal(n, err)
	}
}
