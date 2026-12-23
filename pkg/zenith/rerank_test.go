package zenith

import (
	"context"
	"errors"
	"math"
	"slices"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/reranker"
)

type countingScorer struct{ scored int }

func (s *countingScorer) ScoreBatch(_ context.Context, _ string, docs []string) ([]float32, error) {
	s.scored += len(docs)
	return make([]float32, len(docs)), nil
}

// rerankDB is a keyword index of five matching documents with a fake
// cross-encoder in place of the model.
func rerankDB(t *testing.T, opts ...Option) (*DB, *countingScorer) {
	t.Helper()
	db, err := Open(":memory:", append([]Option{WithBM25Only()}, opts...)...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		if err := db.Add(context.Background(), id, "refund window "+id); err != nil {
			t.Fatal(err)
		}
	}
	s := &countingScorer{}
	db.reranker = reranker.NewWithScorer(s)
	return db, s
}

func TestWithRerankOptions_Depth(t *testing.T) {
	ctx := context.Background()
	db, s := rerankDB(t, WithRerankOptions(2, 0.5))
	res, err := db.Search(ctx, "refund")
	if err != nil {
		t.Fatal(err)
	}
	if s.scored != 2 || len(res) != 5 {
		t.Fatalf("Search scored %d and returned %d, want 2 and 5", s.scored, len(res))
	}
	s.scored = 0
	if _, err := db.Retrieve(ctx, "refund", RetrieveOptions{}); err != nil {
		t.Fatal(err)
	}
	if s.scored != 2 {
		t.Fatalf("Retrieve scored %d, want 2", s.scored)
	}
}

func TestWithRerankOptions_Invalid(t *testing.T) {
	for _, o := range []Option{WithRerankOptions(-1, 0), WithRerankOptions(0, -1),
		WithRerankOptions(0, math.NaN()), WithRerankOptions(0, math.Inf(1))} {
		if _, err := Open(":memory:", WithBM25Only(), o); !errors.Is(err, ErrInvalidOption) {
			t.Errorf("err = %v, want ErrInvalidOption", err)
		}
	}
}

// Explain does not rerank, and says so.
func TestExplain_SaysRerankSkipped(t *testing.T) {
	ctx := context.Background()
	db, s := rerankDB(t)
	res, err := db.Search(ctx, "refund", Explain())
	if err != nil {
		t.Fatal(err)
	}
	if len(res) == 0 || res[0].Signals == nil || !res[0].Signals.RerankSkipped || s.scored != 0 {
		t.Fatalf("scored %d, results %+v", s.scored, res)
	}
	db.reranker = nil
	res, err = db.Search(ctx, "refund", Explain())
	if err != nil {
		t.Fatal(err)
	}
	if res[0].Signals.RerankSkipped {
		t.Fatal("RerankSkipped without a reranker")
	}
}

// secondBest prefers the second candidate, then the first.
type secondBest struct{}

func (secondBest) ScoreBatch(_ context.Context, _ string, docs []string) ([]float32, error) {
	out := make([]float32, len(docs))
	out[1] = 1
	return out, nil
}

// At Blend 1 the ranks (1, 2) and (2, 1) blend to the same score. Search must
// keep the reranker's order then, fused first, and not fall back to the ids.
func TestSearch_RerankTieKeepsOrder(t *testing.T) {
	ctx := context.Background()
	db, err := Open(":memory:", WithBM25Only(), WithRerankOptions(2, 1))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for id, text := range map[string]string{"z": "refund refund refund", "a": "refund policy for annual plans"} {
		if err := db.Add(ctx, id, text); err != nil {
			t.Fatal(err)
		}
	}
	ids := func(opts ...SearchOption) []string {
		t.Helper()
		res, err := db.Search(ctx, "refund", opts...)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, r := range res {
			out = append(out, r.ID)
		}
		return out
	}
	want := []string{"z", "a"}
	if got := ids(); !slices.Equal(got, want) {
		t.Fatalf("fused order %v, want %v", got, want)
	}
	db.reranker = reranker.NewWithScorer(secondBest{})
	if got := ids(); !slices.Equal(got, want) {
		t.Fatalf("reranked order %v, want %v", got, want)
	}
}
