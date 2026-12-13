package zenith_test

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A file's chunks share an id prefix; dropping the file must drop all of them
// and nothing else, and must survive a crash like any other delete.
func TestRemoveByPrefix_RemovesOnlyThatPrefixDurably(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "p.zdb")
	db, err := zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	db.AddBatch(ctx, map[string]string{
		"/docs/a.pdf#p1#c0": "alpha chunk one", "/docs/a.pdf#p1#c1": "alpha chunk two",
		"/docs/a.pdf":       "alpha path doc",
		"/docs/ab.pdf#p1#c0": "different file with a longer name",
		"/docs/b.pdf#p1#c0": "bravo chunk",
	})
	n, err := db.RemoveByPrefix(ctx, "/docs/a.pdf#")
	if err != nil || n != 2 {
		t.Fatalf("removed %d, %v; want 2", n, err)
	}
	if db.Count() != 3 {
		t.Fatalf("count = %d, want 3", db.Count())
	}
	if n, _ := db.RemoveByPrefix(ctx, "/nothing/"); n != 0 {
		t.Fatalf("no-match prefix removed %d", n)
	}
	if _, err := db.RemoveByPrefix(ctx, ""); err == nil {
		t.Fatal("an empty prefix would delete everything and must be refused")
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}
	db, err = zenith.Open(path, zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if db.Count() != 3 {
		t.Fatalf("after reopen count = %d, want 3", db.Count())
	}
	if _, found, _ := db.Get("/docs/a.pdf#p1#c0"); found {
		t.Fatal("removed chunk came back after reopen")
	}
}
