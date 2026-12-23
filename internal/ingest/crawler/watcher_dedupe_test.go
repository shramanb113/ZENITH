package crawler_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// countingLive also counts how often each document is added.
type countingLive struct {
	*liveIndexer
	mu   sync.Mutex
	adds map[string]int
}

func newCountingLive() *countingLive {
	return &countingLive{liveIndexer: newLiveIndexer(), adds: map[string]int{}}
}

func (c *countingLive) Add(ctx context.Context, id, text string) error {
	c.mu.Lock()
	c.adds[id]++
	c.mu.Unlock()
	return c.liveIndexer.Add(ctx, id, text)
}

func (c *countingLive) count(id string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.adds[id]
}

// git clone or unzip sends a Create for every folder and file, in order, after
// the first folder's walk may already have indexed all of them.
func TestWatcher_DirectoryBurst_IndexesEachFileOnce(t *testing.T) {
	top := filepath.Join(t.TempDir(), "clone")
	mid := filepath.Join(top, "a")
	deep := filepath.Join(mid, "b")
	files := []string{filepath.Join(top, "1.txt"), filepath.Join(mid, "2.txt"), filepath.Join(deep, "3.txt")}
	for _, f := range files {
		mkFile(t, f, "content of "+filepath.Base(f))
	}

	idx := newCountingLive()
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	send := func(path string, op fsnotify.Op) {
		w.SimulateEvent(context.Background(), fsnotify.Event{Name: path, Op: op})
	}
	for _, d := range []string{top, mid, deep} {
		send(d, fsnotify.Create)
	}
	for _, f := range files {
		send(f, fsnotify.Create)
		send(f, fsnotify.Write)
	}
	for _, f := range files {
		if n := idx.count(f); n != 1 {
			t.Errorf("%s indexed %d times, want 1", filepath.Base(f), n)
		}
	}

	// A later change is still picked up.
	mkFile(t, files[2], "changed")
	send(files[2], fsnotify.Write)
	if n := idx.count(files[2]); n != 2 {
		t.Errorf("a changed file was indexed %d times, want 2", n)
	}

	// A folder removed and put back, unchanged, is indexed again.
	send(mid, fsnotify.Remove)
	send(mid, fsnotify.Create)
	want := slices.Clone(files)
	slices.Sort(want)
	if got := idx.ids(); !slices.Equal(got, want) {
		t.Fatalf("after remove and create: %q, want %q", got, want)
	}
}

// When fsnotify loses events the watched folders are read again, and documents
// of files that went away unnoticed are dropped.
func TestWatcher_EventOverflow_ReindexesAndSweeps(t *testing.T) {
	root := t.TempDir()
	idx := &sweepingIndexer{liveIndexer: newLiveIndexer()}
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel() // register root and return
	if err := w.Watch(ctx, root); err != nil {
		t.Fatal(err)
	}

	missed := filepath.Join(root, "sub", "missed.txt")
	mkFile(t, missed, "no event arrived for this")
	stale := filepath.Join(root, "stale.txt")
	_ = idx.Add(ctx, stale, "its removal was not reported")
	var removed []string
	w.SetAfterRemove(func(p string) { removed = append(removed, p) })

	w.SimulateError(context.Background(), fsnotify.ErrEventOverflow)

	if got := idx.ids(); !slices.Equal(got, []string{missed}) {
		t.Fatalf("after overflow the index holds %q, want %q", got, missed)
	}
	if !slices.Equal(removed, []string{stale}) {
		t.Fatalf("reported as removed: %q, want %q", removed, stale)
	}
}

// sweepingIndexer implements crawler.Sweeper over its own documents.
type sweepingIndexer struct{ *liveIndexer }

func (s *sweepingIndexer) Sweep(ctx context.Context, _ string) ([]string, error) {
	var gone []string
	for _, id := range s.ids() {
		if _, err := os.Stat(id); err != nil {
			gone = append(gone, id)
			_ = s.Remove(ctx, id)
		}
	}
	return gone, nil
}
