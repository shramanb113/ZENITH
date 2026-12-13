package index

import (
	"bytes"
	"log/slog"
	"strings"
	"testing"
)

// A condition that holds for every document (no embedding model) must be
// reported once, not once per document or per search.
func TestWarnOnce_ReportsAConditionOnlyTheFirstTime(t *testing.T) {
	var buf bytes.Buffer
	prev := slog.Default()
	defer slog.SetDefault(prev)
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelWarn})))
	resetWarnOnce()

	for i := 0; i < 50; i++ {
		warnOnce("no-embedder", "embedding unavailable", "error", "x")
	}
	warnOnce("other", "a different condition")
	if n := strings.Count(buf.String(), "embedding unavailable"); n != 1 {
		t.Fatalf("logged %d times, want 1:\n%s", n, buf.String())
	}
	if !strings.Contains(buf.String(), "a different condition") {
		t.Fatal("a different key must still be reported")
	}
}
