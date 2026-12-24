package crawler

import (
	"context"

	"github.com/fsnotify/fsnotify"
)

// Watching reports whether Watch has registered all its watches.
func (w *Watcher) Watching() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.roots) > 0
}

// SimulateError injects an fsnotify error.
func (w *Watcher) SimulateError(ctx context.Context, err error) { w.handleError(ctx, err) }

// SimulateEvent injects a synthetic fsnotify event for testing, from the
// external crawler_test package.
func (w *Watcher) SimulateEvent(ctx context.Context, event fsnotify.Event) {
	w.handleEvent(ctx, event)
}
