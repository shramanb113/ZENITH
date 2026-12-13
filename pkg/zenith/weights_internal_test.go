package zenith

import (
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/index"
)

// A question is judged mostly by meaning; one or two words are looked up as
// keywords. A caller who sets a weight is always obeyed.
func TestWeightsFor_QuestionsLeanOnMeaningKeywordsKeepTheDefault(t *testing.T) {
	q := weightsFor("how does a b-tree split a node", index.Weights{})
	if q.Vector != questionVectorWeight {
		t.Fatalf("question vector weight = %v, want %v", q.Vector, float64(questionVectorWeight))
	}
	for _, kw := range []string{"bloom", "bloom filter", "  lamport  ", ""} {
		if got := weightsFor(kw, index.Weights{}); got.Vector != 0 {
			t.Errorf("%q vector weight = %v, want the engine default (0)", kw, got.Vector)
		}
	}
	set := weightsFor("how does a b-tree split a node", index.Weights{Vector: 3, Phonetic: 0.2, RRF: 10})
	if set != (index.Weights{Vector: 3, Phonetic: 0.2, RRF: 10}) {
		t.Fatalf("caller-set weights were changed: %+v", set)
	}
	partly := weightsFor("how does a b-tree split a node", index.Weights{Phonetic: 0.2})
	if partly.Vector != questionVectorWeight || partly.Phonetic != 0.2 {
		t.Fatalf("a caller setting only phonetic: %+v", partly)
	}
}
