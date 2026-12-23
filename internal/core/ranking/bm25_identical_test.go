package ranking

import (
	"math/rand"
	"testing"
)

// ScoreDocsWeighted must report the very bits QueryWeighted reports: Explain
// compares the two exactly. Weights other than 1 catch a different order of
// multiplication; GOAMD64=v3 and arm64 also catch a different fused
// multiply-add.
func TestScoreDocsWeighted_BitIdenticalToQueryWeighted(t *testing.T) {
	words := []string{"alpha", "beta", "gamma", "delta", "epsilon", "zeta", "eta", "theta"}
	r := rand.New(rand.NewSource(7))
	s := NewBM25Scorer(BM25Params{})
	for id := uint64(1); id <= 400; id++ {
		tokens := make([]string, 1+r.Intn(30))
		for i := range tokens {
			tokens[i] = words[r.Intn(len(words))]
		}
		s.Index(id, tokens)
	}

	queries := [][]WeightedTerm{
		{{"alpha", 1}, {"beta", 1}, {"gamma", 1}},
		{{"alpha", 1}, {"delta", 0.4}},
		{{"epsilon", 0.2}},
		{{"theta", 1}, {"zeta", 0.4}, {"eta", 0.2}, {"beta", 1}},
	}
	for qi, q := range queries {
		full := s.QueryWeighted(q)
		ids := make([]uint64, len(full))
		for i, res := range full {
			ids[i] = res.DocID
		}
		got := s.ScoreDocsWeighted(ids, q)
		differ := 0
		for _, res := range full {
			if got[res.DocID] != res.Score {
				differ++
			}
		}
		if differ > 0 {
			t.Errorf("query #%d: %d of %d documents scored differently", qi, differ, len(full))
		}
	}
}
