package metrics

import (
	"math"
	"math/rand"
	"slices"
	"sort"
)

// Rel is the graded relevance of each document for one query; absent or 0 = not relevant.
type Rel map[string]int

// Binary returns rel with every relevant grade set to 1, the gain that
// internal/core/index's TestBEIR uses.
func Binary(rel Rel) Rel {
	out := Rel{}
	for id, g := range rel {
		if g > 0 {
			out[id] = 1
		}
	}
	return out
}

// topK removes repeated ids, keeping the first, then cuts to k.
func topK(ranked []string, k int) []string {
	seen := make(map[string]bool, len(ranked))
	out := make([]string, 0, min(k, len(ranked)))
	for _, id := range ranked {
		if len(out) >= k {
			break
		}
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}

func relevant(rel Rel) (grades []int) {
	for _, g := range rel {
		if g > 0 {
			grades = append(grades, g)
		}
	}
	return grades
}

func hits(ranked []string, rel Rel, k int) (n int) {
	for _, id := range topK(ranked, k) {
		if rel[id] > 0 {
			n++
		}
	}
	return n
}

// NDCG is DCG@k over the best possible DCG@k. Gain is the grade, discount log2(rank+1).
func NDCG(ranked []string, rel Rel, k int) float64 {
	dcg := 0.0
	for i, id := range topK(ranked, k) {
		if g := rel[id]; g > 0 {
			dcg += float64(g) / math.Log2(float64(i+2))
		}
	}
	grades := relevant(rel)
	slices.SortFunc(grades, func(a, b int) int { return b - a })
	ideal := 0.0
	for i := 0; i < len(grades) && i < k; i++ {
		ideal += float64(grades[i]) / math.Log2(float64(i+2))
	}
	if ideal == 0 {
		return 0
	}
	return dcg / ideal
}

// Recall is the share of relevant documents found in the first k.
func Recall(ranked []string, rel Rel, k int) float64 {
	total := len(relevant(rel))
	if total == 0 {
		return 0
	}
	return float64(hits(ranked, rel, k)) / float64(total)
}

// Precision divides by k, even for a short list.
func Precision(ranked []string, rel Rel, k int) float64 {
	if k <= 0 {
		return 0
	}
	return float64(hits(ranked, rel, k)) / float64(k)
}

// MRR is 1/rank of the first relevant document within k, else 0.
func MRR(ranked []string, rel Rel, k int) float64 {
	for i, id := range topK(ranked, k) {
		if rel[id] > 0 {
			return 1 / float64(i+1)
		}
	}
	return 0
}

// Hit is 1 if any relevant document is in the first k, else 0.
func Hit(ranked []string, rel Rel, k int) float64 {
	if hits(ranked, rel, k) > 0 {
		return 1
	}
	return 0
}

// PairedBootstrap returns the mean of b-a and its 95% interval. a and b hold
// one score per query, in the same query order. The seed makes it repeatable.
func PairedBootstrap(a, b []float64, rounds int, seed int64) (mean, lo, hi float64) {
	n := min(len(a), len(b))
	if n == 0 || rounds <= 0 {
		return 0, 0, 0
	}
	diff := make([]float64, n)
	for i := range diff {
		diff[i] = b[i] - a[i]
		mean += diff[i]
	}
	mean /= float64(n)
	rng := rand.New(rand.NewSource(seed))
	means := make([]float64, rounds)
	for r := range means {
		s := 0.0
		for range n {
			s += diff[rng.Intn(n)]
		}
		means[r] = s / float64(n)
	}
	sort.Float64s(means)
	return mean, means[int(0.025*float64(rounds))], means[min(rounds-1, int(0.975*float64(rounds)))]
}
