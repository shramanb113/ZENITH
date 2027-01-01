package index

import (
	"math"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// Rare words over whole files.
//
// A question's distinctive words can be spread over several passages of a file,
// or stand only in its path, so that no passage ranks high on them. Each file
// among the candidates is scored by the rare query words found anywhere in it,
// and the files so scored form a third ranked list for rank fusion.

// A query word is rare when at most this share of the candidate files holds it,
// or at most rareFiles of them in a small index.
const (
	rareFileShare = 0.1
	rareFiles     = 2
)

// fileList is the third list: the best passage of each candidate file holding a
// rare query word, scored by the words' summed inverse document frequency over
// the candidate files. kw and vec are keyed by each group's best passage, and
// members lists its other passages. Engine.mu held.
func (e *Engine) fileList(query string, w Weights, kw, vec map[uint64]float64,
	members map[string][]uint64, name ranking.IDLookup) identList {
	terms := dedupe(e.analyzedTerms(query))
	if len(terms) == 0 {
		return identList{}
	}
	holding := make([]map[uint64]bool, len(terms)) // the passages with each term
	for i, t := range terms {
		holding[i] = make(map[uint64]bool)
		for _, r := range e.bm25.QueryWeighted([]ranking.WeightedTerm{{Term: t, Weight: 1}}) {
			holding[i][r.DocID] = true
		}
	}

	held := make(map[uint64][]int) // a file's best passage -> the terms it has
	df := make([]int, len(terms))
	files := 0
	seen := make(map[uint64]bool, len(kw)+len(vec))
	visit := func(best uint64) {
		if seen[best] {
			return
		}
		seen[best] = true
		path, ok := w.FilePath(name(best), e.attrs[best])
		if !ok {
			return
		}
		files++
		inPath := make(map[string]bool)
		for _, t := range e.analyzedTerms(pathSeparators.Replace(path)) {
			inPath[t] = true
		}
		group := append([]uint64{best}, members[name(best)]...)
		for i, t := range terms {
			has := inPath[t]
			for _, id := range group {
				has = has || holding[i][id]
			}
			if has {
				held[best] = append(held[best], i)
				df[i]++
			}
		}
	}
	for id := range kw {
		visit(id)
	}
	for id := range vec {
		visit(id)
	}

	limit := max(rareFiles, int(rareFileShare*float64(files)))
	list := identList{docs: make(map[uint64]struct{}), weight: w.FileList, score: make(map[uint64]float64)}
	for id, has := range held {
		for _, i := range has { // in term order, so the sum is the same every time
			if df[i] <= limit {
				list.docs[id] = struct{}{}
				list.score[id] += math.Log(1 + (float64(files-df[i])+0.5)/(float64(df[i])+0.5))
			}
		}
	}
	return list
}

var pathSeparators = strings.NewReplacer("/", " ", `\`, " ", ".", " ", "_", " ", "-", " ")
