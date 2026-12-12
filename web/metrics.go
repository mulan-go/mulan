package web

import (
	"slices"
	"strconv"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/penglongli/gin-metrics/bloom"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

// Keep the gin-metrics series and labels shared by all listeners. Its stock
// middleware resets an unsynchronized visitor filter each time it is installed.
var metricsMiddleware = sync.OnceValue(func() gin.HandlerFunc {
	labels := []string{"uri", "method", "code"}
	total := promauto.NewCounter(prometheus.CounterOpts{Name: "gin_request_total", Help: "Total requests."})
	visitors := promauto.NewCounter(prometheus.CounterOpts{Name: "gin_request_uv_total", Help: "Estimated distinct client IPs."})
	requestBytes := promauto.NewCounter(prometheus.CounterOpts{Name: "gin_request_body_total", Help: "Request body bytes."})
	responseBytes := promauto.NewCounter(prometheus.CounterOpts{Name: "gin_response_body_total", Help: "Response body bytes."})
	requests := promauto.NewCounterVec(prometheus.CounterOpts{Name: "gin_uri_request_total", Help: "Requests by route, method and status."}, labels)
	slow := promauto.NewCounterVec(prometheus.CounterOpts{Name: "gin_slow_request_total", Help: "Requests exceeding ten seconds."}, labels)
	duration := promauto.NewHistogramVec(prometheus.HistogramOpts{
		Name: "gin_request_duration", Help: "Request duration in seconds.", Buckets: []float64{0.1, 0.3, 1.2, 5, 10},
	}, []string{"uri"})

	seen := bloom.NewBloomFilter()
	var mu sync.Mutex
	return func(c *gin.Context) {
		if slices.Contains(loggerSkipPaths, c.Request.URL.Path) {
			c.Next()
			return
		}
		start := time.Now()
		c.Next()
		elapsed := time.Since(start)
		path, method, status := c.FullPath(), c.Request.Method, strconv.Itoa(c.Writer.Status())
		total.Inc()
		requests.WithLabelValues(path, method, status).Inc()
		duration.WithLabelValues(path).Observe(elapsed.Seconds())
		if elapsed > 10*time.Second {
			slow.WithLabelValues(path, method, status).Inc()
		}
		requestBytes.Add(float64(max(0, c.Request.ContentLength)))
		responseBytes.Add(float64(max(0, c.Writer.Size())))

		ip := c.ClientIP()
		mu.Lock()
		if !seen.Contains(ip) {
			seen.Add(ip)
			visitors.Inc()
		}
		mu.Unlock()
	}
})

func registerMetrics(engine *gin.Engine) {
	engine.Use(metricsMiddleware())
	engine.GET("/metrics", gin.WrapH(promhttp.Handler()))
}
