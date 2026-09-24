package requestlog

import (
	"net/http"
	"time"

	"gopkg.in/yaml.v3"

	"dev.ograh/internal/observability"
	"dev.ograh/internal/plugin"
)

func init() {
	plugin.Register("requestlog", New)
}

type Plugin struct {
	logger *observability.AccessLogger
}

func New(_ yaml.Node, deps plugin.Deps) (plugin.Plugin, error) {
	return &Plugin{}, nil
}

// SetLogger injects the async access logger after construction.
func (p *Plugin) SetLogger(l *observability.AccessLogger) { p.logger = l }

func (p *Plugin) Name() string { return "requestlog" }

func (p *Plugin) Middleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &statusWriter{ResponseWriter: w, status: 200}
		next.ServeHTTP(rw, r)
		if p.logger != nil {
			p.logger.Log(observability.AccessEvent{
				Method:    r.Method,
				Path:      r.URL.Path,
				Status:    rw.status,
				Duration:  time.Since(start),
				RequestID: observability.RequestIDFrom(r.Context()),
				Remote:    r.RemoteAddr,
			})
		}
	})
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (s *statusWriter) WriteHeader(code int) {
	s.status = code
	s.ResponseWriter.WriteHeader(code)
}

func (s *statusWriter) Unwrap() http.ResponseWriter { return s.ResponseWriter }
