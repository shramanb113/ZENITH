package evalrun

import (
	"context"
	"strconv"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

const longFactDir = "../../testdata/longfact"

// fakeDB answers every query with answer(query), whatever was added.
type fakeDB struct {
	docs   int
	answer func(string) string
	ro     zenith.RetrieveOptions // of the last Retrieve
}

func (f *fakeDB) Add(context.Context, string, string) error             { f.docs++; return nil }
func (f *fakeDB) AddBatch(_ context.Context, d map[string]string) error { f.docs += len(d); return nil }
func (f *fakeDB) Close() error                                          { return nil }
func (f *fakeDB) Retrieve(_ context.Context, q string, ro zenith.RetrieveOptions, _ ...zenith.SearchOption) (zenith.PromptContext, error) {
	f.ro = ro
	return zenith.PromptContext{Text: "[1] " + f.answer(q), Tokens: 10}, nil
}

func TestLongFact_FixtureScores(t *testing.T) {
	set, err := dataset.LoadLongFact(longFactDir)
	if err != nil {
		t.Fatal(err)
	}
	facts := map[string]string{}
	for _, c := range set.Cases {
		facts[c.Query] = c.Fact
	}
	for _, tc := range []struct {
		answer func(string) string
		want   float64
	}{
		// Line breaks inside a passage do not hide the fact.
		{func(q string) string { return "before. " + strings.ReplaceAll(facts[q], " ", "\n") + " after." }, 1},
		{func(string) string { return "something else" }, 0},
	} {
		rep, err := RunLongFact(context.Background(), LongFactOptions{Set: set,
			open: func() (longFactDB, error) { return &fakeDB{answer: tc.answer}, nil }})
		if err != nil {
			t.Fatal(err)
		}
		r := rep.Results[0]
		if r.Name != "longfact" || len(r.QueryIDs) != 9 || len(r.PerQuery[Found]) != 9 || r.Mean[Found] != tc.want || r.Tokens != 10 {
			t.Errorf("result %+v, want %v of 9", r, tc.want)
		}
	}
}

// The wiring to the library, keyword-only so that it needs no model and says
// nothing about the score the shipped configuration gets.
func TestLongFact_RunsOnTheLibrary(t *testing.T) {
	set, err := dataset.LoadLongFact(longFactDir)
	if err != nil {
		t.Fatal(err)
	}
	rep, err := RunLongFact(context.Background(), LongFactOptions{Set: set, Knobs: Knobs{MinRelevance: -1},
		open: func() (longFactDB, error) { return zenith.Open(":memory:", zenith.WithBM25Only()) }})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Results[0].Tokens <= 0 || rep.Config["min-relevance"] != "-1" {
		t.Errorf("report %+v", rep)
	}
}

// -max-per-source reaches Retrieve and is recorded; negative asks for unlimited.
func TestKnobs_MaxPerSource(t *testing.T) {
	set, err := dataset.LoadLongFact(longFactDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, n := range []int{1, -1} {
		k, err := ParseOptions([]string{"-max-per-source", strconv.Itoa(n)})
		if err != nil {
			t.Fatal(err)
		}
		f := &fakeDB{answer: func(string) string { return "" }}
		rep, err := RunLongFact(context.Background(), LongFactOptions{Set: set, Knobs: k,
			open: func() (longFactDB, error) { return f, nil }})
		if err != nil {
			t.Fatal(err)
		}
		if f.ro.MaxPerSource != n || rep.Config["max-per-source"] != strconv.Itoa(n) {
			t.Errorf("-max-per-source %d: Retrieve got %d, recorded %v", n, f.ro.MaxPerSource, rep.Config)
		}
	}
}
