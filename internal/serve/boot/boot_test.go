package boot_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/boot"
	"github.com/shramanb113/ZENITH/internal/store/storage"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Starting against a directory left by the old server: documents that were
// only in its Pebble journal appear, the journal is set aside, and everything
// is still there after the next restart.
func TestStartup_ImportsLegacyJournalOnceAndSurvivesRestart(t *testing.T) {
	root := t.TempDir()
	p := boot.Paths{
		DB:            filepath.Join(root, "zenith.db"),
		LegacyJournal: filepath.Join(root, "data", "pebble"),
	}
	eng, err := storage.Open(storage.EngineConfig{Dir: p.LegacyJournal})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Put(context.Background(), []byte("old-doc"), []byte("kubernetes operators guide")); err != nil {
		t.Fatal(err)
	}
	eng.Close()

	ctx := context.Background()
	db, res, err := boot.OpenDB(ctx, p, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 1 {
		t.Fatalf("imported %d, want 1", res.Imported)
	}
	hits, err := db.Search(ctx, "kubernetes")
	if err != nil || len(hits) != 1 || hits[0].ID != "old-doc" {
		t.Fatalf("search after import = %+v, %v", hits, err)
	}
	if err := db.Add(ctx, "new-doc", "kubernetes ingress"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(p.LegacyJournal); !os.IsNotExist(err) {
		t.Fatal("legacy journal still in place")
	}

	db, res, err = boot.OpenDB(ctx, p, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if res.Imported != 0 {
		t.Fatalf("second start imported %d, want 0", res.Imported)
	}
	hits, _ = db.Search(ctx, "kubernetes")
	if len(hits) != 2 {
		t.Fatalf("after restart got %d hits, want 2", len(hits))
	}
}
