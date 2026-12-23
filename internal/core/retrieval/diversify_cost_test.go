package retrieval

import (
	"math/rand"
	"strconv"
	"strings"
	"testing"
)

// randomHits draws from a small vocabulary, so that overlaps, ties and near
// duplicates are all common.
func randomHits(r *rand.Rand, n int) []Hit {
	vocab := strings.Fields("Alpha alpha, beta (gamma) delta. epsilon zeta eta theta iota kappa")
	hits := make([]Hit, n)
	for i := range hits {
		words := make([]string, r.Intn(12))
		for j := range words {
			words[j] = vocab[r.Intn(len(vocab))]
		}
		hits[i] = Hit{ID: strconv.Itoa(i), Text: strings.Join(words, " ")}
	}
	return hits
}

// Passing JaccardSimilarity in takes the pair-by-pair path, so the default path
// has to agree with it exactly.
func TestDefaultSimilarity_SameOutputAsPairwise(t *testing.T) {
	r := rand.New(rand.NewSource(1))
	for round := 0; round < 300; round++ {
		hits := randomHits(r, 1+r.Intn(25))
		k := 1 + r.Intn(len(hits))
		for _, lambda := range []float64{0, 0.01, 0.5, 0.9, 1, 2} {
			if got, want := ids(Diversify(hits, k, lambda, nil)), ids(Diversify(hits, k, lambda, JaccardSimilarity)); got != want {
				t.Fatalf("round %d, lambda %v: Diversify = %s, want %s", round, lambda, got, want)
			}
		}
		for _, threshold := range []float64{0.2, 0.8, 1} {
			if got, want := ids(DropNearDuplicates(hits, threshold, nil)), ids(DropNearDuplicates(hits, threshold, JaccardSimilarity)); got != want {
				t.Fatalf("round %d, threshold %v: DropNearDuplicates = %s, want %s", round, threshold, got, want)
			}
		}
	}
}

// With lambda 1 similarity cannot change the order, so none is computed.
func TestDiversify_LambdaOneComparesNothing(t *testing.T) {
	hits := randomHits(rand.New(rand.NewSource(2)), 20)
	calls := 0
	got := Diversify(hits, 5, 1, func(Hit, Hit) float64 { calls++; return 1 })
	if calls != 0 {
		t.Errorf("similarity called %d times", calls)
	}
	if ids(got) != ids(hits[:5]) {
		t.Errorf("got %s, want %s", ids(got), ids(hits[:5]))
	}
}

// A word set is built once per hit, not once per comparison.
func TestWordSetsBuiltOncePerHit(t *testing.T) {
	hits := randomHits(rand.New(rand.NewSource(3)), 30)
	once := testing.AllocsPerRun(10, func() {
		for _, h := range hits {
			wordSet(h.Text)
		}
	})
	for name, f := range map[string]func(){
		"Diversify":          func() { Diversify(hits, len(hits), 0.5, nil) },
		"DropNearDuplicates": func() { DropNearDuplicates(hits, 0.99, nil) },
	} {
		// Room for the slices the functions themselves need.
		if got := testing.AllocsPerRun(10, f); got > once+20 {
			t.Errorf("%s: %.0f allocations, building each word set once takes %.0f", name, got, once)
		}
	}
}
