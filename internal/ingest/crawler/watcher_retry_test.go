package crawler_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// downIndexer fails every Add the way an unreachable embedding model does.
type downIndexer struct {
	*liveIndexer
	down  atomic.Bool
	tries atomic.Int32
}

func (d *downIndexer) Add(ctx context.Context, id, text string) error {
	if d.down.Load() {
		d.tries.Add(1)
		return fmt.Errorf("add: %w", embedding.ErrRemote)
	}
	return d.liveIndexer.Add(ctx, id, text)
}

func TestWatcher_Live_RetriesAfterTheEmbeddingModelComesBack(t *testing.T) {
	root := t.TempDir()
	old := filepath.Join(root, "old.txt")
	idx := &downIndexer{liveIndexer: newLiveIndexer()}
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	w.SetRetryDelay(50*time.Millisecond, 100*time.Millisecond)
	mkFile(t, old, "first version")
	if err := w.IndexDir(context.Background(), root); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); _ = w.Watch(ctx, root) }()
	defer func() { cancel(); <-done }()
	time.Sleep(200 * time.Millisecond)

	idx.down.Store(true)
	added := filepath.Join(root, "new.txt")
	mkFile(t, added, "written while the model was down")
	mkFile(t, old, "second version")
	waitUntil(t, "the failed adds", func() bool { return idx.tries.Load() >= 3 })
	if got := idx.text(old); got != "first version" {
		t.Errorf("an outage dropped the indexed version: %q", got)
	}

	idx.down.Store(false)
	waitUntil(t, "both files after recovery", func() bool {
		return idx.text(added) == "written while the model was down" && idx.text(old) == "second version"
	})
}

func waitUntil(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(10 * time.Second); !ok(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("never saw " + what)
		}
	}
}

func (l *liveIndexer) text(id string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.docs[id]
}

// A save in place truncates the file before writing it, and the event for the
// truncation can be handled in between.
func TestWatcher_SaveInPlace_DoesNotDropTheDocumentWhileEmpty(t *testing.T) {
	file := filepath.Join(t.TempDir(), "note.txt")
	idx := &downIndexer{liveIndexer: newLiveIndexer()}
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	mkFile(t, file, "first version")
	w.SimulateEvent(context.Background(), fsnotify.Event{Name: file, Op: fsnotify.Create})
	idx.down.Store(true)

	mkFile(t, file, "") // truncated
	written := make(chan error)
	go func() {
		time.Sleep(50 * time.Millisecond)
		written <- os.WriteFile(file, []byte("second version"), 0o644)
	}()
	w.SimulateEvent(context.Background(), fsnotify.Event{Name: file, Op: fsnotify.Write})
	if err := <-written; err != nil {
		t.Fatal(err)
	}
	if got := idx.text(file); got != "first version" {
		t.Errorf("a save in place dropped the indexed version: %q", got)
	}
}
