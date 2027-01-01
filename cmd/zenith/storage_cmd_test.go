package main

import (
	"os"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/legacyimport/legacytest"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// dbText is Get without the error, for tests.
func dbText(db *zenith.DB, id string) (string, bool) {
	text, found, _ := db.Get(id)
	return text, found
}

func writeLegacyJournal(t *testing.T, id, text string) {
	t.Helper()
	legacytest.Write(t, effectiveStorageDir(), legacytest.Put(id, []byte(text)))
}

func TestStorageInspectCmd_FindsJournaledDoc(t *testing.T) {
	withTestCLIFlags(t)
	writeLegacyJournal(t, "doc1", "some text")

	found, err := runStorageInspect(nil, []string{"doc1"})
	if err != nil {
		t.Fatalf("runStorageInspect: %v", err)
	}
	if !found {
		t.Error("expected doc1 to be found in the journal")
	}
}

func TestStorageInspectCmd_MissingDocReturnsFalse(t *testing.T) {
	withTestCLIFlags(t)
	writeLegacyJournal(t, "other", "x")

	found, err := runStorageInspect(nil, []string{"never-written"})
	if err != nil {
		t.Fatalf("runStorageInspect: %v", err)
	}
	if found {
		t.Error("expected a miss for an id that was never journaled")
	}
}

// Looking for a journal that is not there must not make one.
func TestStorageInspectCmd_CreatesNothing(t *testing.T) {
	withTestCLIFlags(t)
	found, err := runStorageInspect(nil, []string{"x"})
	if err != nil || found {
		t.Fatalf("found=%v, err=%v", found, err)
	}
	if _, err := os.Stat(effectiveStorageDir()); !os.IsNotExist(err) {
		t.Error("inspect created the journal directory")
	}
}

// `zenith search` opens read-only, which cannot import. It must import first
// rather than fail.
func TestBuildReadDB_ImportsAPendingJournal(t *testing.T) {
	withTestCLIFlags(t)
	writeLegacyJournal(t, "old", "legacy document text")

	db, _, teardown, err := buildReadDB()
	if err != nil {
		t.Fatalf("buildReadDB: %v", err)
	}
	defer teardown()
	if text, ok := dbText(db, "old"); !ok || text != "legacy document text" {
		t.Fatalf("old = %q, %v", text, ok)
	}
}

// `storage prune` drains a legacy journal into the index and sets it aside, so
// the documents are searchable and the journal no longer exists to be applied
// a second time.
func TestStoragePruneCmd_ImportsAndRetiresTheLegacyJournal(t *testing.T) {
	withTestCLIFlags(t)
	writeLegacyJournal(t, "doc1", "some text")

	if err := runStoragePrune(nil, nil); err != nil {
		t.Fatalf("runStoragePrune: %v", err)
	}
	if _, err := os.Stat(effectiveStorageDir()); !os.IsNotExist(err) {
		t.Error("the legacy journal directory is still in place")
	}
	if _, err := os.Stat(effectiveStorageDir() + ".imported"); err != nil {
		t.Errorf("the retired journal was not kept: %v", err)
	}

	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatalf("buildDB (verify): %v", err)
	}
	defer teardown()
	if _, ok := dbText(db, "doc1"); !ok {
		t.Error("expected doc1 to have been imported into the index")
	}
}
