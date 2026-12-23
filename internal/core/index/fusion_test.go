package index

import (
	"context"
	"errors"
	"math"
	"slices"
	"strings"
	"testing"
)

func ids(rs []SearchResponse) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.ID)
	}
	return out
}

// fusionDocs: keyword order is k, m, v; vector order is v, m, k.
var fusionDocs = []groupDoc{
	{"k", "zebra zebra zebra", []float32{0.1, 0.9}},
	{"m", "zebra zebra among a few other words", []float32{0.7, 0.3}},
	{"v", "zebra inside a much longer passage that is mostly about other things entirely", []float32{1, 0}},
}

func TestFusion_MinMaxAlpha(t *testing.T) {
	e := groupEngine(t, fusionDocs, true, 100)
	rrf := ids(search(t, e, "zebra", Weights{}))
	for spec, want := range map[string][]string{"minmax:0": {"k", "m", "v"}, "minmax:1": {"v", "m", "k"}} {
		// Cached, so this also shows that each fusion has its own entry.
		if got := ids(search(t, e, "zebra", Weights{Fusion: spec})); !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", spec, got, want)
		}
	}
	if got := ids(search(t, e, "zebra", Weights{})); !slices.Equal(got, rrf) {
		t.Errorf("RRF after min-max: %v, want %v", got, rrf)
	}
}

// The keyword side of min-max is the BM25 score, not the keyword list's rank key.
func TestFusion_MinMaxUsesBM25Scale(t *testing.T) {
	e := groupEngine(t, fusionDocs, false, 0)
	got := search(t, e, "zebra", Weights{Fusion: "minmax:0"})
	if len(got) != 3 || got[0].Score != 1 || got[2].Score != 0 || got[1].Score <= 0 || got[1].Score >= 1 {
		t.Errorf("%v", got)
	}
}

func TestFusion_CacheKey(t *testing.T) {
	a, b, c := bucketKey("n", 1, nil, Weights{}, "e"), bucketKey("n", 1, nil, Weights{Fusion: "minmax:0.3"}, "e"),
		bucketKey("n", 1, nil, Weights{Fusion: "minmax:0.5"}, "e")
	if a == b || b == c || a == c {
		t.Error("Weights.Fusion is not in the bucket key")
	}
}

func TestFusion_Validate(t *testing.T) {
	for _, ok := range []string{"", "minmax:0", "minmax:0.5", "minmax:1"} {
		if err := (Weights{Fusion: ok}).Validate(); err != nil {
			t.Errorf("%q: %v", ok, err)
		}
	}
	for _, bad := range []string{"rrf", "minmax", "minmax:", "minmax:2", "minmax:-1", "minmax:NaN", "minmax:x"} {
		if err := (Weights{Fusion: bad}).Validate(); !errors.Is(err, ErrInvalidWeights) {
			t.Errorf("%q: err = %v", bad, err)
		}
	}
	if _, err := groupEngine(t, fusionDocs, true, 0).SearchFilteredWeighted(context.Background(), "zebra", nil, Weights{Fusion: "nope"}); err == nil {
		t.Error("a search took an unknown fusion")
	}
}

func TestFusion_MinMaxWithGroupsAndIdent(t *testing.T) {
	w := partsOnly
	w.Fusion = "minmax:0.5"
	got := search(t, groupEngine(t, splitEvidence, true, 0), "zebra", w)
	if len(got) != 2 || !strings.HasPrefix(got[0].ID, "A||") || len(got[0].Rest) != 1 {
		t.Errorf("grouped min-max: %+v", got)
	}
	e := identEngine(t, true, 0, 0)
	exact := func(w Weights) float64 {
		for _, r := range search(t, e, "ERR_TOKEN_EXPIRED", w) {
			if r.ID == "exact" {
				return r.Score
			}
		}
		t.Fatal("exact is missing")
		return 0
	}
	// The holder of the identifier gains 1 inside the keyword term, 1-alpha in all.
	off, on := exact(Weights{Fusion: "minmax:0.5"}), exact(Weights{Fusion: "minmax:0.5", Ident: 1})
	if math.Abs(on-off-0.5) > 1e-9 {
		t.Errorf("identifier bonus: %v -> %v, want +0.5", off, on)
	}
}
