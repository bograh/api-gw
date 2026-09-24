package cors

import (
	"net/http"
	"strings"

	"gopkg.in/yaml.v3"

	"dev.ograh/internal/plugin"
)

func init() {
	plugin.Register("cors", New)
}

type cfg struct {
	AllowOrigins []string `yaml:"allow_origins"`
	AllowMethods []string `yaml:"allow_methods"`
	AllowHeaders []string `yaml:"allow_headers"`
}

type Plugin struct {
	origins string
	methods string
	headers string
	all     bool
}

func New(node yaml.Node, _ plugin.Deps) (plugin.Plugin, error) {
	var c cfg
	if err := node.Decode(&c); err != nil {
		return nil, err
	}
	p := &Plugin{
		methods: strings.Join(c.AllowMethods, ", "),
		headers: strings.Join(c.AllowHeaders, ", "),
	}
	for _, o := range c.AllowOrigins {
		if o == "*" {
			p.all = true
		}
	}
	p.origins = strings.Join(c.AllowOrigins, ", ")
	if p.methods == "" {
		p.methods = "GET, POST, PUT, DELETE, OPTIONS"
	}
	if p.headers == "" {
		p.headers = "Authorization, Content-Type, X-API-Key"
	}
	return p, nil
}

func (p *Plugin) Name() string { return "cors" }

func (p *Plugin) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if p.all {
			w.Header().Set("Access-Control-Allow-Origin", "*")
		} else if origin != "" && strings.Contains(p.origins, origin) {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
		}
		w.Header().Set("Access-Control-Allow-Methods", p.methods)
		w.Header().Set("Access-Control-Allow-Headers", p.headers)
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}
