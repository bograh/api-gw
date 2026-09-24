package balancer

import (
	"errors"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
)

var ErrNoHealthyBackends = errors.New("no healthy backends")

// Backend is a single upstream target.
type Backend struct {
	URL    *url.URL
	Weight int
	healthy atomic.Bool
	active  atomic.Int64 // in-flight connections for least_conn
	name    string
}

func NewBackend(rawURL string, weight int) (*Backend, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, err
	}
	if weight <= 0 {
		weight = 1
	}
	b := &Backend{URL: u, Weight: weight, name: rawURL}
	b.healthy.Store(true)
	return b, nil
}

func (b *Backend) Healthy() bool          { return b.healthy.Load() }
func (b *Backend) SetHealthy(v bool)      { b.healthy.Store(v) }
func (b *Backend) Name() string           { return b.name }
func (b *Backend) InFlight() int64        { return b.active.Load() }
func (b *Backend) IncInFlight()           { b.active.Add(1) }
func (b *Backend) DecInFlight()           { b.active.Add(-1) }

// Balancer selects the next backend.
type Balancer interface {
	Next(r *http.Request) (*Backend, error)
	Backends() []*Backend
}

func New(strategy string, backends []*Backend) Balancer {
	switch strategy {
	case "weighted":
		return NewWeighted(backends)
	case "least_conn":
		return NewLeastConn(backends)
	default:
		return NewRoundRobin(backends)
	}
}

// RoundRobin cycles through healthy backends.
type RoundRobin struct {
	backends []*Backend
	counter  atomic.Uint64
}

func NewRoundRobin(backends []*Backend) *RoundRobin {
	return &RoundRobin{backends: backends}
}

func (rr *RoundRobin) Backends() []*Backend { return rr.backends }

func (rr *RoundRobin) Next(_ *http.Request) (*Backend, error) {
	n := len(rr.backends)
	if n == 0 {
		return nil, ErrNoHealthyBackends
	}
	start := rr.counter.Add(1) - 1
	for i := 0; i < n; i++ {
		b := rr.backends[int((start+uint64(i))%uint64(n))]
		if b.Healthy() {
			return b, nil
		}
	}
	return nil, ErrNoHealthyBackends
}

// Weighted implements nginx smooth weighted round-robin.
type Weighted struct {
	mu       sync.Mutex
	backends []*Backend
	current  []int
	total    int
}

func NewWeighted(backends []*Backend) *Weighted {
	w := &Weighted{
		backends: backends,
		current:  make([]int, len(backends)),
	}
	for _, b := range backends {
		w.total += b.Weight
	}
	return w
}

func (w *Weighted) Backends() []*Backend { return w.backends }

func (w *Weighted) Next(_ *http.Request) (*Backend, error) {
	w.mu.Lock()
	defer w.mu.Unlock()

	var best *Backend
	bestIdx := -1
	totalHealthy := 0
	for i, b := range w.backends {
		if !b.Healthy() {
			continue
		}
		totalHealthy += b.Weight
		w.current[i] += b.Weight
		if best == nil || w.current[i] > w.current[bestIdx] {
			best = b
			bestIdx = i
		}
	}
	if best == nil {
		return nil, ErrNoHealthyBackends
	}
	w.current[bestIdx] -= totalHealthy
	return best, nil
}

// LeastConn picks the healthy backend with fewest in-flight requests.
type LeastConn struct {
	backends []*Backend
}

func NewLeastConn(backends []*Backend) *LeastConn {
	return &LeastConn{backends: backends}
}

func (lc *LeastConn) Backends() []*Backend { return lc.backends }

func (lc *LeastConn) Next(_ *http.Request) (*Backend, error) {
	var best *Backend
	for _, b := range lc.backends {
		if !b.Healthy() {
			continue
		}
		if best == nil || b.InFlight() < best.InFlight() {
			best = b
		}
	}
	if best == nil {
		return nil, ErrNoHealthyBackends
	}
	return best, nil
}
