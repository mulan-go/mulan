package session

import (
	"errors"
	"fmt"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

type generatedTokenData struct {
	DefaultData
	calls int
}

func (d *generatedTokenData) New() string {
	d.calls++
	return fmt.Sprintf("generated-%d", d.calls)
}

func TestStoreUsesGeneratedCustomToken(t *testing.T) {
	fs, err := NewFsStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, store := range []Store{NewMemStore(), NewShardedMemStore(4), fs} {
		d := &generatedTokenData{}
		d.SetID(7)
		if err := store.Save(t.Context(), d); err != nil {
			t.Fatal(err)
		}
		got, err := store.Get(t.Context(), "generated-1")
		if err != nil || got.Token() != "generated-1" || got.ID() != 7 || d.calls != 1 {
			t.Fatalf("%T did not persist the generated token: %+v, %v", store, got, err)
		}
	}
}

func TestSessionGeneratesCustomTokenOncePerRotation(t *testing.T) {
	store := NewMemStore()
	d := &generatedTokenData{}
	s := NewSession(t.Context(), store, d)
	for i := 1; i <= 2; i++ {
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
		if d.calls != i || s.Token() != d.Token() {
			t.Fatalf("rotation %d: generated %d tokens, inconsistent=%t", i, d.calls, s.Token() != d.Token())
		}
		if _, err := store.Get(t.Context(), s.Token()); err != nil {
			t.Fatal(err)
		}
		if i == 1 {
			if err := s.Clear(); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func TestMemStoreExpiryQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := NewMemStore(0)
		save := func(token string, lifetime time.Duration) {
			t.Helper()
			if err := s.Save(t.Context(), &DefaultData{Token_: token}, lifetime); err != nil {
				t.Fatal(err)
			}
		}
		for i := range 24 {
			save(fmt.Sprint(i), time.Second)
		}
		save("extend", time.Second)
		save("persist", time.Second)
		save("shorten", time.Hour)
		save("remove", time.Hour)
		save("persist", 0)
		save("shorten", time.Second)
		for range 20 {
			save("extend", time.Hour)
		}
		if err := s.Clear(t.Context(), "remove"); err != nil {
			t.Fatal(err)
		}
		if n := len(s.expirations); n != 26 {
			t.Fatalf("expected one expiry per timed session, got %d", n)
		}
		time.Sleep(time.Second)
		if _, err := s.Get(t.Context(), "shorten"); !errors.Is(err, ErrTokenExpired) {
			t.Fatalf("shortened session should expire at its deadline, got %v", err)
		}
		save("first", 0)
		if n := len(s.expirations); n == 0 || n >= 25 {
			t.Fatalf("expected incremental cleanup, got %d pending expiries", n)
		}
		save("second", 0)
		if len(s.data) != 4 || len(s.expirations) != 1 {
			t.Fatalf("got %d sessions and %d pending expiries", len(s.data), len(s.expirations))
		}
		for _, token := range []string{"persist", "extend"} {
			if _, err := s.Get(t.Context(), token); err != nil {
				t.Fatalf("lost %s: %v", token, err)
			}
		}
	})
}

func TestMemStoreConcurrentRenewal(t *testing.T) {
	s := NewMemStore(0)
	d := &DefaultData{Token_: "session"}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for range 100 {
				if err := s.Save(t.Context(), d, time.Duration(i%3)*time.Nanosecond); err != nil {
					t.Error(err)
				}
				_, _ = s.Get(t.Context(), d.Token())
			}
		})
	}
	wg.Wait()
	if err := s.Save(t.Context(), d, time.Hour); err != nil {
		t.Fatal(err)
	}
	if len(s.expirations) != 1 || s.expirations[0] != s.data[d.Token()] {
		t.Fatal("stale expiry entries after concurrent renewal")
	}
}

func TestShardedStoreConcurrentFirstSave(t *testing.T) {
	s := NewShardedMemStore(8)
	for range 20 {
		d := &DefaultData{}
		var wg sync.WaitGroup
		for range 16 {
			wg.Go(func() {
				if err := s.Save(t.Context(), d); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		data, err := s.Get(t.Context(), d.Token())
		if err != nil || data.Token() == "" || data.Token() != d.Token() {
			t.Fatal("stored token and key must agree")
		}
		if err := s.Clear(t.Context(), d.Token()); err != nil {
			t.Fatal(err)
		}
		for _, shard := range s.shards {
			if len(shard.data) != 0 || len(shard.expirations) != 0 {
				t.Fatal("concurrent initial saves left an unreachable session")
			}
		}
	}
}
