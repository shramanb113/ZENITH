package zenith

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The path is not a pattern: an index under "proj[1]" must find its archives.
func TestArchivesFoundUnderBracketPath(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "proj[1]")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Join(src, "ckpt.db"), WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := range 3 {
		if err := db.Add(ctx, docText(i), docText(i)); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "copy[2]")
	ckptTestHook = func(stage string) {
		if stage == "after-rotate" {
			if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
				t.Log(err) // the lock file is held; everything else is what matters
			}
			os.Remove(filepath.Join(dir, "ckpt.db.lock"))
		}
	}
	defer func() { ckptTestHook = nil }()
	if err := db.ckptNow(); err != nil {
		t.Fatal(err)
	}
	after, err := Open(filepath.Join(dir, "ckpt.db"), WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	if n := after.engine.Count(); n != 3 {
		t.Fatalf("%d documents, want 3", n)
	}
}
