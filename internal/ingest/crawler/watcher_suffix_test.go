package crawler_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// "chart.js" and "notes.md" can be folders. The event for a removed or renamed
// one cannot say so, and their contents must still be dropped.
func TestWatcher_RenamedFolderNamedLikeAFile_DropsItsContents(t *testing.T) {
	for _, name := range []string{"chart.js", "notes.md"} {
		for _, chunked := range []bool{false, true} {
			root := t.TempDir()
			folder := filepath.Join(root, name)
			inside := filepath.Join(folder, "a.txt")
			neighbour := filepath.Join(root, name+".bak.txt")
			idx := newLiveIndexer()
			_ = idx.Add(context.Background(), inside, "inside")
			_ = idx.Add(context.Background(), neighbour, "neighbour")
			w, err := crawler.NewWatcher(idx)
			if err != nil {
				t.Fatal(err)
			}
			if chunked {
				w.RegisterFileIndexer(filepath.Ext(name), &fakeChunkIndexer{})
			}

			w.SimulateEvent(context.Background(), fsnotify.Event{Name: folder, Op: fsnotify.Rename})

			if got := idx.ids(); len(got) != 1 || got[0] != neighbour {
				t.Errorf("%s (chunked=%v): index holds %q, want only %q", name, chunked, got, neighbour)
			}
			w.Close()
		}
	}
}

// Without telling the hash cache, a file that is removed and comes back with
// the same content would be skipped as unchanged.
func TestWatcher_ReportsWhatItRemoves(t *testing.T) {
	root := t.TempDir()
	w, err := crawler.NewWatcher(&addRejectingIndexer{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	var removed []string
	w.SetAfterRemove(func(p string) { removed = append(removed, p) })
	w.SetOnFileError(func(string, error) {})

	file, folder := filepath.Join(root, "a.txt"), filepath.Join(root, "dir")
	w.SimulateEvent(context.Background(), fsnotify.Event{Name: file, Op: fsnotify.Remove})
	w.SimulateEvent(context.Background(), fsnotify.Event{Name: folder, Op: fsnotify.Rename})
	emptied := filepath.Join(root, "empty.txt")
	if err := os.WriteFile(emptied, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	w.SimulateEvent(context.Background(), fsnotify.Event{Name: emptied, Op: fsnotify.Write})

	want := []string{file, folder, emptied}
	if len(removed) != len(want) || removed[0] != want[0] || removed[1] != want[1] || removed[2] != want[2] {
		t.Fatalf("reported %q, want %q", removed, want)
	}
}
