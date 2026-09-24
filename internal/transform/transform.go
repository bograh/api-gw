package transform

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
)

// Config describes request/response mutations.
type Config struct {
	Request  Side `yaml:"request"`
	Response Side `yaml:"response"`
}

type Side struct {
	HeadersSet        map[string]string `yaml:"headers_set"`
	HeadersAdd        map[string]string `yaml:"headers_add"`
	HeadersRemove     []string          `yaml:"headers_remove"`
	PathStripPrefix   string            `yaml:"path_strip_prefix"`
	PathReplace       string            `yaml:"path_replace"` // "regex|replacement"
	QuerySet          map[string]string `yaml:"query_set"`
	JSONSet           map[string]any    `yaml:"json_set"`
	JSONRemove        []string          `yaml:"json_remove"`
	JSONRename        map[string]string `yaml:"json_rename"`
	MaxBodyBytes      int64             `yaml:"max_body_bytes"`
}

const defaultMaxBody = 1 << 20

// ApplyRequest mutates the incoming request.
func ApplyRequest(r *http.Request, c Side) error {
	applyHeaders(r.Header, c)
	if c.PathStripPrefix != "" && strings.HasPrefix(r.URL.Path, c.PathStripPrefix) {
		r.URL.Path = strings.TrimPrefix(r.URL.Path, c.PathStripPrefix)
		if r.URL.Path == "" {
			r.URL.Path = "/"
		}
	}
	if c.PathReplace != "" {
		parts := strings.SplitN(c.PathReplace, "|", 2)
		if len(parts) == 2 {
			re, err := regexp.Compile(parts[0])
			if err == nil {
				r.URL.Path = re.ReplaceAllString(r.URL.Path, parts[1])
			}
		}
	}
	if len(c.QuerySet) > 0 {
		q := r.URL.Query()
		for k, v := range c.QuerySet {
			q.Set(k, v)
		}
		r.URL.RawQuery = q.Encode()
	}
	return applyJSONBody(r, c)
}

func applyHeaders(h http.Header, c Side) {
	for _, name := range c.HeadersRemove {
		h.Del(name)
	}
	for k, v := range c.HeadersSet {
		h.Set(k, v)
	}
	for k, v := range c.HeadersAdd {
		h.Add(k, v)
	}
}

func applyJSONBody(r *http.Request, c Side) error {
	if len(c.JSONSet) == 0 && len(c.JSONRemove) == 0 && len(c.JSONRename) == 0 {
		return nil
	}
	ct := r.Header.Get("Content-Type")
	if !strings.Contains(ct, "application/json") {
		return nil
	}
	max := c.MaxBodyBytes
	if max <= 0 {
		max = defaultMaxBody
	}
	body, err := io.ReadAll(io.LimitReader(r.Body, max+1))
	if err != nil {
		return err
	}
	_ = r.Body.Close()
	if int64(len(body)) > max {
		r.Body = io.NopCloser(bytes.NewReader(body[:max]))
		return nil
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		r.Body = io.NopCloser(bytes.NewReader(body))
		return nil
	}
	for _, k := range c.JSONRemove {
		delete(m, k)
	}
	for from, to := range c.JSONRename {
		if v, ok := m[from]; ok {
			m[to] = v
			delete(m, from)
		}
	}
	for k, v := range c.JSONSet {
		m[k] = v
	}
	out, err := json.Marshal(m)
	if err != nil {
		return err
	}
	r.Body = io.NopCloser(bytes.NewReader(out))
	r.ContentLength = int64(len(out))
	r.Header.Set("Content-Length", strconvItoa(len(out)))
	return nil
}

func strconvItoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b [20]byte
	i := len(b)
	for n > 0 {
		i--
		b[i] = byte('0' + n%10)
		n /= 10
	}
	return string(b[i:])
}

// ResponseTransformer wraps a ResponseWriter to apply response transforms.
type ResponseTransformer struct {
	http.ResponseWriter
	cfg     Side
	buf     *bytes.Buffer
	status  int
	headers http.Header
	max     int64
}

func NewResponseTransformer(w http.ResponseWriter, c Side) *ResponseTransformer {
	max := c.MaxBodyBytes
	if max <= 0 {
		max = defaultMaxBody
	}
	return &ResponseTransformer{
		ResponseWriter: w,
		cfg:            c,
		buf:            &bytes.Buffer{},
		status:         200,
		headers:        make(http.Header),
		max:            max,
	}
}

func (t *ResponseTransformer) Header() http.Header { return t.headers }

func (t *ResponseTransformer) WriteHeader(code int) { t.status = code }

func (t *ResponseTransformer) Write(b []byte) (int, error) {
	if int64(t.buf.Len()) < t.max {
		_, _ = t.buf.Write(b)
	}
	return len(b), nil
}

func (t *ResponseTransformer) Flush() {
	h := t.ResponseWriter.Header()
	for k, vv := range t.headers {
		for _, v := range vv {
			h.Add(k, v)
		}
	}
	applyHeaders(h, t.cfg)

	body := t.buf.Bytes()
	ct := h.Get("Content-Type")
	if strings.Contains(ct, "application/json") && int64(len(body)) <= t.max {
		if transformed, ok := transformJSON(body, t.cfg); ok {
			body = transformed
			h.Set("Content-Length", strconvItoa(len(body)))
		}
	}
	t.ResponseWriter.WriteHeader(t.status)
	_, _ = t.ResponseWriter.Write(body)
}

func transformJSON(body []byte, c Side) ([]byte, bool) {
	if len(c.JSONSet) == 0 && len(c.JSONRemove) == 0 && len(c.JSONRename) == 0 {
		return nil, false
	}
	var m map[string]any
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, false
	}
	for _, k := range c.JSONRemove {
		delete(m, k)
	}
	for from, to := range c.JSONRename {
		if v, ok := m[from]; ok {
			m[to] = v
			delete(m, from)
		}
	}
	for k, v := range c.JSONSet {
		m[k] = v
	}
	out, err := json.Marshal(m)
	if err != nil {
		return nil, false
	}
	return out, true
}
