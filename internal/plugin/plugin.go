package plugin

import (
	"fmt"
	"log/slog"
	"net/http"
	"sync"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/redis/go-redis/v9"
	"gopkg.in/yaml.v3"

	"dev.ograh/internal/cache"
)

// Plugin is a named middleware component.
type Plugin interface {
	Name() string
	Middleware(next http.Handler) http.Handler
}

// Closer is optionally implemented by plugins that hold resources.
type Closer interface {
	Close() error
}

// Deps are shared dependencies injected into plugin factories.
type Deps struct {
	Redis   redis.UniversalClient
	Log     *slog.Logger
	Metrics *prometheus.Registry
	Cache   cache.Store
}

// Factory constructs a plugin from YAML config.
type Factory func(cfg yaml.Node, deps Deps) (Plugin, error)

var (
	mu        sync.RWMutex
	factories = map[string]Factory{}
)

func Register(name string, f Factory) {
	mu.Lock()
	defer mu.Unlock()
	factories[name] = f
}

func Lookup(name string) (Factory, bool) {
	mu.RLock()
	defer mu.RUnlock()
	f, ok := factories[name]
	return f, ok
}

// Build creates a plugin instance by name.
func Build(name string, cfg yaml.Node, deps Deps) (Plugin, error) {
	f, ok := Lookup(name)
	if !ok {
		return nil, fmt.Errorf("unknown plugin %q", name)
	}
	return f(cfg, deps)
}

// Chain wraps handler with plugins in reverse order (first plugin is outermost).
func Chain(handler http.Handler, plugins []Plugin) http.Handler {
	for i := len(plugins) - 1; i >= 0; i-- {
		handler = plugins[i].Middleware(handler)
	}
	return handler
}
