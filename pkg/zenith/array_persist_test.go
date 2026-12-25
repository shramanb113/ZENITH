package zenith

import (
	"context"
	"path/filepath"
	"testing"
)

func TestArrayAttributesSurviveReopen(t *testing.T) {
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "a.db")
	db, err := Open(path, WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	if err := db.AddWithAttrs(ctx, "d1", "hello world", map[string]any{"tags": []string{"a", "b"}}); err != nil {
		t.Fatal(err)
	}
	for _, stage := range []string{"before close", "after reopen", "after second reopen"} {
		res, err := db.Search(ctx, "hello", WithFilter(Eq("tags", "b")))
		if err != nil || len(res) != 1 {
			t.Fatalf("%s: %d hits, err %v; want 1", stage, len(res), err)
		}
		if err := db.Close(); err != nil {
			t.Fatal(err)
		}
		if db, err = Open(path, WithBM25Only()); err != nil {
			t.Fatal(err)
		}
	}
	db.Close()
}
