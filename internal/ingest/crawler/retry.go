package crawler

// A file whose embedding model did not answer has no other event coming, so
// without a retry it would stay out of the index until it next changes.

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"slices"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

const (
	defaultRetryMin = 5 * time.Second
	defaultRetryMax = 5 * time.Minute
)

// SetRetryDelay changes how soon, and at most how far apart, files are retried
// after the embedding model failed to answer.
func (w *Watcher) SetRetryDelay(first, longest time.Duration) {
	w.retryMin, w.retryMax = first, longest
}

func pathExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

// noteResult remembers path for a retry if err says the model did not answer,
// and forgets it otherwise.
func (w *Watcher) noteResult(path string, err error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if errors.Is(err, embedding.ErrRemote) {
		w.failedRemote[path] = struct{}{}
	} else {
		delete(w.failedRemote, path)
	}
}

func (w *Watcher) anyFailed() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.failedRemote) > 0
}

// retryFailed indexes the remembered files again and reports whether any got
// through. One that still fails goes to the back of a later round; if nothing
// gets through, the round stops early rather than hammer a server that is down.
func (w *Watcher) retryFailed(ctx context.Context) (progress bool) {
	w.mu.Lock()
	paths := make([]string, 0, len(w.failedRemote))
	for p := range w.failedRemote {
		paths = append(paths, p)
	}
	w.mu.Unlock()
	slices.Sort(paths)

	failures := 0
	for _, p := range paths {
		if ctx.Err() != nil {
			return progress
		}
		if !pathExists(p) {
			w.noteResult(p, nil)
			continue
		}
		indexed, err := w.indexFile(ctx, p)
		if indexed {
			progress = true
			continue
		}
		if err != nil {
			slog.Warn("crawler: retry failed", "path", p, "error", err)
		}
		if failures++; !progress && failures >= 3 {
			break
		}
	}
	return progress
}
