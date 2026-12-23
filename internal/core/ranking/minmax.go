package ranking

import (
	"cmp"
	"slices"
)

// MinMaxFuser fuses the lists by score instead of rank:
//
//	score(d) = Alpha*norm(vector) + (1-Alpha)*norm(keyword)
//
// where norm is min-max over this query's list, and a document missing from a
// list gets 0 from it. A list whose scores are all equal gives each 1. Without
// a vector list the keyword side is all there is, so Alpha is taken as 0.
//
// It is experimental: RRFRanker is what ships.
type MinMaxFuser struct {
	Alpha float64 // weight of the vector side; the keyword side has 1-Alpha
	TopN  int     // returnable results cap; 0 = 10
	// KeywordBase, when above 0, is subtracted from every keyword score that
	// reaches it. The engine lifts BM25 hits by such a constant to order them
	// before other matches, and normalising has to see the scores without it.
	KeywordBase float64
}

// Score implements Scorer.
func (f MinMaxFuser) Score(keywordIDs []uint64, keywordScores map[uint64]float64, vectorIDs []uint64,
	vectorScores map[uint64]float64, idMapping IDLookup) []ScoredResult {
	return f.ScoreWithList(keywordIDs, keywordScores, vectorIDs, vectorScores, nil, 0, idMapping)
}

// ScoreWithList is Score with a third list: each document in it has 1 added to
// its normalised keyword score when weight is above 0. Its order and the size
// of the weight do not count.
func (f MinMaxFuser) ScoreWithList(keywordIDs []uint64, keywordScores map[uint64]float64, vectorIDs []uint64,
	vectorScores map[uint64]float64, list []uint64, weight float64, idMapping IDLookup) []ScoredResult {
	scores := f.ScoreAll(keywordIDs, keywordScores, vectorIDs, vectorScores, list, weight, idMapping)
	out := make([]ScoredResult, 0, len(scores))
	for id, s := range scores {
		out = append(out, ScoredResult{ID: idMapping(id), Score: s})
	}
	slices.SortFunc(out, func(a, b ScoredResult) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), cmp.Compare(a.ID, b.ID))
	})
	topN := f.TopN
	if topN == 0 {
		topN = defaultTopN
	}
	return out[:min(topN, len(out))]
}

// ScoreAll is the fused score of every candidate, keyed by id and with no
// top-N cut.
func (f MinMaxFuser) ScoreAll(keywordIDs []uint64, keywordScores map[uint64]float64, vectorIDs []uint64,
	vectorScores map[uint64]float64, list []uint64, weight float64, _ IDLookup) map[uint64]float64 {
	alpha := f.Alpha
	if len(vectorIDs) == 0 {
		alpha = 0
	}
	out := make(map[uint64]float64, max(len(keywordIDs), len(vectorIDs)))
	addNormalised(out, keywordIDs, 1-alpha, func(id uint64) float64 {
		s := keywordScores[id]
		if f.KeywordBase > 0 && s >= f.KeywordBase {
			s -= f.KeywordBase
		}
		return s
	})
	addNormalised(out, vectorIDs, alpha, func(id uint64) float64 { return vectorScores[id] })
	if weight > 0 {
		for _, id := range list {
			out[id] += 1 - alpha
		}
	}
	return out
}

// addNormalised adds weight times each id's min-max normalised score to out.
func addNormalised(out map[uint64]float64, ids []uint64, weight float64, score func(uint64) float64) {
	if len(ids) == 0 {
		return
	}
	lo, hi := score(ids[0]), score(ids[0])
	for _, id := range ids[1:] {
		s := score(id)
		lo, hi = min(lo, s), max(hi, s)
	}
	for _, id := range ids {
		n := 1.0
		if hi > lo {
			n = (score(id) - lo) / (hi - lo)
		}
		out[id] += weight * n
	}
}
