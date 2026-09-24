package auth_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"

	"dev.ograh/internal/auth"
)

func TestJWTValidateHS256(t *testing.T) {
	v, err := auth.NewJWTValidator(auth.JWTConfig{
		Algorithm:      "HS256",
		Secret:         "secret",
		Issuer:         "api-gw",
		Audience:       "users",
		RequiredScopes: []string{"users:read"},
	})
	if err != nil {
		t.Fatal(err)
	}
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub":   "alice",
		"iss":   "api-gw",
		"aud":   "users",
		"scope": "users:read users:write",
		"exp":   time.Now().Add(time.Hour).Unix(),
	})
	signed, err := token.SignedString([]byte("secret"))
	if err != nil {
		t.Fatal(err)
	}
	sub, scopes, err := v.Validate(signed)
	if err != nil {
		t.Fatal(err)
	}
	if sub != "alice" {
		t.Fatalf("sub=%s", sub)
	}
	if len(scopes) < 1 {
		t.Fatal("scopes")
	}
}

func TestJWTMissingScope(t *testing.T) {
	v, _ := auth.NewJWTValidator(auth.JWTConfig{
		Algorithm: "HS256", Secret: "secret", RequiredScopes: []string{"admin"},
	})
	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "bob", "scope": "users:read", "exp": time.Now().Add(time.Hour).Unix(),
	})
	signed, _ := token.SignedString([]byte("secret"))
	_, _, err := v.Validate(signed)
	if err != auth.ErrMissingScope {
		t.Fatalf("err=%v", err)
	}
}

func TestAPIKey(t *testing.T) {
	raw := "my-secret-key"
	hash := auth.HashAPIKey(raw)
	v := auth.NewAPIKeyValidator("X-API-Key", []auth.APIKey{{Hash: hash, Name: "demo", Scopes: []string{"a"}}})
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	req.Header.Set("X-API-Key", raw)
	name, scopes, _, err := v.Validate(req)
	if err != nil || name != "demo" || len(scopes) != 1 {
		t.Fatalf("name=%s scopes=%v err=%v", name, scopes, err)
	}
	req2, _ := http.NewRequest(http.MethodGet, "/", nil)
	req2.Header.Set("X-API-Key", "wrong")
	_, _, _, err = v.Validate(req2)
	if err != auth.ErrInvalidKey {
		t.Fatalf("err=%v", err)
	}
}
