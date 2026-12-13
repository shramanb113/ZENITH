package ranking

import (
	"fmt"
	"math"
	"math/rand"
	"sort"
	"testing"
)

// These tests compare the production scorers with deliberately naive
// reference implementations written straight from the definitions. The
// reference shares no code with the engine, so agreement means the formulas
// are right, not merely self-consistent.

func refBM25(docs map[uint64][]string, query []string, k1, b float64) map[uint64]float64 {
	n := float64(len(docs))
	var total float64
	df := map[string]float64{}
	for _, toks := range docs {
		total += float64(len(toks))
		seen := map[string]bool{}
		for _, t := range toks {
			if !seen[t] {
				seen[t] = true
				df[t]++
			}
		}
	}
	avg := total / n
	out := map[uint64]float64{}
	for id, toks := range docs {
		var s float64
		for _, q := range query {
			f := 0.0
			for _, t := range toks {
				if t == q {
					f++
				}
			}
			if f == 0 {
				continue
			}
			idf := math.Log(1 + (n-df[q]+0.5)/(df[q]+0.5))
			s += idf * f * (k1 + 1) / (f + k1*(1-b+b*float64(len(toks))/avg))
		}
		if s > 0 {
			out[id] = s
		}
	}
	return out
}

func oracleCorpus(r *rand.Rand, n int) map[uint64][]string {
	vocab := []string{"alpha", "beta", "gamma", "delta", "kube", "node", "pod", "cache", "index", "query", "rank", "fuse"}
	docs := map[uint64][]string{}
	for i := 1; i <= n; i++ {
		l := 1 + r.Intn(40)
		toks := make([]string, l)
		for j := range toks {
			toks[j] = vocab[r.Intn(len(vocab))]
		}
		docs[uint64(i)] = toks
	}
	return docs
}

func closeTo(a, b float64) bool { return math.Abs(a-b) <= 1e-9*math.Max(1, math.Abs(b)) }

func TestBM25_MatchesTheTextbookDefinition(t *testing.T) {
	r := rand.New(rand.NewSource(7))
	for trial := 0; trial < 50; trial++ {
		docs := oracleCorpus(r, 5+r.Intn(60))
		s := NewBM25Scorer(BM25Params{})
		for id, toks := range docs {
			s.Index(id, toks)
		}
		q := []string{"kube", "pod", "rank"}[:1+r.Intn(3)]
		want := refBM25(docs, q, 1.2, 0.75)
		got := map[uint64]float64{}
		for _, res := range s.Query(q) {
			got[res.DocID] = res.Score
		}
		if len(got) != len(want) {
			t.Fatalf("trial %d: %d scored docs, want %d", trial, len(got), len(want))
		}
		for id, w := range want {
			if !closeTo(got[id], w) {
				t.Fatalf("trial %d doc %d: score %v, want %v", trial, id, got[id], w)
			}
		}
	}
}

// Deleting and re-indexing must leave exactly the statistics of a corpus built
// from scratch; stale document frequencies silently skew every later score.
func TestBM25_StatisticsSurviveDeletesAndReindexing(t *testing.T) {
	r := rand.New(rand.NewSource(11))
	docs := oracleCorpus(r, 80)
	s := NewBM25Scorer(BM25Params{})
	for id, toks := range docs {
		s.Index(id, toks)
	}
	for id := range docs {
		switch r.Intn(3) {
		case 0:
			s.Remove(id)
			delete(docs, id)
		case 1:
			fresh := oracleCorpus(r, 1)[1]
			s.Index(id, fresh)
			docs[id] = fresh
		}
	}
	q := []string{"kube", "cache", "fuse"}
	want := refBM25(docs, q, 1.2, 0.75)
	got := map[uint64]float64{}
	for _, res := range s.Query(q) {
		got[res.DocID] = res.Score
	}
	if len(got) != len(want) {
		t.Fatalf("%d scored docs, want %d", len(got), len(want))
	}
	for id, w := range want {
		if !closeTo(got[id], w) {
			t.Fatalf("doc %d: %v, want %v", id, got[id], w)
		}
	}
}

func TestBM25_ShorterDocumentOutranksLongerWithEqualTermCounts(t *testing.T) {
	s := NewBM25Scorer(BM25Params{})
	s.Index(1, []string{"kube", "x", "x", "x", "x", "x", "x", "x", "x", "x"})
	s.Index(2, []string{"kube", "x"})
	s.Index(3, []string{"other"})
	res := s.Query([]string{"kube"})
	if len(res) != 2 || res[0].DocID != 2 {
		t.Fatalf("got %+v, want doc 2 first", res)
	}
}

func TestBM25_RareTermsOutweighCommonOnes(t *testing.T) {
	s := NewBM25Scorer(BM25Params{})
	for i := uint64(1); i <= 20; i++ {
		s.Index(i, []string{"common", "filler"})
	}
	s.Index(21, []string{"rare", "filler"})
	s.Index(22, []string{"common", "filler"})
	res := s.Query([]string{"common", "rare"})
	if res[0].DocID != 21 {
		t.Fatalf("got %+v, want the document with the rare term first", res[:2])
	}
}

// ---- RRF ----

func refRRF(kwOrder, vecOrder []uint64, k, wKw, wVec float64) map[uint64]float64 {
	out := map[uint64]float64{}
	for i, id := range kwOrder {
		out[id] += wKw / (k + float64(i+1))
	}
	for i, id := range vecOrder {
		out[id] += wVec / (k + float64(i+1))
	}
	return out
}

func TestRRF_MatchesTheDefinitionForWeightsAndLists(t *testing.T) {
	r := rand.New(rand.NewSource(3))
	name := func(id uint64) string { return fmt.Sprintf("d%05d", id) }
	for trial := 0; trial < 100; trial++ {
		universe := 5 + r.Intn(80)
		kwIDs, vecIDs := []uint64{}, []uint64{}
		kwScore, vecScore := map[uint64]float64{}, map[uint64]float64{}
		for id := 1; id <= universe; id++ {
			if r.Intn(3) != 0 {
				kwIDs = append(kwIDs, uint64(id))
				kwScore[uint64(id)] = r.Float64() * 100 // distinct with probability 1
			}
			if r.Intn(3) != 0 {
				vecIDs = append(vecIDs, uint64(id))
				vecScore[uint64(id)] = r.Float64()
			}
		}
		k := []float64{20, 60}[r.Intn(2)]
		wKw, wVec := 1.0, []float64{1, 2, 0.5}[r.Intn(3)]

		order := func(ids []uint64, sc map[uint64]float64) []uint64 {
			o := append([]uint64(nil), ids...)
			sort.Slice(o, func(i, j int) bool { return sc[o[i]] > sc[o[j]] })
			return o
		}
		want := refRRF(order(kwIDs, kwScore), order(vecIDs, vecScore), k, wKw, wVec)

		rk := NewWeightedRRFRanker(k, 1000, wKw, wVec)
		got := rk.Score(kwIDs, kwScore, vecIDs, vecScore, name)
		if len(got) != len(want) {
			t.Fatalf("trial %d: %d results, want %d", trial, len(got), len(want))
		}
		for i, g := range got {
			var id uint64
			fmt.Sscanf(g.ID, "d%d", &id)
			if !closeTo(g.Score, want[id]) {
				t.Fatalf("trial %d: %s score %v, want %v", trial, g.ID, g.Score, want[id])
			}
			if i > 0 && got[i-1].Score < g.Score {
				t.Fatalf("trial %d: results not sorted by score at %d", trial, i)
			}
		}
	}
}

func TestRRF_DocumentInBothListsBeatsEquallyRankedSingleListDocument(t *testing.T) {
	rk := NewRRFRanker(60, 10)
	name := func(id uint64) string { return fmt.Sprintf("d%d", id) }
	got := rk.Score([]uint64{1, 2}, map[uint64]float64{1: 9, 2: 8}, []uint64{2, 3}, map[uint64]float64{2: .9, 3: .8}, name)
	if got[0].ID != "d2" {
		t.Fatalf("got %+v, want d2 first (in both lists)", got)
	}
}

func TestRRF_TopNTruncatesToTheBestN(t *testing.T) {
	name := func(id uint64) string { return fmt.Sprintf("d%03d", id) }
	ids := []uint64{}
	sc := map[uint64]float64{}
	for i := 1; i <= 50; i++ {
		ids = append(ids, uint64(i))
		sc[uint64(i)] = float64(100 - i)
	}
	full := NewWeightedRRFRanker(60, 1000, 1, 1).Score(ids, sc, ids, sc, name)
	top := NewWeightedRRFRanker(60, 7, 1, 1).Score(ids, sc, ids, sc, name)
	if len(top) != 7 {
		t.Fatalf("len = %d", len(top))
	}
	for i := range top {
		if top[i] != full[i] {
			t.Fatalf("top[%d] = %+v, want %+v", i, top[i], full[i])
		}
	}
}
