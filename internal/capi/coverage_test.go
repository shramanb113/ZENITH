package capi

import (
	"context"
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// refused expects method to answer with an error that says want.
func refused(t *testing.T, want, method string, args m) {
	t.Helper()
	if ok, result, msg := try(t, method, args); ok || !strings.Contains(msg, want) {
		t.Errorf("%s %s: ok=%v %s %q, want an error with %q", method, asJSON(args), ok, asJSON(result), msg, want)
	}
}

func TestExtraCalls_Refusals(t *testing.T) {
	h := call(t, "open", m{"path": ":memory:", "options": m{"bm25_only": true}}).(m)["handle"]
	defer call(t, "close", m{"handle": h})
	unknown := m{"nonsense": 1}
	for _, method := range []string{"search_facets", "read", "add_dir"} {
		refused(t, "nonsense", method, m{"handle": h, "id": "a", "query": "q", "options": unknown})
	}
	for _, method := range []string{"migrate", "models", "pull_model"} {
		refused(t, "nonsense", method, m{"options": unknown})
	}
	refused(t, "handle", "facets", m{"handle": 987654})
	refused(t, "offset", "search_facets", m{"handle": h, "query": "q", "options": m{"offset": -1}})
	refused(t, "filter", "search_facets", m{"handle": h, "query": "q", "options": m{"filter": m{"op": "nope"}}})
	refused(t, "MinRelevance", "search_facets", m{"handle": h, "query": "q", "options": m{"min_relevance": 0.5, "without_relevance": true}})
	refused(t, "ref and cache_dir", "add_dir", m{"handle": h, "path": ".", "options": m{"ref": "main"}})
	refused(t, "", "add_dir", m{"handle": h, "path": "no-such-folder"})
	refused(t, "add_file", "add_dir", m{"handle": h, "path": "extra_test.go"})
	refused(t, "", "add_url", m{"handle": h, "path": "https://u:p@example.invalid/r", "options": m{"cache_dir": t.TempDir(), "max_new": 1}})
	refused(t, "", "compact", m{"path": filepath.Join(t.TempDir(), "none", "i.db")})
	refused(t, "", "search", m{"handle": h, "query": "q", "options": m{"weights": 1}})
}

func TestSearchOptionsAreAllPassedOn(t *testing.T) {
	h := call(t, "open", m{"path": ":memory:", "options": m{"bm25_only": true}}).(m)["handle"]
	defer call(t, "close", m{"handle": h})
	call(t, "add", m{"handle": h, "id": "a", "text": "raft elects a leader", "attrs": m{"n": 1}})
	got := asJSON(call(t, "search", m{"handle": h, "query": "leader", "options": m{"without_relevance": true,
		"fuse_by_document": "best", "min_max_alpha": 0.5, "sort": "n", "desc": true, "filter": m{"op": "exists", "field": "n"}}}))
	if !strings.Contains(got, `"id":"a"`) || !strings.Contains(got, `"relevance":0`) {
		t.Error(got)
	}
	status := asJSON(call(t, "status", m{"handle": h, "id": "nothing"}))
	if !strings.Contains(status, `"lacks_sentence_vectors":false`) {
		t.Error(status)
	}
}

func TestAddFileOptions(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "a.md")
	os.WriteFile(file, []byte("zebra crossing"), 0o600)
	h := call(t, "open", m{"path": ":memory:", "options": m{"bm25_only": true}}).(m)["handle"]
	defer call(t, "close", m{"handle": h})
	call(t, "add_file", m{"handle": h, "path": file, "options": m{"root": dir, "replace_document": true, "max_new": 5}})
	refused(t, "nonsense", "add_file", m{"handle": h, "path": file, "options": m{"nonsense": 1}})
	refused(t, "folder", "add_file", m{"handle": h, "path": dir})
}

func TestModelsWithoutAHome(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	refused(t, "", "models", m{})
	refused(t, "", "pull_model", m{"id": "labse"})
}

func TestUIStart_Refusals(t *testing.T) {
	dir := t.TempDir()
	refused(t, "nonsense", "ui_start", m{"options": m{"nonsense": 1}})
	refused(t, "unknown method", "ui_restart", m{})
	for _, port := range []int{-1, 70000} {
		refused(t, "out of range", "ui_start", m{"options": m{"dir": dir, "embedder": "keyword", "port": port}})
	}
	refused(t, "", "ui_start", m{"options": m{"dir": dir, "embedder": "no-such-embedder"}})
	taken, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer taken.Close()
	refused(t, "zenith", "ui_start", m{"options": m{"dir": dir, "embedder": "keyword", "port": taken.Addr().(*net.TCPAddr).Port}})
	if got := call(t, "ui_stop", m{"options": m{"handle": 987654}}); got != false {
		t.Error("stopped a dashboard that is not there:", got)
	}
}

func TestCloseStopsDashboards(t *testing.T) {
	url := call(t, "ui_start", m{"options": m{"dir": t.TempDir(), "embedder": "keyword"}}).(m)["url"].(string)
	call(t, "collection_close", m{})
	if _, err := net.Dial("tcp", strings.Split(strings.TrimPrefix(url, "http://"), "/")[0]); err == nil {
		t.Error("still listening after collection_close")
	}
}

func TestDashboardStore(t *testing.T) {
	home, src := t.TempDir(), t.TempDir()
	os.WriteFile(filepath.Join(src, "a.md"), []byte("zebra crossing"), 0o600)
	os.WriteFile(filepath.Join(home, "notes.txt"), nil, 0o600)
	t.Cleanup(func() { do(t, "collection_close", nil) })
	s := &sdkStore{args: collectionArgs{Dir: home, Embedder: "keyword"}, dir: home}
	ctx := context.Background()
	if !s.ValidID("a.b") || s.ValidID("../a") {
		t.Error("ValidID")
	}
	nothing := func(*zenith.DB) error { return nil }
	if err := s.With(ctx, "none", nothing); !errors.Is(err, collections.ErrNotFound) {
		t.Error("missing:", err)
	}
	if err := s.With(ctx, "../a", nothing); !errors.Is(err, collections.ErrInvalidID) {
		t.Error("bad name:", err)
	}
	if err := s.Delete("../a"); err == nil {
		t.Error("deleted a bad name")
	}
	if err := s.Delete("none"); err != nil {
		t.Error(err)
	}
	for _, want := range []bool{true, false} {
		if made, err := s.Create("kept"); err != nil || made != want {
			t.Fatalf("Create: %v %v, want %v", made, err, want)
		}
	}
	rep, err := s.AddDir(ctx, "kept", src)
	if err != nil || rep.Added != 1 {
		t.Fatalf("%+v %v", rep, err)
	}
	var count int
	if err := s.With(ctx, "kept", func(db *zenith.DB) error { count = db.Count(); return nil }); err != nil || count != 1 {
		t.Fatal(count, err)
	}
	if _, err := s.Create("empty"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(s.Names(), " "); got != "empty kept" {
		t.Errorf("names %q", got)
	}
	// Only what was left empty is removed.
	for _, name := range []string{"empty", "kept"} {
		if err := s.Delete(name); err != nil {
			t.Fatal(err)
		}
	}
	if got := strings.Join(s.Names(), " "); got != "kept" {
		t.Errorf("names %q", got)
	}
}
