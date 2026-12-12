package session_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mulan-go/mulan/auth/session"
)

func TestTokenMem(t *testing.T) {
	checkSessionRoundTrip(t, session.NewMemStore())
}

func TestTokenRedis(t *testing.T) {
	client, ok := getRedisClient()
	if !ok {
		t.Skip("Redis unavailable")
	}
	defer client.Close()
	store, err := session.NewRedisStore(client, 0)
	if err != nil {
		t.Fatal(err)
	}
	checkSessionRoundTrip(t, store)

	ctx := t.Context()
	d := &session.DefaultData{}
	if err := store.Save(ctx, d, time.Minute); err != nil {
		t.Fatal(err)
	}
	defer store.Clear(ctx, d.Token())
	key := session.DefaultKeyPrefix + d.Token()
	if ttl, err := client.PTTL(ctx, key).Result(); err != nil || ttl <= 0 || ttl > time.Minute {
		t.Fatal(ttl, err)
	}
	if err := store.Save(ctx, d); err != nil {
		t.Fatal(err)
	}
	if ttl, err := client.PTTL(ctx, key).Result(); err != nil || ttl != -1 {
		t.Fatal(ttl, err)
	}
}

func checkSessionRoundTrip(t *testing.T, store session.Store) {
	t.Helper()
	r := gin.New()
	r.Use(session.Mw("token", store))
	r.GET("/login", func(c *gin.Context) {
		s := session.Default(c)
		s.SetID(1)
		s.SetRoles([]string{"admin"})
		s.SetValues("zone", "east")
		if err := s.Save(); err != nil {
			t.Fatal(err)
		}
		c.Status(http.StatusNoContent)
	})
	r.GET("/info", session.AuthMW(), func(c *gin.Context) {
		s := session.Default(c)
		if s.ID() != 1 || !s.HasRole("admin") || s.Get("zone") != "east" {
			t.Error("session data lost")
		}
		c.Status(http.StatusNoContent)
	})
	request := func(path, token string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", path, nil)
		req.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		return w
	}
	unknown := strings.Repeat("a", 40)
	login := request("/login", unknown)
	token := login.Result().Header.Get("X-Token")
	if token == "" || token == unknown {
		t.Fatal("login did not issue a fresh token")
	}
	defer store.Clear(t.Context(), token)
	if got := request("/info", token).Code; got != http.StatusNoContent {
		t.Fatal(got)
	}
	if got := request("/info", unknown).Code; got != http.StatusUnauthorized {
		t.Fatal(got)
	}
}
