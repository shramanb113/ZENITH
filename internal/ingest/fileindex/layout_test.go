package fileindex

import (
	"os"
	"path/filepath"
	"testing"
)

// A hash recorded before the storage layout changed must not count, so that
// every file is indexed again once.
func TestMark_SaltedWithLayout(t *testing.T) {
	dir := t.TempDir()
	file, store := filepath.Join(dir, "a.txt"), filepath.Join(dir, "hashes.json")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	old, err := hashFile(file)
	if err != nil {
		t.Fatal(err)
	}
	fi, _ := Open(store)
	fi.hashes[file] = old // as an earlier release recorded it
	if fi.IsUpToDate(file) || fi.Outdated() != 1 {
		t.Fatalf("an old entry matched, outdated %d", fi.Outdated())
	}
	if err := fi.Mark(file); err != nil {
		t.Fatal(err)
	}
	if !fi.IsUpToDate(file) || fi.Outdated() != 0 {
		t.Fatalf("a new entry does not match, outdated %d", fi.Outdated())
	}
}
