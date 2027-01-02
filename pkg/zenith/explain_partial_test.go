package zenith

import (
	"context"
	"slices"
	"testing"
)

// A document found only because a word begins like the query's, or sounds like
// it, has no whole-word match to report; it is still a result.
func TestExplainKeepsPartialAndPhoneticMatches(t *testing.T) {
	ctx := context.Background()
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.AddBatch(ctx, map[string]string{
		"exact":   "the heart of the matter",
		"prefix":  "severe chest heaviness",
		"sound":   "lou brought bread",
		"nothing": "a bowl of rice",
	}); err != nil {
		t.Fatal(err)
	}
	ids := func(rs []Result) []string {
		var out []string
		for _, r := range rs {
			out = append(out, r.ID)
		}
		slices.Sort(out)
		return out
	}
	for _, q := range []string{"heart", "lee", "heart lee"} {
		plain, err := db.Search(ctx, q)
		if err != nil {
			t.Fatal(err)
		}
		explained, err := db.Search(ctx, q, Explain())
		if err != nil {
			t.Fatal(err)
		}
		if len(plain) == 0 || !slices.Equal(ids(plain), ids(explained)) {
			t.Errorf("%q: plain %v, explained %v", q, ids(plain), ids(explained))
		}
		for _, r := range explained {
			if r.Signals == nil {
				t.Errorf("%q: %s has no signals", q, r.ID)
			}
		}
	}
}
