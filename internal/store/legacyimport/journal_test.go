package legacyimport_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/legacyimport"
	"github.com/shramanb113/ZENITH/internal/store/legacyimport/legacytest"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// fixtureJournal rebuilds testdata/journal.json: the stored keys and values the
// last version of the journal writer produced for adds (plain, and with
// attributes and a vector), a delete, an old "||" chunk id and a two-document
// transaction.
func fixtureJournal(t *testing.T) string {
	t.Helper()
	raw, err := os.ReadFile("testdata/journal.json")
	if err != nil {
		t.Fatal(err)
	}
	var entries []legacytest.Entry
	if err := json.Unmarshal(raw, &entries); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "pebble")
	legacytest.Write(t, dir, entries...)
	return dir
}

func memDB(t *testing.T) *zenith.DB {
	t.Helper()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	return db
}

func assertFixtureImported(t *testing.T, db *zenith.DB) {
	t.Helper()
	want := map[string]string{
		"plain":                  "kubernetes operators guide",
		"tagged":                 "postgres vacuum tuning",
		"long":                   strings.Repeat("The scheduler places pods on nodes. It reads resource requests first. ", 8),
		"/docs/report.pdf#p3#c1": "quarterly revenue grew",
		"txn-a":                  "alpha batch entry",
		"txn-b":                  "beta batch entry",
	}
	for id, text := range want {
		got, found, err := db.Get(id)
		if err != nil || !found || got != text {
			t.Errorf("%s = %q, found=%v, err=%v", id, got, found, err)
		}
	}
	if n := db.Count(); n != len(want) {
		t.Errorf("count = %d, want %d (ids %v)", n, len(want), db.IDs(""))
	}
	if attrs, err := db.GetAttrs("tagged"); err != nil || !reflect.DeepEqual(attrs, zenith.Attrs{"team": "core", "year": float64(2026)}) {
		t.Errorf("tagged attrs = %v, %v", attrs, err)
	}
}

func TestImportJournal_EveryEntryOfARealJournalArrives(t *testing.T) {
	dir := fixtureJournal(t)
	db := memDB(t)
	res, err := legacyimport.ImportJournal(context.Background(), dir, db)
	if err != nil || res.Imported != 6 || res.Deleted != 1 || res.Skipped != 0 {
		t.Fatalf("import = %+v, %v", res, err)
	}
	assertFixtureImported(t, db)
}

// failingTarget fails its third write, as a full disk would.
type failingTarget struct {
	*zenith.DB
	writes int
}

func (f *failingTarget) AddWithAttrs(ctx context.Context, id, text string, attrs zenith.Attrs) error {
	if f.writes++; f.writes == 3 {
		return errors.New("disk full")
	}
	return f.DB.AddWithAttrs(ctx, id, text, attrs)
}

func TestImportJournal_AnInterruptedImportFinishesOnRetry(t *testing.T) {
	dir := fixtureJournal(t)
	db := memDB(t)
	if _, err := legacyimport.ImportJournal(context.Background(), dir, &failingTarget{DB: db}); err == nil {
		t.Fatal("want the write error")
	}
	if pending, err := legacyimport.Pending(dir); err != nil || !pending {
		t.Fatalf("pending = %v, %v; the journal must stay until every entry is applied", pending, err)
	}
	if _, err := legacyimport.ImportJournal(context.Background(), dir, db); err != nil {
		t.Fatal(err)
	}
	assertFixtureImported(t, db)
	if pending, _ := legacyimport.Pending(dir); pending {
		t.Error("the journal is still pending after a complete import")
	}
}

// --storage-dir may point anywhere. A directory without a journal in it must
// not be filled with one or renamed away.
func TestImportJournal_LeavesADirectoryThatIsNotAJournalAlone(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := legacyimport.ImportJournal(context.Background(), dir, memDB(t)); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil || len(entries) != 1 || entries[0].Name() != "notes.txt" {
		t.Fatalf("directory changed: %v, %v", entries, err)
	}
}

func TestLookup(t *testing.T) {
	dir := fixtureJournal(t)
	value, found, err := legacyimport.Lookup(dir, "plain")
	if err != nil || !found || string(value) != "kubernetes operators guide" {
		t.Fatalf("plain = %q, %v, %v", value, found, err)
	}
	for _, id := range []string{"gone", "never"} {
		if _, found, err := legacyimport.Lookup(dir, id); err != nil || found {
			t.Errorf("%s: found=%v err=%v", id, found, err)
		}
	}
	absent := filepath.Join(t.TempDir(), "absent")
	if _, found, err := legacyimport.Lookup(absent, "x"); err != nil || found {
		t.Fatalf("absent journal: %v, %v", found, err)
	}
	if _, err := os.Stat(absent); !os.IsNotExist(err) {
		t.Error("looking in a missing journal created it")
	}
}
