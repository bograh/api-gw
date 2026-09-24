package config_test

import (
	"testing"
	"time"

	"dev.ograh/internal/config"
)

func TestParseAndValidate(t *testing.T) {
	yaml := `
server:
  listen: ":8080"
admin:
  listen: ":9090"
upstreams:
  - name: users
    strategy: weighted
    backends:
      - url: http://127.0.0.1:9001
        weight: 2
      - url: http://127.0.0.1:9002
        weight: 1
routes:
  - name: users-api
    match:
      path: /users/*
      methods: [GET, POST]
      headers:
        X-Tenant: acme
      query:
        v: "1"
    upstream: users
    plugins:
      - name: ratelimit
        config:
          rate: 100
          burst: 200
`
	cfg, err := config.Parse([]byte(yaml))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if cfg.Server.Listen != ":8080" {
		t.Errorf("listen = %q", cfg.Server.Listen)
	}
	if len(cfg.Upstreams) != 1 || cfg.Upstreams[0].Name != "users" {
		t.Errorf("upstreams = %+v", cfg.Upstreams)
	}
	if cfg.Upstreams[0].Health.Interval.Duration() != 5*time.Second {
		t.Errorf("health interval default = %v", cfg.Upstreams[0].Health.Interval.Duration())
	}
	if len(cfg.Routes) != 1 || cfg.Routes[0].Upstream != "users" {
		t.Errorf("routes = %+v", cfg.Routes)
	}
}

func TestValidateUnknownUpstream(t *testing.T) {
	yaml := `
server:
  listen: ":8080"
admin:
  listen: ":9090"
upstreams: []
routes:
  - name: r
    match:
      path: /
    upstream: missing
`
	_, err := config.Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestValidateDuplicateNames(t *testing.T) {
	yaml := `
server:
  listen: ":8080"
admin:
  listen: ":9090"
upstreams:
  - name: a
    backends:
      - url: http://127.0.0.1:1
  - name: a
    backends:
      - url: http://127.0.0.1:2
routes: []
`
	_, err := config.Parse([]byte(yaml))
	if err == nil {
		t.Fatal("expected duplicate upstream error")
	}
}
