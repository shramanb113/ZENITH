package retrieval

import "strings"

// Similarity returns how alike two hits are in [0,1]; 1 means interchangeable.
type Similarity func(a, b Hit) float64

// JaccardSimilarity compares the sets of lower-cased words of two hits. It
// needs no embeddings, so it works for every index, including BM25-only ones.
func JaccardSimilarity(a, b Hit) float64 {
	return jaccard(wordSet(a.Text), wordSet(b.Text))
}

func jaccard(wa, wb map[string]struct{}) float64 {
	if len(wa) == 0 && len(wb) == 0 {
		return 1
	}
	inter := 0
	for w := range wa {
		if _, ok := wb[w]; ok {
			inter++
		}
	}
	union := len(wa) + len(wb) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// pairSimilarity compares hits by index. With a nil sim it is
// JaccardSimilarity over word sets built once per hit.
func pairSimilarity(hits []Hit, sim Similarity) func(i, j int) float64 {
	if sim != nil {
		return func(i, j int) float64 { return sim(hits[i], hits[j]) }
	}
	sets := make([]map[string]struct{}, len(hits))
	for i, h := range hits {
		sets[i] = wordSet(h.Text)
	}
	return func(i, j int) float64 { return jaccard(sets[i], sets[j]) }
}

func wordSet(s string) map[string]struct{} {
	m := make(map[string]struct{})
	for _, w := range strings.Fields(strings.ToLower(s)) {
		m[strings.Trim(w, ".,;:!?\"'()[]")] = struct{}{}
	}
	return m
}

// Diversify picks up to k hits by Maximal Marginal Relevance: each pick
// maximises lambda*relevance - (1-lambda)*similarity-to-what-is-already-picked.
// Relevance comes from input rank (best first), so scores from different
// retrievers need not be comparable. lambda=1 keeps the input order; lower
// values trade relevance for variety. A nil sim uses JaccardSimilarity. The
// input slice is not modified.
func Diversify(hits []Hit, k int, lambda float64, sim Similarity) []Hit {
	if len(hits) == 0 || k <= 0 {
		return nil
	}
	if lambda < 0 {
		lambda = 0
	}
	if lambda > 1 {
		lambda = 1
	}
	if k > len(hits) {
		k = len(hits)
	}
	// Similarity has no weight at lambda 1, so the input order is the answer.
	if lambda == 1 {
		return append([]Hit(nil), hits[:k]...)
	}
	similarity := pairSimilarity(hits, sim)
	n := len(hits)
	rel := func(i int) float64 { return 1 - float64(i)/float64(n) }

	picked := make([]int, 0, k)
	used := make([]bool, n)
	for len(picked) < k {
		best, bestScore := -1, 0.0
		for i := 0; i < n; i++ {
			if used[i] {
				continue
			}
			maxSim := 0.0
			for _, p := range picked {
				if s := similarity(i, p); s > maxSim {
					maxSim = s
				}
			}
			score := lambda*rel(i) - (1-lambda)*maxSim
			if best == -1 || score > bestScore {
				best, bestScore = i, score
			}
		}
		used[best] = true
		picked = append(picked, best)
	}
	out := make([]Hit, len(picked))
	for i, p := range picked {
		out[i] = hits[p]
	}
	return out
}

// DropNearDuplicates removes every hit whose similarity to an earlier kept hit
// is at least threshold, so the best-ranked passage of each cluster of
// repeats survives. Order is preserved. A threshold <= 0 disables dropping; a
// nil sim uses JaccardSimilarity.
func DropNearDuplicates(hits []Hit, threshold float64, sim Similarity) []Hit {
	if threshold <= 0 || len(hits) < 2 {
		return hits
	}
	similarity := pairSimilarity(hits, sim)
	kept := make([]Hit, 0, len(hits))
	keptAt := make([]int, 0, len(hits))
	for i, h := range hits {
		dup := false
		for _, k := range keptAt {
			if similarity(i, k) >= threshold {
				dup = true
				break
			}
		}
		if !dup {
			kept = append(kept, h)
			keptAt = append(keptAt, i)
		}
	}
	return kept
}
