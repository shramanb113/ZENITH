package reconcile_test

import (
	"context"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/reconcile"
)

// fakeStore is a Store over a set of ids.
type fakeStore struct{ ids map[string]bool }

func newStore(ids ...string) *fakeStore {
	s := &fakeStore{ids: map[string]bool{}}
	for _, id := range ids {
		s.ids[id] = true
	}
	return s
}
func (s *fakeStore) IDs(prefix string) []string {
	var out []string
	for id := range s.ids {
		if strings.HasPrefix(id, prefix) {
			out = append(out, id)
		}
	}
	sort.Strings(out)
	return out
}
func (s *fakeStore) RemoveBatch(_ context.Context, ids []string) error {
	for _, id := range ids {
		delete(s.ids, id)
	}
	return nil
}
func (s *fakeStore) left() []string { return s.IDs("") }

func existsOf(files ...string) func(string) bool {
	set := map[string]bool{}
	for _, f := range files {
		set[filepath.ToSlash(f)] = true
	}
	return func(p string) bool { return set[filepath.ToSlash(p)] }
}

func TestSweep_RemovesDocumentsOfFilesThatNoLongerExist(t *testing.T) {
	root := filepath.FromSlash("/docs")
	st := newStore(
		"/docs/keep.txt",
		"/docs/gone.txt",
		"/docs/sub/gone2.md",
		"/docs/report.pdf#p1#c0", "/docs/report.pdf#p1#c1", "/docs/report.pdf#p2#c0", // still there
		"/docs/old.pdf#p1#c0", "/docs/old.pdf#p3#img0", // deleted pdf, several chunks
	)
	res, err := reconcile.Sweep(context.Background(), st, root, existsOf("/docs/keep.txt", "/docs/report.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/docs/keep.txt", "/docs/report.pdf#p1#c0", "/docs/report.pdf#p1#c1", "/docs/report.pdf#p2#c0"}
	if !reflect.DeepEqual(st.left(), want) {
		t.Fatalf("left = %v\nwant %v", st.left(), want)
	}
	wantGone := []string{"/docs/gone.txt", "/docs/old.pdf", "/docs/sub/gone2.md"}
	got := append([]string(nil), res.GoneSources...)
	sort.Strings(got)
	if !reflect.DeepEqual(got, wantGone) {
		t.Errorf("gone sources = %v, want %v", got, wantGone)
	}
	if res.RemovedDocs != 4 {
		t.Errorf("removed docs = %d, want 4", res.RemovedDocs)
	}
}

// Documents that do not live under the root belong to someone else: ids that
// are not paths, other directories, and a sibling whose name merely starts
// with the root's name.
func TestSweep_NeverTouchesDocumentsOutsideTheRoot(t *testing.T) {
	st := newStore("api-doc-1", "/other/x.txt", "/docs2/x.txt", "/docs/x.txt")
	_, err := reconcile.Sweep(context.Background(), st, filepath.FromSlash("/docs"), existsOf())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/docs2/x.txt", "/other/x.txt", "api-doc-1"}
	if !reflect.DeepEqual(st.left(), want) {
		t.Fatalf("left = %v, want %v", st.left(), want)
	}
}

// A real file name may contain '#'; the chunk suffix must not be confused
// with it.
func TestSweep_FileNamesContainingHashAreRecognised(t *testing.T) {
	st := newStore("/docs/notes#1.txt", "/docs/c#sharp.pdf#p1#c0", "/docs/c#sharp-gone.pdf#p1#c0")
	_, err := reconcile.Sweep(context.Background(), st, filepath.FromSlash("/docs"), existsOf("/docs/notes#1.txt", "/docs/c#sharp.pdf"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/docs/c#sharp.pdf#p1#c0", "/docs/notes#1.txt"}
	if !reflect.DeepEqual(st.left(), want) {
		t.Fatalf("left = %v, want %v", st.left(), want)
	}
}

func TestSweep_EmptyRootAndNothingToDoAreSafe(t *testing.T) {
	st := newStore("/docs/a.txt")
	if _, err := reconcile.Sweep(context.Background(), st, "", existsOf()); err == nil {
		t.Error("an empty root would sweep everything and must be refused")
	}
	if _, err := reconcile.Sweep(context.Background(), st, filepath.FromSlash("/"), existsOf()); err == nil {
		t.Error("the filesystem root must be refused")
	}
	res, err := reconcile.Sweep(context.Background(), newStore(), filepath.FromSlash("/docs"), existsOf())
	if err != nil || res.RemovedDocs != 0 {
		t.Errorf("empty store: %+v, %v", res, err)
	}
	if len(st.left()) != 1 {
		t.Error("refused sweeps must not remove anything")
	}
}

// Removal is one atomic batch: a failure part way must not leave half a
// file's chunks behind, which the Store contract provides.
func TestSweep_RemovesEachGoneSourceInOneBatch(t *testing.T) {
	var batches [][]string
	st := &recordingStore{fakeStore: *newStore("/docs/a.pdf#p1#c0", "/docs/a.pdf#p1#c1", "/docs/b.txt"), batches: &batches}
	if _, err := reconcile.Sweep(context.Background(), st, filepath.FromSlash("/docs"), existsOf()); err != nil {
		t.Fatal(err)
	}
	if len(batches) != 1 || len(batches[0]) != 3 {
		t.Fatalf("batches = %v, want a single batch of 3", batches)
	}
}

type recordingStore struct {
	fakeStore
	batches *[][]string
}

func (r *recordingStore) RemoveBatch(ctx context.Context, ids []string) error {
	*r.batches = append(*r.batches, append([]string(nil), ids...))
	return r.fakeStore.RemoveBatch(ctx, ids)
}

func TestIndexedSources_ListsEachSourceOnce(t *testing.T) {
	st := newStore("/docs/a.txt", "/docs/r.pdf#p1#c0", "/docs/r.pdf#p2#c0", "/docs/gone.txt", "/elsewhere/x.txt")
	got := reconcile.IndexedSources(st, filepath.FromSlash("/docs"), existsOf("/docs/a.txt", "/docs/r.pdf"))
	want := map[string]bool{"/docs/a.txt": true, "/docs/r.pdf": true}
	if len(got) != len(want) {
		t.Fatalf("got %v, want %v", got, want)
	}
	for k := range want {
		if !got[k] {
			t.Errorf("missing %s in %v", k, got)
		}
	}
}

func TestSweepAll_RemovesVanishedFilesAnywhereButLeavesNonPathIds(t *testing.T) {
	st := newStore("/a/keep.txt", "/b/gone.txt", "/b/gone.pdf#p1#c0", "plain-api-id", "ticket-42")
	res, err := reconcile.SweepAll(context.Background(), st, existsOf("/a/keep.txt"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"/a/keep.txt", "plain-api-id", "ticket-42"}
	if !reflect.DeepEqual(st.left(), want) {
		t.Fatalf("left = %v, want %v", st.left(), want)
	}
	if res.RemovedDocs != 2 || len(res.GoneSources) != 2 {
		t.Fatalf("result = %+v", res)
	}
}

func TestSources_GroupsDocumentsByFileAndFlagsMissingOnes(t *testing.T) {
	st := newStore("/d/a.txt", "/d/r.pdf#p1#c0", "/d/r.pdf#p1#c1", "/d/gone.txt")
	got := reconcile.Sources(st, "", existsOf("/d/a.txt", "/d/r.pdf"))
	want := []reconcile.Source{
		{Path: "/d/a.txt", Docs: 1, Exists: true},
		{Path: "/d/gone.txt", Docs: 1, Exists: false},
		{Path: "/d/r.pdf", Docs: 2, Exists: true},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
}

// A document someone named "/api/v1/users" is not a file that went missing.
func TestSweepAll_LeavesIdsThatAreNotFilePaths(t *testing.T) {
	st := newStore("/api/v1/users", "/docs/gone.txt", "/docs/keep.txt", "plain-id")
	res, err := reconcile.SweepAll(context.Background(), st, existsOf("/docs/keep.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedDocs != 1 || len(res.GoneSources) != 1 || res.GoneSources[0] != "/docs/gone.txt" {
		t.Fatalf("only the vanished file should go, got %+v", res)
	}
	for _, id := range []string{"/api/v1/users", "/docs/keep.txt", "plain-id"} {
		if len(st.IDs(id)) == 0 {
			t.Fatalf("%q must survive a sweep", id)
		}
	}
}
