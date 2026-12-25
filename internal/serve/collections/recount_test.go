package collections

import (
	"context"
	"errors"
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

// The stored count follows the index, also after another process wrote to it.
func TestDocCountFollowsTheIndex(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	m, _ := New(Config{Root: root})
	defer func() { m.CloseAll() }()
	if _, _, err := m.Create("c", CreateOptions{MaxDocs: 10}); err != nil {
		t.Fatal(err)
	}
	if _, err := m.Upsert(ctx, "c", map[string]string{"a": "one", "b": "two"}, nil); err != nil {
		t.Fatal(err)
	}
	m.CloseAll()
	m, _ = New(Config{Root: root})

	// What another process leaves behind: a newer collection.json.
	dir := filepath.Join(root, "c")
	meta, err := readMeta(dir)
	if err != nil {
		t.Fatal(err)
	}
	meta.MaxDocs = 7
	if err := writeMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	if _, err := m.RotateKey("c"); err != nil {
		t.Fatal(err)
	}
	if got, _ := readMeta(dir); got.MaxDocs != 7 {
		t.Errorf("an old copy of the metadata was saved over a newer one: %+v", got)
	}
	meta.MaxDocs, meta.DocCount = 8, 9
	if err := writeMeta(dir, meta); err != nil {
		t.Fatal(err)
	}
	if err := m.DeleteDoc(ctx, "c", "a"); err != nil {
		t.Fatal(err)
	}
	if got, _ := readMeta(dir); got.DocCount != 1 || got.MaxDocs != 8 {
		t.Errorf("after a delete: %+v, want 1 document and max 8", got)
	}
	if err := m.DeleteDoc(ctx, "c", "gone"); !errors.Is(err, ErrDocNotFound) {
		t.Errorf("deleting an unknown id: %v, want ErrDocNotFound", err)
	}
}
