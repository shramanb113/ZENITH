package zenith

import (
	"context"
	"errors"
	"testing"
)

func TestSearch_IdentBoost(t *testing.T) {
	ctx := context.Background()
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.AddBatch(ctx, map[string]string{
		"scattered1": "token expired err expired token",
		"scattered2": "err expired token token err",
		"exact": "the middleware returns ERR_TOKEN_EXPIRED when a request arrives after the deadline " +
			"and the caller must sign in again before it can continue working with the billing service",
	}); err != nil {
		t.Fatal(err)
	}
	first := func(opts ...SearchOption) string {
		t.Helper()
		rs, err := db.Search(ctx, "ERR_TOKEN_EXPIRED", opts...)
		if err != nil || len(rs) != 3 {
			t.Fatalf("results %v, %v", rs, err)
		}
		return rs[0].ID
	}
	if got := first(); got == "exact" {
		t.Fatal("the boost is on by default")
	}
	// Cached without the boost, then asked with it, in either option order.
	for _, opts := range [][]SearchOption{
		{WithIdentBoost(1)},
		{WithIdentBoost(1), WithWeights(2, 0, 0)},
		{WithWeights(2, 0, 0), WithIdentBoost(1)},
	} {
		if got := first(opts...); got != "exact" {
			t.Errorf("first = %s, want exact", got)
		}
	}
	pc, err := db.Retrieve(ctx, "ERR_TOKEN_EXPIRED", RetrieveOptions{MaxTokens: 500, MinRelevance: -1, Diversity: 1}, WithIdentBoost(1))
	if err != nil || len(pc.Citations) == 0 || pc.Citations[0].Source != "exact" {
		t.Errorf("Retrieve: %+v, %v", pc.Citations, err)
	}
	if _, err := db.Search(ctx, "x", WithIdentBoost(-1)); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("negative weight: %v", err)
	}
}
