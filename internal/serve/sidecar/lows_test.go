package sidecar

import (
	"context"
	"testing"
	"time"
)

type hangEmbedder struct{ stuck, release chan struct{} }

func (h hangEmbedder) Dimensions() int { return 3 }
func (h hangEmbedder) Embed(_ context.Context, text string) ([]float32, error) {
	if text == "hang" {
		h.stuck <- struct{}{}
		<-h.release
	}
	return []float32{1, 0, 0}, nil
}
func (h hangEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i := range out {
		out[i] = []float32{1, 0, 0}
	}
	return out, nil
}

// Closing a namespace waits for its searches; that must not stall the others.
func TestClosingOneNamespaceDoesNotStallTheRest(t *testing.T) {
	emb := hangEmbedder{make(chan struct{}, 1), make(chan struct{})}
	s, ts, _, _ := newTest(t, func(c *Config) { c.Embedder = emb })
	put(t, ts, "a", "hello world")
	put(t, ts, "b", "hello there")

	n := s.touch("a")
	searched := make(chan struct{})
	go func() { _, _ = n.db.Search(context.Background(), "hang"); close(searched) }()
	<-emb.stuck
	deleted := make(chan struct{})
	go func() { do(t, ts, "DELETE", "/v1/ns/a", nil, nil); close(deleted) }()
	time.Sleep(200 * time.Millisecond)

	other := make(chan struct{})
	go func() { s.touch("b"); close(other) }()
	select {
	case <-other:
	case <-time.After(3 * time.Second):
		t.Error("namespace b is stalled by the close of a")
	}
	close(emb.release)
	<-searched
	<-deleted
}

func TestChromaWhereLimits(t *testing.T) {
	deep := map[string]any{"a": "b"}
	for range 40 {
		deep = map[string]any{"$and": []any{deep}}
	}
	if _, err := chromaWhereToFilter(deep); err == nil {
		t.Error("a filter 40 levels deep was accepted")
	}
	wide := make([]any, 2000)
	for i := range wide {
		wide[i] = map[string]any{"a": "b"}
	}
	if _, err := chromaWhereToFilter(map[string]any{"$or": wide}); err == nil {
		t.Error("a filter of 2000 clauses was accepted")
	}
}
