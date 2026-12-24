package index

import (
	"context"
	"fmt"
	"strings"
	"testing"
)

// Rebuilding the fuzzy dictionary costs a sort and an FST build over the whole
// vocabulary. A batch write that does it itself makes loading a folder, which
// writes one batch a file, quadratic: it was 82% of the time to index 6,175
// files. The write only marks the dictionary stale; the next reader builds it.
func TestBatchWrites_LeaveFSTRebuildToTheNextReader(t *testing.T) {
	ctx := context.Background()
	docs := []BatchDoc{
		{ID: "d1", Text: "kubernetes cluster service"},
		{ID: "d2", Text: "kubernetes deployment pod"},
	}
	writes := map[string]func(*Engine) error{
		"AddBatch":       func(e *Engine) error { return e.AddBatch(ctx, docs) },
		"AddTransaction": func(e *Engine) error { return e.AddTransaction(ctx, docs, newFakeTxn()) },
	}
	for name, write := range writes {
		t.Run(name, func(t *testing.T) {
			e := newTestEngine()
			if err := write(e); err != nil {
				t.Fatal(err)
			}
			if e.fst.IsBuilt() {
				t.Fatal("the write rebuilt the FST")
			}
			// A reader that goes through the FST sees what was written.
			_, hits, err := e.ExplainFiltered(ctx, "kubernets", nil)
			if err != nil {
				t.Fatal(err)
			}
			if len(hits) != 2 {
				t.Fatalf("a misspelt word explains %d documents, want 2", len(hits))
			}
		})
	}
}

// BenchmarkAddBatch_LargeVocabulary is one small file added to an index that
// already holds many words.
func BenchmarkAddBatch_LargeVocabulary(b *testing.B) {
	ctx := context.Background()
	e := newTestEngine()
	var words strings.Builder
	for i := range 100_000 {
		fmt.Fprintf(&words, "term%dx ", i)
	}
	if err := e.AddBatch(ctx, []BatchDoc{{ID: "vocab", Text: words.String()}}); err != nil {
		b.Fatal(err)
	}
	b.ResetTimer()
	for i := range b.N {
		docs := []BatchDoc{
			{ID: fmt.Sprintf("f%d#c0", i), Text: fmt.Sprintf("alpha new%dy", i)},
			{ID: fmt.Sprintf("f%d#c1", i), Text: "beta gamma"},
		}
		if err := e.AddBatch(ctx, docs); err != nil {
			b.Fatal(err)
		}
	}
}
