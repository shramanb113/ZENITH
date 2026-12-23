package ranking

import (
	"math"
	"slices"
	"strconv"
	"testing"
)

func mmName(id uint64) string { return "d" + strconv.FormatUint(id, 10) }

func mmIDs(rs []ScoredResult) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

func TestMinMax_ImplementsScorer(t *testing.T) {
	var _ Scorer = MinMaxFuser{}
}

// Constant scores and a lone candidate have no spread to divide by.
func TestMinMax_Normalises(t *testing.T) {
	f := MinMaxFuser{Alpha: 0.5}
	got := f.Score([]uint64{1, 2}, map[uint64]float64{1: 3, 2: 3}, []uint64{1, 2}, map[uint64]float64{1: 0.4, 2: 0.4}, mmName)
	for _, r := range got {
		if r.Score != 1 {
			t.Errorf("constant scores: %v, want 1 each", got)
		}
	}
	one := f.Score([]uint64{7}, map[uint64]float64{7: 2}, nil, nil, mmName)
	if len(one) != 1 || math.IsNaN(one[0].Score) || one[0].Score != 1 {
		t.Errorf("single candidate: %v", one)
	}
	got = f.Score([]uint64{1, 2, 3}, map[uint64]float64{1: 10, 2: 6, 3: 2}, []uint64{1, 2, 3}, map[uint64]float64{1: 0.2, 2: 0.9, 3: 0.2}, mmName)
	want := []ScoredResult{{"d2", 0.5*1 + 0.5*0.5}, {"d1", 0.5}, {"d3", 0}}
	if !slices.Equal(got, want) {
		t.Errorf("%v, want %v", got, want)
	}
}

func TestMinMax_AlphaExtremes(t *testing.T) {
	kwIDs, kw := []uint64{1, 2, 3}, map[uint64]float64{1: 3, 2: 2, 3: 1}
	vcIDs, vc := []uint64{3, 2, 4}, map[uint64]float64{3: 0.9, 2: 0.5, 4: 0.1}
	if got := mmIDs(MinMaxFuser{Alpha: 1}.Score(kwIDs, kw, vcIDs, vc, mmName)); !slices.Equal(got[:2], []string{"d3", "d2"}) || len(got) != 4 {
		t.Errorf("alpha 1: %v, want vector order and every candidate", got)
	}
	if got := mmIDs(MinMaxFuser{Alpha: 0}.Score(kwIDs, kw, vcIDs, vc, mmName)); !slices.Equal(got[:2], []string{"d1", "d2"}) {
		t.Errorf("alpha 0: %v, want keyword order", got)
	}
	// Without a vector list the keyword scores are all there is, whatever alpha.
	if got := mmIDs(MinMaxFuser{Alpha: 1}.Score(kwIDs, kw, nil, nil, mmName)); !slices.Equal(got, []string{"d1", "d2", "d3"}) {
		t.Errorf("keyword only, alpha 1: %v", got)
	}
}

// The third list is a flat bonus inside the keyword term.
func TestMinMax_ListBonus(t *testing.T) {
	f := MinMaxFuser{Alpha: 0.5}
	kwIDs, kw := []uint64{1, 2}, map[uint64]float64{1: 2, 2: 1}
	got := f.ScoreWithList(kwIDs, kw, nil, nil, []uint64{2}, 0.5, mmName)
	if !slices.Equal(got, []ScoredResult{{"d1", 1}, {"d2", 1}}) {
		t.Errorf("BM25-only with bonus: %v", got)
	}
	got = f.ScoreWithList(kwIDs, kw, []uint64{1, 2}, map[uint64]float64{1: 0.5, 2: 0.5}, []uint64{2}, 0.5, mmName)
	if !slices.Equal(got, []ScoredResult{{"d1", 1}, {"d2", 1}}) {
		t.Errorf("hybrid with bonus: %v", got)
	}
}

func TestMinMax_TopNAndScoreAll(t *testing.T) {
	kwIDs, kw := []uint64{1, 2, 3}, map[uint64]float64{1: 3, 2: 2, 3: 1}
	f := MinMaxFuser{Alpha: 0.3, TopN: 2}
	if got := f.Score(kwIDs, kw, nil, nil, mmName); len(got) != 2 {
		t.Errorf("TopN 2: %v", got)
	}
	all := f.ScoreAll(kwIDs, kw, nil, nil, nil, 0, mmName)
	if len(all) != 3 || all[1] != 1 || all[3] != 0 {
		t.Errorf("ScoreAll = %v", all)
	}
}
