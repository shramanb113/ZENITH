package legacyimport_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/legacyimport"
	"github.com/shramanb113/ZENITH/internal/store/storage"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// One entry the library will never accept must not stop the import, and so the
// server, for ever.
func TestImportJournal_SkipsRefusedEntries(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "pebble")
	eng, err := storage.Open(storage.EngineConfig{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	long := strings.Repeat("x", 600)
	for _, id := range []string{"a", long, "z"} {
		if err := eng.Put(ctx, []byte(id), []byte("some words")); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.Delete(ctx, []byte(long+"y")); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := legacyimport.ImportJournal(ctx, dir, db)
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 || res.Skipped != 1 {
		t.Fatalf("result = %+v", res)
	}
}
