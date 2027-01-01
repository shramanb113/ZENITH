package zenith

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// markEmbedder puts texts holding "TARGET" (and the query) together and counts
// every text it is asked for.
type markEmbedder struct{ asked atomic.Int64 }

func markVector(text string) []float32 {
	if strings.Contains(text, "TARGET") || text == "which gate code" {
		return []float32{1, 0.1}
	}
	return []float32{0.1, 1}
}

func (e *markEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	e.asked.Add(1)
	return markVector(text), nil
}

func (e *markEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	e.asked.Add(int64(len(texts)))
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i] = markVector(t)
	}
	return out, nil
}

func (*markEmbedder) Dimensions() int { return 2 }

// With stored sentence vectors a search embeds at most the query and the
// sentences of the best group, and a long passage is still cut around the part
// that is about it.
func TestRetrieve_CutsByStoredGroups(t *testing.T) {
	ctx := context.Background()
	emb := &markEmbedder{}
	db, err := Open(":memory:", WithEmbedder(emb), WithoutWordVectors(), WithQueryCacheSize(0))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	text := filler(30) + targetSentence + " " + filler(30)
	if err := db.Add(ctx, "doc", text); err != nil {
		t.Fatal(err)
	}
	ro := RetrieveOptions{PassageWords: 60, MinRelevance: -1, RelativeFloor: -1, EmptyBelow: -1}
	// The first call also measures the noise floor.
	if _, err := db.Retrieve(ctx, "which gate code", ro); err != nil {
		t.Fatal(err)
	}
	emb.asked.Store(0)
	pc, err := db.Retrieve(ctx, "which gate code", ro)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(pc.Text, targetSentence) {
		t.Errorf("not cut around the target: %q", pc.Text)
	}
	// The query, asked for at most three times, and one group's sentences.
	all := int64(len(retrieval.SentenceSpans(text)))
	if n := emb.asked.Load(); n >= all {
		t.Errorf("%d texts embedded by a search of a passage of %d sentences", n, all)
	}
}

func TestApplySentences_StoredGroups(t *testing.T) {
	ctx := context.Background()
	long := filler(10) + targetSentence + " " + filler(10)
	at := len(strings.Fields(filler(10)))
	mk := func() []retrieval.Hit {
		return hitsFor([2]string{"s#c0", filler(3)}, [2]string{"x", filler(3)}, [2]string{"s#c1", long})
	}
	stored := []storedRead{
		{ok: true, whole: true, cos: 0.2},
		{},
		{ok: true, cos: 0.9, span: [2]int{at, at + 8}},
	}
	e := &targetEmbedder{}
	got, _, err := applySentences(ctx, "q", mk(), 20, 2, -1, 64, nil, stored, e.embed)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.calls) != 1 || len(e.calls[0]) != 1 {
		t.Errorf("want one call for the best group's one sentence, got %q", e.calls)
	}
	if ids(got) != "s#c1 x s#c0" || !strings.Contains(got[0].Text, targetSentence) || len(strings.Fields(got[0].Text)) > 20 {
		t.Errorf("order %q, first %q", ids(got), got[0].Text)
	}

	// A source with a passage that has nothing stored is read by sentence.
	stored[0] = storedRead{}
	e.calls = nil
	got, _, err = applySentences(ctx, "q", mk(), 20, 2, -1, 64, nil, stored, e.embed)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.calls) != 1 || len(e.calls[0]) != 3+21 {
		t.Fatalf("calls %d", len(e.calls))
	}
	if ids(got) != "s#c1 x s#c0" {
		t.Errorf("order %q", ids(got))
	}
}

// A source's only hit is cut around its best stored group without reading any
// sentence, unless the group is longer than the cut or SentenceRank is on.
func TestApplySentences_LoneHitCutFromStoredGroup(t *testing.T) {
	ctx := context.Background()
	long := filler(10) + targetSentence + " " + filler(10)
	at := len(strings.Fields(filler(10)))
	stored := []storedRead{{ok: true, cos: 0.9, span: [2]int{at, at + len(strings.Fields(targetSentence))}}}
	for _, c := range []struct {
		name        string
		words, rank int
		calls       int
	}{
		{"lone hit", 20, -1, 0},
		{"group longer than the cut", 5, -1, 1},
		{"SentenceRank on", 20, 3, 1},
	} {
		e := &targetEmbedder{}
		got, _, err := applySentences(ctx, "q", hitsFor([2]string{"a", long}), c.words, 2, c.rank, 64, nil, stored, e.embed)
		if err != nil {
			t.Fatal(err)
		}
		if len(e.calls) != c.calls {
			t.Errorf("%s: %d embedding calls, want %d", c.name, len(e.calls), c.calls)
		}
		if c.words == 20 && (!strings.Contains(got[0].Text, targetSentence) || len(strings.Fields(got[0].Text)) > c.words) {
			t.Errorf("%s: cut to %q", c.name, got[0].Text)
		}
	}
}
