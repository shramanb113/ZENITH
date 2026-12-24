package zenith

import (
	"context"
	"testing"
)

// A caller that cannot trust a non-empty result needs each passage's relevance
// to decide whether the answer is there.
func TestRetrieve_CitationsCarryRelevance(t *testing.T) {
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := context.Background()
	for id, text := range map[string]string{
		"wal":  "the write ahead log is replayed after a crash",
		"pets": "office rules about lunch and the kitchen",
	} {
		if err := db.Add(ctx, id, text); err != nil {
			t.Fatal(err)
		}
	}
	rel := func(q string) float64 {
		pc, err := db.Retrieve(ctx, q, RetrieveOptions{})
		if err != nil || len(pc.Citations) == 0 {
			t.Fatalf("%q: %v, %d citations", q, err, len(pc.Citations))
		}
		return pc.Citations[0].Relevance
	}
	full, part := rel("write ahead log crash"), rel("write invoices for penguins")
	if full <= 0 || full > 1 || part >= full {
		t.Errorf("relevance: full match %.2f, partial %.2f", full, part)
	}
}
