//go:build cgo

package localembedder

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
)

// The bundled model is int8 and quantises each forward pass as a whole, so a
// text embedded next to others used to get a different vector than on its own.
// An index must not depend on what a text happened to be batched with.
func TestEmbedBatch_VectorDoesNotDependOnBatchMates(t *testing.T) {
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	texts := []string{
		"a short line",
		strings.Repeat("the write-ahead log is replayed after a crash. ", 40),
		"func (db *DB) Close() error",
		"",
		strings.Repeat("sentence vectors ", 90),
		"another short line",
	}
	want := make([][]float32, len(texts))
	for i, s := range texts {
		if want[i], err = e.Embed(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	// Several callers at once, as concurrent collections do.
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := e.EmbedBatch(ctx, texts)
			if err != nil {
				t.Error(err)
				return
			}
			for i := range texts {
				if !slices.Equal(got[i], want[i]) {
					t.Errorf("text %d: batch vector differs from the single one", i)
				}
			}
		}()
	}
	wg.Wait()
}

func TestEmbedBatch_Cancelled(t *testing.T) {
	e, err := New()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := e.EmbedBatch(ctx, []string{"a", "b"}); err == nil {
		t.Fatal("want the context's error")
	}
}
