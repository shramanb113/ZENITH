package crawler_test

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler/winrecurse"
)

// liveIndexer keeps the set of documents an index would hold.
type liveIndexer struct {
	mu   sync.Mutex
	docs map[string]string
}

func newLiveIndexer() *liveIndexer { return &liveIndexer{docs: map[string]string{}} }

func (l *liveIndexer) Add(_ context.Context, id, text string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.docs[id] = text
	return nil
}

func (l *liveIndexer) Remove(_ context.Context, id string) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	delete(l.docs, id)
	return nil
}

func (l *liveIndexer) RemoveByIDPrefix(_ context.Context, prefix string) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	n := 0
	for id := range l.docs {
		if strings.HasPrefix(id, prefix) {
			delete(l.docs, id)
			n++
		}
	}
	return n, nil
}

func (l *liveIndexer) ids() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	out := make([]string, 0, len(l.docs))
	for id := range l.docs {
		out = append(out, id)
	}
	sort.Strings(out)
	return out
}

// waitIDs polls until the index holds exactly want.
func waitIDs(t *testing.T, idx *liveIndexer, want ...string) {
	t.Helper()
	sort.Strings(want)
	deadline := time.Now().Add(10 * time.Second)
	for !slices.Equal(idx.ids(), want) {
		if time.Now().After(deadline) {
			t.Fatalf("index holds %q, want %q", idx.ids(), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func mkFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A folder that is renamed or moved into a watched tree arrives as one Create
// event; the files already inside it must be indexed.
func TestWatcher_CreatedDirectory_IndexesItsFiles(t *testing.T) {
	root := filepath.Join(t.TempDir(), "moved")
	top := filepath.Join(root, "a.txt")
	nested := filepath.Join(root, "sub", "deeper", "b.md")
	skipped := filepath.Join(root, "sub", "skip.txt")
	mkFile(t, top, "alpha")
	mkFile(t, nested, "beta")
	mkFile(t, skipped, "gamma")
	mkFile(t, filepath.Join(root, "sub", "clip.mp4"), "unsupported")

	idx := newLiveIndexer()
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.SetSkipFile(func(p string) bool { return p == skipped })
	var mu sync.Mutex
	var after []string
	w.SetAfterFile(func(p string) {
		mu.Lock()
		defer mu.Unlock()
		after = append(after, p)
	})

	w.SimulateEvent(context.Background(), fsnotify.Event{Name: root, Op: fsnotify.Create})

	want := []string{top, nested}
	sort.Strings(want)
	if got := idx.ids(); !slices.Equal(got, want) {
		t.Fatalf("indexed %q, want %q", got, want)
	}
	sort.Strings(after)
	if !slices.Equal(after, want) {
		t.Fatalf("after-file callback got %q, want %q", after, want)
	}
}

// startWatching runs Watch on root and returns once events are being handled.
func startWatching(t *testing.T, idx *liveIndexer, root string) {
	t.Helper()
	startWatchingWith(t, idx, idx, root)
}

// startWatchingWith watches root into idx, whose documents state records.
func startWatchingWith(t *testing.T, idx crawler.Indexer, state *liveIndexer, root string) {
	t.Helper()
	w, err := crawler.NewWatcher(idx)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Watch(ctx, root) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-done:
		case <-time.After(10 * time.Second):
			t.Error("Watch did not return")
		}
	})

	// Ids are absolute however the root was given.
	sentinel, err := filepath.Abs(filepath.Join(root, "ready.txt"))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	// Write nothing until the watches are in place. On macOS a write made while
	// fsnotify is still listing a folder can report what was already there as
	// new, which would index files these tests expect Watch to leave alone.
	for !w.Watching() {
		if time.Now().After(deadline) {
			t.Fatal("watcher never registered its watches")
		}
		time.Sleep(5 * time.Millisecond)
	}
	for !slices.Contains(state.ids(), sentinel) {
		if time.Now().After(deadline) {
			t.Fatal("watcher never started")
		}
		mkFile(t, sentinel, "ready")
		time.Sleep(50 * time.Millisecond)
	}
	if err := os.Remove(sentinel); err != nil {
		t.Fatal(err)
	}
	waitIDs(t, state)
}

func TestWatcher_Live_MovedInDirectory(t *testing.T) {
	base := t.TempDir()
	root, outside := filepath.Join(base, "root"), filepath.Join(base, "outside")
	mkFile(t, filepath.Join(outside, "a.txt"), "alpha")
	mkFile(t, filepath.Join(outside, "sub", "b.txt"), "beta")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	idx := newLiveIndexer()
	startWatching(t, idx, root)

	in := filepath.Join(root, "in")
	if err := renameFolder(outside, in); err != nil {
		t.Fatal(err)
	}
	a, b := filepath.Join(in, "a.txt"), filepath.Join(in, "sub", "b.txt")
	waitIDs(t, idx, a, b)

	later := filepath.Join(in, "sub", "later.txt")
	mkFile(t, later, "written after the move")
	waitIDs(t, idx, a, b, later)
}

func TestWatcher_Live_RenamedDirectory(t *testing.T) {
	root := t.TempDir()
	old, renamed := filepath.Join(root, "old"), filepath.Join(root, "new")
	mkFile(t, filepath.Join(old, "a.txt"), "alpha")
	mkFile(t, filepath.Join(old, "sub", "deeper", "b.txt"), "beta")
	idx := newLiveIndexer()
	startWatching(t, idx, root)
	// The initial files are not indexed by Watch itself; touch them so that
	// the index holds documents under the old name.
	mkFile(t, filepath.Join(old, "a.txt"), "alpha 2")
	mkFile(t, filepath.Join(old, "sub", "deeper", "b.txt"), "beta 2")
	waitIDs(t, idx, filepath.Join(old, "a.txt"), filepath.Join(old, "sub", "deeper", "b.txt"))

	if err := renameFolder(old, renamed); err != nil {
		t.Fatalf("renaming a watched folder: %v", err)
	}
	a, b := filepath.Join(renamed, "a.txt"), filepath.Join(renamed, "sub", "deeper", "b.txt")
	waitIDs(t, idx, a, b)

	// Edits in the renamed subfolders are reported under the new name.
	later := filepath.Join(renamed, "sub", "deeper", "later.txt")
	mkFile(t, later, "written after the rename")
	waitIDs(t, idx, a, b, later)
	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	waitIDs(t, idx, a, later)
}

// If an fsnotify upgrade renames the switch, subtree watches silently stop
// working. Watching must still see everything, by watching each folder.
func TestWatcher_Live_WithoutSubtreeWatches(t *testing.T) {
	winrecurse.Enable(false)
	defer winrecurse.Enable(true)

	root := t.TempDir()
	nested := filepath.Join(root, "sub", "deeper")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	idx := newLiveIndexer()
	startWatching(t, idx, root)

	a := filepath.Join(nested, "a.txt")
	mkFile(t, a, "alpha")
	waitIDs(t, idx, a)

	// A folder that appears later is watched too.
	b := filepath.Join(root, "new", "inner", "b.txt")
	mkFile(t, b, "beta")
	waitIDs(t, idx, a, b)
	c := filepath.Join(root, "new", "inner", "c.txt")
	mkFile(t, c, "gamma")
	waitIDs(t, idx, a, b, c)
}

// A watch left behind on a moved folder must not stop a new folder of the old
// name from being watched.
func TestWatcher_Live_OldNameReused(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "root")
	old := filepath.Join(root, "dir")
	mkFile(t, filepath.Join(old, "sub", "a.txt"), "alpha")
	idx := newLiveIndexer()
	startWatching(t, idx, root)

	if err := renameFolder(old, filepath.Join(base, "away")); err != nil {
		t.Fatalf("moving a watched folder out: %v", err)
	}
	b := filepath.Join(old, "sub", "b.txt")
	mkFile(t, b, "beta")
	waitIDs(t, idx, b)
	c := filepath.Join(old, "sub", "c.txt")
	mkFile(t, c, "gamma")
	waitIDs(t, idx, b, c)
}

// renameFolder is os.Rename, retried as Explorer would. Windows refuses to
// rename a folder while any file in it is open, whatever the share mode, and the
// watcher may be reading one when the event of an earlier write arrives. A
// watch that kept the folder held would still fail here.
func renameFolder(from, to string) error {
	deadline := time.Now().Add(2 * time.Second)
	for {
		err := os.Rename(from, to)
		if err == nil || time.Now().After(deadline) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}
