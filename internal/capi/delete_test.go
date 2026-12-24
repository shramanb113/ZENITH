package capi

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAddFileOnAFolderSaysWhatToDo(t *testing.T) {
	h, err := Open(":memory:", `{"bm25_only":true}`)
	if err != nil {
		t.Fatal(err)
	}
	defer Close(h)
	if _, err := AddFile(h, t.TempDir(), "", ""); codeOf(err) != "invalid_argument" || !strings.Contains(err.Error(), "folder") {
		t.Fatalf("AddFile on a folder: %v", err)
	}
}

// Deleting a file's id removes its passages, whether the caller chose the id or
// it is the path.
func TestDeleteRemovesAddedFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "offline.md")
	if err := os.WriteFile(file, []byte(strings.Repeat("The agent sends heartbeats every minute.\n\n", 200)), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"offline.md", ""} {
		h, err := Open(":memory:", `{"bm25_only":true}`)
		if err != nil {
			t.Fatal(err)
		}
		if n, err := AddFile(h, file, id, ""); err != nil || n < 2 {
			t.Fatalf("AddFile: %d passages, %v", n, err)
		}
		if err := Add(h, "keep", "heartbeats are documented elsewhere", ""); err != nil {
			t.Fatal(err)
		}
		del := id
		if del == "" {
			del = file
		}
		if err := Delete(h, del); err != nil {
			t.Fatal(err)
		}
		db, err := lookup(h)
		if err != nil {
			t.Fatal(err)
		}
		if got := db.IDs(""); len(got) != 1 || got[0] != "keep" {
			t.Errorf("id %q: left %v", id, got)
		}
		Close(h)
	}
}
