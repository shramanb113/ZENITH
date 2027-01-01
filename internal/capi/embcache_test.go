package capi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/storage"
)

// countingOllama answers every text with the same vector and keeps the texts.
type countingOllama struct {
	mu    sync.Mutex
	texts []string
}

func (c *countingOllama) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Input []string `json:"input"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	c.mu.Lock()
	c.texts = append(c.texts, req.Input...)
	c.mu.Unlock()
	out := make([][]float32, len(req.Input))
	for i := range out {
		out[i] = []float32{1, 2, 3, 4}
	}
	_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out, "data": apiData(out)})
}

func apiData(vecs [][]float32) []map[string]any {
	data := make([]map[string]any, len(vecs))
	for i, v := range vecs {
		data[i] = map[string]any{"index": i, "embedding": v}
	}
	return data
}

// asked reports how many requested texts contain s.
func (c *countingOllama) asked(s string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(slices.DeleteFunc(slices.Clone(c.texts), func(t string) bool { return !strings.Contains(t, s) }))
}

func redirectCacheDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for _, k := range []string{"LocalAppData", "XDG_CACHE_HOME", "HOME"} {
		t.Setenv(k, dir)
	}
	return dir
}

// checkCacheFree fails if the library still holds the cache.
func checkCacheFree(t *testing.T) {
	t.Helper()
	c, err := storage.OpenEmbeddingCache(storage.DefaultEmbeddingCacheDir())
	if err != nil {
		t.Fatalf("cache still held after close: %v", err)
	}
	c.Close()
}

func TestOpenUsesTheOnDiskVectorCache(t *testing.T) {
	redirectCacheDir(t)
	model := &countingOllama{}
	srv := httptest.NewServer(model)
	defer srv.Close()
	dir := t.TempDir()

	index := func(name string) {
		h, err := Open(filepath.Join(dir, name), fmt.Sprintf(`{"ollama":{"url":%q,"model":"m"}}`, srv.URL))
		if err != nil {
			t.Fatal(err)
		}
		// A new remote model's size is unknown until its first reply, so
		// nothing is looked up before this one.
		if err := Add(h, "first", "warming up "+name, ""); err != nil {
			t.Fatal(err)
		}
		if err := Add(h, "doc", "the walrus sleeps on the ice", ""); err != nil {
			t.Fatal(err)
		}
		if err := Close(h); err != nil {
			t.Fatal(err)
		}
		checkCacheFree(t)
	}
	index("one.db")
	index("two.db")
	if n := model.asked("walrus"); n != 1 {
		t.Errorf("unchanged text was embedded %d times, want 1", n)
	}
}

func TestCollectionsUseTheOnDiskVectorCache(t *testing.T) {
	redirectCacheDir(t)
	model := &countingOllama{}
	srv := httptest.NewServer(model)
	defer srv.Close()
	dir := t.TempDir()

	index := func(collection string) {
		for i, text := range []string{"warming up " + collection, "the walrus sleeps on the ice"} {
			args, _ := json.Marshal(map[string]any{"options": map[string]any{
				"collection": collection, "dir": dir,
				"api_embedder": map[string]any{"url": srv.URL, "model": "m"},
				"documents":    []map[string]any{{"id": "d" + strconv.Itoa(i), "text": text}},
			}})
			if got := Call("collection_index", string(args)); strings.Contains(got, `"error"`) {
				t.Fatal(got)
			}
		}
		if err := closeCollections(); err != nil {
			t.Fatal(err)
		}
		checkCacheFree(t)
	}
	index("one")
	index("two")
	if n := model.asked("walrus"); n != 1 {
		t.Errorf("unchanged text was embedded %d times, want 1", n)
	}
}
