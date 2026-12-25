package sidecar

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/internal/serve/metrics"
)

func TestBadRequestsSayWhatIsWrongInJSON(t *testing.T) {
	h := New(Config{LocalOnly: true}).Handler()
	call := func(method, path, host, body string) (int, string) {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Host = host
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Code, w.Body.String()
	}
	for _, c := range []struct {
		method, path, host, body string
		status                   int
		want                     string
	}{
		{"GET", "/nope", "localhost", "", 404, `"code":"not_found"`},
		{"GET", "/v1/ns/a/search", "localhost", "", 405, `"code":"method_not_allowed"`},
		{"GET", "/healthz", "evil.example.com", "", 403, `"code":"refused"`},
		{"POST", "/v1/ns/a/search", "localhost", `{"query":1}`, 400, `field \"query\"`},
		{"POST", "/v1/ns/a/search", "localhost", `{"query":"x"} trailing`, 400, "data after"},
		{"POST", "/v1/ns/a/search", "localhost", `{"query":"x","queries":[{"id":"1","text":"y"}]}`, 400, "either"},
		{"POST", "/v1/ns/a/search", "localhost", `{"query":"x","limit":-5}`, 400, "limit"},
		{"POST", "/v1/ns/a/search", "localhost", `{"query":"x","min_semantic":7}`, 400, "min_semantic"},
	} {
		status, body := call(c.method, c.path, c.host, c.body)
		if status != c.status || !strings.Contains(body, c.want) {
			t.Errorf("%s %s %s: %d %s", c.method, c.path, c.body, status, body)
		}
	}
}

func TestEmbeddingRoutesOutliveTheWriteTimeout(t *testing.T) {
	slow := untimed(func(w http.ResponseWriter, _ *http.Request) {
		time.Sleep(600 * time.Millisecond)
		_, _ = io.WriteString(w, "done")
	})
	srv := httptest.NewUnstartedServer(metrics.Route("PUT /slow", slow))
	srv.Config.WriteTimeout = 200 * time.Millisecond
	srv.Start()
	defer srv.Close()
	resp, err := http.Get(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if b, _ := io.ReadAll(resp.Body); string(b) != "done" {
		t.Fatalf("body %q", b)
	}
}
