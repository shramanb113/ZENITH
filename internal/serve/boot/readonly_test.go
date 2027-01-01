package boot_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/boot"
	"github.com/shramanb113/ZENITH/internal/store/legacyimport/legacytest"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestOpenReadOnly_ImportsAPendingJournalFirst(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	p := boot.Paths{DB: filepath.Join(root, "zenith.db"), LegacyJournal: filepath.Join(root, "pebble")}
	legacytest.Write(t, p.LegacyJournal, legacytest.Put("old", []byte("legacy document text")))

	db, res, err := boot.OpenReadOnly(ctx, p, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if res.Imported != 1 {
		t.Errorf("imported = %d, want 1", res.Imported)
	}
	if text, found, _ := db.Get("old"); !found || text != "legacy document text" {
		t.Fatalf("old = %q, %v", text, found)
	}
	if err := db.Add(ctx, "new", "text"); err == nil {
		t.Error("the DB handed back is writable")
	}
}

// While another process holds the index the import has to wait, and reading
// what is already saved must still work.
func TestOpenReadOnly_WhileAWriterHoldsTheIndex(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	p := boot.Paths{DB: filepath.Join(root, "zenith.db"), LegacyJournal: filepath.Join(root, "pebble")}
	w, err := zenith.Open(p.DB, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(ctx, "saved", "already indexed"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if w, err = zenith.Open(p.DB, zenith.WithBM25Only()); err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	legacytest.Write(t, p.LegacyJournal, legacytest.Put("old", []byte("legacy document text")))

	db, res, err := boot.OpenReadOnly(ctx, p, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, found, _ := db.Get("saved"); !found || res.Imported != 0 {
		t.Errorf("saved found=%v, imported=%d", found, res.Imported)
	}
}
