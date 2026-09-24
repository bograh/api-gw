package runtime

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"sync/atomic"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"

	"dev.ograh/internal/balancer"
	"dev.ograh/internal/cache"
	"dev.ograh/internal/config"
	"dev.ograh/internal/health"
	"dev.ograh/internal/observability"
	"dev.ograh/internal/plugin"
	"dev.ograh/internal/proxy"
	"dev.ograh/internal/router"

	// Register built-in plugins.
	_ "dev.ograh/internal/plugins/auth_apikey"
	_ "dev.ograh/internal/plugins/auth_jwt"
	_ "dev.ograh/internal/plugins/cache"
	_ "dev.ograh/internal/plugins/cors"
	_ "dev.ograh/internal/plugins/ratelimit"
	_ "dev.ograh/internal/plugins/requestlog"
	_ "dev.ograh/internal/plugins/transform"
)

// Snapshot is an immutable serving state for one config version.
type Snapshot struct {
	Router   *router.Router
	Handler  http.Handler
	closers  []plugin.Closer
	cancel   context.CancelFunc
	upstreams map[string]*upstreamRuntime
}

type upstreamRuntime struct {
	balancer balancer.Balancer
	health   *health.Manager
	handler  *proxy.UpstreamHandler
}

// Gateway owns the atomic snapshot pointer and shared deps.
type Gateway struct {
	current atomic.Pointer[Snapshot]
	deps    plugin.Deps
	log     *slog.Logger
	metrics *observability.Metrics
	access  *observability.AccessLogger
	ready   *observability.Ready
	cache   cache.Store
	sem     chan struct{}
}

func NewGateway(cfg *config.Config, redisClient redis.UniversalClient, log *slog.Logger, reg *prometheus.Registry) (*Gateway, error) {
	if log == nil {
		log = slog.Default()
	}
	if reg == nil {
		reg = prometheus.NewRegistry()
	}
	metrics := observability.NewMetrics(reg)
	access := observability.NewAccessLogger(log, cfg.Server.AccessLogBuffer)
	store := cache.Store(cache.NewMemoryStore(4096, 32))
	if cfg.Redis.Enabled && redisClient != nil {
		// memory remains default; redis used by cache plugin when configured
	}
	g := &Gateway{
		deps: plugin.Deps{
			Redis:   redisClient,
			Log:     log,
			Metrics: reg,
			Cache:   store,
		},
		log:     log,
		metrics: metrics,
		access:  access,
		ready:   observability.NewReady(),
		cache:   store,
	}
	if cfg.Server.MaxConcurrent > 0 {
		g.sem = make(chan struct{}, cfg.Server.MaxConcurrent)
	}
	if err := g.Swap(cfg); err != nil {
		return nil, err
	}
	return g, nil
}

func (g *Gateway) AccessLogger() *observability.AccessLogger { return g.access }
func (g *Gateway) Ready() *observability.Ready               { return g.ready }
func (g *Gateway) Metrics() *observability.Metrics           { return g.metrics }
func (g *Gateway) Cache() cache.Store                        { return g.cache }

func (g *Gateway) Swap(cfg *config.Config) error {
	snap, err := g.build(cfg)
	if err != nil {
		return err
	}
	old := g.current.Swap(snap)
	if old != nil {
		old.cancel()
		for _, c := range old.closers {
			_ = c.Close()
		}
	}
	return nil
}

func (g *Gateway) build(cfg *config.Config) (*Snapshot, error) {
	ctx, cancel := context.WithCancel(context.Background())
	snap := &Snapshot{
		upstreams: make(map[string]*upstreamRuntime),
		cancel:    cancel,
	}

	for _, u := range cfg.Upstreams {
		backends := make([]*balancer.Backend, 0, len(u.Backends))
		for _, bcfg := range u.Backends {
			b, err := balancer.NewBackend(bcfg.URL, bcfg.Weight)
			if err != nil {
				cancel()
				return nil, err
			}
			backends = append(backends, b)
		}
		bal := balancer.New(u.Strategy, backends)
		hm := health.NewManager(backends, u.Health, g.log)
		go hm.Run(ctx)
		for _, b := range backends {
			healthy := 0.0
			if b.Healthy() {
				healthy = 1
			}
			g.metrics.BackendHealth.WithLabelValues(u.Name, b.Name()).Set(healthy)
		}
		h := proxy.NewUpstreamHandler(bal, hm, u.Proxy, "")
		snap.upstreams[u.Name] = &upstreamRuntime{balancer: bal, health: hm, handler: h}
	}

	rt, err := router.Compile(cfg.Routes)
	if err != nil {
		cancel()
		return nil, err
	}
	snap.Router = rt

	globalPlugins := make([]plugin.Plugin, 0, len(cfg.Plugins))
	for _, pc := range cfg.Plugins {
		p, err := plugin.Build(pc.Name, pc.Config, g.deps)
		if err != nil {
			cancel()
			return nil, fmt.Errorf("global plugin %s: %w", pc.Name, err)
		}
		if rl, ok := p.(interface{ SetLogger(*observability.AccessLogger) }); ok {
			rl.SetLogger(g.access)
		}
		globalPlugins = append(globalPlugins, p)
		if c, ok := p.(plugin.Closer); ok {
			snap.closers = append(snap.closers, c)
		}
	}

	routeHandlers := make(map[string]http.Handler, len(rt.Routes()))
	for _, route := range rt.Routes() {
		up := snap.upstreams[route.Upstream]
		if up == nil {
			cancel()
			return nil, fmt.Errorf("route %s: missing upstream", route.Name)
		}
		// Per-route proxy with strip prefix
		upCfg := findUpstream(cfg, route.Upstream)
		handler := proxy.NewUpstreamHandler(up.balancer, up.health, upCfg.Proxy, route.StripPrefix)

		plugins := make([]plugin.Plugin, 0, len(globalPlugins)+len(route.Plugins))
		plugins = append(plugins, globalPlugins...)
		for _, pc := range route.Plugins {
			p, err := plugin.Build(pc.Name, pc.Config, g.deps)
			if err != nil {
				cancel()
				return nil, fmt.Errorf("route %s plugin %s: %w", route.Name, pc.Name, err)
			}
			if rl, ok := p.(interface{ SetLogger(*observability.AccessLogger) }); ok {
				rl.SetLogger(g.access)
			}
			plugins = append(plugins, p)
			if c, ok := p.(plugin.Closer); ok {
				snap.closers = append(snap.closers, c)
			}
		}
		routeHandlers[route.Name] = plugin.Chain(handler, plugins)
	}

	mux := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		route := rt.Match(r)
		if route == nil {
			http.NotFound(w, r)
			return
		}
		r.Header.Set("X-Route-Name", route.Name)
		h := routeHandlers[route.Name]
		h.ServeHTTP(w, r)
	})

	var handler http.Handler = mux
	handler = observability.Middleware(handler, g.metrics, g.ready)
	handler = observability.Recovery(handler, g.log)
	if g.sem != nil {
		handler = concurrencyLimit(handler, g.sem)
	}
	snap.Handler = handler
	return snap, nil
}

func findUpstream(cfg *config.Config, name string) config.UpstreamConfig {
	for _, u := range cfg.Upstreams {
		if u.Name == name {
			return u
		}
	}
	return config.UpstreamConfig{}
}

func concurrencyLimit(next http.Handler, sem chan struct{}) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case sem <- struct{}{}:
			defer func() { <-sem }()
			next.ServeHTTP(w, r)
		default:
			http.Error(w, "too many requests", http.StatusServiceUnavailable)
		}
	})
}

func (g *Gateway) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	snap := g.current.Load()
	if snap == nil || snap.Handler == nil {
		http.Error(w, "not ready", http.StatusServiceUnavailable)
		return
	}
	snap.Handler.ServeHTTP(w, r)
}

func (g *Gateway) Close() {
	if snap := g.current.Load(); snap != nil {
		snap.cancel()
		for _, c := range snap.closers {
			_ = c.Close()
		}
	}
	g.access.Close()
}
