package crawler

// A renamed, moved-in or freshly unpacked folder is read in one walk, after
// which the events already queued for its subfolders and files arrive. What the
// walk indexed is remembered so that those events do not index it all again.

import (
	"context"
	"crypto/sha256"
	"github.com/shramanb113/ZENITH/internal/ingest/sharedfile"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"time"
)

// emptySettle is how long a file that reads empty is given to fill.
const emptySettle = 250 * time.Millisecond

// awaitContent waits briefly while path is empty. A save in place truncates a
// file before writing it, and taking that moment for an emptied file would drop
// its document, for as long as the embedding model is down if it is.
func awaitContent(ctx context.Context, path string) {
	for end := time.Now().Add(emptySettle); time.Now().Before(end) && ctx.Err() == nil; time.Sleep(10 * time.Millisecond) {
		if st, err := os.Stat(path); err != nil || st.IsDir() || st.Size() > 0 {
			return
		}
	}
}

func hashFile(path string) (sum [sha256.Size]byte, ok bool) {
	f, err := sharedfile.Open(path)
	if err != nil {
		return sum, false
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return sum, false
	}
	return [sha256.Size]byte(h.Sum(nil)), true
}

// walkedAlready reports whether an earlier walk of a parent listed dir while
// dir was watched, so that everything written to it since has its own event.
func (w *Watcher) walkedAlready(dir string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, ok := w.walked[filepath.Clean(dir)]
	return ok
}

func (w *Watcher) noteWalked(dir string) {
	if !w.covered(dir) {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.walked[dir] = struct{}{}
}

// indexChanged handles an event for one file: it indexes the file unless a walk
// already indexed this very content.
func (w *Watcher) indexChanged(ctx context.Context, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	awaitContent(ctx, abs)
	w.mu.Lock()
	was, walked := w.seen[abs]
	w.mu.Unlock()
	if walked {
		if now, ok := hashFile(abs); ok && now == was {
			return nil
		}
		w.mu.Lock()
		delete(w.seen, abs)
		w.mu.Unlock()
	}
	_, err = w.indexFile(ctx, abs)
	return err
}

// indexWalked indexes a file found by walking a new folder and remembers what
// was indexed. The hash is taken first, so a change made meanwhile still counts.
func (w *Watcher) indexWalked(ctx context.Context, path string) error {
	abs, err := filepath.Abs(path)
	if err != nil {
		abs = path
	}
	awaitUnlocked(ctx, abs)
	sum, hashed := hashFile(abs)
	indexed, err := w.indexFile(ctx, abs)
	if indexed && hashed {
		w.mu.Lock()
		w.seen[abs] = sum
		w.mu.Unlock()
	}
	return err
}

// removed forgets what was remembered at and under path, and tells the caller.
func (w *Watcher) removed(path string) {
	w.mu.Lock()
	for p := range w.seen {
		if within(p, path) {
			delete(w.seen, p)
		}
	}
	for p := range w.failedRemote {
		if within(p, path) && !pathExists(p) {
			delete(w.failedRemote, p)
		}
	}
	for p := range w.walked {
		if within(p, path) {
			delete(w.walked, p)
		}
	}
	w.mu.Unlock()
	if w.afterRemove != nil {
		w.afterRemove(path)
	}
}

// resync reads the watched roots again after events were lost: what appeared is
// indexed, what disappeared is dropped, and new folders are watched.
func (w *Watcher) resync(ctx context.Context) {
	w.mu.Lock()
	clear(w.seen)
	clear(w.walked)
	roots := w.roots
	w.mu.Unlock()
	for _, root := range roots {
		if _, err := os.Stat(root); err != nil {
			slog.Warn("crawler: cannot read a watched folder again", "dir", root, "error", err)
			continue
		}
		w.forgetDirs(root)
		if err := w.watchTree(root); err != nil {
			slog.Warn("crawler: watching a folder again failed", "dir", root, "error", err)
		}
		if err := w.IndexDir(ctx, root); err != nil {
			slog.Warn("crawler: indexing a folder again failed", "dir", root, "error", err)
		}
		s, ok := w.indexer.(Sweeper)
		if !ok {
			continue
		}
		gone, err := s.Sweep(ctx, root)
		if err != nil {
			slog.Warn("crawler: dropping documents of vanished files failed", "dir", root, "error", err)
		}
		for _, p := range gone {
			w.removed(p)
		}
	}
}
