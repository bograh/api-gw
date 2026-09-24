package balancer_test

import (
	"net/http"
	"testing"

	"dev.ograh/internal/balancer"
)

func mustBackend(t *testing.T, u string, w int) *balancer.Backend {
	t.Helper()
	b, err := balancer.NewBackend(u, w)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRoundRobin(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	b := mustBackend(t, "http://b", 1)
	rr := balancer.NewRoundRobin([]*balancer.Backend{a, b})
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	seen := map[string]int{}
	for i := 0; i < 100; i++ {
		got, err := rr.Next(req)
		if err != nil {
			t.Fatal(err)
		}
		seen[got.Name()]++
	}
	if seen["http://a"] != 50 || seen["http://b"] != 50 {
		t.Fatalf("distribution = %#v", seen)
	}
}

func TestRoundRobinSkipsUnhealthy(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	b := mustBackend(t, "http://b", 1)
	a.SetHealthy(false)
	rr := balancer.NewRoundRobin([]*balancer.Backend{a, b})
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	for i := 0; i < 10; i++ {
		got, err := rr.Next(req)
		if err != nil {
			t.Fatal(err)
		}
		if got.Name() != "http://b" {
			t.Fatalf("got %s", got.Name())
		}
	}
}

func TestWeightedDistribution(t *testing.T) {
	a := mustBackend(t, "http://a", 3)
	b := mustBackend(t, "http://b", 1)
	w := balancer.NewWeighted([]*balancer.Backend{a, b})
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	seen := map[string]int{}
	const n = 400
	for i := 0; i < n; i++ {
		got, err := w.Next(req)
		if err != nil {
			t.Fatal(err)
		}
		seen[got.Name()]++
	}
	ratio := float64(seen["http://a"]) / float64(seen["http://b"])
	if ratio < 2.5 || ratio > 3.5 {
		t.Fatalf("ratio a/b = %v, seen=%#v", ratio, seen)
	}
}

func TestLeastConn(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	b := mustBackend(t, "http://b", 1)
	a.IncInFlight()
	a.IncInFlight()
	lc := balancer.NewLeastConn([]*balancer.Backend{a, b})
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	got, err := lc.Next(req)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name() != "http://b" {
		t.Fatalf("got %s", got.Name())
	}
}

func TestNoHealthy(t *testing.T) {
	a := mustBackend(t, "http://a", 1)
	a.SetHealthy(false)
	rr := balancer.NewRoundRobin([]*balancer.Backend{a})
	req, _ := http.NewRequest(http.MethodGet, "/", nil)
	_, err := rr.Next(req)
	if err != balancer.ErrNoHealthyBackends {
		t.Fatalf("err = %v", err)
	}
}
