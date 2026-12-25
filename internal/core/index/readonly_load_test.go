package index

import (
	"context"
	"path/filepath"
	"testing"
)

// A writer that compacts between the reader's manifest read and its segment
// opens takes the listed segments away; the reader must read again.
func TestReadOnlyLoadRetriesWhenSegmentsGo(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a.db")
	w := newTestEngine()
	defer w.Close()
	for _, id := range []string{"d1", "d2"} {
		if err := w.AddDoc(ctx, BatchDoc{ID: id, Text: "hello " + id}); err != nil {
			t.Fatal(err)
		}
		if err := w.Save(path); err != nil {
			t.Fatal(err)
		}
	}
	r := newTestEngine()
	defer r.Close()
	r.SetReadOnly()
	compacted := false
	loadTestHook = func() {
		if compacted {
			return
		}
		compacted = true
		if err := w.Compact(); err != nil {
			t.Error(err)
		}
	}
	defer func() { loadTestHook = nil }()
	if err := r.Load(path); err != nil {
		t.Fatalf("read-only load: %v", err)
	}
	if n := r.docCountLocked(); n != 2 {
		t.Fatalf("docs = %d, want 2", n)
	}
}
