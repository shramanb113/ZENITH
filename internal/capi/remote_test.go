package capi_test

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shramanb113/ZENITH/internal/capi"
)

const capiKey = "sk-capi-test-9f3"

type fakeModel struct {
	url    string
	auth   atomic.Value // last Authorization header
	input  atomic.Value // last input text
	broken atomic.Bool
}

// startModel answers both the Ollama and the OpenAI-compatible endpoint.
func startModel(t *testing.T) *fakeModel {
	t.Helper()
	m := &fakeModel{}
	m.auth.Store("")
	m.input.Store("")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.auth.Store(r.Header.Get("Authorization"))
		if m.broken.Load() {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		var req struct {
			Input []string `json:"input"`
		}
		_ = json.NewDecoder(r.Body).Decode(&req)
		var vecs [][]float32
		var data []map[string]any
		for i, in := range req.Input {
			m.input.Store(in)
			vecs = append(vecs, []float32{1, 2, 3})
			data = append(data, map[string]any{"index": i, "embedding": []float32{1, 2, 3}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"embeddings": vecs, "data": data})
	}))
	t.Cleanup(srv.Close)
	m.url = srv.URL
	return m
}

type remoteReply struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Code   string          `json:"code"`
	Error  string          `json:"error"`
}

func send(t *testing.T, method string, args map[string]any) remoteReply {
	t.Helper()
	b, err := json.Marshal(args)
	if err != nil {
		t.Fatal(err)
	}
	var r remoteReply
	if err := json.Unmarshal([]byte(capi.Call(method, string(b))), &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func openRemote(t *testing.T, path string, options map[string]any) (int64, remoteReply) {
	t.Helper()
	r := send(t, "open", map[string]any{"path": path, "options": options})
	var h struct{ Handle int64 }
	if r.OK {
		if err := json.Unmarshal(r.Result, &h); err != nil {
			t.Fatal(err)
		}
	}
	return h.Handle, r
}

func TestOpenWithARemoteModel(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // where macOS keeps the vector cache
	for name, key := range map[string]string{"ollama": "ollama", "api": "api_embedder"} {
		t.Run(name, func(t *testing.T) {
			m := startModel(t)
			t.Setenv("ZENITH_EMBED_API_KEY", capiKey)
			dir := t.TempDir()
			path := filepath.Join(dir, "z.db")
			h, r := openRemote(t, path, map[string]any{key: map[string]any{
				"url": m.url, "model": "my-model", "document_prefix": "doc! ",
			}})
			if !r.OK {
				t.Fatal(r.Error)
			}
			if r := send(t, "add", map[string]any{"handle": h, "id": "a", "text": "alpha"}); !r.OK {
				t.Fatal(r.Error)
			}
			if got := m.input.Load(); got != "doc! alpha" {
				t.Errorf("input = %q", got)
			}
			if r := send(t, "search", map[string]any{"handle": h, "query": "alpha"}); !r.OK {
				t.Fatal(r.Error)
			}
			wantAuth := ""
			if name == "api" {
				wantAuth = "Bearer " + capiKey
			}
			if got := m.auth.Load(); got != wantAuth {
				t.Errorf("Authorization = %q, want %q", got, wantAuth)
			}

			m.broken.Store(true)
			r = send(t, "add", map[string]any{"handle": h, "id": "b", "text": "beta"})
			if r.OK || r.Code != "embedding" || strings.Contains(r.Error, capiKey) {
				t.Errorf("failed add: %+v", r)
			}
			if r := send(t, "close", map[string]any{"handle": h}); !r.OK {
				t.Fatal(r.Error)
			}
			_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
				if err == nil && !d.IsDir() {
					if b, rerr := os.ReadFile(p); rerr == nil && strings.Contains(string(b), capiKey) {
						t.Errorf("the key was written to %s", p)
					}
				}
				return nil
			})

			// Without the model the index must not open with another one.
			if _, r := openRemote(t, path, map[string]any{"bm25_only": false}); r.Code != "embedder_mismatch" {
				t.Errorf("reopen without the model: %+v", r)
			}
		})
	}
}

func TestRemoteOptionsRefused(t *testing.T) {
	t.Setenv("ZENITH_EMBED_API_KEY", capiKey)
	api := map[string]any{"url": "http://example.test", "model": "m"}
	for name, options := range map[string]map[string]any{
		"plain http with a key":  {"api_embedder": api},
		"a key as an option":     {"api_embedder": map[string]any{"model": "m", "api_key": "sk-inline"}},
		"both providers":         {"ollama": map[string]any{}, "api_embedder": map[string]any{"model": "m"}},
		"with a local model":     {"ollama": map[string]any{}, "model": "gte-small"},
		"with bm25_only":         {"ollama": map[string]any{}, "bm25_only": true},
		"api without a model":    {"api_embedder": map[string]any{}},
		"opt-in on ollama (n/a)": {"ollama": map[string]any{"allow_insecure_http": true}},
	} {
		_, r := openRemote(t, ":memory:", options)
		if r.OK || r.Code != "invalid_argument" {
			t.Errorf("%s: %+v", name, r)
		}
		if strings.Contains(r.Error, capiKey) || strings.Contains(r.Error, "sk-inline") {
			t.Errorf("%s: the error carries a key: %s", name, r.Error)
		}
	}

	api["allow_insecure_http"] = true
	h, r := openRemote(t, ":memory:", map[string]any{"api_embedder": api})
	if !r.OK {
		t.Fatalf("with the opt-in: %+v", r)
	}
	send(t, "close", map[string]any{"handle": h})
}

func TestCollectionsWithAPIEmbedder(t *testing.T) {
	t.Setenv("HOME", t.TempDir()) // where macOS keeps the vector cache
	m := startModel(t)
	t.Setenv("ZENITH_EMBED_API_KEY", capiKey)
	dir := t.TempDir()
	t.Cleanup(func() { send(t, "collection_close", map[string]any{}) })
	call := func(method string, options map[string]any) remoteReply {
		t.Helper()
		options["dir"], options["collection"] = dir, "docs"
		return send(t, method, map[string]any{"options": options})
	}
	api := map[string]any{"url": m.url, "model": "my-model", "document_prefix": "doc! "}
	docs := []any{map[string]any{"id": "a", "text": "alpha"}}

	if r := call("collection_index", map[string]any{"api_embedder": api, "documents": docs}); !r.OK {
		t.Fatal(r.Error)
	}
	if got := m.input.Load(); got != "doc! alpha" {
		t.Errorf("input = %q", got)
	}
	if got := m.auth.Load(); got != "Bearer "+capiKey {
		t.Errorf("Authorization = %q", got)
	}
	if r := call("collection_search", map[string]any{"api_embedder": api, "query": "alpha"}); !r.OK {
		t.Fatal(r.Error)
	}

	// Another model, or none, must not read the collection, open or not.
	other := map[string]any{"url": m.url, "model": "other"}
	for name, options := range map[string]map[string]any{
		"another model": {"api_embedder": other, "query": "alpha"},
		"no model":      {"embedder": "keyword", "query": "alpha"},
	} {
		if r := call("collection_search", options); r.Code != "embedder_mismatch" {
			t.Errorf("%s: %+v", name, r)
		}
	}

	for name, options := range map[string]map[string]any{
		"both":         {"api_embedder": api, "embedder": "ollama", "query": "x"},
		"no model":     {"api_embedder": map[string]any{}, "query": "x"},
		"a key":        {"api_embedder": map[string]any{"model": "m", "api_key": "sk-inline"}, "query": "x"},
		"remote http":  {"api_embedder": map[string]any{"model": "m", "url": "http://example.test"}, "query": "x"},
		"embedder=api": {"embedder": "api", "query": "x"},
	} {
		r := call("collection_search", options)
		if r.OK || r.Code != "invalid_argument" || strings.Contains(r.Error, capiKey) || strings.Contains(r.Error, "sk-inline") {
			t.Errorf("%s: %+v", name, r)
		}
	}

	send(t, "collection_close", map[string]any{})
	_ = filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if b, rerr := os.ReadFile(p); rerr == nil && strings.Contains(string(b), capiKey) {
				t.Errorf("the key was written to %s", p)
			}
		}
		return nil
	})
}
