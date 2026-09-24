package cache

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"golang.org/x/sync/singleflight"
	"gopkg.in/yaml.v3"

	"dev.ograh/internal/cache"
	"dev.ograh/internal/plugin"
)

func init() {
	plugin.Register("cache", New)
}

type cfg struct {
	TTL   string   `yaml:"ttl"`
	Store string   `yaml:"store"`
	Vary  []string `yaml:"vary"`
}

type Plugin struct {
	store cache.Store
	ttl   time.Duration
	vary  []string
	group singleflight.Group
}

func New(node yaml.Node, deps plugin.Deps) (plugin.Plugin, error) {
	var c cfg
	if err := node.Decode(&c); err != nil {
		return nil, err
	}
	ttl := 30 * time.Second
	if c.TTL != "" {
		if d, err := time.ParseDuration(c.TTL); err == nil {
			ttl = d
		}
	}
	store := deps.Cache
	if store == nil {
		store = cache.NewMemoryStore(1024, 16)
	}
	if c.Store == "redis" && deps.Redis != nil {
		store = cache.NewRedisStore(deps.Redis, "gw:cache:")
	}
	return &Plugin{store: store, ttl: ttl, vary: c.Vary}, nil
}

func (p *Plugin) Name() string { return "cache" }

func (p *Plugin) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			next.ServeHTTP(w, r)
			return
		}
		if strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
			next.ServeHTTP(w, r)
			return
		}

		key := buildCacheKey(r, p.vary)
		if entry, ok, _ := p.store.Get(r.Context(), key); ok {
			w.Header().Set("X-Cache", "HIT")
			writeEntry(w, entry)
			return
		}

		v, err, _ := p.group.Do(key, func() (any, error) {
			if entry, ok, _ := p.store.Get(r.Context(), key); ok {
				return entry, nil
			}
			rec := &responseRecorder{header: make(http.Header), body: &bytes.Buffer{}, status: 200}
			next.ServeHTTP(rec, r)
			ttl := p.ttl
			cc := rec.header.Get("Cache-Control")
			if strings.Contains(cc, "no-store") {
				return &cache.Entry{Status: rec.status, Headers: cloneHeader(rec.header), Body: rec.body.Bytes()}, nil
			}
			if ma := parseMaxAge(cc); ma > 0 {
				ttl = ma
			}
			entry := &cache.Entry{
				Status:  rec.status,
				Headers: cloneHeader(rec.header),
				Body:    append([]byte(nil), rec.body.Bytes()...),
			}
			if rec.status >= 200 && rec.status < 400 {
				_ = p.store.Set(r.Context(), key, entry, ttl)
			}
			return entry, nil
		})
		if err != nil {
			http.Error(w, "cache error", http.StatusInternalServerError)
			return
		}
		w.Header().Set("X-Cache", "MISS")
		writeEntry(w, v.(*cache.Entry))
	})
}

type responseRecorder struct {
	header http.Header
	body   *bytes.Buffer
	status int
}

func (r *responseRecorder) Header() http.Header         { return r.header }
func (r *responseRecorder) WriteHeader(code int)        { r.status = code }
func (r *responseRecorder) Write(b []byte) (int, error) { return r.body.Write(b) }

func writeEntry(w http.ResponseWriter, e *cache.Entry) {
	for k, vv := range e.Headers {
		for _, v := range vv {
			w.Header().Add(k, v)
		}
	}
	status := e.Status
	if status == 0 {
		status = 200
	}
	w.WriteHeader(status)
	_, _ = w.Write(e.Body)
}

func buildCacheKey(r *http.Request, vary []string) string {
	var b strings.Builder
	b.WriteString(r.Method)
	b.WriteByte('|')
	b.WriteString(r.Host)
	b.WriteByte('|')
	b.WriteString(r.URL.Path)
	b.WriteByte('|')
	q := r.URL.Query()
	keys := make([]string, 0, len(q))
	for k := range q {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		b.WriteString(k)
		b.WriteByte('=')
		b.WriteString(q.Get(k))
		b.WriteByte('&')
	}
	for _, h := range vary {
		b.WriteString(h)
		b.WriteByte('=')
		b.WriteString(r.Header.Get(h))
		b.WriteByte('|')
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func cloneHeader(h http.Header) map[string][]string {
	out := make(map[string][]string, len(h))
	for k, vv := range h {
		out[k] = append([]string(nil), vv...)
	}
	return out
}

func parseMaxAge(cc string) time.Duration {
	for _, part := range strings.Split(cc, ",") {
		part = strings.TrimSpace(part)
		if strings.HasPrefix(part, "max-age=") {
			sec, err := strconv.Atoi(strings.TrimPrefix(part, "max-age="))
			if err == nil && sec > 0 {
				return time.Duration(sec) * time.Second
			}
		}
	}
	return 0
}
