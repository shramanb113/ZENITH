package embedding

import (
	"context"
	"testing"
)

// byLength is a model whose vector is the text's length.
type byLength struct{}

func (byLength) Embed(_ context.Context, s string) ([]float32, error) {
	return []float32{float32(len(s))}, nil
}

func (b byLength) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	out := make([][]float32, len(texts))
	for i, s := range texts {
		out[i], _ = b.Embed(ctx, s)
	}
	return out, nil
}

func (byLength) Dimensions() int { return 1 }

type adopting struct {
	Embedder
	dims *int
}

func (a adopting) AdoptDimensions(n int) { *a.dims = n }

func TestCachingEmbedderWrapsItsBase(t *testing.T) {
	var dims int
	base := adopting{byLength{}, &dims}
	c, err := NewCachingEmbedder(base, 10)
	if err != nil {
		t.Fatal(err)
	}
	c.AdoptDimensions(5)
	if dims != 5 || c.IsRemote() || c.Base() != Embedder(base) || c.Dimensions() != 1 {
		t.Error("wrapper does not forward")
	}
	ctx := context.Background()
	first, err := c.EmbedScratch(ctx, []string{"a piece", "another"})
	if err != nil || len(first) != 2 {
		t.Fatal(first, err)
	}
	first[0][0] = 42
	again, err := c.EmbedScratch(ctx, []string{"a piece"})
	if err != nil || again[0][0] == 42 {
		t.Error("a caller can change the cached vector", err)
	}
	q, err := c.EmbedQueries(ctx, []string{"a piece"})
	if err != nil || q[0][0] != again[0][0] {
		t.Error("a symmetric model embeds queries like documents", err)
	}
}
