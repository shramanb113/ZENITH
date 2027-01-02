package index

import (
	"context"
	"fmt"
	"math"
	"math/rand"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// oldLexicalPass is lexicalPass as it was before row accumulation.
func oldLexicalPass(e *Engine, queryTerms []ranking.WeightedTerm, phoneticWeight float64) map[uint64]float64 {
	keywordScores := make(map[uint64]float64)
	cap := e.prefixCap()
	for _, qt := range queryTerms {
		token := qt.Term
		Q := len(token)
		var frags []string
		if Q >= 3 {
			frags = generateEdgeNgrams(token)
		} else {
			frags = []string{token}
		}
		for _, frag := range frags {
			if cap > 0 && len(frag) < Q && e.fragCount(frag) > cap {
				continue
			}
			w := (float64(len(frag)) / float64(Q)) * 100.0 * qt.Weight
			e.eachFragDoc(frag, func(id uint64) { keywordScores[id] += w })
		}
		if phon := analysis.Soundex(token); phon != "" {
			w := phoneticWeight * qt.Weight
			e.eachPhonDoc(phon, func(id uint64) { keywordScores[id] += w })
		}
		if Q >= 2 && qt.Weight >= 1 {
			for _, match := range e.fuzzyMatches(token) {
				if match.Distance == 0 {
					continue
				}
				w := 60.0 / float64(match.Distance)
				e.eachFragDoc(match.Word, func(id uint64) { keywordScores[id] += w })
			}
		}
	}
	return keywordScores
}

// oldSearch is the search pipeline over the old lexical pass, with BM25 scored
// document by document (ScoreDocsWeighted, a path that shares no accumulator).
// WordVectors must be off: it does no neural expansion.
func oldSearch(t *testing.T, e *Engine, query string, f *Filter) []SearchResponse {
	t.Helper()
	ctx := context.Background()
	e.mu.RLock()
	defer e.mu.RUnlock()

	var terms []ranking.WeightedTerm
	seen := map[string]bool{}
	for _, tk := range e.analyzer.(analysis.QueryAnalyzer).AnalyzeQuery(query) {
		w := 1.0
		switch tk.Type {
		case analysis.SYNONYM:
			w = e.config.SynonymWeight
		case analysis.USER_SYNONYM:
			w = userSynonymWeight
		}
		if w <= 0 {
			continue
		}
		if seen[tk.Term] {
			t.Skipf("query %q repeats a term", query)
		}
		seen[tk.Term] = true
		terms = append(terms, ranking.WeightedTerm{Term: tk.Term, Weight: w})
	}
	if len(terms) == 0 {
		return nil
	}

	e.inverted.RLock()
	e.phonetics.RLock()
	want := oldLexicalPass(e, terms, e.config.PhoneticWeight)
	got, err := e.lexicalPass(ctx, terms, e.config.PhoneticWeight)
	e.phonetics.RUnlock()
	e.inverted.RUnlock()
	if err != nil {
		t.Fatal(err)
	}
	sameBits(t, "lexical "+query, want, got)

	var ids []uint64
	for id := range e.attrsAndDocs() {
		ids = append(ids, id)
	}
	bm25 := e.bm25.ScoreDocsWeighted(ids, terms)
	sameBits(t, "bm25 "+query, bm25, e.bm25.ScoresWeighted(terms))

	e.filterCandidates(f.pred(), want)
	var allowed map[uint64]struct{}
	if phrases := e.analyzePhrases(query); len(phrases) > 0 {
		allowed = e.phraseDocs(phrases, f.pred())
		if len(allowed) == 0 {
			return nil
		}
		keepOnly(want, allowed)
		keepOnly(bm25, allowed)
	}
	vec, err := embedding.EmbedQuery(ctx, e.embedder, query)
	if err != nil {
		t.Fatal(err)
	}
	queryVec := normalizeVector(vec)
	var vScores map[uint64]float64
	if allowed != nil {
		vScores = e.vectorScoresOf(queryVec, allowed)
	} else if vScores, err = e.vectorPass(ctx, queryVec, f); err != nil {
		t.Fatal(err)
	}
	out, err := e.rankAndFuse(ctx, query, want, bm25, vScores, e.scorer, identList{}, Weights{})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// attrsAndDocs is the set of live internal ids.
func (e *Engine) attrsAndDocs() map[uint64]struct{} {
	out := map[uint64]struct{}{}
	for id := range e.idMapping {
		out[id] = struct{}{}
	}
	if f := e.frozen; f != nil {
		for id := range f.idMapping {
			if f.live(id) {
				out[id] = struct{}{}
			}
		}
	}
	for _, l := range e.segs {
		for row := 0; row < l.seg.NumDocs(); row++ {
			if !l.isDead(row) {
				out[l.seg.DocID(row)] = struct{}{}
			}
		}
	}
	return out
}

func sameBits(t *testing.T, what string, want, got map[uint64]float64) {
	t.Helper()
	if len(want) != len(got) {
		t.Fatalf("%s: %d documents, want %d", what, len(got), len(want))
	}
	for id, w := range want {
		g, ok := got[id]
		if !ok || math.Float64bits(g) != math.Float64bits(w) {
			t.Fatalf("%s: doc %d = %v (present %v), want %v", what, id, g, ok, w)
		}
	}
}

// Random corpora spread over segments, a frozen layer and the delta, with
// deleted and replaced documents: the search equals the old pipeline, in order
// and score, with filters and quoted phrases.
func TestLexicalRows_MatchesOldPipeline(t *testing.T) {
	ctx := context.Background()
	queries := append([]string{
		`"search index"`, `"vector embedding" database`, `cluster "crash recovery"`, `kube`, `phonetik`,
	}, diffQueries...)
	compared := 0
	for trial := 0; trial < 12; trial++ {
		r := rand.New(rand.NewSource(int64(trial)))
		e := diffEngine()
		e.config.WordVectors = false
		if trial%2 == 0 {
			e.embedder = noVecEmbedder{}
		}
		if trial%3 == 0 {
			e.scorer = ranking.NewWeightedRRFRanker(e.config.RRFConstant, e.config.MaxResults, 1, e.config.VectorWeight)
		}
		path := filepath.Join(t.TempDir(), "rows.db")
		next := 0
		add := func(id int) {
			attrs := Attrs{"tenant": {Kind: AttrString, S: []string{"a", "b"}[r.Intn(2)]}}
			if err := e.AddDoc(ctx, BatchDoc{ID: fmt.Sprintf("d%d", id), Text: diffText(r), Attrs: attrs}); err != nil {
				t.Fatal(err)
			}
		}
		churn := func(n int) {
			for i := 0; i < n; i++ {
				switch k := r.Intn(8); {
				case k == 0 && next > 0:
					_ = e.Remove(ctx, fmt.Sprintf("d%d", r.Intn(next)))
				case k == 1 && next > 0:
					add(r.Intn(next))
				default:
					add(next)
					next++
				}
			}
		}
		check := func(stage string) {
			for _, q := range queries {
				for _, f := range []*Filter{nil, {Pred: tenantPred("a")}} {
					want := oldSearch(t, e, q, f)
					got, err := e.SearchFiltered(ctx, q, f)
					if err != nil {
						t.Fatal(err)
					}
					if len(want) != len(got) {
						t.Fatalf("trial %d %s %q: %d results, want %d", trial, stage, q, len(got), len(want))
					}
					for i := range want {
						if want[i].ID != got[i].ID || want[i].Score != got[i].Score {
							t.Fatalf("trial %d %s %q: result %d = %+v, want %+v", trial, stage, q, i, got[i], want[i])
						}
					}
					compared += len(got)
				}
			}
		}
		churn(40 + r.Intn(80))
		check("delta")
		for s := 0; s < 1+r.Intn(3); s++ {
			if err := e.Save(path); err != nil {
				t.Fatal(err)
			}
			churn(20 + r.Intn(60))
			check(fmt.Sprintf("segments %d", s))
		}
		e.mu.Lock()
		e.freezeLocked()
		e.mu.Unlock()
		churn(30)
		check("frozen")
		e.Close()
	}
	if compared == 0 {
		t.Fatal("nothing compared")
	}
}

// Benchmarks at the two scales of the launch plan, flushed to a segment (what an
// opened index looks like) and unflushed.
func BenchmarkLexicalScale(b *testing.B) {
	for _, docs := range []int{20000, 100000} {
		for _, layout := range []string{"segments", "delta"} {
			b.Run(fmt.Sprintf("docs=%d/%s", docs, layout), func(b *testing.B) {
				eng, words := buildLexEngine(b, docs, 30000)
				defer eng.Close()
				if layout == "segments" {
					if err := eng.Save(filepath.Join(b.TempDir(), "bench.db")); err != nil {
						b.Fatal(err)
					}
				}
				r := rand.New(rand.NewSource(2))
				queries := make([]string, 200)
				for i := range queries {
					queries[i] = words[r.Intn(len(words)/3)] + " " + words[r.Intn(len(words)/3)] + " " + words[r.Intn(50)]
				}
				ctx := context.Background()
				b.ReportAllocs()
				eng.ensureFST() // built lazily: keep the one-off build out of the timing
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if _, err := eng.Search(ctx, queries[i%len(queries)]); err != nil {
						b.Fatal(err)
					}
				}
			})
		}
	}
}
