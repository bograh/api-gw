package health

import (
	"context"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"dev.ograh/internal/balancer"
	"dev.ograh/internal/config"
)

// Checker runs active health checks and tracks passive ejections.
type Checker struct {
	backend *balancer.Backend
	cfg     config.HealthConfig
	client  *http.Client
	log     *slog.Logger

	mu            sync.Mutex
	successes     int
	failures      int
	passiveFails  int
	ejectedUntil  time.Time
}

func NewChecker(b *balancer.Backend, cfg config.HealthConfig, log *slog.Logger) *Checker {
	if log == nil {
		log = slog.Default()
	}
	return &Checker{
		backend: b,
		cfg:     cfg,
		client: &http.Client{
			Timeout: cfg.Timeout.Duration(),
		},
		log: log,
	}
}

func (c *Checker) Run(ctx context.Context) {
	interval := c.cfg.Interval.Duration()
	if interval <= 0 {
		interval = 5 * time.Second
	}
	t := time.NewTicker(interval)
	defer t.Stop()

	c.checkOnce()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			c.checkOnce()
		}
	}
}

// CheckOnceForTest exposes a single active check for unit tests.
func (c *Checker) CheckOnceForTest() { c.checkOnce() }

func (c *Checker) checkOnce() {
	c.mu.Lock()
	if !c.ejectedUntil.IsZero() && time.Now().Before(c.ejectedUntil) {
		c.backend.SetHealthy(false)
		c.mu.Unlock()
		return
	}
	if !c.ejectedUntil.IsZero() && time.Now().After(c.ejectedUntil) {
		c.ejectedUntil = time.Time{}
		c.passiveFails = 0
	}
	c.mu.Unlock()

	u := *c.backend.URL
	u.Path = c.cfg.Path
	req, err := http.NewRequest(http.MethodGet, u.String(), nil)
	if err != nil {
		c.record(false)
		return
	}
	resp, err := c.client.Do(req)
	if err != nil {
		c.record(false)
		return
	}
	_ = resp.Body.Close()
	c.record(resp.StatusCode >= 200 && resp.StatusCode < 300)
}

func (c *Checker) record(ok bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if ok {
		c.failures = 0
		c.successes++
		if c.successes >= c.cfg.HealthyThreshold {
			if !c.backend.Healthy() {
				c.log.Info("backend healthy", "backend", c.backend.Name())
			}
			c.backend.SetHealthy(true)
		}
	} else {
		c.successes = 0
		c.failures++
		if c.failures >= c.cfg.UnhealthyThreshold {
			if c.backend.Healthy() {
				c.log.Warn("backend unhealthy", "backend", c.backend.Name())
			}
			c.backend.SetHealthy(false)
		}
	}
}

// ReportPassiveFailure records a proxy error / 5xx and may eject the backend.
func (c *Checker) ReportPassiveFailure() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.passiveFails++
	if c.passiveFails >= c.cfg.PassiveEjectAfter {
		c.ejectedUntil = time.Now().Add(c.cfg.PassiveEjectFor.Duration())
		c.backend.SetHealthy(false)
		c.log.Warn("backend passively ejected", "backend", c.backend.Name(), "until", c.ejectedUntil)
		c.passiveFails = 0
	}
}

func (c *Checker) ReportPassiveSuccess() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.passiveFails = 0
}

// Manager owns checkers for an upstream.
type Manager struct {
	checkers map[string]*Checker
}

func NewManager(backends []*balancer.Backend, cfg config.HealthConfig, log *slog.Logger) *Manager {
	m := &Manager{checkers: make(map[string]*Checker, len(backends))}
	for _, b := range backends {
		m.checkers[b.Name()] = NewChecker(b, cfg, log)
	}
	return m
}

func (m *Manager) Run(ctx context.Context) {
	var wg sync.WaitGroup
	for _, c := range m.checkers {
		wg.Add(1)
		go func(c *Checker) {
			defer wg.Done()
			c.Run(ctx)
		}(c)
	}
	wg.Wait()
}

func (m *Manager) For(b *balancer.Backend) *Checker {
	return m.checkers[b.Name()]
}
