package crawler

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

type panickingIndexer struct{}

func (panickingIndexer) Add(context.Context, string, string) error { panic("indexer") }
func (panickingIndexer) Remove(context.Context, string) error      { return nil }

// Files are indexed on a pool of goroutines.
func TestAPanickingIndexerFailsTheFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("the ledger"), 0o600); err != nil {
		t.Fatal(err)
	}
	w, err := NewWatcher(panickingIndexer{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	if err := w.IndexDir(context.Background(), dir); err == nil {
		t.Fatal("want an error")
	}
}
