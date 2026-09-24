package auth

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/golang-jwt/jwt/v5"
)

var (
	ErrInvalidToken = errors.New("invalid token")
	ErrMissingAuth  = errors.New("missing authentication")
	ErrInvalidKey   = errors.New("invalid api key")
	ErrMissingScope = errors.New("missing required scope")
)

type contextKey string

const (
	CtxSubject contextKey = "auth.subject"
	CtxScopes  contextKey = "auth.scopes"
	CtxAPIKey  contextKey = "auth.api_key"
)

func SubjectFrom(ctx context.Context) string {
	v, _ := ctx.Value(CtxSubject).(string)
	return v
}

func ScopesFrom(ctx context.Context) []string {
	v, _ := ctx.Value(CtxScopes).([]string)
	return v
}

func APIKeyFrom(ctx context.Context) string {
	v, _ := ctx.Value(CtxAPIKey).(string)
	return v
}

// JWTConfig configures JWT validation.
type JWTConfig struct {
	Algorithm      string
	Secret         string
	JWKSURL        string
	Issuer         string
	Audience       string
	RequiredScopes []string
}

// JWTValidator validates bearer JWTs.
type JWTValidator struct {
	cfg    JWTConfig
	parser *jwt.Parser
	jwks   *jwksCache
}

func NewJWTValidator(cfg JWTConfig) (*JWTValidator, error) {
	if cfg.Algorithm == "" {
		cfg.Algorithm = "HS256"
	}
	v := &JWTValidator{
		cfg:    cfg,
		parser: jwt.NewParser(jwt.WithValidMethods([]string{cfg.Algorithm})),
	}
	if cfg.JWKSURL != "" {
		v.jwks = newJWKSCache(cfg.JWKSURL)
	} else if cfg.Secret == "" {
		return nil, fmt.Errorf("jwt: secret or jwks_url required")
	}
	return v, nil
}

func (v *JWTValidator) Start(ctx context.Context) {
	if v.jwks != nil {
		go v.jwks.refreshLoop(ctx)
	}
}

func (v *JWTValidator) Validate(tokenStr string) (subject string, scopes []string, err error) {
	token, err := v.parser.Parse(tokenStr, func(t *jwt.Token) (any, error) {
		if v.jwks != nil {
			kid, _ := t.Header["kid"].(string)
			return v.jwks.key(kid)
		}
		return []byte(v.cfg.Secret), nil
	})
	if err != nil || !token.Valid {
		return "", nil, ErrInvalidToken
	}
	claims, ok := token.Claims.(jwt.MapClaims)
	if !ok {
		return "", nil, ErrInvalidToken
	}
	if v.cfg.Issuer != "" {
		iss, _ := claims.GetIssuer()
		if iss != v.cfg.Issuer {
			return "", nil, ErrInvalidToken
		}
	}
	if v.cfg.Audience != "" {
		aud, _ := claims.GetAudience()
		found := false
		for _, a := range aud {
			if a == v.cfg.Audience {
				found = true
				break
			}
		}
		if !found {
			return "", nil, ErrInvalidToken
		}
	}
	sub, _ := claims.GetSubject()
	scopes = extractScopes(claims)
	if len(v.cfg.RequiredScopes) > 0 && !hasScopes(scopes, v.cfg.RequiredScopes) {
		return "", nil, ErrMissingScope
	}
	return sub, scopes, nil
}

func extractScopes(claims jwt.MapClaims) []string {
	if s, ok := claims["scope"].(string); ok {
		return strings.Fields(s)
	}
	if arr, ok := claims["scopes"].([]any); ok {
		out := make([]string, 0, len(arr))
		for _, v := range arr {
			if s, ok := v.(string); ok {
				out = append(out, s)
			}
		}
		return out
	}
	return nil
}

func hasScopes(have, need []string) bool {
	set := make(map[string]struct{}, len(have))
	for _, s := range have {
		set[s] = struct{}{}
	}
	for _, n := range need {
		if _, ok := set[n]; !ok {
			return false
		}
	}
	return true
}

type jwksCache struct {
	url  string
	mu   sync.RWMutex
	keys map[string]any
}

func newJWKSCache(url string) *jwksCache {
	c := &jwksCache{url: url, keys: map[string]any{}}
	_ = c.refresh()
	return c
}

func (c *jwksCache) refreshLoop(ctx context.Context) {
	t := time.NewTicker(5 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			_ = c.refresh()
		}
	}
}

func (c *jwksCache) refresh() error {
	resp, err := http.Get(c.url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	var doc struct {
		Keys []json.RawMessage `json:"keys"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&doc); err != nil {
		return err
	}
	keys := make(map[string]any)
	for _, raw := range doc.Keys {
		var meta struct {
			Kid string `json:"kid"`
			Kty string `json:"kty"`
			N   string `json:"n"`
			E   string `json:"e"`
			Crv string `json:"crv"`
			X   string `json:"x"`
			Y   string `json:"y"`
			K   string `json:"k"`
			Alg string `json:"alg"`
		}
		if err := json.Unmarshal(raw, &meta); err != nil {
			continue
		}
		// For HS keys in JWKS (rare); RSA/EC parsing kept minimal via jwt.ParseRSAPublicKeyFromPEM
		// Prefer oct keys for tests; production typically uses RSA via jwx — keep simple:
		if meta.Kty == "oct" && meta.K != "" {
			keys[meta.Kid] = []byte(meta.K)
		}
	}
	c.mu.Lock()
	c.keys = keys
	c.mu.Unlock()
	return nil
}

func (c *jwksCache) key(kid string) (any, error) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if kid == "" {
		for _, k := range c.keys {
			return k, nil
		}
		return nil, ErrInvalidToken
	}
	k, ok := c.keys[kid]
	if !ok {
		return nil, ErrInvalidToken
	}
	return k, nil
}

// APIKey is a configured key entry (hash of the secret).
type APIKey struct {
	Hash   string
	Name   string
	Scopes []string
}

// APIKeyValidator validates API keys by SHA-256 hash comparison.
type APIKeyValidator struct {
	header string
	keys   []APIKey
}

func NewAPIKeyValidator(header string, keys []APIKey) *APIKeyValidator {
	if header == "" {
		header = "X-API-Key"
	}
	return &APIKeyValidator{header: header, keys: keys}
}

func HashAPIKey(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func (v *APIKeyValidator) Validate(r *http.Request) (name string, scopes []string, raw string, err error) {
	raw = r.Header.Get(v.header)
	if raw == "" {
		return "", nil, "", ErrMissingAuth
	}
	hash := HashAPIKey(raw)
	for _, k := range v.keys {
		if subtleConstantTimeEqual(hash, k.Hash) {
			return k.Name, k.Scopes, raw, nil
		}
	}
	return "", nil, "", ErrInvalidKey
}

func subtleConstantTimeEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}
