package auth_jwt

import (
	"context"
	"net/http"
	"strings"

	"gopkg.in/yaml.v3"

	"dev.ograh/internal/auth"
	"dev.ograh/internal/plugin"
)

func init() {
	plugin.Register("auth_jwt", New)
}

type cfg struct {
	Algorithm      string   `yaml:"algorithm"`
	Secret         string   `yaml:"secret"`
	JWKSURL        string   `yaml:"jwks_url"`
	Issuer         string   `yaml:"issuer"`
	Audience       string   `yaml:"audience"`
	RequiredScopes []string `yaml:"required_scopes"`
}

type Plugin struct {
	validator *auth.JWTValidator
}

func New(node yaml.Node, deps plugin.Deps) (plugin.Plugin, error) {
	var c cfg
	if err := node.Decode(&c); err != nil {
		return nil, err
	}
	v, err := auth.NewJWTValidator(auth.JWTConfig{
		Algorithm:      c.Algorithm,
		Secret:         c.Secret,
		JWKSURL:        c.JWKSURL,
		Issuer:         c.Issuer,
		Audience:       c.Audience,
		RequiredScopes: c.RequiredScopes,
	})
	if err != nil {
		return nil, err
	}
	return &Plugin{validator: v}, nil
}

func (p *Plugin) Name() string { return "auth_jwt" }

func (p *Plugin) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := r.Header.Get("Authorization")
		if !strings.HasPrefix(strings.ToLower(h), "bearer ") {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		token := strings.TrimSpace(h[7:])
		sub, scopes, err := p.validator.Validate(token)
		if err != nil {
			status := http.StatusUnauthorized
			if err == auth.ErrMissingScope {
				status = http.StatusForbidden
			}
			http.Error(w, err.Error(), status)
			return
		}
		ctx := context.WithValue(r.Context(), auth.CtxSubject, sub)
		ctx = context.WithValue(ctx, auth.CtxScopes, scopes)
		r.Header.Set("X-Auth-Subject", sub)
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}
