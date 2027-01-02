package crawler

// On Windows a folder or file that was just renamed or moved in can be refused
// to readers for a moment: whoever moved it, or a virus scanner, still holds it.
// Its Create event is often handled within that moment and no other follows.

import (
	"context"
	"github.com/shramanb113/ZENITH/internal/ingest/sharedfile"
	"os"
	"time"
)

// busyWait is how long a held path is waited for. A rename lets go within
// milliseconds; the rest is room for a scanner.
const busyWait = time.Second

// openToRead opens path the way it will be read next: files through
// sharedfile, folders as os.ReadDir does.
func openToRead(path string) (*os.File, error) {
	if isDirectory(path) {
		return os.Open(path)
	}
	return sharedfile.Open(path)
}

// awaitUnlocked waits while path cannot be opened because something holds it.
// Any other outcome is left for the read that follows to report.
func awaitUnlocked(ctx context.Context, path string) {
	delay := time.Millisecond
	for end := time.Now().Add(busyWait); ctx.Err() == nil; delay = min(2*delay, 50*time.Millisecond) {
		f, err := openToRead(path)
		if err == nil {
			f.Close()
			return
		}
		if !isBusy(err) || time.Now().After(end) {
			return
		}
		time.Sleep(delay)
	}
}
