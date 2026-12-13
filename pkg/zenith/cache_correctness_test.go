package zenith_test

import (
	"context"
	"testing"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A cache that returns yesterday's answer is worse than no cache: every write
// must be visible to the very next identical query.
func TestQueryCache_NeverServesStaleResultsAfterWrites(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only(), zenith.WithQueryCacheSize(100))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()

	search := func() []string {
		rs, err := db.Search(ctx, "zebra")
		if err != nil {
			t.Fatal(err)
		}
		return corrIDs(rs)
	}
	if got := search(); len(got) != 0 {
		t.Fatalf("empty index returned %v", got)
	}
	db.Add(ctx, "a", "a zebra appears")
	if got := search(); len(got) != 1 || got[0] != "a" {
		t.Fatalf("after add: %v, want [a]", got)
	}
	_ = search() // warm the cache
	db.Add(ctx, "b", "another zebra here")
	if got := search(); len(got) != 2 {
		t.Fatalf("after second add: %v, want both", got)
	}
	_ = search()
	db.Delete(ctx, "a")
	if got := search(); len(got) != 1 || got[0] != "b" {
		t.Fatalf("after delete: %v, want [b]", got)
	}
	_ = search()
	db.Add(ctx, "b", "now about horses")
	if got := search(); len(got) != 0 {
		t.Fatalf("after replace: %v, want none", got)
	}
	_ = search()
	db.AddTransaction(ctx, map[string]string{"c": "zebra crossing", "d": "zebra stripes"})
	if got := search(); len(got) != 2 {
		t.Fatalf("after transaction: %v, want 2", got)
	}
	_ = search()
	db.RemoveBatch(ctx, []string{"c", "d"})
	if got := search(); len(got) != 0 {
		t.Fatalf("after batch remove: %v, want none", got)
	}
}
