package collections

import (
	"context"
	"testing"
	"time"
)

type gatedEmbedder struct{ entered, release chan struct{} }

func (g gatedEmbedder) Embed(context.Context, string) ([]float32, error) {
	select {
	case g.entered <- struct{}{}:
	default:
	}
	<-g.release
	return []float32{1, 0}, nil
}
func (g gatedEmbedder) Dimensions() int { return 2 }

// Reading a collection's key, quota and listing must not wait for an upsert
// that is waiting on its model.
func TestUpsertDoesNotBlockMetadataReads(t *testing.T) {
	g := gatedEmbedder{entered: make(chan struct{}, 1), release: make(chan struct{})}
	m, err := New(Config{Root: t.TempDir(), Embedder: g})
	if err != nil {
		t.Fatal(err)
	}
	defer m.CloseAll()
	_, key, err := m.Create("c", CreateOptions{})
	if err != nil {
		t.Fatal(err)
	}
	upsert := make(chan error, 1)
	go func() {
		_, err := m.Upsert(context.Background(), "c", map[string]string{"a": "some words here"}, nil)
		upsert <- err
	}()
	<-g.entered
	done := make(chan struct{})
	go func() {
		m.CheckKey("c", key)
		m.MaxBody("c")
		m.List()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Error("metadata reads waited for the upsert")
	}
	close(g.release)
	if err := <-upsert; err != nil {
		t.Fatal(err)
	}
}

func (g gatedEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, t := range texts {
		out[i], _ = g.Embed(ctx, t)
	}
	return out, nil
}
