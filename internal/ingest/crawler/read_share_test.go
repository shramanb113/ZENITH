package crawler_test

import (
	"bytes"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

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
	if got, err := crawler.ExtractText(path); err != nil || len(got) < len(content)/2 {
		t.Fatalf("reading the file: %d bytes, %v", len(got), err)
	}

	var reads atomic.Int64
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-stop:
				return
			default:
				// It is gone now and then.
				if _, err := crawler.ExtractText(path); err == nil {
					reads.Add(1)
				}
			}
		}
	}()
	defer func() { close(stop); <-done }()

	// overlapped counts the renames done while the reader had the file open.
	overlapped := 0
	for i := range 50 {
		waitUntilOpen(path)
		if err := os.Rename(path, moved); err != nil {
			t.Fatalf("round %d: renaming a file being read: %v", i, err)
		}
		if isOpen(moved) {
			overlapped++
		}
		if err := os.Rename(moved, path); err != nil {
			t.Fatalf("round %d: renaming it back: %v", i, err)
		}
		waitUntilOpen(path)
		if err := os.Remove(path); err != nil {
			t.Fatalf("round %d: deleting a file being read: %v", i, err)
		}
		write(path)
	}
	if overlapped == 0 {
		t.Error("the file was never renamed while the reader had it open")
	}
	// The file now stays put. On a loaded machine the rounds above can be over
	// before the reader finishes its first read, so give it time to.
	for deadline := time.Now().Add(30 * time.Second); reads.Load() == 0 && time.Now().Before(deadline); {
		time.Sleep(10 * time.Millisecond)
	}
	if reads.Load() == 0 {
		t.Error("no read succeeded after the moves and deletes")
	}
}
