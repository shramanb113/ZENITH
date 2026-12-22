package evalrun

import (
	"context"
	"math"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
)

func TestRunBM25OnFixture(t *testing.T) {
	set, err := dataset.LoadBEIR("../dataset/testdata/tiny", "test")
	if err != nil {
		t.Fatal(err)
	}
	rep, err := Run(context.Background(), Options{Set: set, WorkDir: t.TempDir(), Configs: []string{"bm25"}})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Results) != 1 {
		t.Fatalf("results = %d", len(rep.Results))
	}
	r := rep.Results[0]
	if r.Name != "bm25" || len(r.QueryIDs) != 2 || len(r.PerQuery[NDCG10]) != 2 {
		t.Fatalf("unexpected result: %+v", r)
	}
	for _, m := range []string{NDCG10, Recall10, MRR10, Hit10} {
		if r.Mean[m] != 1 {
			t.Errorf("%s = %v, want 1", m, r.Mean[m])
		}
	}
	if want := 1.0 / 3; math.Abs(r.Mean[Precision3]-want) > 1e-9 {
		t.Errorf("P@3 = %v, want %v", r.Mean[Precision3], want)
	}
	if r.P50 <= 0 || r.Bytes <= 0 || r.IndexSeconds <= 0 {
		t.Errorf("cost not measured: p50 %v bytes %d index %v", r.P50, r.Bytes, r.IndexSeconds)
	}
}

func TestRunRejectsUnknownConfig(t *testing.T) {
	set, err := dataset.LoadBEIR("../dataset/testdata/tiny", "test")
	if err != nil {
		t.Fatal(err)
	}
	_, err = Run(context.Background(), Options{Set: set, WorkDir: t.TempDir(), Configs: []string{"bm25", "nope"}})
	if err == nil || !strings.Contains(err.Error(), "nope") {
		t.Fatalf("err = %v, want it to name the config", err)
	}
}

func TestCompare(t *testing.T) {
	a := &Report{Results: []ConfigResult{{Name: "hybrid", QueryIDs: []string{"q1", "q2"}, PerQuery: map[string][]float64{NDCG10: {0, 0.5}}}}}
	b := &Report{Results: []ConfigResult{{Name: "hybrid", QueryIDs: []string{"q1", "q2"}, PerQuery: map[string][]float64{NDCG10: {0.1, 0.6}}}}}
	out, err := Compare(a, b)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "hybrid") || !strings.Contains(out, "+0.1000 [+0.1000, +0.1000]") {
		t.Errorf("compare output:\n%s", out)
	}
	b.Results[0].QueryIDs = []string{"q1", "q9"}
	if _, err := Compare(a, b); err == nil {
		t.Error("different query sets must not be compared")
	}
}

// A sweep has to weigh queries the way the library does, or it tunes a rule
// nobody runs: q-wN applies the weight to questions only.
func TestQuestionWeightConfig(t *testing.T) {
	c, err := parseConfig("q-w4")
	if err != nil {
		t.Fatal(err)
	}
	if got := c.weightFor("how long are logs kept"); got != 4 {
		t.Errorf("question weight = %v, want 4", got)
	}
	if got := c.weightFor("log retention"); got != 0 {
		t.Errorf("keyword weight = %v, want the shipped default (0)", got)
	}
	all, err := parseConfig("hybrid-w4")
	if err != nil {
		t.Fatal(err)
	}
	if got := all.weightFor("log retention"); got != 4 {
		t.Errorf("hybrid-w4 weight = %v, want 4 for every query", got)
	}
}
