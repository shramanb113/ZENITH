package zenith

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/reconcile"
)

// proj/dist indexed on purpose survives indexing proj, by AddDir and by a sweep.
func TestParentIndexKeepsAFolderIndexedOnPurpose(t *testing.T) {
	root := t.TempDir()
	dist := filepath.Join(root, "dist")
	for _, p := range []string{filepath.Join(root, "a.md"), filepath.Join(dist, "b.md")} {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("zebra"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for _, dir := range []string{dist, root, root} {
		if _, err := db.AddDir(ctx, dir); err != nil {
			t.Fatal(err)
		}
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	if _, err := reconcile.Sweep(ctx, db, root, exists); err != nil {
		t.Fatal(err)
	}
	if got := len(db.IDs(dist)); got == 0 {
		t.Fatal("the folder indexed on purpose was dropped")
	}
	// Deleted files still go.
	if err := os.Remove(filepath.Join(dist, "b.md")); err != nil {
		t.Fatal(err)
	}
	if _, err := db.AddDir(ctx, root); err != nil {
		t.Fatal(err)
	}
	if got := db.IDs(dist); len(got) != 0 {
		t.Fatalf("vanished file kept: %v", got)
	}
}
