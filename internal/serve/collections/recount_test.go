package collections

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// A crash in the middle of a write leaves the stored count marked inexact; it
// is counted again when the collection is opened.
func TestDirtyCountIsRecountedOnOpen(t *testing.T) {
	root := t.TempDir()
	m, _ := New(Config{Root: root})
	if _, _, err := m.Create("c", CreateOptions{MaxDocs: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Upsert(context.Background(), "c", map[string]string{"a": "one", "b": "two"}, nil); err != nil {
		t.Fatal(err)
	}
	m.CloseAll()
	dir := filepath.Join(root, "c")
	meta, err := readMeta(dir)
	if err != nil {
		t.Fatal(err)
	}
	meta.DocCount, meta.Dirty = 10, true
	if err := writeMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	m, _ = New(Config{Root: root})
	defer m.CloseAll()
	res, err := m.Upsert(context.Background(), "c", map[string]string{"d": "three"}, nil)
	if err != nil || res.DocCount != 3 {
		t.Fatalf("res=%+v err=%v, want 3 documents", res, err)
	}
}

func TestDeleteThatCannotRemoveSaysSo(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("an open file stops a folder being moved on Windows only")
	}
	root := t.TempDir()
	m, _ := New(Config{Root: root})
	defer m.CloseAll()
	if _, _, err := m.Create("c", CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(root, "c", "held"))
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Delete("c"); err == nil {
		t.Error("Delete reported success while the data is still there")
	}
	f.Close()
	if err := m.Delete("c"); err != nil {
		t.Errorf("delete once the file is closed: %v", err)
	}
}
