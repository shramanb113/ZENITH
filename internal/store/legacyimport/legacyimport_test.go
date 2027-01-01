package legacyimport_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/store/legacyimport"
	"github.com/shramanb113/ZENITH/internal/store/legacyimport/legacytest"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func writeLegacyJournal(t *testing.T, dir string) {
	t.Helper()
	legacytest.Write(t, dir,
		legacytest.Put("plain", []byte("kubernetes operators guide")),
		legacytest.Put("gone", []byte("this one is deleted later")),
		legacytest.Put("report||p3||c1||text||1.00,2.00,3.00,4.00", []byte("quarterly revenue grew")),
		legacytest.Delete("gone"),
	)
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

// journalValue is a journal entry with string and number attributes.
func journalValue(t *testing.T, text string, attrs map[string]any) []byte {
	t.Helper()
	wire := map[string]map[string]any{}
	for name, v := range attrs {
		if s, ok := v.(string); ok {
			wire[name] = map[string]any{"k": index.AttrString, "s": s}
		} else {
			wire[name] = map[string]any{"k": index.AttrNumber, "n": v}
		}
	}
	enc, err := json.Marshal(wire)
	if err != nil {
		t.Fatal(err)
	}
	out := binary.AppendUvarint([]byte{0xFF, 'Z', 'A', '1'}, uint64(len(enc)))
	return append(append(out, enc...), text...)
}

// Attribute names that are reserved now may sit in an old journal; they must
// not stop the server from starting.
func TestImportJournal_DropsReservedAttributes(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "pebble")
	legacytest.Write(t, dir, legacytest.Put("doc", journalValue(t, "an old note", map[string]any{
		"_start": 1, "_end": 2, "_line": 3, "_line_end": 4, "_heading": "h", "_part": 5, "team": "core",
	})))
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	res, err := legacyimport.ImportJournal(context.Background(), dir, db)
	if err != nil || res.Imported != 1 {
		t.Fatalf("import = %+v, %v", res, err)
	}
	got, err := db.GetAttrs("doc")
	if err != nil || !reflect.DeepEqual(got, zenith.Attrs{"team": "core"}) {
		t.Fatalf("attrs = %v, %v", got, err)
	}
}

// v0.1.0 journalled an image's OCR text as "<path>||ocr||c<N>" with no
// attributes. Imported, it must still count as cut from that file, so that
// removing the file removes it.
func TestImportJournal_OCRChunksAreRemovedWithTheirImage(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "pebble")
	legacytest.Write(t, dir,
		legacytest.Put("/pics/scan.png", []byte("scan png pics")),
		legacytest.Put("/pics/scan.png||ocr||c0", []byte("invoice total forty")),
		legacytest.Put("/pics/scan.png||ocr||c1", []byte("payable within thirty days")),
	)
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if res, err := legacyimport.ImportJournal(ctx, dir, db); err != nil || res.Imported != 3 {
		t.Fatalf("import = %+v, %v", res, err)
	}
	attrs, err := db.GetAttrs("/pics/scan.png#ocr#c1")
	if err != nil || attrs["_chunk"] != float64(1) || attrs["_source"] != "ocr" {
		t.Fatalf("attrs = %v, %v", attrs, err)
	}
	if _, err := db.RemoveFile(ctx, "/pics/scan.png"); err != nil {
		t.Fatal(err)
	}
	if got := db.IDs(""); len(got) != 0 {
		t.Fatalf("left %v", got)
	}
}
