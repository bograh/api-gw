package transform

import (
	"net/http"

	"gopkg.in/yaml.v3"

	"dev.ograh/internal/plugin"
	"dev.ograh/internal/transform"
)

func init() {
	plugin.Register("transform", New)
}

type Plugin struct {
	cfg transform.Config
}

func New(node yaml.Node, _ plugin.Deps) (plugin.Plugin, error) {
	var c transform.Config
	if err := node.Decode(&c); err != nil {
		return nil, err
	}
	return &Plugin{cfg: c}, nil
}

func (p *Plugin) Name() string { return "transform" }

func (p *Plugin) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := transform.ApplyRequest(r, p.cfg.Request); err != nil {
			http.Error(w, "transform error", http.StatusBadRequest)
			return
		}
		hasResp := len(p.cfg.Response.HeadersSet) > 0 ||
			len(p.cfg.Response.HeadersAdd) > 0 ||
			len(p.cfg.Response.HeadersRemove) > 0 ||
			len(p.cfg.Response.JSONSet) > 0 ||
			len(p.cfg.Response.JSONRemove) > 0 ||
			len(p.cfg.Response.JSONRename) > 0
		if !hasResp {
			next.ServeHTTP(w, r)
			return
		}
		tw := transform.NewResponseTransformer(w, p.cfg.Response)
		next.ServeHTTP(tw, r)
		tw.Flush()
	})
}
