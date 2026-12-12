package web_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/gin-gonic/gin"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"

	"github.com/mulan-go/mulan/web"
)

func BenchmarkBuildWithRoutes(b *testing.B) {
	paths := make([]string, 500)
	for i := range paths {
		paths[i] = fmt.Sprintf("/resources/%d", i)
	}
	router := func(r gin.IRouter) {
		for _, path := range paths {
			r.GET(path, web.DefaultHealthHandler)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		web.New(&web.Config{Prefix: "/v1"}, nil, router).Build()
	}
}

func TestApplicationCatchAllTakesPrecedence(t *testing.T) {
	s := web.New(&web.Config{Host: "127.0.0.1", Metrics: true, Pprof: true}, nil, func(router gin.IRouter) {
		router.GET("/*path", func(c *gin.Context) { c.String(http.StatusOK, "application") })
	}).Build()
	for _, path := range []string{"/version", "/health", "/healthz", "/ready", "/other", "/metrics", "/pprof/"} {
		rec := httptest.NewRecorder()
		s.Engine().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "application" {
			t.Fatalf("%s: %d %q", path, rec.Code, rec.Body.String())
		}
	}
}

func TestApplicationDiagnosticRoutesTakePrecedence(t *testing.T) {
	s := web.New(&web.Config{Host: "127.0.0.1", Metrics: true, Pprof: true}, nil, func(router gin.IRouter) {
		router.GET("/metrics", func(c *gin.Context) { c.String(http.StatusOK, "application") })
		router.GET("/pprof/*path", func(c *gin.Context) { c.String(http.StatusOK, "application") })
		router.POST("/health", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	}).Build()
	for _, path := range []string{"/metrics", "/pprof/heap"} {
		rec := httptest.NewRecorder()
		s.Engine().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK || rec.Body.String() != "application" {
			t.Fatalf("%s: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	rec := httptest.NewRecorder()
	s.Engine().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatal("POST route masked default GET /health")
	}
}

func TestPprofCoexistsWithUnrelatedRoutes(t *testing.T) {
	s := web.New(&web.Config{Host: "127.0.0.1", Pprof: true}, nil, func(router gin.IRouter) {
		router.GET("/pprof/custom", web.DefaultHealthHandler)
		router.POST("/pprof/heap", web.DefaultHealthHandler)
	}).Build()
	for _, path := range []string{"/pprof/custom", "/pprof/", "/pprof/heap", "/pprof/symbol"} {
		rec := httptest.NewRecorder()
		s.Engine().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
		if rec.Code != http.StatusOK {
			t.Errorf("GET %s returned %d", path, rec.Code)
		}
	}
}

func TestPprofRespectsExactApplicationRoute(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodPost} {
		s := web.New(&web.Config{Host: "127.0.0.1", Pprof: true}, nil, func(router gin.IRouter) {
			router.Handle(method, "/pprof/symbol", func(c *gin.Context) { c.Status(http.StatusNoContent) })
		}).Build()
		rec := httptest.NewRecorder()
		s.Engine().ServeHTTP(rec, httptest.NewRequest(method, "/pprof/symbol", nil))
		if rec.Code != http.StatusNoContent {
			t.Errorf("%s /pprof/symbol returned %d", method, rec.Code)
		}
	}
}

func TestRecoveredRequestMetrics(t *testing.T) {
	s := web.New(&web.Config{Host: "127.0.0.1", Metrics: true}, nil, func(router gin.IRouter) {
		router.GET("/failure/:id", func(*gin.Context) { panic("expected failure") })
	}).Build()
	rec := httptest.NewRecorder()
	s.Engine().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/failure/42", nil))
	if rec.Code != http.StatusInternalServerError || rec.Header().Get("X-Request-ID") == "" {
		t.Fatalf("recovery: %d %v", rec.Code, rec.Header())
	}
	rec = httptest.NewRecorder()
	s.Engine().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/metrics", nil))
	if !strings.Contains(rec.Body.String(), `gin_uri_request_total{code="500",method="GET",uri="/failure/:id"}`) {
		t.Error("missing recovered request metric for route and status")
	}
}

func TestNew(t *testing.T) {
	logger, err := zap.NewDevelopment(zap.AddCaller())
	if err != nil {
		t.Fatal(err)
	}
	undo := zap.ReplaceGlobals(logger)
	defer undo()

	cfg := &web.Config{
		Host:  "127.0.0.1",
		Port:  3003,
		Pprof: false,
	}
	webInfo := &web.Info{
		Name:    "test",
		Version: "1.0.0",
		Commit:  "dev",
		BuildAt: "2026-07-30T00:00:00Z",
	}
	webSrv := web.New(cfg, webInfo, func(api gin.IRouter) {
		api.Handle("GET", "/aaa", func(c *gin.Context) {
			zap.L().Info("Hello, World!")
			c.String(200, "Hello, World!")
		})
	})
	response := httptest.NewRecorder()
	webSrv.Build().Engine().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/aaa", nil))
	if response.Code != http.StatusOK || response.Body.String() != "Hello, World!" {
		t.Fatalf("response = (%d, %q)", response.Code, response.Body.String())
	}
}

func TestDiagnosticRoutesRequireLoopback(t *testing.T) {
	for _, tt := range []struct {
		host    string
		enabled bool
	}{
		{"0.0.0.0", false}, {"::", false}, {"", false}, {"127.0.0.1", true}, {"::1", true},
	} {
		s := web.New(&web.Config{Host: tt.host, Pprof: true, Metrics: true}, nil, nil).Build()
		var metrics, pprof bool
		for _, route := range s.Routes() {
			metrics = metrics || route.Path == "/metrics"
			pprof = pprof || strings.HasPrefix(route.Path, "/pprof/")
		}
		if metrics != tt.enabled || pprof != tt.enabled {
			t.Errorf("%q: metrics=%v pprof=%v", tt.host, metrics, pprof)
		}
	}
}

func TestMultipleMetricsRouters(t *testing.T) {
	var wg sync.WaitGroup
	for range 3 {
		wg.Go(func() {
			s := web.New(&web.Config{Host: "127.0.0.1", Metrics: true}, nil, func(r gin.IRouter) {
				r.GET("/business", func(c *gin.Context) { c.Status(http.StatusNoContent) })
			}).Build()
			s.Engine().ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/business", nil))
			rec := httptest.NewRecorder()
			s.Engine().ServeHTTP(rec, httptest.NewRequest("GET", "/metrics", nil))
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "gin_request_total") {
				t.Errorf("metrics response %d", rec.Code)
			}
		})
	}
	wg.Wait()
}

func TestServiceLifecycle(t *testing.T) {
	cfg := &web.Config{Host: "::1", Port: 1234}
	if cfg.GetEndpoint() != "[::1]:1234" {
		t.Fatal(cfg.GetEndpoint())
	}
	cfg.Host, cfg.Port = "[::1]", 4321
	if cfg.GetEndpoint() != "[::1]:4321" {
		t.Fatal(cfg.GetEndpoint())
	}
	s := web.New(cfg, nil, nil)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if err := s.Shutdown(t.Context()); err != nil {
		t.Fatal(err)
	}
	r := s.Build().Engine()
	if r != s.Build().Engine() {
		t.Fatal("repeated Build replaced router")
	}
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest("GET", "/version", nil))
	if rec.Code != 200 {
		t.Fatal(rec.Code)
	}
}

func TestServeReturnsListenError(t *testing.T) {
	service := web.New(&web.Config{
		Host: "invalid host", Port: 8080,
	}, &web.Info{Name: "test"}, nil)
	if err := service.Serve(); err == nil {
		t.Fatal("Serve() error = nil")
	}
}

func TestVersionHandlerIsServiceScoped(t *testing.T) {
	first := web.New(&web.Config{}, &web.Info{Name: "first"}, nil).Build()
	second := web.New(&web.Config{}, &web.Info{Name: "second"}, nil).Build()

	for _, test := range []struct {
		service *web.Service
		want    string
	}{
		{service: first, want: "first"},
		{service: second, want: "second"},
	} {
		response := httptest.NewRecorder()
		test.service.Engine().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/version", nil))
		var body struct {
			Name string `json:"name"`
		}
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Name != test.want {
			t.Fatalf("name = %q, want %q", body.Name, test.want)
		}
	}
}

func TestHandlerOverridesAreServiceScoped(t *testing.T) {
	first := web.New(&web.Config{}, &web.Info{Name: "first"}, nil)
	first.SetVersionHandler(func(c *gin.Context) {
		c.Status(http.StatusCreated)
	})
	first.SetHealthzHandler(func(c *gin.Context) {
		c.Status(http.StatusAccepted)
	})
	first.SetReadinessHandler(func(c *gin.Context) {
		c.Status(http.StatusNoContent)
	})
	second := web.New(&web.Config{}, &web.Info{Name: "second"}, nil)
	first.Build()
	second.Build()

	for path, want := range map[string]int{
		"/version": http.StatusCreated,
		"/healthz": http.StatusAccepted,
		"/ready":   http.StatusNoContent,
	} {
		response := httptest.NewRecorder()
		first.Engine().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != want {
			t.Fatalf("first %s status = %d, want %d", path, response.Code, want)
		}
	}

	for _, path := range []string{"/version", "/healthz", "/ready"} {
		response := httptest.NewRecorder()
		second.Engine().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Code != http.StatusOK {
			t.Fatalf("second %s status = %d", path, response.Code)
		}
	}
}

func TestApplicationProbeRoutesTakePrecedence(t *testing.T) {
	service := web.New(&web.Config{Prefix: "/"}, &web.Info{Name: "test"}, func(router gin.IRouter) {
		router.GET("/ready", func(c *gin.Context) { c.String(http.StatusOK, "application-ready") })
		router.GET("/healthz", func(c *gin.Context) { c.String(http.StatusOK, "application-healthz") })
	}).Build()

	for path, want := range map[string]string{
		"/ready":   "application-ready",
		"/healthz": "application-healthz",
	} {
		response := httptest.NewRecorder()
		service.Engine().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
		if response.Body.String() != want {
			t.Fatalf("%s body = %q, want %q", path, response.Body.String(), want)
		}
	}
}

func TestDefaultLoggerSkipsDiagnosticAndNotFoundRequests(t *testing.T) {
	core, observed := observer.New(zap.InfoLevel)
	undo := zap.ReplaceGlobals(zap.New(core))
	defer undo()

	service := web.New(&web.Config{Prefix: "/"}, &web.Info{Name: "test"}, func(router gin.IRouter) {
		router.GET("/business/version", func(c *gin.Context) { c.Status(http.StatusNoContent) })
	}).Build()
	for _, path := range []string{"/healthz", "/ready", "/missing"} {
		response := httptest.NewRecorder()
		service.Engine().ServeHTTP(response, httptest.NewRequest(http.MethodGet, path, nil))
	}
	if observed.Len() != 0 {
		t.Fatalf("diagnostic/not-found log count = %d", observed.Len())
	}

	response := httptest.NewRecorder()
	service.Engine().ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/business/version", nil))
	if observed.Len() != 1 {
		t.Fatalf("business log count = %d", observed.Len())
	}
}
