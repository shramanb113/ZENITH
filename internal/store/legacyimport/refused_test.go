package legacyimport_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/legacyimport"
	"github.com/shramanb113/ZENITH/internal/store/legacyimport/legacytest"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// One entry the library will never accept must not stop the import, and so the
// server, for ever.
func TestImportJournal_SkipsRefusedEntries(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "pebble")
	long := strings.Repeat("x", 600)
	words := []byte("some words")
	legacytest.Write(t, dir,
		legacytest.Put("a", words), legacytest.Put(long, words), legacytest.Put("z", words),
		legacytest.Delete(long+"y"),
	)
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
