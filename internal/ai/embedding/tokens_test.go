package embedding

import (
	"context"
	"strings"
	"testing"
)

type countingBase struct{ DeterministicEmbedder }

func (countingBase) CountTokens(s string) int { return len(strings.Fields(s)) }
func (countingBase) TokenBudget() int         { return 30 }
func (countingBase) Embed(context.Context, string) ([]float32, error) {
	return []float32{1}, nil
}

func TestCachingEmbedder_ForwardsTokenCounter(t *testing.T) {
	c, err := NewCachingEmbedder(&countingBase{}, 10)
	if err != nil {
		t.Fatal(err)
	}
	var tc TokenCounter = c
	if tc.TokenBudget() != 30 || tc.CountTokens("a b c") != 3 {
		t.Fatalf("budget %d count %d", tc.TokenBudget(), tc.CountTokens("a b c"))
	}

	plain, err := NewCachingEmbedder(NewDeterministicEmbedder(4), 10)
	if err != nil {
		t.Fatal(err)
	}
	if plain.TokenBudget() != 0 || plain.CountTokens("a b c") != 0 {
		t.Fatalf("an embedder without a counter must report budget 0, got %d", plain.TokenBudget())
	}
}
