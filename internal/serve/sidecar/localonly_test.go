package sidecar

import (
	"net/http"
	"net/http/httptest"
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
