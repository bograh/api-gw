package proxy

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httputil"
	"strings"
	"sync"
	"time"

	"dev.ograh/internal/balancer"
	"dev.ograh/internal/config"
	"dev.ograh/internal/health"
)

type bufferPool struct {
	pool sync.Pool
}

func newBufferPool() *bufferPool {
	return &bufferPool{
		pool: sync.Pool{
			New: func() any {
				b := make([]byte, 32*1024)
				return &b
			},
		},
	}
}

func (p *bufferPool) Get() []byte  { return *(p.pool.Get().(*[]byte)) }
func (p *bufferPool) Put(b []byte) { p.pool.Put(&b) }

// UpstreamHandler reverse-proxies to backends selected by a balancer.
type UpstreamHandler struct {
	balancer  balancer.Balancer
	health    *health.Manager
	transport *http.Transport
	timeout   time.Duration
	retries   int
	buffers   *bufferPool
	strip     string
}

func NewUpstreamHandler(b balancer.Balancer, hm *health.Manager, cfg config.ProxyConfig, stripPrefix string) *UpstreamHandler {
	tr := &http.Transport{
		Proxy: http.ProxyFromEnvironment,
		DialContext: (&net.Dialer{
			Timeout:   10 * time.Second,
			KeepAlive: 30 * time.Second,
		}).DialContext,
		ForceAttemptHTTP2:     cfg.ForceHTTP2,
		MaxIdleConns:          1000,
		MaxIdleConnsPerHost:   cfg.MaxIdleConnsPerHost,
		IdleConnTimeout:       cfg.IdleConnTimeout.Duration(),
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: cfg.Timeout.Duration(),
	}
	if cfg.H2C {
		tr.Protocols = new(http.Protocols)
		tr.Protocols.SetHTTP1(true)
		tr.Protocols.SetUnencryptedHTTP2(true)
	}
	return &UpstreamHandler{
		balancer:  b,
		health:    hm,
		transport: tr,
		timeout:   cfg.Timeout.Duration(),
		retries:   cfg.Retries,
		buffers:   newBufferPool(),
		strip:     stripPrefix,
	}
}

func (h *UpstreamHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	attempts := 1 + h.retries
	idempotent := isIdempotent(r.Method)
	var lastErr error

	for attempt := 0; attempt < attempts; attempt++ {
		backend, err := h.balancer.Next(r)
		if err != nil {
			http.Error(w, "no healthy upstream", http.StatusServiceUnavailable)
			return
		}

		backend.IncInFlight()
		result := h.proxyOnce(w, r, backend)
		backend.DecInFlight()

		if result.ok {
			if c := h.health.For(backend); c != nil {
				c.ReportPassiveSuccess()
			}
			return
		}

		lastErr = result.err
		if c := h.health.For(backend); c != nil {
			c.ReportPassiveFailure()
		}
		// Cannot retry after response headers were flushed to the client.
		if result.wrote || !idempotent {
			return
		}
	}

	if lastErr != nil {
		http.Error(w, "upstream error", http.StatusBadGateway)
	}
}

type proxyResult struct {
	ok    bool
	wrote bool
	err   error
}

func (h *UpstreamHandler) proxyOnce(w http.ResponseWriter, r *http.Request, backend *balancer.Backend) proxyResult {
	ctx := r.Context()
	var cancel context.CancelFunc
	if h.timeout > 0 {
		ctx, cancel = context.WithTimeout(ctx, h.timeout)
		defer cancel()
	}

	var proxyErr error
	cw := &captureWriter{ResponseWriter: w, status: http.StatusOK}

	rp := &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(backend.URL)
			pr.Out.Host = backend.URL.Host
			if h.strip != "" && strings.HasPrefix(pr.In.URL.Path, h.strip) {
				pr.Out.URL.Path = strings.TrimPrefix(pr.In.URL.Path, h.strip)
				if pr.Out.URL.Path == "" {
					pr.Out.URL.Path = "/"
				}
			}
			pr.SetXForwarded()
		},
		Transport:  h.transport,
		BufferPool: h.buffers,
		ErrorHandler: func(rw http.ResponseWriter, req *http.Request, err error) {
			proxyErr = err
			if !cw.wroteHeader {
				http.Error(rw, "bad gateway", http.StatusBadGateway)
				cw.wroteHeader = true
				cw.status = http.StatusBadGateway
			}
		},
	}

	rp.ServeHTTP(cw, r.WithContext(ctx))

	if proxyErr != nil {
		return proxyResult{wrote: cw.wroteHeader, err: proxyErr}
	}
	if cw.status >= 500 {
		return proxyResult{wrote: cw.wroteHeader, err: fmt.Errorf("upstream status %d", cw.status)}
	}
	return proxyResult{ok: true, wrote: cw.wroteHeader}
}

type captureWriter struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (c *captureWriter) WriteHeader(code int) {
	if !c.wroteHeader {
		c.status = code
		c.wroteHeader = true
	}
	c.ResponseWriter.WriteHeader(code)
}

func (c *captureWriter) Write(b []byte) (int, error) {
	if !c.wroteHeader {
		c.WriteHeader(http.StatusOK)
	}
	return c.ResponseWriter.Write(b)
}

func (c *captureWriter) Unwrap() http.ResponseWriter { return c.ResponseWriter }

func isIdempotent(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions, http.MethodPut, http.MethodDelete:
		return true
	default:
		return false
	}
}
