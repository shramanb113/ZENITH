package main

import (
	"bufio"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/storage"
)

// startRemoteAgent is startAgent with a model served at url.
func startRemoteAgent(t *testing.T, dir, url string) (*agent, func()) {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	args, err := json.Marshal([]string{"--collections-dir", dir,
		"--embedder", "ollama", "--embed-model", "m", "--embed-url", url})
	if err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "ZENITH_MCP_TEST_ARGS="+string(args))
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	stop := func() { in.Close(); _ = cmd.Wait() }
	t.Cleanup(stop)
	return &agent{t: t, in: in, out: bufio.NewReader(out)}, stop
}

func TestServersUseTheOnDiskVectorCache(t *testing.T) {
	home := t.TempDir()
	for _, k := range []string{"LocalAppData", "XDG_CACHE_HOME", "HOME", "USERPROFILE"} {
		t.Setenv(k, home)
	}
	var walrus atomic.Int64
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		out := make([][]float32, len(req.Input))
		for i, s := range req.Input {
			if strings.Contains(s, "on the ice") {
				walrus.Add(1)
			}
			out[i] = []float32{1, 2, 3, 4}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": out})
	}))
	defer srv.Close()
	dir := t.TempDir()

	index := func(a *agent, collection string) {
		a.call("upsert_document", map[string]any{"collection": collection, "id": "first", "text": "warming up " + collection})
		a.call("upsert_document", map[string]any{"collection": collection, "id": "doc", "text": "the walrus sleeps on the ice"})
	}
	a, stop := startRemoteAgent(t, dir, srv.URL)
	index(a, "one")
	stop()
	b, stop := startRemoteAgent(t, dir, srv.URL)
	index(b, "two")
	stop()
	if n := walrus.Load(); n != 1 {
		t.Errorf("unchanged text was embedded %d times, want 1", n)
	}

	// With another process holding the cache, a server does without it.
	held, err := storage.OpenEmbeddingCache(storage.DefaultEmbeddingCacheDir())
	if err != nil {
		t.Fatal(err)
	}
	defer held.Close()
	c, stop := startRemoteAgent(t, dir, srv.URL)
	defer stop()
	index(c, "three")
	if got := c.call("search_collection", map[string]any{"collection": "three", "query": "walrus"}); !strings.Contains(got, "doc") {
		t.Fatalf("search with the cache locked: %s", got)
	}
	if n := walrus.Load(); n != 2 {
		t.Errorf("embeddings with the cache locked = %d, want 2", n)
	}
}
