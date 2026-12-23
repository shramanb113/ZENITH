package main

import (
	"log/slog"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

func TestBuildEmbedderRemote(t *testing.T) {
	t.Setenv("ZENITH_EMBED_API_KEY", "k")
	logger := slog.New(slog.DiscardHandler)
	for kind, rc := range map[string]embedding.RemoteConfig{
		"api":    {Model: "m"},
		"ollama": {},
	} {
		emb, name := buildEmbedder(kind, "", t.TempDir(), logger, rc)
		if !embedding.IsRemote(emb) || !strings.HasPrefix(name, kind+":") {
			t.Errorf("%s: got %q", kind, name)
		}
	}
}
