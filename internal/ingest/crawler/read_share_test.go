package crawler_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// Reading a file to index it must not stop its owner deleting or renaming it.
// Windows refuses both while a file is open without delete sharing.
func TestReadingDoesNotBlockTheOwner(t *testing.T) {
	dir := t.TempDir()
	path, moved := filepath.Join(dir, "notes.txt"), filepath.Join(dir, "moved.txt")
	content := bytes.Repeat([]byte("some words to read\n"), 200_000)
	write := func(p string) {
		t.Helper()
		if err := os.WriteFile(p, content, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(path)

	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				_, _ = crawler.ExtractText(path) // it is gone now and then
			}
		}
	}()
	defer func() { close(stop); <-done }()

	for i := range 50 {
		if err := os.Rename(path, moved); err != nil {
			t.Fatalf("round %d: renaming a file being read: %v", i, err)
		}
		if err := os.Rename(moved, path); err != nil {
			t.Fatalf("round %d: renaming it back: %v", i, err)
		}
		if err := os.Remove(path); err != nil {
			t.Fatalf("round %d: deleting a file being read: %v", i, err)
		}
		write(path)
	}
}
