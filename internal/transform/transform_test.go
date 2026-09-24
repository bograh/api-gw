package transform_test

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"testing"

	"dev.ograh/internal/transform"
)

func TestApplyRequest(t *testing.T) {
	body := `{"a":1,"b":2}`
	req := httptest.NewRequest(http.MethodPost, "http://x/api/users/1?z=1", bytes.NewBufferString(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Old", "1")
	err := transform.ApplyRequest(req, transform.Side{
		HeadersSet:      map[string]string{"X-New": "y"},
		HeadersRemove:   []string{"X-Old"},
		PathStripPrefix: "/api",
		QuerySet:        map[string]string{"v": "2"},
		JSONRemove:      []string{"b"},
		JSONSet:         map[string]any{"c": 3},
	})
	if err != nil {
		t.Fatal(err)
	}
	if req.URL.Path != "/users/1" {
		t.Fatalf("path=%s", req.URL.Path)
	}
	if req.Header.Get("X-New") != "y" || req.Header.Get("X-Old") != "" {
		t.Fatalf("headers=%v", req.Header)
	}
	if req.URL.Query().Get("v") != "2" {
		t.Fatalf("query=%s", req.URL.RawQuery)
	}
	out, _ := io.ReadAll(req.Body)
	if !bytes.Contains(out, []byte(`"c":3`)) || bytes.Contains(out, []byte(`"b"`)) {
		t.Fatalf("body=%s", out)
	}
}

func TestResponseTransform(t *testing.T) {
	rr := httptest.NewRecorder()
	tw := transform.NewResponseTransformer(rr, transform.Side{
		HeadersSet: map[string]string{"X-GW": "1"},
		JSONSet:    map[string]any{"extra": true},
	})
	tw.Header().Set("Content-Type", "application/json")
	tw.WriteHeader(200)
	_, _ = tw.Write([]byte(`{"ok":true}`))
	tw.Flush()
	if rr.Header().Get("X-GW") != "1" {
		t.Fatalf("headers=%v", rr.Header())
	}
	if !bytes.Contains(rr.Body.Bytes(), []byte(`"extra":true`)) {
		t.Fatalf("body=%s", rr.Body.String())
	}
}
