package session_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/mulan-go/mulan/auth/session"
)

func TestSessionJSONDoesNotPartiallyApplyInvalidFields(t *testing.T) {
	s := session.NewSession(t.Context(), session.NewMemStore(), &session.DefaultData{ID_: 7})
	if err := s.UnmarshalJSON([]byte(`{"id":9,"roles":false}`)); err == nil {
		t.Fatal("malformed roles should fail to decode")
	}
	if s.ID() != 7 {
		t.Fatal("failed decode changed the session")
	}
}

func TestConcurrentSessionJSON(t *testing.T) {
	s := session.NewSession(t.Context(), session.NewMemStore(), &session.DefaultData{})
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for i := range 100 {
				s.SetID(uint64(i))
				s.SetValues("item", i)
				if err := s.UnmarshalJSON([]byte(`{"roles":["member"]}`)); err != nil {
					t.Error(err)
				}
				if !s.HasRole("member") {
					t.Error("lost role")
				}
				if _, err := s.MarshalJSON(); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
}

type failedSaveStore struct{ session.Store }

func (failedSaveStore) Save(context.Context, session.Data, ...time.Duration) error {
	return errors.New("save failed")
}

func TestFailedSaveDoesNotPublishToken(t *testing.T) {
	r := gin.New()
	r.Use(session.Mw("test", failedSaveStore{session.NewMemStore()}))
	r.GET("/", func(c *gin.Context) {
		sess := session.Default(c)
		sess.SetID(1)
		if err := sess.Save(); err == nil || !sess.IsNil {
			t.Fatal("failed save published a session")
		}
		c.AbortWithStatus(http.StatusInternalServerError)
	})
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
	resp := w.Result()
	if resp.StatusCode != 500 || resp.Header.Get("X-Token") != "" || len(resp.Cookies()) != 0 {
		t.Fatal("unexpected login response")
	}
}

func TestPooledSessionLoadsIdentity(t *testing.T) {
	store := session.NewMemStore()
	d := &session.DefaultData{}
	d.SetID(7)
	if err := store.Save(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	for _, token := range []string{d.Token(), "missing", ""} {
		s := session.NewSessionWithPool(t.Context(), store, &session.DefaultData{Token_: token})
		if s.IsNil != (token != d.Token()) {
			t.Error("unexpected initial session state")
		}
		if token == d.Token() && s.ID() != 7 {
			t.Error("session not loaded")
		}
		session.ReleaseSession(s)
	}
}

func TestLogoutClearsResponseCookie(t *testing.T) {
	router := buildInitNameRouter(t, &session.Config{Name: "auth"})
	router.GET("/logout", session.AuthMW(), func(c *gin.Context) {
		if err := session.Default(c).Clear(); err != nil {
			t.Fatal(err)
		}
		c.JSON(200, gin.H{"ok": true})
	})
	login := httptest.NewRecorder()
	router.ServeHTTP(login, httptest.NewRequest("GET", "/login", nil))
	cookies := login.Result().Cookies()
	if len(cookies) != 1 {
		t.Fatalf("expected login cookie")
	}
	req := httptest.NewRequest("GET", "/logout", nil)
	req.AddCookie(cookies[0])
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	resp := w.Result()
	expired := resp.Cookies()
	if resp.StatusCode != 200 || resp.Header.Get("X-Token") != "" || len(expired) != 1 || expired[0].Name != "auth" || expired[0].MaxAge >= 0 {
		t.Fatal("logout did not revoke the cookie")
	}
}

func TestClearRemovesSavedIdentity(t *testing.T) {
	store := session.NewMemStore()
	s := session.NewSession(t.Context(), store, &session.DefaultData{})
	s.SetID(42)
	s.SetRoles([]string{"admin"})
	if err := s.Save(); err != nil {
		t.Fatal(err)
	}
	old := s.Token()
	if err := s.Clear(); err != nil {
		t.Fatal(err)
	}
	if s.Token() == "" || s.Token() == old || !s.IsNil || s.ID() != 0 || s.HasRole("admin") {
		t.Fatal("clear did not reset the session")
	}
	for _, token := range []string{old, s.Token()} {
		if _, err := store.Get(t.Context(), token); !errors.Is(err, session.ErrTokenNotFound) {
			t.Fatalf("unexpected stored session after clear: %v", err)
		}
	}
}

func TestTokenHeadersReachClient(t *testing.T) {
	for _, only := range []bool{true, false} {
		r := buildInitNameRouter(t, &session.Config{HeaderOnly: only})
		login := httptest.NewRecorder()
		r.ServeHTTP(login, httptest.NewRequest(http.MethodGet, "/login", nil))
		resp := login.Result()
		resp.Body.Close()
		if resp.Header.Get("X-Token") == "" || resp.Header.Get("X-Token") != login.Body.String() {
			t.Fatal("session header missing from the committed HTTP response")
		}
		if (len(resp.Cookies()) == 0) != only {
			t.Fatalf("unexpected cookies for header-only=%v", only)
		}
	}
}

func TestMemoryStoreRequiresSave(t *testing.T) {
	store := session.NewMemStore()
	d := &session.DefaultData{}
	roles := []string{"user"}
	d.SetRoles(roles).SetValues("a", 1)
	if err := store.Save(t.Context(), d); err != nil {
		t.Fatal(err)
	}
	roles[0] = "changed"
	d.SetValues("a", 2)
	read, err := store.Get(t.Context(), d.Token())
	if err != nil || read.Roles()[0] != "user" || read.Get("a") != 1 {
		t.Fatalf("mutation after save changed stored data: %+v, %v", read, err)
	}
	read.SetID(123)
	again, err := store.Get(t.Context(), d.Token())
	if err != nil || again.ID() != 0 {
		t.Fatalf("mutation after get changed stored data: %+v, %v", again, err)
	}
}
