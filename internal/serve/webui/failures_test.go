package webui

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/webui/app"
)

func quietManager(t *testing.T, cfg collections.Config) (*Server, *collections.Manager) {
	t.Helper()
	cfg.Log = slog.New(slog.NewTextHandler(io.Discard, nil))
	if cfg.Root == "" {
		cfg.Root = t.TempDir()
	}
	mgr, err := collections.New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mgr.Wait(); _ = mgr.CloseAll() })
	return New(Config{Manager: mgr, Log: cfg.Log}), mgr
}

// Documents put through the HTTP API are counted apart from files.
func TestOverviewCountsDocuments(t *testing.T) {
	h, mgr := newTest(t)
	ctx := context.Background()
	if _, _, err := mgr.Create("docs", collections.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.Upsert(ctx, "docs", map[string]string{"ticket-1": "printer on fire"}, nil); err != nil {
		t.Fatal(err)
	}
	describe := func() app.Overview {
		return result[app.Overview](t, post(h, "Describe", app.OverviewArgs{Collection: "docs"}))
	}
	if o := describe(); o.Indexed != "1 document indexed" || o.Empty {
		t.Errorf("%+v", o)
	}
	res := result[app.SearchResult](t, post(h, "Search", app.SearchArgs{Collection: "docs", Query: "printer fire"}))
	if len(res.Passages) != 1 || res.Passages[0].Source != "ticket-1" || res.Passages[0].Location != "" {
		t.Errorf("%+v", res.Passages)
	}
	if _, err := mgr.AddDir(ctx, "docs", folder(t, sample)); err != nil {
		t.Fatal(err)
	}
	if o := describe(); o.Indexed != "3 files and 1 document indexed" {
		t.Errorf("%+v", o)
	}
}

// Adding a folder again picks up what changed.
func TestAddFolderAgain(t *testing.T) {
	h, mgr := newTest(t)
	dir := folder(t, sample)
	add := func() app.AddResult {
		defer mgr.Wait() // the background pass would otherwise see the deletions first
		return result[app.AddResult](t, post(h, "AddFolder", app.AddArgs{Path: dir}))
	}
	add()
	if err := os.Remove(filepath.Join(dir, "shipping.md")); err != nil {
		t.Fatal(err)
	}
	got := add()
	if got.Message != "Indexed 2 files into my-notes. Dropped 1 deleted file." || got.Overview.Indexed != "2 files indexed" {
		t.Errorf("%+v", got)
	}
	// Emptied: the collection is kept, as it was not made by this call.
	for _, name := range []string{"refunds.md", "pay.go"} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	got = add()
	if !got.Overview.Empty || got.Overview.Indexed != "0 files indexed" {
		t.Errorf("%+v", got)
	}
}

func TestAddFolderReportsFailedFiles(t *testing.T) {
	h, mgr := newTest(t)
	bad := "%PDF-1.4 this is not a PDF"
	m := message(t, post(h, "AddFolder", app.AddArgs{Path: folder(t, map[string]string{"x.pdf": bad})}), 400)
	if !strings.Contains(m, "x.pdf") {
		t.Errorf("message %q", m)
	}
	if n := len(mgr.List()); n != 0 {
		t.Errorf("%d collections kept", n)
	}
	got := result[app.AddResult](t, post(h, "AddFolder", app.AddArgs{Path: folder(t, map[string]string{"x.pdf": bad, "a.md": "words here"})}))
	if !strings.Contains(got.Message, "failed:") {
		t.Errorf("message %q", got.Message)
	}
}

func TestAddFolderOverQuota(t *testing.T) {
	s, _ := quietManager(t, collections.Config{DefaultMaxDocs: 1})
	_, err := s.AddFolder(context.Background(), app.AddArgs{Path: folder(t, sample)})
	if err == nil || !strings.Contains(err.Error(), "quota") {
		t.Errorf("%v", err)
	}

}

func TestClosedManager(t *testing.T) {
	s, mgr := quietManager(t, collections.Config{})
	ctx := context.Background()
	dir := folder(t, sample)
	if _, err := s.AddFolder(ctx, app.AddArgs{Path: dir}); err != nil {
		t.Fatal(err)
	}
	mgr.Wait()
	if err := mgr.CloseAll(); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Search(ctx, app.SearchArgs{Collection: "my-notes", Query: "refunds"}); err == nil {
		t.Error("searched a closed manager")
	}
	if _, err := s.Describe(ctx, app.OverviewArgs{Collection: "my-notes"}); err == nil {
		t.Error("described a closed manager")
	}
	if _, err := s.AddFolder(ctx, app.AddArgs{Path: dir, Collection: "other"}); err == nil {
		t.Error("added to a closed manager")
	}
}

// A collection made with another embedding model is named as such, on the page
// and in the calls.
func TestOtherEmbeddingModel(t *testing.T) {
	root := t.TempDir()
	first, mgr := quietManager(t, collections.Config{Root: root, Embedder: namedEmbedder{embedding.NewDeterministicEmbedder(384), "model-a"}})
	if _, err := first.AddFolder(context.Background(), app.AddArgs{Path: folder(t, sample)}); err != nil {
		t.Fatal(err)
	}
	mgr.Wait()
	if err := mgr.CloseAll(); err != nil {
		t.Fatal(err)
	}
	s, _ := quietManager(t, collections.Config{Root: root, Embedder: namedEmbedder{embedding.NewDeterministicEmbedder(384), "model-b"}})
	h := s.Handler("7710")
	w := get(h, "/?q=refunds")
	if w.Code != 200 || !strings.Contains(w.Body.String(), "That did not work") {
		t.Errorf("status %d: %s", w.Code, w.Body)
	}
	message(t, post(h, "Search", app.SearchArgs{Collection: "my-notes", Query: "refunds"}), 500)
	message(t, post(h, "Describe", app.OverviewArgs{Collection: "my-notes"}), 500)
}

type namedEmbedder struct {
	*embedding.DeterministicEmbedder
	name string
}

func (e namedEmbedder) Name() string { return e.name }

func TestAbortedRequestStaysAborted(t *testing.T) {
	s := New(Config{})
	h := s.recover(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { panic(http.ErrAbortHandler) }))
	defer func() {
		if v := recover(); v != http.ErrAbortHandler {
			t.Errorf("recovered %v", v)
		}
	}()
	h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest("GET", "/", nil))
}

func TestPageThatCannotBeRendered(t *testing.T) {
	h, _ := newTest(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	r := httptest.NewRequest("GET", "/", nil).WithContext(ctx)
	r.Host = testHost
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != http.StatusInternalServerError {
		t.Errorf("status %d", w.Code)
	}
}

func TestPolicyWithoutAnImportMap(t *testing.T) {
	if p := policy(""); !strings.Contains(p, "script-src 'self';") {
		t.Errorf("%q", p)
	}
}
