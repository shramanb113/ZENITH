package reranker

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/index"
)

// fakeScorer scores docs by a caller-supplied lookup, so tests can assert
// exact reordering without an ONNX runtime.
type fakeScorer struct {
	logits map[string]float32 // doc text -> logit
	err    error
}

func (f *fakeScorer) ScoreBatch(_ context.Context, _ string, docs []string) ([]float32, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make([]float32, len(docs))
	for i, d := range docs {
		out[i] = f.logits[d]
	}
	return out, nil
}

func textLookup(m map[string]string) TextLookup {
	return func(id string) (string, bool) {
		t, ok := m[id]
		return t, ok
	}
}

func TestRerank_ReordersByLogit(t *testing.T) {
	raw := []index.SearchResponse{
		{ID: "a", Score: 0.9}, // hybrid winner, but the cross-encoder disagrees
		{ID: "b", Score: 0.5}, // hybrid loser, but the cross-encoder prefers it
	}
	texts := map[string]string{"a": "irrelevant text", "b": "relevant text"}
	s := &fakeScorer{logits: map[string]float32{"irrelevant text": -5, "relevant text": 5}}

	got := RerankWith(context.Background(), s, "query", raw, textLookup(texts), Options{Blend: 2})
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "a" {
		t.Fatalf("got %+v, want [b, a]", got)
	}
	if got[0].Score <= got[1].Score || got[1].Score <= 0 {
		t.Fatalf("scores must be positive and follow the order: %+v", got)
	}
	if raw[0].ID != "a" || raw[0].Score != 0.9 {
		t.Fatalf("raw was modified: %+v", raw)
	}
}

// recorder keeps what it was asked to score.
type recorder struct{ docs []string }

func (r *recorder) ScoreBatch(_ context.Context, _ string, docs []string) ([]float32, error) {
	r.docs = append(r.docs, docs...)
	return make([]float32, len(docs)), nil
}

func longText(match string) string {
	filler := strings.Repeat("lorem ipsum dolor sit amet ", 120)
	return "OPENING " + filler + match + " " + filler
}

func TestRerank_FeedsBestPassage(t *testing.T) {
	const match = "the refund window for annual subscriptions is thirty days"
	texts := textLookup(map[string]string{"a": longText(match)})
	raw := []index.SearchResponse{{ID: "a", Score: 1}}
	s := &recorder{}
	RerankWith(context.Background(), s, "refund window annual subscriptions", raw, texts, Options{})
	if len(s.docs) != 1 {
		t.Fatalf("scored %d docs, want 1", len(s.docs))
	}
	if !strings.Contains(s.docs[0], match) || strings.Contains(s.docs[0], "OPENING") {
		t.Fatalf("want the matching middle, not the opening: %.200q", s.docs[0])
	}

	// Window caps the words fed.
	s = &recorder{}
	RerankWith(context.Background(), s, "refund window", raw, texts, Options{Window: 12})
	if n := len(strings.Fields(s.docs[0])); n != 12 {
		t.Fatalf("Window 12 fed %d words", n)
	}
}

// heavy is a scorer whose tokenizer spends four tokens on every word.
type heavy struct{ recorder }

func (h *heavy) PassageTokens(_, passage string) (used, budget int) {
	return 4 * len(strings.Fields(passage)), 200
}

func TestRerank_PassageFitsModelWindow(t *testing.T) {
	const match = "the refund window is thirty days"
	h := &heavy{}
	RerankWith(context.Background(), h, "refund window", []index.SearchResponse{{ID: "a", Score: 1}},
		textLookup(map[string]string{"a": longText(match)}), Options{})
	used, budget := h.PassageTokens("", h.docs[0])
	if used > budget || used < budget/2 {
		t.Fatalf("passage uses %d of %d tokens", used, budget)
	}
	if !strings.Contains(h.docs[0], match) {
		t.Fatalf("lost the match: %q", h.docs[0])
	}
}

// inverter prefers the candidates in exactly the reverse of the order given.
type inverter struct{}

func (inverter) ScoreBatch(_ context.Context, _ string, docs []string) ([]float32, error) {
	out := make([]float32, len(docs))
	for i := range out {
		out[i] = float32(i)
	}
	return out, nil
}

func ranked(n int) ([]index.SearchResponse, map[string]string) {
	raw := make([]index.SearchResponse, n)
	texts := map[string]string{}
	for i := range raw {
		id := fmt.Sprintf("d%02d", i)
		raw[i] = index.SearchResponse{ID: id, Score: float64(n - i)}
		texts[id] = id + " text"
	}
	return raw, texts
}

func TestRerank_BlendKeepsStrongFused(t *testing.T) {
	for _, n := range []int{2, 3, 5, 20, 50} {
		raw, texts := ranked(n)
		got := RerankWith(context.Background(), inverter{}, "q", raw, textLookup(texts), Options{Depth: n, Blend: 1})
		at := slices.IndexFunc(got, func(r index.SearchResponse) bool { return r.ID == "d00" })
		if at < 0 || at > 2 {
			t.Errorf("n=%d: the fused first result is at position %d, want third or better", n, at+1)
		}
	}
}

func TestRerank_DepthBound(t *testing.T) {
	for _, depth := range []int{0, 3, 7} {
		want := depth
		if want == 0 {
			want = DefaultDepth
		}
		raw, texts := ranked(want + 5)
		s := &recorder{}
		got := RerankWith(context.Background(), s, "q", raw, textLookup(texts), Options{Depth: depth})
		if len(s.docs) != want {
			t.Fatalf("depth %d scored %d candidates, want %d", depth, len(s.docs), want)
		}
		if len(got) != len(raw) {
			t.Fatalf("got %d results, want %d", len(got), len(raw))
		}
		for i := want; i < len(raw); i++ {
			if got[i].ID != raw[i].ID {
				t.Fatalf("tail[%d] = %q, want %q", i, got[i].ID, raw[i].ID)
			}
		}
		// Callers sort by score, so the scores themselves must keep the tail below.
		for i := 1; i < len(got); i++ {
			if got[i].Score > got[i-1].Score || (i >= want && got[i].Score >= got[i-1].Score) {
				t.Fatalf("depth %d: score at %d (%v) does not stay below %v", depth, i, got[i].Score, got[i-1].Score)
			}
		}
	}
}

func TestRerank_FailureIsNoop(t *testing.T) {
	raw := []index.SearchResponse{{ID: "a", Score: 0.9}, {ID: "b", Score: 0.5}}
	both := map[string]string{"a": "x", "b": "y"}
	for name, got := range map[string][]index.SearchResponse{
		"scorer error": Rerank(context.Background(), &fakeScorer{err: errors.New("ort failure")}, "q", raw, textLookup(both)),
		"missing text": Rerank(context.Background(), &fakeScorer{}, "q", raw, textLookup(map[string]string{"a": "x"})),
		"short answer": Rerank(context.Background(), short{}, "q", raw, textLookup(both)),
	} {
		if !reflect.DeepEqual(got, raw) {
			t.Errorf("%s: got %+v, want raw unchanged", name, got)
		}
	}
}

type short struct{}

func (short) ScoreBatch(context.Context, string, []string) ([]float32, error) {
	return []float32{1}, nil
}

func TestRerank_NilScorerIsNoop(t *testing.T) {
	raw := []index.SearchResponse{{ID: "a", Score: 0.9}}
	got := Rerank(context.Background(), nil, "q", raw, textLookup(nil))
	if len(got) != 1 || got[0].ID != "a" {
		t.Fatalf("expected raw unchanged with nil scorer, got %+v", got)
	}
}

func TestRerank_EmptyRaw(t *testing.T) {
	got := Rerank(context.Background(), &fakeScorer{}, "q", nil, textLookup(nil))
	if len(got) != 0 {
		t.Fatalf("expected empty result for empty raw, got %+v", got)
	}
}
