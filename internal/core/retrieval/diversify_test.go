package retrieval

import "testing"

func ids(hs []Hit) string {
	s := ""
	for i, h := range hs {
		if i > 0 {
			s += ","
		}
		s += h.ID
	}
	return s
}

// The second-ranked hit is a near copy of the first; with room for only two,
// diversity picks the distinct third hit instead.
func TestDiversify_PrefersDistinctOverNearDuplicate(t *testing.T) {
	hits := []Hit{
		{ID: "a", Text: "the quick brown fox jumps over the lazy dog near the river bank"},
		{ID: "a2", Text: "the quick brown fox jumps over the lazy dog near the river"},
		{ID: "b", Text: "quarterly revenue grew twelve percent driven by subscription renewals"},
	}
	got := Diversify(hits, 2, 0.5, nil)
	if ids(got) != "a,b" {
		t.Fatalf("got %s, want a,b", ids(got))
	}
}

// lambda=1 means relevance only: the input order survives untouched.
func TestDiversify_LambdaOneKeepsRankOrder(t *testing.T) {
	hits := []Hit{
		{ID: "a", Text: "same words here"},
		{ID: "b", Text: "same words here"},
		{ID: "c", Text: "same words here"},
	}
	if got := Diversify(hits, 3, 1, nil); ids(got) != "a,b,c" {
		t.Fatalf("got %s, want a,b,c", ids(got))
	}
}

func TestDiversify_EdgeCasesAndNoMutation(t *testing.T) {
	if got := Diversify(nil, 5, 0.5, nil); len(got) != 0 {
		t.Fatalf("empty in, got %v", got)
	}
	hits := []Hit{{ID: "x", Text: "one"}, {ID: "y", Text: "two"}}
	got := Diversify(hits, 10, 0.5, nil)
	if len(got) != 2 {
		t.Fatalf("k larger than input should return everything, got %d", len(got))
	}
	if hits[0].ID != "x" || hits[1].ID != "y" {
		t.Fatal("input slice was reordered")
	}
}

// A caller with embeddings can inject its own similarity.
func TestDiversify_UsesInjectedSimilarity(t *testing.T) {
	hits := []Hit{{ID: "a", Text: "p"}, {ID: "b", Text: "q"}, {ID: "c", Text: "r"}}
	sim := func(x, y Hit) float64 { // a and b are "the same", c is different
		if (x.ID == "a" && y.ID == "b") || (x.ID == "b" && y.ID == "a") {
			return 1
		}
		return 0
	}
	if got := Diversify(hits, 2, 0.5, sim); ids(got) != "a,c" {
		t.Fatalf("got %s, want a,c", ids(got))
	}
}

func TestDropNearDuplicates_KeepsTheBestOfEachCluster(t *testing.T) {
	hits := []Hit{
		{ID: "a", Text: "refund within thirty days to the original payment method"},
		{ID: "b", Text: "refund within thirty days to the original payment method today"},
		{ID: "c", Text: "shipping takes five business days"},
		{ID: "d", Text: "refund within thirty days to the original payment method online"},
	}
	got := DropNearDuplicates(hits, 0.8, nil)
	if ids(got) != "a,c" {
		t.Fatalf("got %v, want a then c", ids(got))
	}
	if len(DropNearDuplicates(hits, 0, nil)) != len(hits) {
		t.Error("threshold 0 must disable dropping")
	}
}
