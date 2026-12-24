package sidecar

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// A misspelt field must be reported, and errors must name limits, not code.
func TestRequestErrorsAreReadable(t *testing.T) {
	h := New(Config{MaxDocs: 7, MaxQueries: 9}).Handler()
	for _, c := range []struct{ method, path, body, want string }{
		{"PUT", "/v1/ns/a/docs", `{"docs":[]}`, "1..7"},
		{"POST", "/v1/ns/a/search", `{"queries":[]}`, "1..9"},
			} {
		if c.method == "POST" && c.want == "1..9" {
			put := httptest.NewRequest("PUT", "/v1/ns/a/docs", strings.NewReader(`{"docs":[{"id":"d","text":"words"}]}`))
			h.ServeHTTP(httptest.NewRecorder(), put)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(c.method, c.path, strings.NewReader(c.body)))
		if w.Code != http.StatusBadRequest || !strings.Contains(w.Body.String(), c.want) {
			t.Errorf("%s %s %s: %d %s, want 400 naming %q", c.method, c.path, c.body, w.Code, w.Body, c.want)
		}
	}
}

func TestCollectionRequestsRefuseUnknownFields(t *testing.T) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(`{"query":"x","limt":3}`))
	w := httptest.NewRecorder()
	var req struct {
		Query string `json:"query"`
	}
	if decodeStrict(w, r, &req) || !strings.Contains(w.Body.String(), "limt") {
		t.Errorf("%d %s, want a refusal naming limt", w.Code, w.Body)
	}
}
