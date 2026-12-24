package zenith

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Indexing a folder again removes the copy of a file that was stored under
// another spelling of its path, and keeps what was added on purpose.
func TestAddDirRemovesSecondSpelling(t *testing.T) {
	if runtime.GOOS != "windows" && runtime.GOOS != "darwin" {
		t.Skip("names are case-sensitive here")
	}
	root := filepath.Join(t.TempDir(), "Notes")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "a.txt")
	if err := os.WriteFile(file, []byte("alpha beta"), 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	old := filepath.Join(filepath.Dir(root), "notes", "a.txt")
	if _, err := db.AddFile(ctx, old); err != nil {
		t.Fatal(err)
	}
	mine := strings.ToUpper(file)
	if err := db.Add(ctx, mine, "my own remark"); err != nil {
		t.Fatal(err)
	}
	rep, err := db.AddDir(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Added != 1 || rep.Removed != 1 {
		t.Fatalf("report %+v", rep)
	}
	if ids := db.IDs(""); len(ids) != 2 {
		t.Fatalf("ids = %v, want the file's own and the remark", ids)
	}
	if _, found, _ := db.Get(mine); !found {
		t.Fatal("a document added on purpose was removed")
	}
}
