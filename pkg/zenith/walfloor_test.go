package zenith

import (
	"os"
	"path/filepath"
	"testing"
)

// v0.2.0 numbers its archives from 1 again after this version has written
// wal_covered. One it leaves behind in a crash must be replayed.
func TestLowNumberedArchiveIsReplayed(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zenith.db")
	open := func(p string) *DB {
		db, err := Open(p, WithBM25Only())
		if err != nil {
			t.Fatal(err)
		}
		return db
	}
	db := open(path)
	if err := db.Add(t.Context(), "a", "first"); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	other := filepath.Join(t.TempDir(), "zenith.db")
	o := open(other)
	defer o.Close()
	if err := o.Add(t.Context(), "b", "written by the old version"); err != nil {
		t.Fatal(err)
	}
	log, err := os.ReadFile(other + ".wal")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".wal.old-000001", log, 0o644); err != nil {
		t.Fatal(err)
	}

	db = open(path)
	defer db.Close()
	if n := db.Count(); n != 2 {
		t.Fatalf("%d documents, want 2", n)
	}
}
