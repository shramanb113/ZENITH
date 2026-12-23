package crawler

import (
	"context"
	"errors"
	"log/slog"

	"github.com/fsnotify/fsnotify"
)

// notice is one thing fsnotify had to say: an event or an error.
type notice struct {
	event fsnotify.Event
	err   error
}

// pump takes fsnotify's events and errors as they come and queues them without
// limit. fsnotify's reader blocks while nobody takes them (it buffers 50 on
// Windows), and a blocked reader cannot serve Add or Remove: calling either
// from the loop that handles events would deadlock. Draining also keeps the
// kernel's buffer from overflowing while a large file is being indexed.
func (w *Watcher) pump() <-chan notice {
	out := make(chan notice)
	go func() {
		defer close(out)
		var queue []notice
		for {
			var send chan<- notice // nil, so never ready, while the queue is empty
			var next notice
			if len(queue) > 0 {
				send, next = out, queue[0]
			}
			select {
			case event, ok := <-w.watcher.Events:
				if !ok {
					return
				}
				queue = append(queue, notice{event: event})
			case err, ok := <-w.watcher.Errors:
				if !ok {
					return
				}
				queue = append(queue, notice{err: err})
			case send <- next:
				queue = queue[1:]
			}
		}
	}()
	return out
}

func (w *Watcher) handleError(ctx context.Context, err error) {
	if errors.Is(err, fsnotify.ErrEventOverflow) {
		slog.Warn("crawler: file events were lost; reading the watched folders again")
		w.resync(ctx)
		return
	}
	slog.Warn("crawler: fsnotify error", "error", err)
}
