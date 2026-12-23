package index

import (
	"cmp"
	"slices"

	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// Grouped fusion.
//
// A long document is stored as passages, so its keyword hit can be in one and
// its vector hit in another, and neither passage ranks high on both lists.
// Grouping scores the document as one candidate: its evidence is combined
// before rank fusion, and it is returned as its best passage.

// GroupFunc names the group a stored passage belongs to; ok=false leaves it on
// its own. It is called with the engine lock held, so it must not call back
// into the engine. attrs is the engine's own map: it must not be modified or
// kept.
type GroupFunc func(id string, attrs Attrs) (key string, ok bool)

// Aggregate is how a group's keyword score is made from its passages'. Its
// vector score is always its best passage's.
type Aggregate int

const (
	AggMax     Aggregate = iota // the best passage's keyword score
	AggSumBM25                  // the passages' BM25 added up
)

// maxGroupRest bounds the passages reported besides a group's best one, so that
// one very long document does not fill the results and the query cache.
const maxGroupRest = 99

// partScorer is the part of a ranker that scores every candidate passage, which
// is how a group's best passage is told.
type partScorer interface {
	ScoreAll(keywordIDs []uint64, keywordScores map[uint64]float64, vectorIDs []uint64,
		vectorScores map[uint64]float64, list []uint64, weight float64, idMapping ranking.IDLookup) map[uint64]float64
}

// memoNames resolves each id once. For a document in a segment a name costs a
// search and a decode, and grouped fusion asks for it at every step.
func memoNames(lookup ranking.IDLookup) ranking.IDLookup {
	names := make(map[uint64]string)
	return func(id uint64) string {
		name, ok := names[id]
		if !ok {
			name = lookup(id)
			names[id] = name
		}
		return name
	}
}

// groupScores folds the candidates' scores into one entry per group, keyed by
// the group's best passage: the one that would rank highest on its own. The
// ranker then fuses groups exactly as it fuses passages. members maps a best
// passage's id to the group's other passages, best first.
func (e *Engine) groupScores(w Weights, scorer ranking.Scorer, kwRank, bm25ByID, vScores map[uint64]float64,
	ident identList, name ranking.IDLookup) (kw, vec, bm25 map[uint64]float64, grouped identList, members map[string][]uint64) {
	kwIDs := make([]uint64, 0, len(kwRank))
	for id := range kwRank {
		kwIDs = append(kwIDs, id)
	}
	vcIDs := make([]uint64, 0, len(vScores))
	all := slices.Clone(kwIDs)
	for id := range vScores {
		vcIDs = append(vcIDs, id)
		if _, ok := kwRank[id]; !ok {
			all = append(all, id)
		}
	}

	var alone map[uint64]float64 // each passage's own fused score
	if ps, ok := scorer.(partScorer); ok {
		var list []uint64
		if len(ident.docs) > 0 {
			list = ident.ordered(bm25ByID, vScores, name)
		}
		alone = ps.ScoreAll(kwIDs, kwRank, vcIDs, vScores, list, ident.weight, name)
	}

	groups := make(map[string][]uint64)
	var units [][]uint64
	for _, id := range all {
		if key, ok := w.Group(name(id), e.attrs[id]); ok {
			groups[key] = append(groups[key], id)
		} else {
			units = append(units, []uint64{id})
		}
	}
	for _, g := range groups {
		slices.SortFunc(g, func(a, b uint64) int {
			return cmp.Or(
				cmp.Compare(alone[b], alone[a]),
				cmp.Compare(vScores[b], vScores[a]),
				cmp.Compare(kwRank[b], kwRank[a]),
				cmp.Compare(name(a), name(b)))
		})
		units = append(units, g)
	}

	kw = make(map[uint64]float64, len(units))
	vec = make(map[uint64]float64, len(units))
	bm25 = make(map[uint64]float64, len(units))
	grouped = identList{docs: make(map[uint64]struct{}), weight: ident.weight}
	members = make(map[string][]uint64)
	for _, g := range units {
		best := g[0]
		var top, maxBM25, sumBM25 float64
		for _, id := range g {
			top = max(top, kwRank[id])
			if _, ok := kwRank[id]; ok {
				maxBM25 = max(maxBM25, bm25ByID[id])
				sumBM25 += bm25ByID[id]
			}
			if s, ok := vScores[id]; ok && s > vec[best] {
				vec[best] = s
			}
			if _, ok := ident.docs[id]; ok {
				grouped.docs[best] = struct{}{}
			}
		}
		score := maxBM25
		if w.GroupAgg == AggSumBM25 {
			score = sumBM25
			if sumBM25 > 0 {
				top = 1.0 + sumBM25 // buildKwRank's scale for a BM25 hit
			}
		}
		if top > 0 {
			kw[best] = top
		}
		if score > 0 {
			bm25[best] = score
		}
		if len(g) > 1 {
			members[name(best)] = g[1:]
		}
	}
	return kw, vec, bm25, grouped, members
}

// restNames are the ids of a group's other passages.
func restNames(ids []uint64, name ranking.IDLookup) []string {
	if len(ids) == 0 {
		return nil
	}
	out := make([]string, 0, min(len(ids), maxGroupRest))
	for _, id := range ids[:cap(out)] {
		out = append(out, name(id))
	}
	return out
}
