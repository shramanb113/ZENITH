package crawler_test

import (
	"context"
	"errors"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

func TestIndexDirStopsWhenCancelled(t *testing.T) {
	dir := t.TempDir()
	writeTempFileAt(t, dir, "a.txt", "hello")
	idx := &recordingIndexer{}
	w, _ := crawler.NewWatcher(idx)
	defer w.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := w.IndexDir(ctx, dir); !errors.Is(err, context.Canceled) || len(idx.added) != 0 {
		t.Errorf("err=%v added=%v, want context.Canceled and nothing", err, idx.added)
	}
}
