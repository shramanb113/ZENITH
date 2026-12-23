package ranking

import (
	"fmt"
	"math/rand"
	"testing"
)

// The third list leaves the hybrid shortcut exact: the result equals the full
// sort's, with and without a vector list.
func TestIdentBoost_HybridShortcutExact(t *testing.T) {
	for _, tc := range []struct {
		n, nv, ne, distinctKw, topN int
		weight                      float64
	}{
		{30000, 150, 40, 5000, 10, 1},
		{20000, 150, 300, 20, 10, 0.5},
		{5000, 100, 2000, 1, 10, 2},
		{8000, 0, 25, 30, 10, 1},
		{6000, 1, 1, 100, 60, 2},
	} {
		for seed := int64(1); seed <= 4; seed++ {
			r := rand.New(rand.NewSource(seed*7919 + int64(tc.n)))
			names := map[uint64]string{}
			kwIDs := make([]uint64, tc.n)
			kw := map[uint64]float64{}
			for i := range kwIDs {
				id := uint64(i + 1)
				names[id] = fmt.Sprintf("doc-%09d-%d", r.Intn(1_000_000_000), id)
				kwIDs[i] = id
				kw[id] = float64(r.Intn(tc.distinctKw)) + 1
			}
			var vcIDs []uint64
			vc := map[uint64]float64{}
			for _, i := range r.Perm(tc.n)[:tc.nv] {
				vcIDs = append(vcIDs, kwIDs[i])
				vc[kwIDs[i]] = float64(r.Intn(1000)) + 1
			}
			var extra []uint64
			for _, i := range r.Perm(tc.n)[:tc.ne] {
				extra = append(extra, kwIDs[i])
			}
			lookup := func(id uint64) string { return names[id] }

			fast := NewWeightedRRFRanker(20, tc.topN, 1, 2)
			if _, ok := fast.hybridTopList(kwIDs, kw, vcIDs, vc, extra, tc.weight, lookup); !ok {
				t.Fatalf("%+v: shortcut did not apply", tc)
			}
			got := fast.ScoreWithList(kwIDs, kw, vcIDs, vc, extra, tc.weight, lookup)
			// topN beyond every candidate: the shortcut is not eligible.
			ref := NewWeightedRRFRanker(20, tc.n+tc.nv+tc.ne+1, 1, 2).ScoreWithList(kwIDs, kw, vcIDs, vc, extra, tc.weight, lookup)
			ref = ref[:tc.topN]
			if len(got) != len(ref) {
				t.Fatalf("%+v seed %d: len %d, want %d", tc, seed, len(got), len(ref))
			}
			for i := range got {
				if got[i] != ref[i] {
					t.Fatalf("%+v seed %d rank %d: shortcut=%+v full=%+v", tc, seed, i, got[i], ref[i])
				}
			}
		}
	}
}

// Each listed document gains weight/(k+its place in the list).
func TestScoreWithList_AddsTheListTerm(t *testing.T) {
	name := func(id uint64) string { return fmt.Sprint(id) }
	got := NewWeightedRRFRanker(20, 10, 1, 2).ScoreWithList([]uint64{1, 2}, map[uint64]float64{1: 5, 2: 4}, nil, nil, []uint64{2}, 2, name)
	want := []ScoredResult{{ID: "2", Score: 1.0/22 + 2.0/21}, {ID: "1", Score: 1.0 / 21}}
	if len(got) != 2 || got[0].ID != want[0].ID || got[1] != want[1] || got[0].Score-want[0].Score > 1e-15 || want[0].Score-got[0].Score > 1e-15 {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
