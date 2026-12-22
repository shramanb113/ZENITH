package metrics

import (
	"math"
	"testing"
)

func near(t *testing.T, name string, got, want float64) {
	t.Helper()
	if math.IsNaN(got) || math.Abs(got-want) > 1e-9 {
		t.Errorf("%s = %v, want %v", name, got, want)
	}
}

func TestPerfectRankingScoresOne(t *testing.T) {
	rel := Rel{"a": 2, "b": 1}
	ranked := []string{"a", "b", "c"}
	near(t, "NDCG", NDCG(ranked, rel, 10), 1)
	near(t, "Recall", Recall(ranked, rel, 10), 1)
	near(t, "MRR", MRR(ranked, rel, 10), 1)
	near(t, "Hit", Hit(ranked, rel, 10), 1)
}

func TestNDCGRelevantAtRanksTwoAndThree(t *testing.T) {
	rel := Rel{"a": 1, "b": 1}
	got := NDCG([]string{"x", "a", "b"}, rel, 10)
	want := (1/math.Log2(3) + 1/math.Log2(4)) / (1 + 1/math.Log2(3))
	near(t, "NDCG", got, want)
}

func TestNDCGUsesGradeAsGain(t *testing.T) {
	rel := Rel{"a": 2, "b": 1}
	got := NDCG([]string{"b", "a"}, rel, 10)
	want := (1 + 2/math.Log2(3)) / (2 + 1/math.Log2(3))
	near(t, "graded NDCG", got, want)
	near(t, "binary NDCG", NDCG([]string{"b", "a"}, Binary(rel), 10), 1)
}

func TestCutoffAndPrecision(t *testing.T) {
	rel := Rel{"a": 1, "b": 1}
	ranked := []string{"x", "a", "b"}
	near(t, "Recall@2", Recall(ranked, rel, 2), 0.5)
	near(t, "Precision@3", Precision(ranked, rel, 3), 2.0/3)
	near(t, "Precision short list", Precision([]string{"a"}, rel, 4), 0.25)
	near(t, "MRR", MRR(ranked, rel, 10), 0.5)
	near(t, "MRR beyond k", MRR(ranked, rel, 1), 0)
}

func TestEmptyAndUnjudgedScoreZero(t *testing.T) {
	for name, in := range map[string]struct {
		ranked []string
		rel    Rel
	}{
		"empty ranking": {nil, Rel{"a": 1}},
		"no relevant":   {[]string{"a"}, Rel{}},
		"only grade 0":  {[]string{"a"}, Rel{"a": 0}},
	} {
		near(t, name+" NDCG", NDCG(in.ranked, in.rel, 10), 0)
		near(t, name+" Recall", Recall(in.ranked, in.rel, 10), 0)
		near(t, name+" Precision", Precision(in.ranked, in.rel, 10), 0)
		near(t, name+" MRR", MRR(in.ranked, in.rel, 10), 0)
		near(t, name+" Hit", Hit(in.ranked, in.rel, 10), 0)
	}
}

func TestDuplicateIDCountsOnce(t *testing.T) {
	rel := Rel{"a": 1, "b": 1}
	ranked := []string{"a", "a", "b"}
	near(t, "Recall", Recall(ranked, rel, 10), 1)
	near(t, "Precision", Precision(ranked, rel, 2), 1) // duplicate removed before the cut
	near(t, "NDCG", NDCG(ranked, rel, 10), 1)
}

func TestPairedBootstrap(t *testing.T) {
	a := []float64{0.1, 0.5, 0.9, 0.3}
	mean, lo, hi := PairedBootstrap(a, a, 200, 1)
	near(t, "mean", mean, 0)
	near(t, "lo", lo, 0)
	near(t, "hi", hi, 0)

	b := []float64{0.2, 0.6, 1.0, 0.4}
	mean, lo, hi = PairedBootstrap(a, b, 200, 1)
	near(t, "shift mean", mean, 0.1)
	near(t, "shift lo", lo, 0.1)
	near(t, "shift hi", hi, 0.1)

	mean, lo, hi = PairedBootstrap(nil, nil, 200, 1)
	near(t, "empty", mean+lo+hi, 0)
}
