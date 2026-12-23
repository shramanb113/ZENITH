package main

import (
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

func TestBuildEmbedderFromEnvironment(t *testing.T) {
	t.Setenv("ZENITH_EMBEDDER", "api")
	t.Setenv("ZENITH_EMBED_MODEL", "m")
	t.Setenv("ZENITH_EMBED_API_KEY", "k")
	emb, ok, err := buildEmbedder(nil)
	if err != nil || !ok || !embedding.IsRemote(emb) {
		t.Fatalf("api: %v %v %v", emb, ok, err)
	}
	if n := emb.(embedding.Named).Name(); !strings.HasPrefix(n, "api:") {
		t.Errorf("name = %q", n)
	}

	t.Setenv("ZENITH_EMBED_MODEL", "")
	if _, _, err := buildEmbedder(nil); err == nil {
		t.Error("api without a model was accepted")
	}
	t.Setenv("ZENITH_EMBEDDER", "olama")
	if _, _, err := buildEmbedder(nil); err == nil {
		t.Error("a mistyped ZENITH_EMBEDDER was accepted")
	}
}
