package sidecar

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestCORS(t *testing.T) {
	const app = "https://app.example.com"
	do := func(cfg Config, method, origin string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, "http://127.0.0.1:7700/healthz", nil)
		r.Header.Set("Origin", origin)
		if method == http.MethodOptions {
			r.Header.Set("Access-Control-Request-Method", "POST")
		}
		w := httptest.NewRecorder()
		New(cfg).Handler().ServeHTTP(w, r)
		return w
	}
	allow := func(w *httptest.ResponseRecorder) string { return w.Header().Get("Access-Control-Allow-Origin") }

	keyed := Config{Key: "k", CORSOrigins: []string{app}}
	if w := do(keyed, "OPTIONS", app); w.Code != 204 || allow(w) != app || w.Header().Get("Access-Control-Allow-Headers") == "" {
		t.Errorf("preflight: %d %v", w.Code, w.Header())
	}
	if w := do(keyed, "GET", app); w.Code != 200 || allow(w) != app {
		t.Errorf("listed origin: %d %q", w.Code, allow(w))
	}
	if w := do(keyed, "OPTIONS", "https://evil.example"); w.Code == 204 || allow(w) != "" {
		t.Errorf("unlisted origin: %d %q", w.Code, allow(w))
	}
	if w := do(Config{Key: "k"}, "OPTIONS", app); allow(w) != "" {
		t.Error("CORS is off unless origins are listed")
	}
	// Listed or not, a keyless server refuses a page from elsewhere.
	for _, method := range []string{"GET", "OPTIONS"} {
		if w := do(Config{LocalOnly: true, CORSOrigins: []string{app}}, method, app); w.Code != 403 || allow(w) != "" {
			t.Errorf("keyless %s: %d %q", method, w.Code, allow(w))
		}
	}
	if w := do(Config{CORSOrigins: []string{app}}, "GET", app); allow(w) != "" {
		t.Error("CORS without a key")
	}
}

func TestParseOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://App.example.com/": "https://app.example.com", "http://localhost:3000": "http://localhost:3000",
		"*": "", "null": "", "https://*.example.com": "", "example.com": "", "https://a.com/path": "", "file:///x": "",
	} {
		got, err := ParseOrigin(in)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("ParseOrigin(%q) = %q, %v", in, got, err)
		}
	}
}
