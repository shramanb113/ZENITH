package zenith_test

import (
	"errors"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// A DB must be able to say whether meaning-based search is actually active.
// Without it, a build that silently lost its embedding model looks identical
// to one that has it, and quality drops with no signal.
func TestSemantic_ReportsWhetherVectorSearchIsActive(t *testing.T) {
	cases := []struct {
		name string
		opts []zenith.Option
		want bool
	}{
		{"bm25 only", []zenith.Option{zenith.WithBM25Only()}, false},
		{"unavailable embedder", []zenith.Option{zenith.WithEmbedder(embedding.NewDeterministicEmbedder(384))}, false},
		{"working custom embedder", []zenith.Option{zenith.WithEmbedder(&fixedVecEmbedder{dims: 4})}, true},
	}
	for _, c := range cases {
		db, err := zenith.Open(":memory:", c.opts...)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if got := db.Semantic(); got != c.want {
			t.Errorf("%s: Semantic() = %v, want %v", c.name, got, c.want)
		}
		db.Close()
	}
}

func TestWithRequireSemantic_FailsFastWhenNoModelIsAvailable(t *testing.T) {
	_, err := zenith.Open(":memory:", zenith.WithEmbedder(embedding.NewDeterministicEmbedder(384)), zenith.WithRequireSemantic())
	if !errors.Is(err, zenith.ErrSemanticUnavailable) {
		t.Fatalf("got %v, want ErrSemanticUnavailable", err)
	}
	// Asking for semantic search while also choosing BM25-only is contradictory.
	if _, err := zenith.Open(":memory:", zenith.WithBM25Only(), zenith.WithRequireSemantic()); !errors.Is(err, zenith.ErrSemanticUnavailable) {
		t.Fatalf("BM25-only + require-semantic: got %v, want ErrSemanticUnavailable", err)
	}
}
