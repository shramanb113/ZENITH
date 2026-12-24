package sidecar

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A keyless server on this machine must not answer a web page, whether it got
// here by DNS rebinding (a foreign Host) or by a cross-origin request.
func TestLocalOnlyRefusesForeignHostAndOrigin(t *testing.T) {
	h := New(Config{LocalOnly: true}).Handler()
	for _, c := range []struct {
		host, origin string
		ok           bool
	}{
		{"127.0.0.1:7700", "", true},
		{"localhost:7700", "http://localhost:3000", true},
		{"[::1]:7700", "http://127.0.0.1", true},
		{"app.localhost", "", true},
		{"evil.example", "", false},
		{"192.168.1.5:7700", "", false},
		{"127.0.0.1:7700", "https://evil.example", false},
		{"127.0.0.1:7700", "null", false},
	} {
		r := httptest.NewRequest(http.MethodGet, "/healthz", nil)
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if (w.Code == http.StatusOK) != c.ok {
			t.Errorf("host=%q origin=%q: status %d, want ok=%v", c.host, c.origin, w.Code, c.ok)
		}
	}
}

// The shipped docker-compose listens on 0.0.0.0 with no key: programs reach it
// from the host and from other containers, web pages do not.
func TestNoWebPagesOnAnOpenAddress(t *testing.T) {
	h := New(Config{NoWebPages: true}).Handler()
	for _, c := range []struct {
		host, origin string
		ok           bool
	}{
		{"localhost:7700", "", true},
		{"http:7700", "", true},
		{"192.168.1.5:7700", "", true},
		{"host.docker.internal:7700", "", true},
		{"evil.example:7700", "", false},
		{"evil.example", "http://evil.example", false},
		{"localhost:7700", "https://evil.example", false},
		{"192.168.1.5:7700", "null", false},
	} {
		r := httptest.NewRequest(http.MethodPost, "/v1/ns/a/search", strings.NewReader(`{"query":"x"}`))
		r.Host = c.host
		if c.origin != "" {
			r.Header.Set("Origin", c.origin)
		}
		r.Header.Set("Content-Type", "text/plain")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if (w.Code != http.StatusForbidden) != c.ok {
			t.Errorf("host=%q origin=%q: status %d, want ok=%v", c.host, c.origin, w.Code, c.ok)
		}
	}
}
