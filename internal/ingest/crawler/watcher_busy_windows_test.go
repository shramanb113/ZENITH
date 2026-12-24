package crawler_test

import (
	"context"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/fsnotify/fsnotify"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"golang.org/x/sys/windows"
)

// holdForRename opens path as a rename does, with DELETE access, for d. Go
// opens files without FILE_SHARE_DELETE, so reading path fails meanwhile.
func holdForRename(t *testing.T, path string, d time.Duration) {
	t.Helper()
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(p, windows.DELETE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE,
		nil, windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		t.Fatal(err)
	}
	released := make(chan struct{})
	time.AfterFunc(d, func() {
		defer close(released)
		_ = windows.CloseHandle(h)
	})
	t.Cleanup(func() { <-released })
}

// A moved-in folder or file is announced while whoever moved it (or a virus
// scanner) may still hold it. No second event follows, so it has to be waited for.
func TestWatcher_CreatedWhileStillHeld(t *testing.T) {
	for _, held := range []string{"in", "in/sub", "in/sub/a.txt", "note.txt"} {
		t.Run(held, func(t *testing.T) {
			root := t.TempDir()
			file := filepath.Join(root, "in", "sub", "a.txt")
			event := filepath.Join(root, "in")
			if held == "note.txt" {
				file = filepath.Join(root, held)
				event = file
			}
			mkFile(t, file, "alpha")

			idx := newLiveIndexer()
			w, err := crawler.NewWatcher(idx)
			if err != nil {
				t.Fatal(err)
			}
			defer w.Close()
			holdForRename(t, filepath.Join(root, filepath.FromSlash(held)), 200*time.Millisecond)
			w.SimulateEvent(context.Background(), fsnotify.Event{Name: event, Op: fsnotify.Create})

			if got, want := idx.ids(), []string{file}; !slices.Equal(got, want) {
				t.Errorf("index holds %q, want %q", got, want)
			}
		})
	}
}
