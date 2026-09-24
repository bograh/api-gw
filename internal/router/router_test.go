package router_test

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"dev.ograh/internal/config"
	"dev.ograh/internal/router"
)

func TestExactAndPrefixAndParam(t *testing.T) {
	rt, err := router.Compile([]config.RouteConfig{
		{Name: "exact", Match: config.MatchConfig{Path: "/health"}, Upstream: "u"},
		{Name: "prefix", Match: config.MatchConfig{Path: "/api/*"}, Upstream: "u"},
		{Name: "param", Match: config.MatchConfig{Path: "/users/{id}"}, Upstream: "u"},
	})
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		path string
		want string
	}{
		{"/health", "exact"},
		{"/api/foo", "prefix"},
		{"/api", "prefix"},
		{"/users/42", "param"},
		{"/users", ""},
		{"/other", ""},
	}
	for _, tc := range cases {
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		got := rt.Match(req)
		name := ""
		if got != nil {
			name = got.Name
		}
		if name != tc.want {
			t.Errorf("path %s: got %q want %q", tc.path, name, tc.want)
		}
	}
}

func TestMethodHeaderQuery(t *testing.T) {
	rt, err := router.Compile([]config.RouteConfig{
		{
			Name: "special",
			Match: config.MatchConfig{
				Path:    "/api/orders/*",
				Methods: []string{"GET"},
				Headers: map[string]string{"X-API-Version": "1"},
				Query:   map[string]string{"v": "2"},
			},
			Upstream: "u",
		},
		{
			Name:     "fallback",
			Match:    config.MatchConfig{Path: "/api/orders/*"},
			Upstream: "u",
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	req := httptest.NewRequest(http.MethodGet, "/api/orders/1?v=2", nil)
	req.Header.Set("X-API-Version", "1")
	if got := rt.Match(req); got == nil || got.Name != "special" {
		t.Fatalf("expected special, got %#v", got)
	}

	req2 := httptest.NewRequest(http.MethodPost, "/api/orders/1?v=2", nil)
	req2.Header.Set("X-API-Version", "1")
	if got := rt.Match(req2); got == nil || got.Name != "fallback" {
		t.Fatalf("expected fallback for POST, got %#v", got)
	}
}

func TestSpecificityWins(t *testing.T) {
	rt, err := router.Compile([]config.RouteConfig{
		{Name: "broad", Match: config.MatchConfig{Path: "/*"}, Upstream: "u"},
		{Name: "narrow", Match: config.MatchConfig{Path: "/api/users"}, Upstream: "u"},
	})
	if err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodGet, "/api/users", nil)
	if got := rt.Match(req); got == nil || got.Name != "narrow" {
		t.Fatalf("got %#v", got)
	}
}

func BenchmarkMatch(b *testing.B) {
	cfgs := make([]config.RouteConfig, 50)
	for i := range cfgs {
		cfgs[i] = config.RouteConfig{
			Name:     "r",
			Match:    config.MatchConfig{Path: "/api/" + string(rune('a'+i%26)) + "/*"},
			Upstream: "u",
		}
	}
	cfgs = append(cfgs, config.RouteConfig{
		Name: "target", Match: config.MatchConfig{Path: "/api/target/{id}"}, Upstream: "u",
	})
	rt, _ := router.Compile(cfgs)
	req := httptest.NewRequest(http.MethodGet, "/api/target/99", nil)
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		_ = rt.Match(req)
	}
}
