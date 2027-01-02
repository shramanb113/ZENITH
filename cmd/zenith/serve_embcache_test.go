package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

// `serve --http` keeps document vectors on disk like every other command.
func TestHTTPEmbedderUsesTheOnDiskVectorCache(t *testing.T) {
	withTestCLIFlags(t)
	var asked atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		asked.Add(int64(len(req.Input)))
		out := make([][]float32, len(req.Input))
		for i := range out {
			out[i] = []float32{1, 2, 3, 4}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
	}))
	defer srv.Close()
	cliFlags.embedder = embedding.ProviderOllama
	cliFlags.ollamaURL = srv.URL
	cliFlags.ollamaModel = "m"

	for range 2 {
		emb, _, release, err := httpEmbedder(cliFlags.embedder, "")
		if err != nil {
			t.Fatal(err)
		}
		emb.(embedding.DimensionAdopter).AdoptDimensions(4)
		if _, err := emb.EmbedBatch(context.Background(), []string{"the walrus sleeps"}); err != nil {
			t.Fatal(err)
		}
		release()
	}
	if n := asked.Load(); n != 1 {
		t.Errorf("unchanged text was embedded %d times, want 1", n)
	}
}
