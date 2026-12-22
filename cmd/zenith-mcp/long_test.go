package main

import (
	"context"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
)

type windowed struct{}

func (windowed) Embed(context.Context, string) ([]float32, error) { return []float32{1, 0, 0, 0}, nil }
func (w windowed) EmbedBatch(_ context.Context, ts []string) ([][]float32, error) {
	out := make([][]float32, len(ts))
	for i := range ts {
		out[i] = []float32{1, 0, 0, 0}
	}
	return out, nil
}
func (windowed) Dimensions() int          { return 4 }
func (windowed) CountTokens(s string) int { return len(strings.Fields(s)) }
func (windowed) TokenBudget() int         { return 32 }

func TestUpsertLongDocument_GetDocumentWhole(t *testing.T) {
	mgr, err := collections.New(collections.Config{Root: t.TempDir(), Embedder: windowed{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.CloseAll() })
	tools, handlers := buildTools(mgr)
	s := &server{name: "test", version: "0.0.0", tools: tools, handlers: handlers}
	long := strings.Repeat("needle in a haystack ", 60)

	tool := func(n int, name string, args map[string]any) string {
		text, isErr := toolCallResult(t, call(t, s, "tools/call", n, map[string]any{"name": name, "arguments": args}))
		if isErr {
			t.Fatalf("%s: %s", name, text)
		}
		return text
	}
	said := tool(1, "upsert_document", map[string]any{"collection": "m", "id": "big", "text": long})
	if !strings.Contains(said, "stored as ") || !strings.Contains(said, " passages") {
		t.Fatalf("upsert reply: %q", said)
	}
	if got := tool(2, "get_document", map[string]any{"collection": "m", "id": "big"}); got != long {
		t.Fatalf("get_document returned %d bytes of %d", len(got), len(long))
	}
	if got := tool(3, "search_collection", map[string]any{"collection": "m", "query": "needle"}); strings.Count(got, "big") != 1 {
		t.Fatalf("search: %q", got)
	}
}
