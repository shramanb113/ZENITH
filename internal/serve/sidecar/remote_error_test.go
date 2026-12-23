package sidecar

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
)

// A failing remote model is an upstream failure, not a bad request.
func TestRemoteModelFailureIs502(t *testing.T) {
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer model.Close()
	emb, err := embedding.NewOpenAI(embedding.RemoteConfig{URL: model.URL, Model: "m"})
	if err != nil {
		t.Fatal(err)
	}
	mgr, err := collections.New(collections.Config{Root: t.TempDir(), Embedder: emb})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.CloseAll() })
	_, ts, _, _ := newTest(t, func(c *Config) { c.Collections, c.Embedder = mgr, emb })

	docs := map[string]any{"docs": []map[string]any{{"id": "a", "text": "alpha"}}}
	if resp, body := do(t, ts, "PUT", "/v1/ns/n/docs", docs, nil); resp.StatusCode != http.StatusBadGateway {
		t.Errorf("namespace put: %d %v", resp.StatusCode, body)
	}
	resp, created := do(t, ts, "POST", "/v1/collections", map[string]any{"id": "c"}, nil)
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create: %d %v", resp.StatusCode, created)
	}
	key, _ := created["key"].(string)
	resp, body := do(t, ts, "PUT", "/v1/collections/c/docs", docs, map[string]string{"X-Zenith-Key": key})
	if resp.StatusCode != http.StatusBadGateway || body["code"] != "embedding_failed" {
		t.Errorf("collection put: %d %v", resp.StatusCode, body)
	}
}
