package index

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

// Keyword-only is announced once at open; every explain after that must not warn again.
func TestExplainDoesNotWarnWhenThereIsNoModel(t *testing.T) {
	var buf bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&buf, nil)))
	defer slog.SetDefault(old)

	e := &Engine{embedder: embedding.NewDeterministicEmbedder(8)}
	vec, err := e.queryEmbeddingForExplain(context.Background(), "kubernetes")
	if err != nil || vec != nil {
		t.Fatalf("want no vector and no error, got %v, %v", vec, err)
	}
	if strings.Contains(buf.String(), "semantic signal unavailable") {
		t.Fatalf("unexpected warning: %s", buf.String())
	}
}
