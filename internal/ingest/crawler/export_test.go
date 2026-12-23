package crawler

import (
	"context"

	"github.com/fsnotify/fsnotify"
)

// SimulateError injects an fsnotify error.
func (w *Watcher) SimulateError(ctx context.Context, err error) { w.handleError(ctx, err) }

// SimulateEvent injects a synthetic fsnotify event for testing, from the
// external crawler_test package.
func (w *Watcher) SimulateEvent(ctx context.Context, event fsnotify.Event) {
	w.handleEvent(ctx, event)
}
