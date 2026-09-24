package health_test

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"dev.ograh/internal/balancer"
	"dev.ograh/internal/config"
	"dev.ograh/internal/health"
)

func TestActiveHealthTransitions(t *testing.T) {
	var healthy bool = true
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if healthy {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	defer srv.Close()

	b, err := balancer.NewBackend(srv.URL, 1)
	if err != nil {
		t.Fatal(err)
	}
	cfg := config.HealthConfig{
		Path:               "/healthz",
		Interval:           config.Duration(50 * time.Millisecond),
		Timeout:            config.Duration(100 * time.Millisecond),
		HealthyThreshold:   2,
		UnhealthyThreshold: 2,
	}
	c := health.NewChecker(b, cfg, nil)

	c.CheckOnceForTest()
	c.CheckOnceForTest()
	if !b.Healthy() {
		t.Fatal("expected healthy")
	}

	healthy = false
	c.CheckOnceForTest()
	c.CheckOnceForTest()
	if b.Healthy() {
		t.Fatal("expected unhealthy")
	}

	healthy = true
	c.CheckOnceForTest()
	c.CheckOnceForTest()
	if !b.Healthy() {
		t.Fatal("expected healthy again")
	}
}

func TestPassiveEject(t *testing.T) {
	b, _ := balancer.NewBackend("http://example", 1)
	cfg := config.HealthConfig{
		Path:               "/",
		HealthyThreshold:   1,
		UnhealthyThreshold: 1,
		PassiveEjectAfter:  2,
		PassiveEjectFor:    config.Duration(time.Hour),
	}
	c := health.NewChecker(b, cfg, nil)
	c.ReportPassiveFailure()
	if !b.Healthy() {
		t.Fatal("should still be healthy after 1 fail")
	}
	c.ReportPassiveFailure()
	if b.Healthy() {
		t.Fatal("should be ejected")
	}
}
