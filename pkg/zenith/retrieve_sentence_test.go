package zenith

import (
	"context"
	"errors"
	"hash/fnv"
	"maps"
	"math/rand"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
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
	// hook, when set, runs once, inside the EmbedBatch call that embeds the
	// fact sentence: the call Retrieve makes for sentences.
	hook func()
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
	var hook func()
	if slices.Contains(ts, buriedFact) {
		hook, e.hook = e.hook, nil
	}
	e.mu.Unlock()
	if hook != nil {
		hook()
	}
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
	on := retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 8, SentenceTrim: 8, PassageWords: 30})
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
	ro := RetrieveOptions{MinRelevance: -1, PassageWords: 30, SentenceTrim: -1}
	if off := retrieveBuried(t, db, ro); strings.Contains(off.Text, buriedFact) {
		t.Fatalf("fixture: keyword trim should miss the fact, got %q", off.Text)
	}
	ro.SentenceTrim = 8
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
	retrieveBuried(t, db, RetrieveOptions{}) // calibrates
	e.calls()
	retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 30, SentenceTrim: 30})
	got := e.calls()
	if len(got) != 1 || got[0] > 64 || got[0] < 40 {
		t.Fatalf("EmbedBatch sizes = %v, want one call of at most 64 sentences (13 long passages)", got)
	}
}

func TestRetrieve_SentenceRelevanceOffIsUnchanged(t *testing.T) {
	db, e := openBuriedDB(t, 3)
	for _, floor := range []float64{0, -1} {
		off := retrieveBuried(t, db, RetrieveOptions{MinRelevance: floor, SentenceRelevance: -1, SentenceTrim: -1, PassageWords: 30})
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

func TestRetrieve_SentenceLiftAndTrimAreSeparate(t *testing.T) {
	db, _ := openBuriedDB(t, 0)
	lift := retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 8, PassageWords: 30})
	if !cites(lift, "buried") || strings.Contains(lift.Text, buriedFact) {
		t.Errorf("lift alone should cite the passage and cut it by the query's words, got %q", lift.Text)
	}
	trim := retrieveBuried(t, db, RetrieveOptions{SentenceTrim: 8, PassageWords: 30})
	if cites(trim, "buried") {
		t.Errorf("trim alone must not lift a passage over the floor: %q", trim.Text)
	}
}

// Passages above the floor that only need trimming must not use up the
// sentences before a passage below the floor is judged.
func TestRetrieve_SentenceBudgetGoesToLiftingFirst(t *testing.T) {
	db, _ := openBuriedDB(t, 0)
	for i := range 6 {
		n := string(rune('a' + i))
		text := strings.Repeat("Someone can catch evening transport says note "+n+" today. ", 12)
		if err := db.Add(context.Background(), "leading-"+n, text); err != nil {
			t.Fatal(err)
		}
	}
	pc := retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 8, SentenceTrim: 8, PassageWords: 30})
	if !strings.Contains(pc.Text, "Someone can catch") {
		t.Fatalf("fixture: the leading passages should be above the floor: %q", pc.Text)
	}
	if !cites(pc, "buried") || !strings.Contains(pc.Text, buriedFact) {
		t.Fatalf("the buried passage was never judged: %q", pc.Text)
	}
}

// Sentences are embedded without the database lock, so writers go on; a
// document they change or remove meanwhile is left out of the answer.
func TestRetrieve_SentenceEmbeddingHoldsNoLock(t *testing.T) {
	ctx := context.Background()
	for name, write := range map[string]func(*DB) error{
		"changed": func(db *DB) error { return db.Add(ctx, "buried", "Something else entirely.") },
		"removed": func(db *DB) error { return db.Delete(ctx, "buried") },
		"other":   func(db *DB) error { return db.Add(ctx, "new", "An unrelated note.") },
	} {
		t.Run(name, func(t *testing.T) {
			db, e := openBuriedDB(t, 0)
			done := make(chan error, 1)
			e.hook = func() {
				go func() { done <- write(db) }()
				select {
				case err := <-done:
					if err != nil {
						t.Error(err)
					}
				case <-time.After(5 * time.Second):
					t.Error("a write waited for the sentences to be embedded")
				}
			}
			pc := retrieveBuried(t, db, RetrieveOptions{SentenceRelevance: 8, SentenceTrim: 8, PassageWords: 30})
			if got, want := cites(pc, "buried"), name == "other"; got != want {
				t.Errorf("buried cited: %v, want %v: %q", got, want, pc.Text)
			}
		})
	}
}

func TestRetrieve_CloseWhileEmbeddingSentences(t *testing.T) {
	db, e := openBuriedDB(t, 0)
	closed := make(chan error, 1)
	e.hook = func() {
		go func() { closed <- db.Close() }()
		time.Sleep(50 * time.Millisecond) // let Close reach its lock
	}
	_, err := db.Retrieve(context.Background(), buriedQuery, RetrieveOptions{SentenceRelevance: 8})
	if err != nil && !errors.Is(err, ErrClosed) {
		t.Fatal(err)
	}
	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Close never returned")
	}
	if _, err := db.Retrieve(context.Background(), buriedQuery, RetrieveOptions{SentenceRelevance: 8}); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v, want ErrClosed", err)
	}
}

func TestRetrieve_CancelledWhileEmbeddingSentences(t *testing.T) {
	for name, ro := range map[string]RetrieveOptions{
		"lifting":  {SentenceRelevance: 8},
		"trimming": {MinRelevance: -1, SentenceTrim: 8, PassageWords: 30},
	} {
		t.Run(name, func(t *testing.T) {
			db, e := openBuriedDB(t, 0)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			e.hook = cancel
			pc, err := db.Retrieve(ctx, buriedQuery, ro)
			if !errors.Is(err, context.Canceled) || pc.Text != "" {
				t.Fatalf("got %q, err %v; want context.Canceled", pc.Text, err)
			}
		})
	}
}

func TestCutPassage_FallsBackToTheQuerysWords(t *testing.T) {
	text := strings.Repeat("plain filler words here ", 20) + "The coach leaves soon. " + strings.Repeat("more of the same ", 20)
	got := cutPassage(text, "coach", "a sentence this text does not hold", 10)
	if !strings.Contains(got, "coach") {
		t.Fatalf("got %q", got)
	}
}
