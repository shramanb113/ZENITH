package zenith

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestStaleLayout_DetectsOldPassages(t *testing.T) {
	db := openTokens(t, ":memory:")
	defer db.Close()
	ctx := context.Background()

	if err := db.AddWithAttrs(ctx, "f#c0", "an old passage of a file", Attrs{"source": "f"}); err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(ctx, "scan.png#c0", "words read from an image", Attrs{"source": "scan.png", "_source": "ocr"}); err != nil {
		t.Fatal(err)
	}
	if err := db.Add(ctx, "note#c1", "a caller's own id, not a file"); err != nil {
		t.Fatal(err)
	}
	if err := db.Add(ctx, "long", longText("w", 100)); err != nil {
		t.Fatal(err)
	}
	stale, checked := db.StaleLayout(100)
	if stale != 1 || checked != 4 {
		t.Fatalf("StaleLayout = %d of %d, want only f#c0 of 4 documents", stale, checked)
	}
	if _, checked := db.StaleLayout(2); checked > 2 {
		t.Fatalf("checked %d documents with a sample of 2", checked)
	}
}

func TestStaleLayout_DetectsLongWholeDocuments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "old.db")
	db := openTokens(t, path, WithChunking(ChunkOptions{Disabled: true}))
	if err := db.Add(context.Background(), "long", longText("w", 100)); err != nil {
		t.Fatal(err)
	}
	if stale, _ := db.StaleLayout(100); stale != 0 {
		t.Fatalf("with chunking off a whole long document is current, got %d stale", stale)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	db = openTokens(t, path)
	defer db.Close()
	if stale, checked := db.StaleLayout(100); stale != 1 || checked != 1 {
		t.Fatalf("StaleLayout = %d of %d, want 1 of 1", stale, checked)
	}
}

func TestStaleLayout_CleanAfterReAdd(t *testing.T) {
	db := openTokens(t, ":memory:")
	defer db.Close()
	ctx := context.Background()
	if err := db.AddWithAttrs(ctx, "f#c0", "an old passage", Attrs{"source": "f"}); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(p, []byte(longText("w", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddFile(ctx, p, FileID("f")); err != nil {
		t.Fatal(err)
	}
	if stale, checked := db.StaleLayout(100); stale != 0 || checked < 2 {
		t.Fatalf("StaleLayout = %d of %d after re-adding, want none stale", stale, checked)
	}
}
