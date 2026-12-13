package retrieval

import (
	"strings"
	"testing"
)

func words(n int, w string) string { return strings.TrimSpace(strings.Repeat(w+" ", n)) }

// Ranked chunks go in best-first until the token budget is spent; every
// included chunk is numbered and cited, and the numbers in the text match the
// citation list.
func TestAssemble_FillsBudgetBestFirstWithCitations(t *testing.T) {
	hits := []Hit{
		{ID: "a", Text: words(40, "alpha"), Source: "a.pdf"},
		{ID: "b", Text: words(40, "beta"), Source: "b.pdf"},
		{ID: "c", Text: words(40, "gamma"), Source: "c.pdf"},
	}
	ctx := Assemble(hits, Budget{MaxTokens: 90, Count: WordCount})

	if len(ctx.Citations) != 2 {
		t.Fatalf("want 2 chunks within 90 tokens (40 words each), got %d", len(ctx.Citations))
	}
	if ctx.Citations[0].ID != "a" || ctx.Citations[1].ID != "b" {
		t.Fatalf("best-first order broken: %+v", ctx.Citations)
	}
	if ctx.Citations[0].N != 1 || ctx.Citations[1].N != 2 {
		t.Fatalf("citation numbers must be 1..n: %+v", ctx.Citations)
	}
	if !strings.Contains(ctx.Text, "[1] alpha") || !strings.Contains(ctx.Text, "[2] beta") {
		t.Fatalf("text must carry the same numbers: %q", ctx.Text)
	}
	if strings.Contains(ctx.Text, "gamma") {
		t.Fatal("a chunk over budget leaked into the context")
	}
	if ctx.Tokens > 90 {
		t.Fatalf("context is %d tokens, budget 90", ctx.Tokens)
	}
}

// A chunk too big for what is left is skipped, not allowed to block smaller,
// lower-ranked chunks that still fit.
func TestAssemble_SkipsOversizedChunkAndKeepsFilling(t *testing.T) {
	hits := []Hit{
		{ID: "small1", Text: words(10, "one")},
		{ID: "huge", Text: words(500, "huge")},
		{ID: "small2", Text: words(10, "two")},
	}
	ctx := Assemble(hits, Budget{MaxTokens: 60, Count: WordCount})
	var ids []string
	for _, c := range ctx.Citations {
		ids = append(ids, c.ID)
	}
	if strings.Join(ids, ",") != "small1,small2" {
		t.Fatalf("got %v, want [small1 small2]", ids)
	}
	if !ctx.Truncated {
		t.Fatal("Truncated must report that a hit was left out")
	}
}

func TestAssemble_EmptyInputGivesEmptyContext(t *testing.T) {
	ctx := Assemble(nil, Budget{MaxTokens: 100, Count: WordCount})
	if ctx.Text != "" || len(ctx.Citations) != 0 || ctx.Truncated {
		t.Fatalf("expected an empty context, got %+v", ctx)
	}
}
