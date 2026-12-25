package zenith

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

// The path is not a pattern: an index under "proj[1]" must find its archives.
func TestArchivesFoundUnderBracketPath(t *testing.T) {
	ctx := context.Background()
	src := filepath.Join(t.TempDir(), "proj[1]")
	if err := os.Mkdir(src, 0o755); err != nil {
		t.Fatal(err)
	}
	db, err := Open(filepath.Join(src, "ckpt.db"), WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for i := range 3 {
		if err := db.Add(ctx, docText(i), docText(i)); err != nil {
			t.Fatal(err)
		}
	}
	dir := filepath.Join(t.TempDir(), "copy[2]")
	ckptTestHook = func(stage string) {
		if stage == "after-rotate" {
			if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
				t.Log(err) // the lock file is held; everything else is what matters
			}
			os.Remove(filepath.Join(dir, "ckpt.db.lock"))
		}
	}
	defer func() { ckptTestHook = nil }()
	if err := db.ckptNow(); err != nil {
		t.Fatal(err)
	}
	after, err := Open(filepath.Join(dir, "ckpt.db"), WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer after.Close()
	if n := after.engine.Count(); n != 3 {
		t.Fatalf("%d documents, want 3", n)
	}
}

// An archive that could not be deleted must not be replayed over newer data.
func TestLeftoverArchiveIsNotReplayed(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	path := filepath.Join(dir, "ckpt.db")
	db, err := Open(path, WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(db.Add(ctx, "kept", "first version"))
	must(db.Add(ctx, "gone", "to be deleted"))
	var name string
	var old []byte
	ckptTestHook = func(stage string) {
		if stage == "after-flush" && old == nil {
			files, _ := walArchives(path + ".wal")
			name = files[0]
			old, _ = os.ReadFile(name)
		}
	}
	defer func() { ckptTestHook = nil }()
	must(db.ckptNow())
	must(db.Add(ctx, "kept", "second version"))
	must(db.Delete(ctx, "gone"))
	must(db.Close())
	must(os.WriteFile(name, old, 0o644)) // the delete that did not happen

	check := func() {
		t.Helper()
		if text, ok, _ := db.Get("kept"); !ok || text != "second version" {
			t.Fatalf("kept = %q %v", text, ok)
		}
		if _, ok, _ := db.Get("gone"); ok {
			t.Fatal("a deleted document came back")
		}
	}
	db, err = Open(path, WithBM25Only())
	must(err)
	check()

	// Archive numbers must stay above the covered ones, or a later crash would
	// skip an archive that holds unflushed records.
	must(db.Add(ctx, "late", "added later"))
	crash := filepath.Join(t.TempDir(), "crash")
	ckptTestHook = func(stage string) {
		if stage == "after-rotate" {
			os.CopyFS(crash, os.DirFS(dir))
			os.Remove(filepath.Join(crash, "ckpt.db.lock"))
		}
	}
	must(db.ckptNow())
	must(db.Close())
	db, err = Open(filepath.Join(crash, "ckpt.db"), WithBM25Only())
	must(err)
	defer db.Close()
	check()
	if _, ok, _ := db.Get("late"); !ok {
		t.Fatal("record in a new archive was skipped")
	}
}
