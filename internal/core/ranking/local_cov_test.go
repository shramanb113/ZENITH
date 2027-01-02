package ranking

import (
	"fmt"
	"math"
	"testing"
)

func TestDotProductAndMagnitude(t *testing.T) {
	a := []float32{1, 2, 3, 4, 5}
	b := []float32{2, 2, 2, 2, 2}
	if got := DotProduct(a, b); got != 30 {
		t.Errorf("dot = %v", got)
	}
	if DotProduct(a, b[:3]) != 0 || DotProduct(nil, nil) != 0 {
		t.Error("mismatched or empty vectors must give 0")
	}
	if got := Magnitude(a); math.Abs(got-math.Sqrt(55)) > 1e-9 {
		t.Errorf("magnitude = %v", got)
	}
}

func TestBM25LocalViewAndReset(t *testing.T) {
	s := NewBM25Scorer(BM25Params{})
	s.Index(1, []string{"go", "go", "search"})
	s.Index(2, []string{"go"})
	if docs, total := s.LocalTotals(); docs != 2 || total != 4 {
		t.Errorf("totals = %d %d", docs, total)
	}
	if s.LocalDocFreq("go") != 2 || s.LocalDocFreq("none") != 0 {
		t.Error("doc freq")
	}
	seen := map[uint64]int{}
	s.EachLocalPosting("go", func(id uint64, tf, _ int) { seen[id] = tf })
	if len(seen) != 2 || seen[1] != 2 || seen[2] != 1 {
		t.Errorf("postings = %v", seen)
	}
	if tf, n, ok := s.LocalTermFreqs(1); !ok || n != 3 || tf["go"] != 2 {
		t.Errorf("term freqs = %v %d %v", tf, n, ok)
	}
	if s.Share("search") != 0.5 {
		t.Errorf("share = %v", s.Share("search"))
	}
	all := s.ScoreDocs([]uint64{1, 2, 3}, []string{"search"}, 1.2, 0.75)
	if len(all) != 1 || all[1] <= 0 {
		t.Errorf("scores = %v", all)
	}
	// Term order must not matter to the default scorer.
	x := s.ScoreDocsDefault([]uint64{1}, []string{"search", "go"})
	y := s.ScoreDocsDefault([]uint64{1}, []string{"go", "search"})
	if x[1] != y[1] || x[1] <= 0 {
		t.Errorf("default scores %v %v", x, y)
	}
	s.Reset()
	if docs, total := s.LocalTotals(); docs != 0 || total != 0 || s.Share("go") != 0 || s.DocCount() != 0 {
		t.Error("Reset left something")
	}
}

func TestBM25ScoreBlendsAndCaps(t *testing.T) {
	s := NewBM25Scorer(BM25Params{})
	name := func(id uint64) string { return fmt.Sprintf("d%02d", id) }
	ids := make([]uint64, 12)
	kw := map[uint64]float64{}
	for i := range ids {
		ids[i] = uint64(i + 1)
		kw[ids[i]] = float64(i + 1)
	}
	got := s.Score(ids, kw, []uint64{1, 13}, map[uint64]float64{1: 2, 13: 0}, name)
	if len(got) != 10 {
		t.Fatalf("len = %d", len(got))
	}
	// d12 has the best keyword score (0.6); d01 adds the only vector score to a
	// twelfth of it (0.6/12 + 0.4 = 0.45).
	if got[0].ID != "d12" || math.Abs(got[0].Score-0.6) > 1e-9 {
		t.Errorf("first = %+v", got[0])
	}
	found := false
	for _, r := range got {
		if r.ID == "d13" {
			t.Error("a document with no score was returned")
		}
		if r.ID == "d01" {
			found = true
			if math.Abs(r.Score-0.45) > 1e-9 {
				t.Errorf("d01 = %v", r.Score)
			}
		}
	}
	if !found {
		t.Errorf("d01 was dropped: %+v", got)
	}
}
