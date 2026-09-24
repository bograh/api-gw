package ratelimit

import (
	"net"
	"net/http"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"dev.ograh/internal/auth"
	"dev.ograh/internal/plugin"
	"dev.ograh/internal/ratelimit"
)

func init() {
	plugin.Register("ratelimit", New)
}

type cfg struct {
	Rate     float64 `yaml:"rate"`
	Burst    int64   `yaml:"burst"`
	Key      string  `yaml:"key"` // ip, jwt_sub, api_key
	FailOpen bool    `yaml:"fail_open"`
}

type Plugin struct {
	limiter ratelimit.Limiter
	rate    float64
	burst   int64
	key     string
}

func New(node yaml.Node, deps plugin.Deps) (plugin.Plugin, error) {
	var c cfg
	if err := node.Decode(&c); err != nil {
		return nil, err
	}
	if c.Rate <= 0 {
		c.Rate = 10
	}
	if c.Burst <= 0 {
		c.Burst = int64(c.Rate)
	}
	if c.Key == "" {
		c.Key = "ip"
	}
	local := ratelimit.NewLocalLimiter()
	var lim ratelimit.Limiter = local
	if deps.Redis != nil {
		lim = &ratelimit.FallbackLimiter{
			Redis:    ratelimit.NewRedisLimiter(deps.Redis),
			Local:    local,
			FailOpen: c.FailOpen,
		}
	}
	return &Plugin{limiter: lim, rate: c.Rate, burst: c.Burst, key: c.Key}, nil
}

func (p *Plugin) Name() string { return "ratelimit" }

func (p *Plugin) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		key := p.resolveKey(r)
		res, err := p.limiter.Take(r.Context(), key, p.rate, p.burst)
		if err != nil {
			http.Error(w, "rate limiter unavailable", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("X-RateLimit-Limit", strconv.FormatInt(res.Limit, 10))
		w.Header().Set("X-RateLimit-Remaining", strconv.FormatInt(res.Remaining, 10))
		w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(res.ResetAt.Unix(), 10))
		if !res.Allowed {
			if res.RetryAfter > 0 {
				w.Header().Set("Retry-After", strconv.Itoa(int(res.RetryAfter.Seconds())+1))
			}
			http.Error(w, "rate limit exceeded", http.StatusTooManyRequests)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (p *Plugin) resolveKey(r *http.Request) string {
	switch p.key {
	case "jwt_sub":
		if s := auth.SubjectFrom(r.Context()); s != "" {
			return "jwt:" + s
		}
	case "api_key":
		if s := auth.APIKeyFrom(r.Context()); s != "" {
			return "key:" + s
		}
	}
	ip := clientIP(r)
	return "ip:" + ip
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		parts := strings.Split(xff, ",")
		return strings.TrimSpace(parts[0])
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}
