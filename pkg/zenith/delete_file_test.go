package zenith

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// Delete (and RemoveBatch) of a file added with AddFile removes its passages.
func TestDeleteRemovesAFilesPassages(t *testing.T) {
	ctx := context.Background()
	for name, del := range map[string]func(*DB, string) error{
		"Delete":      func(db *DB, id string) error { return db.Delete(ctx, id) },
		"RemoveBatch": func(db *DB, id string) error { return db.RemoveBatch(ctx, []string{id}) },
	} {
		db, err := Open(":memory:", WithBM25Only())
		if err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(t.TempDir(), "notes.md")
		if err := os.WriteFile(file, []byte("# Title\n\nzebra crossing rules\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if n, err := db.AddFile(ctx, file); err != nil || n == 0 {
			t.Fatalf("AddFile: %d %v", n, err)
		}
		if err := db.Add(ctx, "mine#c0", "a zebra of my own"); err != nil {
			t.Fatal(err)
		}
		if err := del(db, file); err != nil {
			t.Fatal(err)
		}
		res, err := db.Search(ctx, "zebra")
		if err != nil || len(res) != 1 || res[0].ID != "mine#c0" {
			t.Errorf("%s: left %+v, %v", name, res, err)
		}
		db.Close()
	}
}
