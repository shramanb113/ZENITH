package crawler_test

import (
	"context"
	"path/filepath"
	"runtime"
	"slices"
	"testing"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// On macOS a name renamed away and taken again at once can produce only the
// rename: fsnotify reads the parent while it still knows the name, and never
// announces the new entry. The rename itself must pick it up.
func TestWatcher_RenameOfAReplacedPathIndexesTheNewOne(t *testing.T) {
	root := t.TempDir()
	dirFile := filepath.Join(root, "dir", "sub", "b.txt")
	file := filepath.Join(root, "note.txt")
	mkFile(t, dirFile, "beta")
	mkFile(t, file, "rewritten")

	idx := newLiveIndexer()
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, name := range []string{filepath.Join(root, "dir"), file} {
		w.SimulateEvent(context.Background(), fsnotify.Event{Name: name, Op: fsnotify.Rename})
	}
	if got, want := idx.ids(), []string{dirFile, file}; !slices.Equal(got, want) {
		t.Errorf("index holds %q, want %q", got, want)
	}
}

// A case-only rename leaves the old spelling openable where names ignore case;
// it must not be indexed a second time.
func TestWatcher_RenameToAnotherCaseDoesNotIndexTheOldName(t *testing.T) {
	if runtime.GOOS == "linux" {
		t.Skip("names are case sensitive")
	}
	root := t.TempDir()
	mkFile(t, filepath.Join(root, "note.txt"), "alpha")
	idx := newLiveIndexer()
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SimulateEvent(context.Background(), fsnotify.Event{Name: filepath.Join(root, "Note.txt"), Op: fsnotify.Rename})
	if got := idx.ids(); len(got) != 0 {
		t.Errorf("indexed %q", got)
	}
}
