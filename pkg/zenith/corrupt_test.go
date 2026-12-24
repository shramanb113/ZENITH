package zenith

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// A damaged segment must fail Open and change nothing, even when the WAL has
// records: rebuilding from the WAL alone would drop every checkpointed document.
func TestDamagedSegmentDoesNotEraseIndex(t *testing.T) {
	ctx := context.Background()
	src := t.TempDir()
	db, err := Open(filepath.Join(src, "ckpt.db"), WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	for i := range 3 {
		if err := db.Add(ctx, docText(i), docText(i)); err != nil {
			t.Fatal(err)
		}
		if err := db.ckptNow(); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Add(ctx, "tail", "only in the log"); err != nil {
		t.Fatal(err)
	}
	dir := copyDir(t, src) // as a crash leaves it: the last add only in the WAL
	db.Close()

	segs, _ := filepath.Glob(filepath.Join(dir, "ckpt.db.seg-*"))
	if len(segs) != 3 {
		t.Fatalf("segments: %v", segs)
	}
	b, err := os.ReadFile(segs[1])
	if err != nil {
		t.Fatal(err)
	}
	b[10] ^= 0xff
	if err := os.WriteFile(segs[1], b, 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "ckpt.db")

	if bad, err := Open(path, WithBM25Only()); !errors.Is(err, ErrCorrupt) {
		if err == nil {
			t.Errorf("Open succeeded with %d documents", bad.engine.Count())
			bad.Close()
		} else {
			t.Errorf("Open: %v, want ErrCorrupt", err)
		}
	}
	for _, s := range segs {
		if _, err := os.Stat(s); err != nil {
			t.Fatalf("segment gone after a failed open: %v", err)
		}
	}

	rec, err := Open(path, WithBM25Only(), WithRecoverFromLog())
	if err != nil {
		t.Fatalf("recovery: %v", err)
	}
	if n := rec.engine.Count(); n != 1 {
		t.Errorf("recovered %d documents, want the 1 in the log", n)
	}
	if err := rec.Close(); err != nil {
		t.Fatal(err)
	}
	kept, _ := filepath.Glob(filepath.Join(dir, "ckpt.db.corrupt-*", "*"))
	if len(kept) < 4 {
		t.Fatalf("old files not kept: %v", kept)
	}
}
