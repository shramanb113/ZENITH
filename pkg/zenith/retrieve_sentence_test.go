package zenith

import (
	"context"
	"hash/fnv"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
)

const (
	buriedQuery = "where can someone catch that evening transport"
	buriedFact  = "The night coach leaves from stand F beside our central library."
)

// buriedEmbedder puts the query and the fact sentence in one direction, a long
// text that holds the fact away from it (the dilution of a mean-pooled vector),
// and everything else in an arbitrary direction of its own.
type buriedEmbedder struct {
	mu      sync.Mutex
	batches []int // size of every EmbedBatch call
}

func (e *buriedEmbedder) Dimensions() int { return 64 }

func (e *buriedEmbedder) vec(text string) []float32 {
	v := make([]float32, 64)
	holds := strings.Contains(text, "night coach")
	switch {
	case text == buriedQuery, holds && len(strings.Fields(text)) <= 40:
		v[0] = 1
	case holds:
		v[0] = 0.15
		v[1] = 1
	default:
		h := fnv.New64a()
		h.Write([]byte(text))
		r := rand.New(rand.NewSource(int64(h.Sum64())))
		for i := 2; i < len(v); i++ {
			v[i] = float32(r.NormFloat64())
		}
		// A little towards the query, so that it outranks the diluted passage.
		v[0] = 2
	}
	return v
}

func (e *buriedEmbedder) Embed(_ context.Context, t string) ([]float32, error) { return e.vec(t), nil }

func (e *buriedEmbedder) EmbedBatch(_ context.Context, ts []string) ([][]float32, error) {
	e.mu.Lock()
	e.batches = append(e.batches, len(ts))
	e.mu.Unlock()
	out := make([][]float32, len(ts))
	for i, t := range ts {
		out[i] = e.vec(t)
	}
	return out, nil
}

// calls returns the batch sizes since the last call of calls.
func (e *buriedEmbedder) calls() []int {
	e.mu.Lock()
	defer e.mu.Unlock()
	b := e.batches
	e.batches = nil
	return b
}

// openBuriedDB holds one long document with the fact in its middle and, when
// others > 0, that many long documents about nothing in particular.
func openBuriedDB(t *testing.T, others int) (*DB, *buriedEmbedder) {
	t.Helper()
	e := &buriedEmbedder{}
	db, err := Open(":memory:", WithEmbedder(e))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	filler := func(word string) string {
		return strings.Repeat("Members keep their "+word+" plots tidy and water them during dry weeks. ", 6)
	}
	docs := map[string]string{"buried": filler("garden") + buriedFact + " " + filler("orchard")}
	for i := range others {
		docs["other-"+string(rune('a'+i))] = strings.Repeat("Paragraph "+string(rune('a'+i))+" describes another matter at some length here. ", 12)
	}
	for _, id := range slices.Sorted(maps.Keys(docs)) {
		if err := db.Add(context.Background(), id, docs[id]); err != nil {
			t.Fatal(err)
		}
	}
	return db, e
}

func retrieveBuried(t *testing.T, db *DB, ro RetrieveOptions) PromptContext {
	t.Helper()
	pc, err := db.Retrieve(context.Background(), buriedQuery, ro)
	if err != nil {
		t.Fatal(err)
	}
	return pc
}

func cites(pc PromptContext, id string) bool {
	return slices.ContainsFunc(pc.Citations, func(c Citation) bool { return c.Source == id || c.ID == id })
}

func TestRetrieve_SentenceRelevanceLiftsBuriedFact(t *testing.T) {
	db, _ := openBuriedDB(t, 0)
	// The window is shorter than the passage, and the query shares no word with
	// the fact, so only the sentence's meaning can place it.
	off := retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: -1, PassageWords: 30})
	if cites(off, "buried") {
		t.Fatalf("fixture: the passage should be below the floor, got %q", off.Text)
	}
	on := retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 8, PassageWords: 30})
	if !cites(on, "buried") || !strings.Contains(on.Text, buriedFact) {
		t.Fatalf("fact not retrieved: %q", on.Text)
	}
	if n := len(strings.Fields(on.Text)); n > 31 {
		t.Errorf("passage not trimmed: %d words", n)
	}
}

// With no floor the passage is in the context either way; the window must still
// be the one that holds the sentence which means the same as the query.
func TestRetrieve_SentenceRelevanceTrimsAroundTheBestSentence(t *testing.T) {
	db, _ := openBuriedDB(t, 0)
	ro := RetrieveOptions{MinRelevance: -1, PassageWords: 30, SentenceRelevance: -1}
	if off := retrieveBuried(t, db, ro); strings.Contains(off.Text, buriedFact) {
		t.Fatalf("fixture: keyword trim should miss the fact, got %q", off.Text)
	}
	ro.SentenceRelevance = 8
	if on := retrieveBuried(t, db, ro); !strings.Contains(on.Text, buriedFact) {
		t.Fatalf("fact cut off: %q", on.Text)
	}
}

func TestRetrieve_SentenceRelevanceJudgesLeadingCandidatesOnly(t *testing.T) {
	// The fact's passage points away from the query, so it is ranked last.
	db, _ := openBuriedDB(t, 3)
	if pc := retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 1}); cites(pc, "buried") {
		t.Fatalf("a candidate past the first was judged: %q", pc.Text)
	}
	if pc := retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 30}); !cites(pc, "buried") {
		t.Fatalf("fact not retrieved: %q", pc.Text)
	}
}

func TestRetrieve_SentenceRelevanceOneEmbedCall(t *testing.T) {
	db, e := openBuriedDB(t, 12)
	retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: -1}) // calibrates
	e.calls()
	retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 30})
	got := e.calls()
	if len(got) != 1 || got[0] > 64 || got[0] < 40 {
		t.Fatalf("EmbedBatch sizes = %v, want one call of at most 64 sentences (13 long passages)", got)
	}
}

func TestRetrieve_SentenceRelevanceOffIsUnchanged(t *testing.T) {
	db, e := openBuriedDB(t, 3)
	for _, floor := range []float64{0, -1} {
		off := retrieveBuried(t, db, RetrieveOptions{MinRelevance: floor, SentenceRelevance: -1, PassageWords: 30})
		e.calls()
		def := retrieveBuried(t, db, RetrieveOptions{MinRelevance: floor, PassageWords: 30})
		if got := e.calls(); len(got) != 0 {
			t.Errorf("floor %v: the default embedded sentences: %v", floor, got)
		}
		if def.Text != off.Text {
			t.Errorf("floor %v: default differs from off:\n%q\n%q", floor, def.Text, off.Text)
		}
	}
}
