package log

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"go.uber.org/zap"
)

func TestInvalidAdaptorFailsInitialization(t *testing.T) {
	old := zap.L()
	defer zap.ReplaceGlobals(old)
	for _, dsn := range []string{
		"bad", "unknown://example", "file:///foo?max-backups=-1", "https:///missing",
		"http://example?buffer-size=-1", "http://example?timeout=0s", "http://example?batch-size=0",
		"http://example?max-retries=-1", "http://example?level=%xx", "https://example?ca-file=/missing/ca.pem",
	} {
		logger, err := NewWithConfig(&Config{Adaptors: []string{"http://localhost", dsn}})
		if err == nil {
			logger.Close()
			t.Errorf("accepted %q", dsn)
			continue
		}
		if !strings.Contains(err.Error(), "adaptor 2") || zap.L() != old {
			t.Errorf("initialization error: %v", err)
		}
	}
}

func testHTTPWriter(t *testing.T, endpoint string) *HTTPWriter {
	t.Helper()
	opts, err := parseHTTPOptions(endpoint + "?batch-size=4&max-retries=0&timeout=2s")
	if err != nil {
		t.Fatal(err)
	}
	w, closer, err := newHTTPWriter(opts)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = closer.Close() })
	return w.(*HTTPWriter)
}

func TestHTTPWriterDrain(t *testing.T) {
	var count atomic.Int32
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var batch []int
		if err := json.NewDecoder(r.Body).Decode(&batch); err != nil {
			t.Error(err)
		}
		count.Add(int32(len(batch)))
	}))
	defer s.Close()
	w := testHTTPWriter(t, s.URL)
	write := func() {
		if _, err := w.Write([]byte("1")); err != nil {
			t.Fatal(err)
		}
	}
	write()
	if err := w.Sync(); err != nil || count.Load() != 1 {
		t.Fatal(err, count.Load())
	}
	for range 31 {
		write()
	}
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			if err := w.Close(); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if count.Load() != 32 {
		t.Fatal(count.Load())
	}
	if _, err := w.Write([]byte("1")); !errors.Is(err, io.ErrClosedPipe) {
		t.Fatal(err)
	}
}

func TestHTTPWriterCloseLimitsRetryTime(t *testing.T) {
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer s.Close()
	opts, err := parseHTTPOptions(s.URL + "?max-retries=3&timeout=50ms")
	if err != nil {
		t.Fatal(err)
	}
	writer, closer, err := newHTTPWriter(opts)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write([]byte("1")); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- closer.Close() }()
	select {
	case err := <-done:
		if err == nil {
			t.Fatal("expected delivery error")
		}
	case <-time.After(time.Second):
		t.Fatal("close blocked on retry backoff")
	}
}

func TestHTTPWriterReportsErrors(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(503) })
	for _, s := range []*httptest.Server{httptest.NewServer(handler), httptest.NewTLSServer(handler)} {
		defer s.Close()
		w := testHTTPWriter(t, s.URL)
		if _, err := w.Write([]byte("1")); err != nil {
			t.Fatal(err)
		}
		err := w.Sync()
		if err == nil || strings.Contains(err.Error(), "503") != (s.TLS == nil) {
			t.Fatalf("unexpected response: %v", err)
		}
		if _, err := w.Write([]byte("2")); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err == nil {
			t.Fatal("missing send error")
		}
	}
}
