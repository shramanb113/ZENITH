package collections

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestManager_WarnsAboutOldLayoutOnOpen(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, nil)))
	defer slog.SetDefault(old)

	m, _ := newTestManager(t, func(c *Config) { c.Embedder = windowed{} })
	if _, _, err := m.Create("c1", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	err := m.With(ctx, "c1", func(db *zenith.DB) error {
		return db.AddWithAttrs(ctx, "f#c0", "an old passage", zenith.Attrs{"source": "f"})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := m.CloseAll(); err != nil {
		t.Fatal(err)
	}

	m2, err := New(m.cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer m2.CloseAll()
	logs.Reset()
	for range 2 {
		if err := m2.With(ctx, "c1", func(*zenith.DB) error { return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(logs.String(), "older layout"); n != 1 {
		t.Fatalf("want one layout warning when the collection opens, got %d in:\n%s", n, logs.String())
	}
}
