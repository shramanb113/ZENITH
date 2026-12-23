package main

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/store/storage"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// withTestCLIFlags points cliFlags at a fresh temp directory for one test
// and restores the previous global values on cleanup. cliFlags is a
// package-level global shared by every command; a test that mutates it
// without restoring leaks state into whichever test runs next (flagged by
// review) — every test in this package that touches cliFlags should use
// this instead of assigning fields directly.
func withTestCLIFlags(t *testing.T) (dir string) {
	t.Helper()
	dir = t.TempDir()
	prev := cliFlags
	t.Cleanup(func() { cliFlags = prev })

	cliFlags.dbPath = filepath.Join(dir, "zenith.db")
	cliFlags.fstPath = filepath.Join(dir, "index.fst")
	cliFlags.storageDir = filepath.Join(dir, "pebble")
	cliFlags.embedder = "deterministic"
	cliFlags.model = ""
	cliFlags.ollamaURL = ""
	cliFlags.ollamaModel = ""
	cliFlags.queryCacheSize = -1
	// Keep the shared embedding cache inside the test's directory.
	t.Setenv("LocalAppData", dir)
	t.Setenv("XDG_CACHE_HOME", dir)
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir) // the home directory on Windows
	return dir
}

// TestEffectiveFileHashPath_TiedToDBPath is a regression test for a real
// bug: the content-hash dedup cache used by `zenith index` and `zenith
// watch run --index-first` used to be one fixed path under ~/.zenith
// regardless of --db. Two different --db instances indexing the same
// directory would then share one cache: the second instance would see a
// file marked up-to-date by the first and skip indexing it into its own,
// different index entirely. The path must be derived from --db (like
// effectiveFSTPath and effectiveStorageDir already are) so two different
// --db instances never collide, and an explicit override is still honored.
func TestEffectiveFileHashPath_TiedToDBPath(t *testing.T) {
	withTestCLIFlags(t)

	cliFlags.dbPath = filepath.Join("some", "dir", "a.db")
	got := effectiveFileHashPath()
	want := filepath.Join("some", "dir", "a.db") + ".filehashes.json"
	if got != want {
		t.Errorf("effectiveFileHashPath() = %q, want %q", got, want)
	}

	cliFlags.dbPath = filepath.Join("other", "dir", "b.db")
	got2 := effectiveFileHashPath()
	if got2 == got {
		t.Error("two different --db paths produced the same file-hash cache path")
	}
}

func TestBuildDB_IndexSurvivesCloseAndReopen(t *testing.T) {
	withTestCLIFlags(t)

	db1, _, teardown1, err := buildDB()
	if err != nil {
		t.Fatalf("buildDB (first): %v", err)
	}
	if err := db1.Add(context.Background(), "doc1", "the quick brown fox"); err != nil {
		t.Fatalf("Add: %v", err)
	}
	teardown1()

	db2, _, teardown2, err := buildDB()
	if err != nil {
		t.Fatalf("buildDB (second): %v", err)
	}
	defer teardown2()
	if _, found, _ := db2.Get("doc1"); !found {
		t.Error("expected doc1 to survive the reopen")
	}
}

// An index written by an older version left its recent documents in a Pebble
// journal. Opening must carry them over so nothing is lost on upgrade.
func TestBuildDB_ImportsALegacyJournalOnce(t *testing.T) {
	withTestCLIFlags(t)
	eng, err := storage.Open(storage.EngineConfig{Dir: effectiveStorageDir()})
	if err != nil {
		t.Fatal(err)
	}
	if err := eng.Put(context.Background(), []byte("old"), []byte("legacy document text")); err != nil {
		t.Fatal(err)
	}
	eng.Close()

	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	if text, found, _ := db.Get("old"); !found || text != "legacy document text" {
		t.Fatalf("legacy document = %q, %v", text, found)
	}
	teardown()

	db, _, teardown, err = buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	if db.Count() != 1 {
		t.Fatalf("count = %d after a second open, want 1 (journal must not be applied twice)", db.Count())
	}
}

// Read commands must work while a writer (watch, serve) keeps the index open.
func TestBuildDB_ReadOnlyWorksWhileAWriterHoldsTheIndex(t *testing.T) {
	withTestCLIFlags(t)
	w, _, wTeardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	w.Add(context.Background(), "a", "written before the checkpoint")
	wTeardown()
	w, _, wTeardown, err = buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer wTeardown()

	r, _, rTeardown, err := buildDB(zenith.WithReadOnly())
	if err != nil {
		t.Fatalf("read-only open while the index is held: %v", err)
	}
	defer rTeardown()
	if _, found, _ := r.Get("a"); !found {
		t.Error("the reader cannot see the checkpointed document")
	}
	_ = w
}
