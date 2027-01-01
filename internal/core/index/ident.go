package index

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// Exact identifier matches.
//
// The analyser splits ERR_TOKEN_EXPIRED into three ordinary words, so a
// document repeating those words can outrank the one holding the constant. The
// documents that hold a query's identifier as a phrase form a third ranked list
// for rank fusion. It only adds score: nothing is removed, unlike a quoted
// phrase.

// defaultIdentWeight is the identifier list's weight when Weights.Ident is
// zero. Zero is off.
const defaultIdentWeight = 0.0

// identCandidateCap is how many keyword candidates, best first, are checked for
// an identifier, so that a common word in one does not re-analyse the index.
const identCandidateCap = 2000

// listScorer is the part of ranking.RRFRanker that takes a third ranked list.
type listScorer interface {
	ScoreWithList(keywordIDs []uint64, keywordScores map[uint64]float64, vectorIDs []uint64,
		vectorScores map[uint64]float64, list []uint64, weight float64, idMapping ranking.IDLookup) []ranking.ScoredResult
}

// identList is the third ranked list of one query; the zero value is none.
type identList struct {
	docs   map[uint64]struct{}
	weight float64
	score  map[uint64]float64 // orders the list ahead of BM25; nil for identifiers
}

func identWeight(w Weights) float64 {
	if w.Ident != 0 {
		return w.Ident
	}
	return defaultIdentWeight
}

// identPhrases returns the analysed terms of each identifier in query.
func (e *Engine) identPhrases(query string) [][]string {
	var out [][]string
	for _, id := range analysis.Identifiers(query) {
		if terms := e.analyzedTerms(id); len(terms) > 0 {
			out = append(out, terms)
		}
	}
	return out
}

// identSignature encodes a query's identifiers ("" when it has none). Like
// phraseSignature it keeps the semantic near-duplicate scan from answering one
// query with another's boosted documents.
func (e *Engine) identSignature(query string) string {
	phrases := e.identPhrases(query)
	if len(phrases) == 0 {
		return ""
	}
	b, _ := json.Marshal(phrases) // [][]string cannot fail to marshal
	return string(b)
}

// identMatches returns the keyword candidates holding any identifier of query.
// Engine.mu held; the caller must not hold e.inverted's lock.
func (e *Engine) identMatches(query string, kwScores map[uint64]float64, bm25 []ranking.BM25Result, weight float64) identList {
	if weight <= 0 {
		return identList{}
	}
	phrases := e.identPhrases(query)
	if len(phrases) == 0 {
		return identList{}
	}
	within := e.identCandidates(kwScores, bm25, identCandidateCap)
	docs := make(map[uint64]struct{})
	for _, ph := range phrases {
		// within has been through the filter already.
		for id := range e.docsWithPhrase(ph, nil, within) {
			docs[id] = struct{}{}
		}
	}
	return identList{docs: docs, weight: weight}
}

// identCandidates is the keyword candidates, or the best limit of them in
// keyword-list order when there are more.
func (e *Engine) identCandidates(kwScores map[uint64]float64, bm25 []ranking.BM25Result, limit int) map[uint64]struct{} {
	ids := make([]uint64, 0, len(kwScores))
	for id := range kwScores {
		ids = append(ids, id)
	}
	if len(ids) > limit {
		rank := buildKwRank(kwScores, bm25Scores(bm25))
		slices.SortFunc(ids, func(a, b uint64) int {
			if d := cmp.Compare(rank[b], rank[a]); d != 0 {
				return d
			}
			return strings.Compare(e.origID(a), e.origID(b))
		})
		ids = ids[:limit]
	}
	out := make(map[uint64]struct{}, len(ids))
	for _, id := range ids {
		out[id] = struct{}{}
	}
	return out
}

func bm25Scores(results []ranking.BM25Result) map[uint64]float64 {
	m := make(map[uint64]float64, len(results))
	for _, r := range results {
		m[r.DocID] = r.Score
	}
	return m
}

// ordered is the list, best score first, then BM25, then vector score, then
// document id.
func (l identList) ordered(bm25ByID, vScores map[uint64]float64, name ranking.IDLookup) []uint64 {
	ids := make([]uint64, 0, len(l.docs))
	for id := range l.docs {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b uint64) int {
		if d := cmp.Compare(l.score[b], l.score[a]); d != 0 {
			return d
		}
		if d := cmp.Compare(bm25ByID[b], bm25ByID[a]); d != 0 {
			return d
		}
		if d := cmp.Compare(vScores[b], vScores[a]); d != 0 {
			return d
		}
		return strings.Compare(name(a), name(b))
	})
	return ids
}
