package auth_apikey

import (
	"context"
	"net/http"

	"gopkg.in/yaml.v3"

	"dev.ograh/internal/auth"
	"dev.ograh/internal/plugin"
)

func init() {
	plugin.Register("auth_apikey", New)
}

type keyCfg struct {
	Hash   string   `yaml:"hash"`
	Name   string   `yaml:"name"`
	Scopes []string `yaml:"scopes"`
}

type cfg struct {
	Header string   `yaml:"header"`
	Keys   []keyCfg `yaml:"keys"`
}

type Plugin struct {
	validator *auth.APIKeyValidator
}

func New(node yaml.Node, _ plugin.Deps) (plugin.Plugin, error) {
	var c cfg
	if err := node.Decode(&c); err != nil {
		return nil, err
	}
	keys := make([]auth.APIKey, 0, len(c.Keys))
	for _, k := range c.Keys {
		keys = append(keys, auth.APIKey{Hash: k.Hash, Name: k.Name, Scopes: k.Scopes})
	}
	return &Plugin{validator: auth.NewAPIKeyValidator(c.Header, keys)}, nil
}

func (p *Plugin) Name() string { return "auth_apikey" }

func (p *Plugin) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, scopes, raw, err := p.validator.Validate(r)
		if err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ctx := context.WithValue(r.Context(), auth.CtxAPIKey, name)
		ctx = context.WithValue(ctx, auth.CtxScopes, scopes)
		_ = raw
		r.Header.Set("X-Auth-API-Key", name)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
