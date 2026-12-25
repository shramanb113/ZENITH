package crawler_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The cause of the flaky folder-rename tests, made certain: a file in the folder
// is open when the rename is asked for.
func TestRenameFolderWhileAFileInItIsRead(t *testing.T) {
	root := t.TempDir()
	old, renamed := filepath.Join(root, "old"), filepath.Join(root, "new")
	mkFile(t, filepath.Join(old, "a.txt"), "alpha")
	f, err := os.Open(filepath.Join(old, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(old, renamed); err == nil {
		t.Fatal("expected Windows to refuse while a file is open")
	}
	time.AfterFunc(100*time.Millisecond, func() { _ = f.Close() })
	if err := renameFolder(old, renamed); err != nil {
		t.Fatal(err)
	}
}
