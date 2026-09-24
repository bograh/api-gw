package observability

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"log/slog"
	"net/http"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

type ctxKey string

const requestIDKey ctxKey = "request_id"

func RequestIDFrom(ctx context.Context) string {
	v, _ := ctx.Value(requestIDKey).(string)
	return v
}

func WithRequestID(ctx context.Context, id string) context.Context {
	return context.WithValue(ctx, requestIDKey, id)
}

func NewRequestID() string {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

// AccessEvent is a single request log record.
type AccessEvent struct {
	Method    string
	Path      string
	Status    int
	Duration  time.Duration
	RequestID string
	Remote    string
	Route     string
}

// AccessLogger writes access logs asynchronously via a buffered channel.
type AccessLogger struct {
	ch     chan AccessEvent
	log    *slog.Logger
	closed atomic.Bool
}

func NewAccessLogger(log *slog.Logger, buffer int) *AccessLogger {
	if buffer <= 0 {
		buffer = 4096
	}
	if log == nil {
		log = slog.Default()
	}
	return &AccessLogger{ch: make(chan AccessEvent, buffer), log: log}
}

func (a *AccessLogger) Start(ctx context.Context) {
	go func() {
		for {
			select {
			case <-ctx.Done():
				for {
					select {
					case ev := <-a.ch:
						a.write(ev)
					default:
						return
					}
				}
			case ev := <-a.ch:
				a.write(ev)
			}
		}
	}()
}

func (a *AccessLogger) Log(ev AccessEvent) {
	if a.closed.Load() {
		return
	}
	select {
	case a.ch <- ev:
	default:
		// drop rather than block request path
	}
}

func (a *AccessLogger) write(ev AccessEvent) {
	a.log.Info("access",
		"method", ev.Method,
		"path", ev.Path,
		"status", ev.Status,
		"duration_ms", ev.Duration.Milliseconds(),
		"request_id", ev.RequestID,
		"remote", ev.Remote,
		"route", ev.Route,
	)
}

func (a *AccessLogger) Close() {
	a.closed.Store(true)
}

// Metrics holds Prometheus collectors.
type Metrics struct {
	Requests      *prometheus.CounterVec
	Latency       *prometheus.HistogramVec
	UpstreamLat   *prometheus.HistogramVec
	InFlight      prometheus.Gauge
	BackendHealth *prometheus.GaugeVec
	RateLimited   prometheus.Counter
	CacheHits     prometheus.Counter
	CacheMisses   prometheus.Counter
}

func NewMetrics(reg prometheus.Registerer) *Metrics {
	factory := promauto.With(reg)
	return &Metrics{
		Requests: factory.NewCounterVec(prometheus.CounterOpts{
			Name: "gateway_requests_total",
			Help: "Total HTTP requests",
		}, []string{"route", "method", "status"}),
		Latency: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gateway_request_duration_seconds",
			Help:    "Request latency",
			Buckets: prometheus.DefBuckets,
		}, []string{"route"}),
		UpstreamLat: factory.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "gateway_upstream_duration_seconds",
			Help:    "Upstream latency",
			Buckets: prometheus.DefBuckets,
		}, []string{"upstream"}),
		InFlight: factory.NewGauge(prometheus.GaugeOpts{
			Name: "gateway_inflight_requests",
			Help: "In-flight requests",
		}),
		BackendHealth: factory.NewGaugeVec(prometheus.GaugeOpts{
			Name: "gateway_backend_healthy",
			Help: "Backend health (1=healthy)",
		}, []string{"upstream", "backend"}),
		RateLimited: factory.NewCounter(prometheus.CounterOpts{
			Name: "gateway_rate_limited_total",
			Help: "Rate limited requests",
		}),
		CacheHits: factory.NewCounter(prometheus.CounterOpts{
			Name: "gateway_cache_hits_total",
			Help: "Cache hits",
		}),
		CacheMisses: factory.NewCounter(prometheus.CounterOpts{
			Name: "gateway_cache_misses_total",
			Help: "Cache misses",
		}),
	}
}

// Ready tracks process readiness for /readyz.
type Ready struct {
	ready atomic.Bool
}

func NewReady() *Ready {
	r := &Ready{}
	r.ready.Store(true)
	return r
}

func (r *Ready) Set(v bool) { r.ready.Store(v) }
func (r *Ready) Get() bool  { return r.ready.Load() }

// Middleware adds request ID and basic metrics.
func Middleware(next http.Handler, m *Metrics, ready *Ready) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.Header.Get("X-Request-ID")
		if id == "" {
			id = NewRequestID()
		}
		w.Header().Set("X-Request-ID", id)
		ctx := WithRequestID(r.Context(), id)
		if m != nil {
			m.InFlight.Inc()
			defer m.InFlight.Dec()
		}
		start := time.Now()
		sw := &statusCapture{ResponseWriter: w, status: 200}
		next.ServeHTTP(sw, r.WithContext(ctx))
		if m != nil {
			route := r.Header.Get("X-Route-Name")
			if route == "" {
				route = "unknown"
			}
			m.Requests.WithLabelValues(route, r.Method, strconv.Itoa(sw.status)).Inc()
			m.Latency.WithLabelValues(route).Observe(time.Since(start).Seconds())
		}
		_ = ready
	})
}

type statusCapture struct {
	http.ResponseWriter
	status int
}

func (s *statusCapture) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusCapture) Unwrap() http.ResponseWriter { return s.ResponseWriter }

// Recovery recovers from panics.
func Recovery(next http.Handler, log *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				log.Error("panic", "error", rec, "path", r.URL.Path)
				http.Error(w, "internal error", http.StatusInternalServerError)
			}
		}()
		next.ServeHTTP(w, r)
	})
}
