package proxy_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"dev.ograh/internal/balancer"
	"dev.ograh/internal/config"
	"dev.ograh/internal/health"
	"dev.ograh/internal/proxy"
)

func TestProxyForwards(t *testing.T) {
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Path", r.URL.Path)
		_, _ = w.Write([]byte("ok"))
	}))
	defer backend.Close()

	b, _ := balancer.NewBackend(backend.URL, 1)
	bal := balancer.NewRoundRobin([]*balancer.Backend{b})
	hm := health.NewManager([]*balancer.Backend{b}, config.HealthConfig{Path: "/healthz"}, nil)
	h := proxy.NewUpstreamHandler(bal, hm, config.ProxyConfig{
		Timeout:             config.Duration(5e9),
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     config.Duration(30e9),
	}, "/api")

	req := httptest.NewRequest(http.MethodGet, "http://gw/api/users", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	res := rr.Result()
	body, _ := io.ReadAll(res.Body)
	if res.StatusCode != 200 {
		t.Fatalf("status %d", res.StatusCode)
	}
	if string(body) != "ok" {
		t.Fatalf("body %q", body)
	}
	if res.Header.Get("X-Path") != "/users" {
		t.Fatalf("path header %q", res.Header.Get("X-Path"))
	}
}

func TestProxyFailover(t *testing.T) {
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer bad.Close()
	good := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("good"))
	}))
	defer good.Close()

	b1, _ := balancer.NewBackend(bad.URL, 1)
	b2, _ := balancer.NewBackend(good.URL, 1)
	// Mark first unhealthy so balancer picks second; also test retries on error backends.
	b1.SetHealthy(false)
	bal := balancer.NewRoundRobin([]*balancer.Backend{b1, b2})
	hm := health.NewManager([]*balancer.Backend{b1, b2}, config.HealthConfig{Path: "/"}, nil)
	h := proxy.NewUpstreamHandler(bal, hm, config.ProxyConfig{
		Timeout:             config.Duration(5e9),
		MaxIdleConnsPerHost: 10,
		IdleConnTimeout:     config.Duration(30e9),
		Retries:             1,
	}, "")

	req := httptest.NewRequest(http.MethodGet, "http://gw/", nil)
	rr := httptest.NewRecorder()
	h.ServeHTTP(rr, req)
	if rr.Code != 200 || rr.Body.String() != "good" {
		t.Fatalf("got %d %q", rr.Code, rr.Body.String())
	}
}
