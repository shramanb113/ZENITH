package index

import (
	"log/slog"
	"sync"
)

var warned sync.Map

// warnOnce logs msg at Warn the first time key is seen and at Debug after
// that. It is for conditions that hold for every document or every query (no
// embedding model), where a line each time buries the one that matters.
func warnOnce(key, msg string, args ...any) {
	if _, seen := warned.LoadOrStore(key, struct{}{}); seen {
		slog.Debug(msg, args...)
		return
	}
	slog.Warn(msg, args...)
}

func resetWarnOnce() {
	warned.Range(func(k, _ any) bool { warned.Delete(k); return true })
}
