package zenith

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// targetEmbedder scores a text 1 when it holds "TARGET", else 0, against a
// query vector of (1, 0). It records every call.
type targetEmbedder struct {
	calls [][]string
	fail  error
	hole  bool // leave the last vector empty
}

func (e *targetEmbedder) embed(_ context.Context, texts []string) ([]float32, [][]float32, error) {
	e.calls = append(e.calls, texts)
	if e.fail != nil {
		return nil, nil, e.fail
	}
	vecs := make([][]float32, len(texts))
	for i, t := range texts {
		if strings.Contains(t, "TARGET") {
			vecs[i] = []float32{1, 0.1}
		} else {
			vecs[i] = []float32{0.1, 1}
		}
	}
	if e.hole {
		vecs[len(vecs)-1] = nil
	}
	return []float32{1, 0}, vecs, nil
}

// filler returns n sentences of six words, none holding TARGET.
func filler(n int) string {
	return strings.Repeat("The committee met again on Tuesday. ", n)
}

func ids(hits []retrieval.Hit) string {
	var s []string
	for _, h := range hits {
		s = append(s, h.ID)
	}
	return strings.Join(s, " ")
}

func hitsFor(texts ...[2]string) []retrieval.Hit { // {id, text}; source = id before '#'
	var hs []retrieval.Hit
	for _, t := range texts {
		src, _, _ := strings.Cut(t[0], "#")
		hs = append(hs, retrieval.Hit{ID: t[0], Source: src, Text: t[1]})
	}
	return hs
}

const targetSentence = "The TARGET answer sits right here today."

func TestApplySentences_RankReorders(t *testing.T) {
	ctx := context.Background()
	mk := func() []retrieval.Hit {
		return hitsFor([2]string{"a", filler(4)}, [2]string{"b", filler(2) + targetSentence + " " + filler(2)}, [2]string{"c", filler(3)})
	}
	e := &targetEmbedder{}
	got, _, err := applySentences(ctx, "q", mk(), 150, -1, 3, 64, nil, nil, e.embed)
	if err != nil {
		t.Fatal(err)
	}
	if ids(got) != "b a c" {
		t.Errorf("SentenceRank on: order %q, want b first, the rest in their order", ids(got))
	}
	got, _, _ = applySentences(ctx, "q", mk(), 150, -1, -1, 64, nil, nil, e.embed)
	if ids(got) != "a b c" {
		t.Errorf("SentenceRank off: order %q, want unchanged", ids(got))
	}
}

func TestApplySentences_SourceSwapAndTrim(t *testing.T) {
	ctx := context.Background()
	long := filler(10) + targetSentence + " " + filler(10)
	mk := func() []retrieval.Hit {
		return hitsFor([2]string{"s#c0", filler(20)}, [2]string{"x", filler(3)}, [2]string{"s#c1", long})
	}
	e := &targetEmbedder{}
	got, _, err := applySentences(ctx, "q", mk(), 20, 2, -1, 200, nil, nil, e.embed)
	if err != nil {
		t.Fatal(err)
	}
	if ids(got) != "s#c1 x s#c0" {
		t.Errorf("SentenceTrim on: order %q, want the passage with the best sentence first for its source", ids(got))
	}
	if !strings.Contains(got[0].Text, targetSentence) || len(strings.Fields(got[0].Text)) > 20 {
		t.Errorf("SentenceTrim on: not cut around the best sentence: %q", got[0].Text)
	}
	// Trim off, rank on: reordered, but cut by query words only.
	got, _, _ = applySentences(ctx, "q", mk(), 20, -1, 3, 200, nil, nil, e.embed)
	if got[0].ID != "s#c1" {
		t.Fatalf("SentenceRank on: order %q", ids(got))
	}
	if want := retrieval.BestPassage(long, "q", 20); got[0].Text != want {
		t.Errorf("SentenceTrim off still cut by sentence: %q", got[0].Text)
	}
}

func TestApplySentences_CapAndOneCall(t *testing.T) {
	ctx := context.Background()
	hs := hitsFor([2]string{"a", filler(5)}, [2]string{"b", filler(5)}, [2]string{"c", targetSentence + " " + filler(4)})
	e := &targetEmbedder{}
	got, _, err := applySentences(ctx, "q", hs, 150, -1, 3, 10, nil, nil, e.embed)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.calls) != 1 {
		t.Fatalf("%d embedding calls, want 1", len(e.calls))
	}
	if n := len(e.calls[0]); n > 10 {
		t.Fatalf("%d sentences embedded, cap 10", n)
	}
	// 15 sentences do not fit in 10: they are joined into longer pieces, so
	// c is still read and its sentence still wins.
	if ids(got) != "c a b" {
		t.Errorf("order %q, want c first", ids(got))
	}
}

func TestApplySentences_FailureKeepsOrder(t *testing.T) {
	mk := func() []retrieval.Hit {
		return hitsFor([2]string{"a", filler(3)}, [2]string{"b", targetSentence + " " + filler(2)})
	}
	for name, e := range map[string]*targetEmbedder{
		"error":          {fail: errors.New("rate limited")},
		"missing vector": {hole: true},
	} {
		got, _, err := applySentences(context.Background(), "q", mk(), 150, 2, 2, 64, nil, nil, e.embed)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if ids(got) != "a b" {
			t.Errorf("%s: order %q, want unchanged", name, ids(got))
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, _, err := applySentences(ctx, "q", mk(), 150, 2, 2, 64, nil, nil, (&targetEmbedder{}).embed); !errors.Is(err, context.Canceled) {
		t.Errorf("cancelled context: err = %v", err)
	}
}

type wordCounter int

func (wordCounter) CountTokens(s string) int { return len(strings.Fields(s)) }
func (w wordCounter) TokenBudget() int       { return int(w) }

// Sentences joined to fit the cap stay within what the model reads; passages
// that no longer fit are left unread, and the others are read as before.
func TestApplySentences_JoinedPiecesFitTheWindow(t *testing.T) {
	hs := hitsFor([2]string{"a", filler(5)}, [2]string{"b", targetSentence + " " + filler(4)}, [2]string{"c", filler(200)})
	e := &targetEmbedder{}
	got, _, err := applySentences(context.Background(), "q", hs, 150, -1, 3, 10, wordCounter(20), nil, e.embed)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.calls) != 1 {
		t.Fatalf("%d embedding calls, want 1", len(e.calls))
	}
	for _, p := range e.calls[0] {
		if n := len(strings.Fields(p)); n > 20 {
			t.Errorf("a piece of %d words, window 20", n)
		}
	}
	if ids(got) != "b a c" {
		t.Errorf("order %q, want the read passages reordered and c after them", ids(got))
	}
}
