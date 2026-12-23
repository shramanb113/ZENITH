package evalrun

import (
	"context"
	"math"
	"slices"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/bench/internal/metrics"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// floorDB behaves as Retrieve's EmptyBelow is documented to: a query whose best
// candidate is below it returns nothing. best < 0 means no candidates at all.
type floorDB struct{ best map[string]float64 }

func (f floorDB) Retrieve(_ context.Context, q string, ro zenith.RetrieveOptions, _ ...zenith.SearchOption) (zenith.PromptContext, error) {
	below := ro.EmptyBelow
	if below == 0 {
		below = 0.05 // as shipped
	}
	if best := f.best[q]; best < 0 || best < below {
		return zenith.PromptContext{}, nil
	}
	return zenith.PromptContext{
		Text:      "[1] a\n\n[2] b",
		Citations: []zenith.Citation{{N: 1, Source: "d1"}, {N: 2, Source: "d2"}},
		Tokens:    40,
	}, nil
}

func TestProbeQuery_TopRelevanceAndSweep(t *testing.T) {
	db := floorDB{best: map[string]float64{"low": 0.01, "mid": 0.15, "full": 1, "none": -1}}
	thresholds := []float64{0, 0.05, 0.3}
	for _, tc := range []struct {
		query string
		top   float64
		empty []bool
	}{
		// A threshold of 0 never empties, which the library spells -1.
		{"low", 0.01, []bool{false, true, true}},
		{"mid", 0.15, []bool{false, false, true}},
		{"full", 1, []bool{false, false, false}},
		{"none", 0, []bool{true, true, true}},
	} {
		right := func(pc zenith.PromptContext) bool { return pc.Citations[0].Source == "d1" }
		p, err := probeQuery(context.Background(), db, tc.query, tc.query, right, Knobs{}, thresholds)
		if err != nil {
			t.Fatal(err)
		}
		if math.Abs(p.Top-tc.top) > 1e-3 {
			t.Errorf("%s: top %v, want %v", tc.query, p.Top, tc.top)
		}
		for i, o := range p.At {
			want := Outcome{Empty: true}
			if !tc.empty[i] {
				want = Outcome{Passages: 2, Tokens: 40, Right: true}
			}
			if o != want {
				t.Errorf("%s at %v: %+v, want %+v", tc.query, thresholds[i], o, want)
			}
		}
	}
}

func TestSummarize(t *testing.T) {
	probes := []Probe{
		{At: []Outcome{{Passages: 2, Tokens: 40, Right: true}, {Empty: true}}},
		{At: []Outcome{{Passages: 4, Tokens: 80}, {Passages: 4, Tokens: 80}}},
	}
	got := summarize(probes, []float64{0, 0.1})
	want := []SweepRow{
		{EmptyBelow: 0, Empty: 0, Passages: 3, Tokens: 60, Right: 0.5},
		// Passages and tokens are of the answers that returned something.
		{EmptyBelow: 0.1, Empty: 0.5, Passages: 4, Tokens: 80, Right: 0},
	}
	if !slices.Equal(got, want) {
		t.Errorf("rows %+v, want %+v", got, want)
	}
}

func TestSeparate(t *testing.T) {
	// Fully apart: any cut in between gets both right.
	s := separate([]float64{0.8, 0.9}, []float64{0.1, 0.2})
	if s.AUC != 1 || s.AnswerableKept != 1 || s.UnanswerableEmpty != 1 || s.Threshold <= 0.2 || s.Threshold > 0.8 {
		t.Errorf("apart: %+v", s)
	}
	// The same scores on both sides: nothing to tell them apart by.
	s = separate([]float64{0.5, 0.5}, []float64{0.5, 0.5})
	if s.AUC != 0.5 || s.AnswerableKept+s.UnanswerableEmpty != 1 {
		t.Errorf("same: %+v", s)
	}
}

func TestSample(t *testing.T) {
	ids := []string{"a", "b", "c", "d", "e", "f"}
	if got := sample(ids, 3); !slices.Equal(got, []string{"a", "c", "e"}) {
		t.Errorf("sample = %v", got)
	}
	if got := sample(ids, 0); !slices.Equal(got, ids) {
		t.Errorf("all = %v", got)
	}
}

// Against the library, keyword-only so that it needs no model: the top relevance
// found through EmptyBelow is the point where Retrieve starts returning nothing.
func TestProbeQuery_OnTheLibrary(t *testing.T) {
	ctx := context.Background()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := db.AddBatch(ctx, map[string]string{"cat": "the cat sat on the mat", "dog": "a dog ran in the park"}); err != nil {
		t.Fatal(err)
	}
	p, err := probeQuery(ctx, db, "q", "cat volcano eruption schedule", nil, Knobs{}, []float64{0, 0.3})
	if err != nil {
		t.Fatal(err)
	}
	if p.Top <= 0 || p.Top >= 1 {
		t.Fatalf("top %v, want a partial match", p.Top)
	}
	for below, empty := range map[float64]bool{p.Top - 1e-3: false, p.Top + 1e-3: true} {
		pc, err := db.Retrieve(ctx, "cat volcano eruption schedule", zenith.RetrieveOptions{EmptyBelow: below})
		if err != nil {
			t.Fatal(err)
		}
		if (len(pc.Citations) == 0) != empty {
			t.Errorf("EmptyBelow %v: %d passages, want empty %v", below, len(pc.Citations), empty)
		}
	}
}

// Corpora of the same name are one corpus indexed several times (one planted
// fact at a time); their probes are reported together.
func TestRunUnanswerable(t *testing.T) {
	ask := func(name string, answerable bool, id, q string) Ask {
		return Ask{Name: name, Answerable: answerable, IDs: []string{id}, Queries: map[string]string{id: q},
			Rel: map[string]metrics.Rel{id: {"cat": 1}}}
	}
	docs := map[string]string{"cat": "the cat sat on the mat"}
	rep, err := RunUnanswerable(context.Background(), UnanswerableOptions{
		Thresholds: []float64{0},
		Corpora: []Corpus{
			{Name: "pets", Docs: docs, Asks: []Ask{ask("own", true, "1", "cat mat")}},
			{Name: "pets", Docs: docs, Asks: []Ask{ask("own", true, "2", "cat"), ask("other", false, "3", "zzzz")}},
		},
		open: func(string) (corpusDB, error) { return zenith.Open(":memory:", zenith.WithBM25Only()) },
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(rep.Pairs) != 2 {
		t.Fatalf("pairs %+v", rep.Pairs)
	}
	own, other := rep.Pairs[0], rep.Pairs[1]
	if own.Questions != "own" || len(own.Probes) != 2 || own.Rows[0].Empty != 0 || own.Rows[0].Right != 1 {
		t.Errorf("own %+v", own)
	}
	if other.Answerable || len(other.Probes) != 1 || other.Rows[0].Empty != 1 {
		t.Errorf("other %+v", other)
	}
}

func TestLongFactCorpora(t *testing.T) {
	set, err := dataset.LoadLongFact(longFactDir)
	if err != nil {
		t.Fatal(err)
	}
	planted, plain := LongFactCorpora(set)
	if len(planted) != len(set.Cases) || len(plain.Docs) != len(set.Docs)+len(set.Notes) {
		t.Fatalf("%d planted, %d plain documents", len(planted), len(plain.Docs))
	}
	c := set.Cases[0]
	if planted[0].Docs[c.Doc] != set.Planted(c) || plain.Docs[c.Doc] != set.Docs[c.Doc] {
		t.Error("the fact is not planted in exactly the planted corpus")
	}
	a := planted[0].Asks[0]
	if !a.Answerable || a.Queries[c.ID] != c.Query || !a.Right(c.ID, zenith.PromptContext{Text: "x " + c.Fact}) || a.Right(c.ID, zenith.PromptContext{}) {
		t.Errorf("ask %+v", a)
	}
}
