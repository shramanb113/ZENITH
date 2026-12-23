package index

import (
	"context"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

func byParts(id string, _ Attrs) (string, bool) {
	doc, _, ok := strings.Cut(id, "||")
	return doc, ok
}

var partsOnly = Weights{Group: byParts, GroupTag: "parts"}

type groupDoc struct {
	id, text string
	vec      []float32
}

// splitEvidence: A's keyword match is in one part and its vector match in
// another; B's one part is second on both lists.
var splitEvidence = []groupDoc{
	{"A||c0", "zebra zebra zebra", []float32{0, 1}},
	{"A||c1", "quiet river", []float32{1, 0}},
	{"B", "zebra and many other words about something else entirely", []float32{0.9, 0.1}},
}

func groupEngine(t *testing.T, docs []groupDoc, hybrid bool, cacheSize int) *Engine {
	t.Helper()
	cfg := config.DefaultConfig()
	cfg.WordVectors = false
	cfg.QueryCacheSize = cacheSize
	var queryVec []float32
	if hybrid {
		queryVec = []float32{1, 0}
	}
	e := NewEngine(cfg, fixedQueryEmbedder{vec: queryVec},
		ranking.NewWeightedRRFRanker(cfg.RRFConstant, cfg.MaxResults, 1.0, cfg.VectorWeight), analysis.NewStandardAnalyzer())
	e.SetAutoCompact(false)
	t.Cleanup(func() { e.Close() })
	for _, d := range docs {
		var vec []float32
		if hybrid {
			vec = d.vec
		}
		if err := e.AddWithVectorAttrs(context.Background(), d.id, d.text, vec, nil); err != nil {
			t.Fatal(err)
		}
	}
	return e
}

func search(t *testing.T, e *Engine, q string, w Weights) []SearchResponse {
	t.Helper()
	res, err := e.SearchFilteredWeighted(context.Background(), q, nil, w)
	if err != nil {
		t.Fatal(err)
	}
	return res
}

func TestGroupFuse_SplitEvidence(t *testing.T) {
	e := groupEngine(t, splitEvidence, true, 0)
	if off := search(t, e, "zebra", Weights{Vector: 1}); off[0].ID != "B" {
		t.Fatalf("per passage: %v, want B first (the problem)", off)
	}
	for _, agg := range []Aggregate{AggMax, AggSumBM25} {
		w := partsOnly
		w.Vector, w.GroupAgg = 1, agg
		on := search(t, e, "zebra", w)
		if len(on) != 2 || !strings.HasPrefix(on[0].ID, "A||") || on[1].ID != "B" {
			t.Fatalf("grouped, agg %d: %v, want A once and first, then B", agg, on)
		}
		members := append([]string{on[0].ID}, on[0].Rest...)
		slices.Sort(members)
		if !slices.Equal(members, []string{"A||c0", "A||c1"}) {
			t.Errorf("A's passages = %v", members)
		}
	}
}

// The returned passage is the one that scores best by itself.
func TestGroupFuse_BestPartShown(t *testing.T) {
	docs := []groupDoc{
		{"A||c0", "nothing relevant here", []float32{0.1, 0.9}},
		{"A||c1", "zebra crossing", []float32{1, 0}},
		{"A||c2", "zebra elsewhere in a much longer passage of other words", []float32{0.5, 0.5}},
	}
	for _, hybrid := range []bool{true, false} {
		got := search(t, groupEngine(t, docs, hybrid, 0), "zebra", partsOnly)
		want := []string{"A||c2", "A||c0"}
		if !hybrid {
			want = []string{"A||c2"}
		}
		if len(got) != 1 || got[0].ID != "A||c1" || !slices.Equal(got[0].Rest, want) {
			t.Errorf("hybrid=%v: %+v, want A||c1 then %v", hybrid, got, want)
		}
	}
}

// Keyword scores of the passages add up under AggSumBM25 and do not under AggMax.
func TestGroupFuse_SumBM25(t *testing.T) {
	docs := []groupDoc{
		{"A||c0", "zebra habitat notes", nil},
		{"A||c1", "zebra feeding notes", nil},
		{"A||c2", "zebra breeding notes", nil},
		{"B", "zebra zebra notes", nil},
		{"C", "unrelated words only", nil},
		{"D", "more unrelated words", nil},
	}
	e := groupEngine(t, docs, false, 0)
	w := partsOnly
	if got := search(t, e, "zebra", w); got[0].ID != "B" {
		t.Errorf("AggMax: %v, want B first", got)
	}
	w.GroupAgg = AggSumBM25
	if got := search(t, e, "zebra", w); !strings.HasPrefix(got[0].ID, "A||") {
		t.Errorf("AggSumBM25: %v, want A first", got)
	}
}

func TestGroupFuse_NoGroupUnchanged(t *testing.T) {
	for _, hybrid := range []bool{true, false} {
		e := groupEngine(t, splitEvidence, hybrid, 0)
		want := search(t, e, "zebra", Weights{})
		// A tag without a function groups nothing.
		got := search(t, e, "zebra", Weights{GroupTag: "parts", GroupAgg: AggSumBM25})
		if !reflect.DeepEqual(want, got) {
			t.Errorf("hybrid=%v: %v, want %v", hybrid, got, want)
		}
		// Grouping a corpus with nothing to group gives the same ranking.
		none := Weights{Group: func(string, Attrs) (string, bool) { return "", false }, GroupTag: "none"}
		if got := search(t, e, "zebra", none); !reflect.DeepEqual(want, got) {
			t.Errorf("hybrid=%v, nothing grouped: %v, want %v", hybrid, got, want)
		}
	}
}

func TestGroupFuse_CacheTagSeparates(t *testing.T) {
	a := bucketKey("n", 1, nil, Weights{}, "e")
	seen := map[string]bool{a: true}
	for _, w := range []Weights{
		{GroupTag: "parts"}, {GroupTag: "parts+files"},
		{GroupTag: "parts", GroupAgg: AggSumBM25}, {GroupTag: "parts+files", GroupAgg: AggSumBM25},
	} {
		k := bucketKey("n", 1, nil, w, "e")
		if seen[k] {
			t.Errorf("tag %q agg %d shares a key", w.GroupTag, w.GroupAgg)
		}
		seen[k] = true
	}
	e := groupEngine(t, splitEvidence, true, 100)
	if off := search(t, e, "zebra", Weights{}); len(off) != 3 {
		t.Fatalf("per passage: %v", off)
	}
	if on := search(t, e, "zebra", partsOnly); len(on) != 2 {
		t.Errorf("grouped after a cached ungrouped search: %v", on)
	}
	// A function without a tag cannot be told apart, so it is not cached.
	untagged := Weights{Group: byParts}
	if got := search(t, e, "zebra", untagged); len(got) != 2 {
		t.Errorf("untagged: %v", got)
	}
	untagged.Group = func(string, Attrs) (string, bool) { return "all", true }
	if got := search(t, e, "zebra", untagged); len(got) != 1 {
		t.Errorf("a second untagged function got the first one's answer: %v", got)
	}
}

// The identifier list counts a group once, through any of its passages.
func TestGroupFuse_IdentList(t *testing.T) {
	docs := []groupDoc{
		{"scattered", "token expired err expired token", nil},
		{"A||c0", "token expired billing service words and more words here", nil},
		{"A||c1", "the constant ERR_TOKEN_EXPIRED is returned by the middleware after the deadline passes", nil},
	}
	w := partsOnly
	w.Ident = 2
	got := search(t, groupEngine(t, docs, false, 0), "ERR_TOKEN_EXPIRED", w)
	if len(got) != 2 || !strings.HasPrefix(got[0].ID, "A||") {
		t.Errorf("%v, want A first", got)
	}
}
