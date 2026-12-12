package web

import (
	"context"
	"errors"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/gin-contrib/pprof"
	"github.com/gin-contrib/requestid"
	ginzap "github.com/gin-contrib/zap"
	"github.com/gin-gonic/gin"
	"go.uber.org/zap"

	"github.com/mulan-go/mulan/app/service"
)

// 默认超时配置
const (
	defaultReadTimeout    = 30 * time.Second
	defaultWriteTimeout   = 30 * time.Second
	defaultIdleTimeout    = 120 * time.Second
	defaultReadHeaderTime = 10 * time.Second
	defaultMaxHeaderBytes = 1 << 20 // 1MB
)

var _ service.Servicer = (*Service)(nil)

type Info struct {
	Name    string
	Version string
	Commit  string
	BuildAt string
}

type Service struct {
	conf             *Config
	info             *Info
	routerFn         func(gin.IRouter)
	versionHandler   gin.HandlerFunc
	healthzHandler   gin.HandlerFunc
	readinessHandler gin.HandlerFunc
	engine           *gin.Engine
	server           *http.Server
	buildOnce        sync.Once
}

func (s *Service) Shutdown(ctx context.Context) error {
	err := s.server.Shutdown(ctx)
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Service) Close() error {
	err := s.server.Close()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *Service) Server() *http.Server    { return s.server }
func (s *Service) Routes() []gin.RouteInfo { return s.engine.Routes() }
func (s *Service) Engine() *gin.Engine     { return s.engine }

func (s *Service) Serve() error {
	s.Build()
	zap.L().Info("HTTP Server Listening on",
		zap.String("host", s.conf.Host),
		zap.Int("port", s.conf.Port),
	)
	err := s.server.ListenAndServe()
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}

func (s *Service) SetVersionHandler(h gin.HandlerFunc) {
	s.versionHandler = h
}

func (s *Service) SetReadinessHandler(h gin.HandlerFunc) {
	s.readinessHandler = h
}

func (s *Service) SetHealthzHandler(h gin.HandlerFunc) {
	s.healthzHandler = h
}

func New(conf *Config, info *Info, fn func(gin.IRouter)) *Service {
	return &Service{conf: conf, info: info, routerFn: fn, server: &http.Server{
		ReadTimeout:       defaultReadTimeout,
		WriteTimeout:      defaultWriteTimeout,
		IdleTimeout:       defaultIdleTimeout,
		ReadHeaderTimeout: defaultReadHeaderTime,
		MaxHeaderBytes:    defaultMaxHeaderBytes,
	}}
}

func (s *Service) Build() *Service {
	s.buildOnce.Do(s.build)
	return s
}

// requestid.New sets a process-wide header name.
var requestIDMiddleware = requestid.New()

func (s *Service) build() {
	if s.conf.Debug {
		gin.SetMode(gin.DebugMode)
	} else {
		gin.SetMode(gin.ReleaseMode)
	}
	ginLog := zap.L().Named("gin")

	s.engine = gin.New()

	// Measure after recovery has converted a handler panic into an HTTP status.
	loopback := (s.conf.Metrics || s.conf.Pprof) && isLoopbackHost(s.conf.Host)
	metricsEnabled := s.conf.Metrics && loopback
	pprofEnabled := s.conf.Pprof && loopback
	if s.conf.Pprof && !pprofEnabled {
		zap.L().Warn("pprof disabled on non-loopback listener")
	}
	if s.conf.Metrics && !metricsEnabled {
		zap.L().Warn("metrics disabled on non-loopback listener")
	}
	if metricsEnabled {
		s.engine.Use(metricsMiddleware())
	}

	s.engine.Use(
		// Recovery
		ginzap.RecoveryWithZap(ginLog, true),
		// RequestID
		requestIDMiddleware,
		// Logger
		defaultLogger(ginLog),
	)

	if s.versionHandler == nil {
		s.versionHandler = VersionHandler(s.info)
	}
	if s.healthzHandler == nil {
		s.healthzHandler = DefaultHealthHandler
	}
	if s.readinessHandler == nil {
		s.readinessHandler = s.healthzHandler
	}

	// Register Router
	if s.routerFn != nil {
		api := s.engine.Group(s.conf.Prefix)
		s.routerFn(api)
	}

	s.registerDefaults(metricsEnabled, pprofEnabled)

	s.server.Addr = s.conf.Addr()
	s.server.Handler = s.engine
}

func (s *Service) registerDefaults(metricsEnabled, pprofEnabled bool) {
	defaults := [...]struct {
		path    string
		handler gin.HandlerFunc
	}{
		{"/version", s.versionHandler},
		{"/health", s.healthzHandler},
		{"/healthz", s.healthzHandler},
		{"/ready", s.readinessHandler},
	}
	// Gin materializes the complete route tree on every Routes call.
	for _, route := range s.engine.Routes() {
		// Pprof installs GET and POST handlers as a group. Avoid partially
		// overriding a group already owned by the application.
		if pprofEnabled && conflictsWithPprof(route) {
			pprofEnabled = false
		}
		if route.Method != http.MethodGet {
			continue
		}
		// A root catch-all owns every default path. Registering any of
		// them would make Gin panic when the service starts.
		if strings.HasPrefix(route.Path, "/*") {
			return
		}
		if route.Path == "/metrics" {
			metricsEnabled = false
		}
		for i := range defaults {
			if route.Path == defaults[i].path {
				defaults[i].handler = nil
			}
		}
	}
	if pprofEnabled {
		pprof.RouteRegister(s.engine, "/pprof")
	}
	if metricsEnabled {
		registerMetrics(s.engine)
	}
	for _, route := range defaults {
		if route.handler != nil {
			s.engine.GET(route.path, route.handler)
		}
	}
}

// Derive exact method/path pairs from the installed version of gin-contrib/pprof.
var pprofRoutes = sync.OnceValue(func() []gin.RouteInfo {
	engine := gin.New()
	pprof.RouteRegister(engine, "/pprof")
	return engine.Routes()
})

func conflictsWithPprof(route gin.RouteInfo) bool {
	if route.Method != http.MethodGet && route.Method != http.MethodPost {
		return false
	}
	if strings.HasPrefix(route.Path, "/*") || strings.HasPrefix(route.Path, "/pprof/*") {
		return true
	}
	if strings.HasPrefix(route.Path, "/pprof/") {
		for _, p := range pprofRoutes() {
			if p.Method == route.Method && p.Path == route.Path {
				return true
			}
		}
	}
	return false
}

func isLoopbackHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}
