package crawler_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

func hiddenTree(t *testing.T) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), ".notes") // the folder asked for is read, whatever its name
	for _, f := range []string{"ok.md", ".secrets.txt", ".ssh/notes.txt", "node_modules/x.md", "a/vendor/y.md", "a/b.md"} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		writeTempFileAt(t, filepath.Dir(p), filepath.Base(p), "some words")
	}
	return root
}

func rel(t *testing.T, root string, ids []string) []string {
	t.Helper()
	var out []string
	for _, id := range ids {
		r, err := filepath.Rel(root, id)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, filepath.ToSlash(r))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func TestWatcher_IndexDir_SkipsHiddenAndDependencyFolders(t *testing.T) {
	root := hiddenTree(t)
	idx := &recordingIndexer{}
	w, _ := crawler.NewWatcher(idx)
	defer w.Close()
	if err := w.IndexDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	if got, want := rel(t, root, idx.added), []string{"a/b.md", "ok.md"}; !slices.Equal(got, want) {
		t.Errorf("indexed %v, want %v", got, want)
	}
}

func TestWatcher_EventsInHiddenFoldersAreIgnored(t *testing.T) {
	root := hiddenTree(t)
	idx := &recordingIndexer{}
	w, _ := crawler.NewWatcher(idx)
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Watch(ctx, root) }()
	defer func() { cancel(); <-done }()
	for !w.Watching() {
		time.Sleep(5 * time.Millisecond)
	}
	for _, f := range []string{".secrets.txt", ".ssh/notes.txt", "node_modules/x.md", "node_modules"} {
		w.SimulateEvent(ctx, fsnotify.Event{Name: filepath.Join(root, f), Op: fsnotify.Create})
		w.SimulateEvent(ctx, fsnotify.Event{Name: filepath.Join(root, f), Op: fsnotify.Write})
	}
	if len(idx.added) != 0 {
		t.Errorf("indexed %v from skipped places", rel(t, root, idx.added))
	}
}
