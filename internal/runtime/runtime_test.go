package runtime_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/prometheus/client_golang/prometheus"

	"dev.ograh/internal/auth"
	"dev.ograh/internal/config"
	"dev.ograh/internal/runtime"
)

func TestEndToEndRoutingAuthCacheRateLimit(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{
			"path": r.URL.Path,
			"sub":  r.Header.Get("X-Auth-Subject"),
		})
	}))
	defer backend.Close()

	yaml := `
server:
  listen: ":0"
  access_log_buffer: 64
admin:
  listen: ":0"
logging:
  level: error
  format: text
upstreams:
  - name: echo
    strategy: round_robin
    backends:
      - url: ` + backend.URL + `
    health:
      path: /
      interval: 1h
    proxy:
      timeout: 5s
routes:
  - name: api
    match:
      path: /api/*
      methods: [GET]
    upstream: echo
    strip_prefix: /api
    plugins:
      - name: auth_jwt
        config:
          algorithm: HS256
          secret: test-secret
          required_scopes: ["read"]
      - name: ratelimit
        config:
          rate: 100
          burst: 100
          key: jwt_sub
          fail_open: true
      - name: cache
        config:
          ttl: 1m
          store: memory
`
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	gw, err := runtime.NewGateway(cfg, nil, nil, prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	gw.AccessLogger().Start(ctx)

	token := jwt.NewWithClaims(jwt.SigningMethodHS256, jwt.MapClaims{
		"sub": "u1", "scope": "read", "exp": time.Now().Add(time.Hour).Unix(),
	})
	signed, _ := token.SignedString([]byte("test-secret"))

	req := httptest.NewRequest(http.MethodGet, "http://gw/api/hello", nil)
	req.Header.Set("Authorization", "Bearer "+signed)
	rr := httptest.NewRecorder()
	gw.ServeHTTP(rr, req)
	if rr.Code != 200 {
		t.Fatalf("status=%d body=%s", rr.Code, rr.Body.String())
	}
	body, _ := io.ReadAll(rr.Body)
	if !strings.Contains(string(body), "/hello") {
		t.Fatalf("body=%s", body)
	}

	rr2 := httptest.NewRecorder()
	gw.ServeHTTP(rr2, req)
	if rr2.Code != 200 {
		t.Fatalf("second status=%d", rr2.Code)
	}

	rr3 := httptest.NewRecorder()
	gw.ServeHTTP(rr3, httptest.NewRequest(http.MethodGet, "http://gw/api/hello", nil))
	if rr3.Code != 401 {
		t.Fatalf("expected 401 got %d", rr3.Code)
	}
}

func TestHotReload(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer backend.Close()

	mk := func(path string) *config.Config {
		yaml := `
server:
  listen: ":0"
admin:
  listen: ":0"
upstreams:
  - name: echo
    backends:
      - url: ` + backend.URL + `
routes:
  - name: r
    match:
      path: ` + path + `
    upstream: echo
`
		cfg, err := config.Parse([]byte(yaml))
		if err != nil {
			t.Fatal(err)
		}
		return cfg
	}

	gw, err := runtime.NewGateway(mk("/v1"), nil, nil, prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()

	rr := httptest.NewRecorder()
	gw.ServeHTTP(rr, httptest.NewRequest(http.MethodGet, "http://gw/v1", nil))
	if rr.Code != 200 {
		t.Fatalf("v1 status=%d", rr.Code)
	}
	rr2 := httptest.NewRecorder()
	gw.ServeHTTP(rr2, httptest.NewRequest(http.MethodGet, "http://gw/v2", nil))
	if rr2.Code != 404 {
		t.Fatalf("v2 before reload=%d", rr2.Code)
	}

	if err := gw.Swap(mk("/v2")); err != nil {
		t.Fatal(err)
	}
	rr3 := httptest.NewRecorder()
	gw.ServeHTTP(rr3, httptest.NewRequest(http.MethodGet, "http://gw/v2", nil))
	if rr3.Code != 200 {
		t.Fatalf("v2 after reload=%d", rr3.Code)
	}
}

func TestAPIKeyRoute(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(r.Header.Get("X-Auth-API-Key")))
	}))
	defer backend.Close()
	raw := "sekrit"
	hash := auth.HashAPIKey(raw)
	yaml := `
server:
  listen: ":0"
admin:
  listen: ":0"
upstreams:
  - name: echo
    backends:
      - url: ` + backend.URL + `
routes:
  - name: k
    match:
      path: /k
    upstream: echo
    plugins:
      - name: auth_apikey
        config:
          header: X-API-Key
          keys:
            - hash: "` + hash + `"
              name: demo
`
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatal(err)
	}
	gw, err := runtime.NewGateway(cfg, nil, nil, prometheus.NewRegistry())
	if err != nil {
		t.Fatal(err)
	}
	defer gw.Close()
	req := httptest.NewRequest(http.MethodGet, "http://gw/k", nil)
	req.Header.Set("X-API-Key", raw)
	rr := httptest.NewRecorder()
	gw.ServeHTTP(rr, req)
	if rr.Code != 200 || rr.Body.String() != "demo" {
		t.Fatalf("got %d %q", rr.Code, rr.Body.String())
	}
}
