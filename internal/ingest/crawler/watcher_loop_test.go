package crawler_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler/winrecurse"
)

// gatedIndexer holds up the event loop inside one Add until released.
type gatedIndexer struct {
	*liveIndexer
	entered, release chan struct{}
	once             sync.Once
}

func (g *gatedIndexer) Add(ctx context.Context, id, text string) error {
	if strings.HasSuffix(id, "gate.txt") {
		g.once.Do(func() {
			close(g.entered)
			<-g.release
		})
	}
	return g.liveIndexer.Add(ctx, id, text)
}

// Removing a watch from the event loop waits for fsnotify's reader, which waits
// for the loop to take its events once more than 50 are pending.
func TestWatcher_Live_RenameWhileManyEventsArePending(t *testing.T) {
	winrecurse.Enable(false) // one watch per folder, so renaming one removes a watch
	defer winrecurse.Enable(true)

	base := t.TempDir()
	root := filepath.Join(base, "root")
	moved := filepath.Join(root, "moved")
	if err := os.MkdirAll(moved, 0o755); err != nil {
		t.Fatal(err)
	}
	idx := &gatedIndexer{liveIndexer: newLiveIndexer(), entered: make(chan struct{}), release: make(chan struct{})}
	startWatchingWith(t, idx, idx.liveIndexer, root)

	mkFile(t, filepath.Join(root, "gate.txt"), "gate")
	select {
	case <-idx.entered:
	case <-time.After(10 * time.Second):
		t.Fatal("the gate file was never indexed")
	}
	if err := renameFolder(moved, filepath.Join(base, "away")); err != nil {
		t.Fatal(err)
	}
	want := []string{filepath.Join(root, "gate.txt")}
	for i := range 200 {
		p := filepath.Join(root, fmt.Sprintf("f%03d.txt", i))
		mkFile(t, p, "pending")
		want = append(want, p)
	}
	close(idx.release)
	waitIDs(t, idx.liveIndexer, want...)
}
