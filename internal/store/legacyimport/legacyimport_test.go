package legacyimport_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/legacyimport"
	"github.com/shramanb113/ZENITH/internal/store/storage"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func writeLegacyJournal(t *testing.T, dir string) {
	t.Helper()
	eng, err := storage.Open(storage.EngineConfig{Dir: dir})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	for id, text := range map[string]string{
		"plain": "kubernetes operators guide",
		"gone":  "this one is deleted later",
		"report||p3||c1||text||1.00,2.00,3.00,4.00": "quarterly revenue grew",
	} {
		if err := eng.Put(ctx, []byte(id), []byte(text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := eng.Delete(ctx, []byte("gone")); err != nil {
		t.Fatal(err)
	}
	if err := eng.Close(); err != nil {
		t.Fatal(err)
	}
}

// The old server kept documents added since its last save in a Pebble
// journal. Starting the new server must carry them over, once, and retire
// the journal so it is never applied twice.
func TestImportJournal_CarriesDocumentsOverAndRetiresTheJournal(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "pebble")
	writeLegacyJournal(t, dir)

	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	res, err := legacyimport.ImportJournal(context.Background(), dir, db)
	if err != nil {
		t.Fatal(err)
	}
	if res.Imported != 2 {
		t.Errorf("imported %d documents, want 2", res.Imported)
	}
	if text, found, _ := db.Get("plain"); !found || text != "kubernetes operators guide" {
		t.Errorf("plain = %q, %v", text, found)
	}
	if _, found, _ := db.Get("gone"); found {
		t.Error("a document deleted in the journal came back")
	}
	// The reserved "||" id is stored under a legal id, its position kept as attrs.
	text, found, _ := db.Get("report#p3#c1")
	attrs, _ := db.GetAttrs("report#p3#c1")
	if !found || text != "quarterly revenue grew" || attrs["_page"] != float64(3) || attrs["_chunk"] != float64(1) {
		t.Errorf("chunk = %q found=%v attrs=%v", text, found, attrs)
	}

	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Error("the journal directory is still in place and would be imported again")
	}
	if _, err := os.Stat(dir + ".imported"); err != nil {
		t.Errorf("the retired journal was not kept for inspection: %v", err)
	}

	again, err := legacyimport.ImportJournal(context.Background(), dir, db)
	if err != nil || again.Imported != 0 {
		t.Errorf("second import = %+v, %v; want nothing", again, err)
	}
}

func TestImportJournal_NoJournalIsNotAnError(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := legacyimport.ImportJournal(context.Background(), filepath.Join(t.TempDir(), "absent"), db)
	if err != nil || res.Imported != 0 {
		t.Fatalf("got %+v, %v", res, err)
	}
}
