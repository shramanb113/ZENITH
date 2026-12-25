package reconcile

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

type memStore []string

func (m *memStore) IDs(string) []string { return slices.Clone(*m) }
func (m *memStore) RemoveBatch(_ context.Context, ids []string) error {
	*m = slices.DeleteFunc(*m, func(id string) bool { return slices.Contains(ids, id) })
	return nil
}

// Files an earlier run indexed and a run today would leave out must go.
func TestSweepRemovesFilesNowLeftOut(t *testing.T) {
	root := t.TempDir()
	var st memStore
	for _, name := range []string{"keep.md", ".env", ".git/config", "dist/out.js", "debug.log"} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		st = append(st, p)
	}
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte("*.log\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	exists := func(p string) bool { _, err := os.Stat(p); return err == nil }
	res, err := Sweep(context.Background(), &st, root, exists)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{filepath.Join(root, "keep.md")}; !slices.Equal(st, want) || res.RemovedDocs != 4 {
		t.Fatalf("left %v, removed %d", st, res.RemovedDocs)
	}
}
