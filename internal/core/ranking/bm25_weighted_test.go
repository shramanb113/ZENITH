package ranking

import (
	"reflect"
	"testing"
)

func TestBM25QueryWeighted(t *testing.T) {
	s := NewBM25Scorer(BM25Params{})
	s.Index(1, []string{"alpha", "beta", "gamma"})
	s.Index(2, []string{"beta", "delta"})
	s.Index(3, []string{"gamma", "epsilon"})

	plain := s.Query([]string{"alpha", "beta", "beta"})
	same := s.QueryWeighted([]WeightedTerm{{"alpha", 1}, {"beta", 1}, {"beta", 1}})
	if !reflect.DeepEqual(plain, same) {
		t.Fatalf("weight 1 must be bit-identical: %v vs %v", plain, same)
	}
	full := s.Query([]string{"alpha"})
	half := s.QueryWeighted([]WeightedTerm{{"alpha", 0.5}})
	if len(half) != 1 || half[0].Score != full[0].Score*0.5 {
		t.Fatalf("half weight = %v, full = %v", half, full)
	}
}
