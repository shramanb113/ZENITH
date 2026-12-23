package zenith_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sync/atomic"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// fakeOllama answers both Ollama endpoints with a fixed-size vector, or 404s
// everything while down is set (the answer for a model that was never pulled).
func fakeOllama(t *testing.T, down *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if down.Load() {
			http.Error(w, "model not found", http.StatusNotFound)
			return
		}
		var req struct {
			Prompt string   `json:"prompt"`
			Input  []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		if r.URL.Path == "/api/embeddings" {
			_ = json.NewEncoder(w).Encode(map[string]any{"embedding": []float32{1, 2, 3, 4}})
			return
		}
		out := make([][]float32, len(req.Input))
		for i := range out {
			out[i] = []float32{1, 2, 3, 4}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
	}))
	t.Cleanup(srv.Close)
	return srv
}

func openWithOllama(t *testing.T, path, url string) *zenith.DB {
	t.Helper()
	db, err := zenith.Open(path, zenith.WithOllama(url, "my-model"))
	if err != nil {
		t.Fatal(err)
	}
	return db
}

func TestRemoteFailureStoresNothing(t *testing.T) {
	var down atomic.Bool
	down.Store(true)
	db := openWithOllama(t, ":memory:", fakeOllama(t, &down).URL)
	defer db.Close()
	ctx := context.Background()
	if err := db.Add(ctx, "a", "alpha document"); err == nil {
		t.Error("Add succeeded although the embedder failed")
	}
	if err := db.AddBatch(ctx, map[string]string{"b": "beta", "c": "gamma"}); err == nil {
		t.Error("AddBatch succeeded although the embedder failed")
	}
	if n := db.Count(); n != 0 {
		t.Errorf("Count = %d, want 0: documents were stored without vectors", n)
	}
}

func TestRemoteFailureFailsSearch(t *testing.T) {
	var down atomic.Bool
	db := openWithOllama(t, ":memory:", fakeOllama(t, &down).URL)
	defer db.Close()
	if err := db.Add(context.Background(), "a", "alpha document"); err != nil {
		t.Fatal(err)
	}
	down.Store(true)
	if res, err := db.Search(context.Background(), "alpha"); err == nil {
		t.Errorf("Search returned %d keyword-only results instead of an error", len(res))
	}
}

// A model whose size is not built in must keep its vectors across a save.
func TestRemoteUnknownModelKeepsVectors(t *testing.T) {
	var down atomic.Bool
	url := fakeOllama(t, &down).URL
	path := filepath.Join(t.TempDir(), "z.db")
	db := openWithOllama(t, path, url)
	if err := db.Add(context.Background(), "a", "alpha document"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db = openWithOllama(t, path, url)
	defer db.Close()
	// No word of the query occurs in the document: only its vector can find it.
	res, err := db.Search(context.Background(), "zzzz qqqq")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 1 {
		t.Fatalf("got %d results after reopening, want 1: the vector was lost", len(res))
	}
}
