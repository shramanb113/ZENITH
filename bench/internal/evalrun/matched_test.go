package evalrun

import (
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/metrics"
)

// Retrieve returns as many sources as its budget holds, often fewer than 10, so
// it is also compared with Search cut to that many per query.
func TestMeasure_RetrieveBudgetMatched(t *testing.T) {
	queries := map[string]string{"q1": "one", "q2": "two"}
	qrels := map[string]metrics.Rel{"q1": {"a": 1, "c": 1}, "q2": {"z": 1}}
	// Retrieve: two sources for q1, none for q2.
	got := map[string][]string{"q1": {"x", "a"}}
	ref := map[string][]string{"q1": {"a", "b", "c"}, "q2": {"z"}}
	res, err := measure(config{name: "retrieve", retrieve: true}, []string{"q1", "q2"}, queries, qrels,
		func(id, _ string) ([]string, int, error) { return got[id], 10, nil },
		func(id, _ string) ([]string, error) { return ref[id], nil })
	if err != nil {
		t.Fatal(err)
	}
	cut := []string{"a", "b"} // c is beyond the two sources Retrieve returned
	for name, want := range map[string]float64{
		Sources:       1,
		MatchedNDCG10: metrics.NDCG(cut, qrels["q1"], 10) / 2,
		MatchedRecall: metrics.Recall(cut, qrels["q1"], 10) / 2,
		NDCG10:        metrics.NDCG(got["q1"], qrels["q1"], 10) / 2,
		Recall10:      metrics.Recall(got["q1"], qrels["q1"], 10) / 2,
	} {
		if res.Mean[name] != want || len(res.PerQuery[name]) != 2 {
			t.Errorf("%s = %v over %d queries, want %v over 2", name, res.Mean[name], len(res.PerQuery[name]), want)
		}
	}

	// A config without a reference reports none of the three.
	res, err = measure(config{name: "hybrid"}, []string{"q1"}, queries, qrels,
		func(id, _ string) ([]string, int, error) { return got[id], 0, nil }, nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{Sources, MatchedNDCG10, MatchedRecall} {
		if _, ok := res.Mean[name]; ok {
			t.Errorf("hybrid reports %s", name)
		}
	}
}
