package zenith_test

import (
	"context"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestCount_TracksLiveDocuments(t *testing.T) {
	ctx := context.Background()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if n := db.Count(); n != 0 {
		t.Fatalf("empty = %d", n)
	}
	db.Add(ctx, "a", "alpha text")
	db.Add(ctx, "b", "beta text")
	db.Add(ctx, "a", "alpha again")
	if n := db.Count(); n != 2 {
		t.Fatalf("after 3 adds (one replace) = %d, want 2", n)
	}
	db.Delete(ctx, "a")
	if n := db.Count(); n != 1 {
		t.Fatalf("after delete = %d, want 1", n)
	}
}
