package zenith

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestMissingManifestWithSegmentsIsCorrupt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "zenith.db")
	db, err := Open(path, WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b", "c"} {
		if err := db.Add(t.Context(), id, "text of "+id); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	for _, o := range [][]Option{{WithBM25Only()}, {WithBM25Only(), WithReadOnly()}} {
		if db, err := Open(path, o...); !errors.Is(err, ErrCorrupt) {
			if err == nil {
				db.Close()
			}
			t.Fatalf("Open = %v, want ErrCorrupt", err)
		}
	}
	db, err = Open(path, WithBM25Only(), WithRecoverFromLog())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if kept, _ := filepath.Glob(filepath.Join(filepath.Dir(path), "zenith.db.corrupt-*", "zenith.db.seg-*")); len(kept) == 0 {
		t.Fatal("the segments were not moved aside")
	}
}

// What v0.2.0 leaves when it dies in its first checkpoint: segments, no
// manifest, and a log holding everything.
func TestCrashedFirstCheckpointWithoutManifestOpens(t *testing.T) {
	for _, torn := range []bool{false, true} {
		src, dst := t.TempDir(), ""
		db, err := Open(filepath.Join(src, "zenith.db"), WithBM25Only())
		if err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"a", "b", "c"} {
			if err := db.Add(t.Context(), id, "text of "+id); err != nil {
				t.Fatal(err)
			}
		}
		ckptTestHook = func(stage string) {
			if stage == "after-flush" {
				dst = copyDir(t, src)
			}
		}
		err = db.Close()
		ckptTestHook = nil
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dst, "zenith.db")
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		segs, _ := filepath.Glob(path + ".seg-*")
		if len(segs) == 0 {
			t.Fatal("no segment in the crash state")
		}
		if torn {
			if err := os.Truncate(segs[0], 100); err != nil {
				t.Fatal(err)
			}
		}
		got, err := Open(path, WithBM25Only())
		if err != nil {
			t.Fatalf("torn=%v: %v", torn, err)
		}
		if n := got.Count(); n != 3 {
			t.Errorf("torn=%v: %d documents, want 3", torn, n)
		}
		got.Close()
	}
}
