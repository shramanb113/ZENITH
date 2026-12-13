package zenith_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A search tool must work while a long-running writer (a watcher, a server)
// holds the index open: read-only opens take no lock, change no file, and
// refuse every write.
func TestReadOnly_ReadsAlongsideAWriterAndRefusesWrites(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "ro.zdb")

	w, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	w.Add(ctx, "a", "checkpointed zebra")
	// A graceful close writes the checkpoint a reader can see; reopen as the
	// long-running writer afterwards.
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	w, err = zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()

	before := snapshotDir(t, filepath.Dir(path))

	r, err := zenith.Open(path, zenith.WithBM25Only(), zenith.WithReadOnly())
	if err != nil {
		t.Fatalf("read-only open while a writer holds the index: %v", err)
	}
	rs, err := r.Search(ctx, "zebra")
	if err != nil || len(rs) != 1 || rs[0].ID != "a" {
		t.Fatalf("read-only search = %v, %v", rs, err)
	}
	if got, _, _ := r.Get("a"); got != "checkpointed zebra" {
		t.Fatalf("Get = %q", got)
	}
	for name, err := range map[string]error{
		"Add":         r.Add(ctx, "b", "new"),
		"Delete":      r.Delete(ctx, "a"),
		"Transaction": r.AddTransaction(ctx, map[string]string{"c": "x"}),
		"RemoveBatch": r.RemoveBatch(ctx, []string{"a"}),
	} {
		if !errors.Is(err, zenith.ErrReadOnly) {
			t.Errorf("%s on a read-only DB = %v, want ErrReadOnly", name, err)
		}
	}
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	if after := snapshotDir(t, filepath.Dir(path)); after != before {
		t.Fatalf("a read-only session changed files on disk:\nbefore %s\nafter  %s", before, after)
	}
	// The writer is unharmed.
	if err := w.Add(ctx, "z", "still writable"); err != nil {
		t.Fatalf("writer broken by a reader: %v", err)
	}
}

func TestReadOnly_MissingIndexIsEmptyAndCreatesNothing(t *testing.T) {
	dir := t.TempDir()
	r, err := zenith.Open(filepath.Join(dir, "none.zdb"), zenith.WithBM25Only(), zenith.WithReadOnly())
	if err != nil {
		t.Fatal(err)
	}
	if rs, _ := r.Search(context.Background(), "x"); len(rs) != 0 {
		t.Fatalf("results from nothing: %v", rs)
	}
	r.Close()
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a read-only open created files: %v", entries)
	}
}

// name + size of every file, so any write shows up.
func snapshotDir(t *testing.T, dir string) string {
	t.Helper()
	entries, _ := os.ReadDir(dir)
	out := ""
	for _, e := range entries {
		if e.Name() == "." || filepath.Ext(e.Name()) == ".lock" {
			continue
		}
		fi, _ := e.Info()
		out += e.Name() + ":" + itoa(fi.Size()) + ";"
	}
	return out
}

func itoa(n int64) string {
	if n == 0 {
		return "0"
	}
	s := ""
	for n > 0 {
		s = string(rune('0'+n%10)) + s
		n /= 10
	}
	return s
}
