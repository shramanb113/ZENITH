package ranking

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"testing"
)

// fakeRows is a backing made of blocks of rows (like segments) plus loose
// documents (like the frozen layer), some of each deleted.
type fakeRows struct {
	blocks [][]fakeDoc
	loose  []fakeDoc
}

type fakeDoc struct {
	id   uint64
	tf   map[string]int
	n    int
	dead bool
}

func (f *fakeRows) each(fn func(d fakeDoc)) {
	for _, d := range f.loose {
		if !d.dead {
			fn(d)
		}
	}
	for _, b := range f.blocks {
		for _, d := range b {
			if !d.dead {
				fn(d)
			}
		}
	}
}

func (f *fakeRows) Totals() (docs, totalLen int) {
	f.each(func(d fakeDoc) { docs++; totalLen += d.n })
	return
}

func (f *fakeRows) DocFreq(term string) (df int) {
	f.each(func(d fakeDoc) {
		if d.tf[term] > 0 {
			df++
		}
	})
	return
}

func (f *fakeRows) EachPosting(term string, fn func(uint64, int, int)) {
	f.each(func(d fakeDoc) {
		if d.tf[term] > 0 {
			fn(d.id, d.tf[term], d.n)
		}
	})
}

func (f *fakeRows) TermFreq(id uint64, term string) (tf, n int, ok bool) {
	f.each(func(d fakeDoc) {
		if d.id == id {
			tf, n, ok = d.tf[term], d.n, true
		}
	})
	return
}

func (f *fakeRows) Blocks() int                { return len(f.blocks) }
func (f *fakeRows) BlockRows(b int) int        { return len(f.blocks[b]) }
func (f *fakeRows) RowDocID(b, row int) uint64 { return f.blocks[b][row].id }
func (f *fakeRows) EachLoosePosting(term string, fn func(uint64, int, int)) {
	for _, d := range f.loose {
		if !d.dead && d.tf[term] > 0 {
			fn(d.id, d.tf[term], d.n)
		}
	}
}
func (f *fakeRows) EachRowPosting(b int, term string, fn func(row, tf, docLen int)) {
	for row, d := range f.blocks[b] {
		if !d.dead && d.tf[term] > 0 {
			fn(row, d.tf[term], d.n)
		}
	}
}

// oldQueryWeighted is QueryWeighted as it was before row accumulation.
func oldQueryWeighted(s *BM25Scorer, queryTerms []WeightedTerm) []BM25Result {
	nDocs, _ := s.corpus()
	if len(queryTerms) == 0 || nDocs == 0 {
		return nil
	}
	weights := make(map[string]float64, len(queryTerms))
	terms := make([]string, 0, len(queryTerms))
	for _, t := range queryTerms {
		if _, ok := weights[t.Term]; !ok {
			terms = append(terms, t.Term)
		}
		weights[t.Term] += t.Weight
	}
	sort.Strings(terms)
	avgdl := s.avgdl()
	scores := make(map[uint64]float64)
	for _, term := range terms {
		idf := float64(s.idf(term) * weights[term])
		for _, docID := range s.postings[term] {
			freq := float64(s.termFreqs[docID][term])
			dl := float64(s.docLengths[docID])
			scores[docID] += bm25Term(idf, freq, dl, avgdl, s.k1, s.b)
		}
		if s.back != nil {
			s.back.EachPosting(term, func(docID uint64, tf, docLen int) {
				scores[docID] += bm25Term(idf, float64(tf), float64(docLen), avgdl, s.k1, s.b)
			})
		}
	}
	results := make([]BM25Result, 0, len(scores))
	for docID, sc := range scores {
		if sc > 0 {
			results = append(results, BM25Result{DocID: docID, Score: sc})
		}
	}
	sort.Slice(results, func(i, j int) bool { return results[i].Score > results[j].Score })
	return results
}

func TestBM25_RowAccumulationMatchesOld(t *testing.T) {
	words := []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	r := rand.New(rand.NewSource(7))
	var nextID uint64
	doc := func() (fakeDoc, []string) {
		nextID++
		d := fakeDoc{id: nextID * 0x9E3779B97F4A7C15, tf: map[string]int{}}
		var toks []string
		for i := 0; i <= r.Intn(20); i++ {
			w := words[r.Intn(1+r.Intn(len(words)))]
			d.tf[w]++
			d.n++
			toks = append(toks, w)
		}
		d.dead = r.Intn(6) == 0
		return d, toks
	}
	for trial := 0; trial < 300; trial++ {
		s := NewBM25Scorer(BM25Params{})
		back := &fakeRows{}
		for i := r.Intn(30); i > 0; i-- {
			d, toks := doc()
			s.Index(d.id, toks)
		}
		for i := r.Intn(10); i > 0; i-- {
			d, _ := doc()
			back.loose = append(back.loose, d)
		}
		for b := r.Intn(4); b > 0; b-- {
			var block []fakeDoc
			for i := r.Intn(40); i > 0; i-- {
				d, _ := doc()
				block = append(block, d)
			}
			back.blocks = append(back.blocks, block)
		}
		// A backing with rows, one without, and none.
		for name, b := range map[string]BM25Backing{"rows": back, "plain": struct{ BM25Backing }{back}, "none": nil} {
			s.SetBacking(b)
			var q []WeightedTerm
			for i := r.Intn(5); i > 0; i-- {
				q = append(q, WeightedTerm{Term: words[r.Intn(len(words))], Weight: []float64{1, 0.4, 0.1}[r.Intn(3)]})
			}
			if r.Intn(4) == 0 {
				q = append(q, WeightedTerm{Term: "absent", Weight: 1})
			}
			want := oldQueryWeighted(s, q)
			for call := 0; call < 2; call++ { // the second reuses pooled buffers
				got := s.ScoresWeighted(q)
				list := s.QueryWeighted(q)
				if len(got) != len(want) || len(list) != len(want) {
					t.Fatalf("trial %d %s: %d scores, %d results, want %d", trial, name, len(got), len(list), len(want))
				}
				at := fmt.Sprintf("trial %d %s", trial, name)
				for i, w := range want {
					if math.Float64bits(got[w.DocID]) != math.Float64bits(w.Score) {
						t.Fatalf("%s: doc %d: %v, want %v", at, w.DocID, got[w.DocID], w.Score)
					}
					if list[i].Score != w.Score || got[list[i].DocID] != list[i].Score {
						t.Fatalf("%s: result %d differs: %+v, want %+v", at, i, list[i], w)
					}
				}
			}
		}
	}
}
