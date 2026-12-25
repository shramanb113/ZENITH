package capi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/internal/capi"
)

func callOpts(t *testing.T, method string, args map[string]any) map[string]any {
	t.Helper()
	b, _ := json.Marshal(map[string]any{"options": args})
	var reply map[string]any
	if err := json.Unmarshal([]byte(capi.Call(method, string(b))), &reply); err != nil {
		t.Fatal(err)
	}
	return reply
}

// A long index() on one collection must not hold up a search on another.
func TestSlowIndexDoesNotBlockOtherCollections(t *testing.T) {
	release := make(chan struct{})
	entered := make(chan struct{}, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Input []string }
		_ = json.NewDecoder(r.Body).Decode(&req)
		var data []map[string]any
		for i, in := range req.Input {
			if strings.Contains(in, "SLOW") {
				select {
				case entered <- struct{}{}:
				default:
				}
				<-release
			}
			data = append(data, map[string]any{"index": i, "embedding": []float32{1, 2, 3}})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"data": data})
	}))
	defer srv.Close()
	dir := t.TempDir()
	base := func(c string) map[string]any {
		return map[string]any{"collection": c, "dir": dir, "api_embedder": map[string]any{"url": srv.URL, "model": "m"}}
	}
	with := func(c, k string, v any) map[string]any { a := base(c); a[k] = v; return a }
	defer capi.Call("collection_close", "{}")

	if r := callOpts(t, "collection_index", with("small", "documents", []map[string]any{{"id": "a", "text": "quick"}})); r["ok"] != true {
		t.Fatal(r)
	}
	done := make(chan map[string]any, 1)
	go func() {
		done <- callOpts(t, "collection_index", with("big", "documents", []map[string]any{{"id": "a", "text": "SLOW one"}}))
	}()
	<-entered
	searched := make(chan map[string]any, 1)
	go func() { searched <- callOpts(t, "collection_search", with("small", "query", "quick")) }()
	select {
	case r := <-searched:
		if r["ok"] != true {
			t.Fatal(r)
		}
		if r["result"].(map[string]any)["semantic"] != true {
			t.Errorf("semantic flag: %v", r["result"])
		}
	case <-time.After(10 * time.Second):
		t.Error("search on another collection waited for the index")
	}
	close(release)
	if r := <-done; r["ok"] != true {
		t.Fatal(r)
	}
}

func TestFailedIndexLeavesNoCollection(t *testing.T) {
	dir := t.TempDir()
	defer capi.Call("collection_close", "{}")
	r := callOpts(t, "collection_index", map[string]any{"collection": "c", "dir": dir, "embedder": "keyword",
		"documents": []map[string]any{{"id": "a||b", "text": "x"}}})
	if r["code"] != "invalid_argument" {
		t.Fatal(r)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("left behind: %v", left)
	}
}

func TestCollectionNamesMayNotDifferOnlyInCase(t *testing.T) {
	dir := t.TempDir()
	defer capi.Call("collection_close", "{}")
	docs := []map[string]any{{"id": "a", "text": "x"}}
	for _, name := range []string{"Notes", "notes"} {
		r := callOpts(t, "collection_index", map[string]any{"collection": name, "dir": dir, "embedder": "keyword", "documents": docs})
		if name == "notes" && r["code"] != "invalid_argument" {
			t.Fatal(r)
		}
	}
}

func TestErrorCodes(t *testing.T) {
	h, err := capi.Open(":memory:", `{"bm25_only":true}`)
	if err != nil {
		t.Fatal(err)
	}
	defer capi.Close(h)
	long := strings.Repeat("q ", 20000)
	b, _ := json.Marshal(map[string]any{"handle": h, "query": long})
	if got := capi.Call("search", string(b)); !strings.Contains(got, `"invalid_argument"`) {
		t.Errorf("long query: %.200s", got)
	}
	junk := filepath.Join(t.TempDir(), "junk.pdf")
	_ = os.WriteFile(junk, []byte("not a pdf"), 0o600)
	b, _ = json.Marshal(map[string]any{"handle": h, "path": junk})
	if got := capi.Call("add_file", string(b)); !strings.Contains(got, `"unreadable_file"`) {
		t.Errorf("junk pdf: %.200s", got)
	}
	b, _ = json.Marshal(map[string]any{"path": t.TempDir()})
	if got := capi.Call("open", string(b)); !strings.Contains(got, "directory") {
		t.Errorf("open a folder: %.200s", got)
	}
}
