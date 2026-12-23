package zenith

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
)

type recordingEmbedder struct {
	mu      sync.Mutex
	batches [][]string
}

func (r *recordingEmbedder) Embed(context.Context, string) ([]float32, error) {
	return []float32{1, 0}, nil
}

func (r *recordingEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.batches = append(r.batches, slices.Clone(texts))
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{1, 0}
	}
	return out, nil
}

func (r *recordingEmbedder) Dimensions() int { return 2 }

// A quantized model's output for one text depends on the other texts in its
// batch, so two builds of the same documents only match if they are batched the
// same way. Equal-length texts make the batching order depend on the input
// order alone.
func TestAddBatch_EmbedsInTheSameOrderEveryBuild(t *testing.T) {
	docs := map[string]string{}
	for i := range 200 {
		docs[fmt.Sprintf("doc-%03d", i)] = fmt.Sprintf("passage number %03d", i)
	}
	build := func() [][]string {
		rec := &recordingEmbedder{}
		db, err := Open(":memory:", WithEmbedder(rec), WithoutWordVectors())
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		if err := db.AddBatch(context.Background(), docs); err != nil {
			t.Fatal(err)
		}
		return rec.batches
	}
	first, second := build(), build()
	if len(first) == 0 {
		t.Fatal("the embedder saw no batch")
	}
	if !slices.EqualFunc(first, second, slices.Equal[[]string]) {
		t.Fatalf("two builds batched the same documents differently:\n%v\n%v", first[0][:5], second[0][:5])
	}
}
