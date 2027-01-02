package metrics

import (
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

type perText struct{ embedding.Embedder }

func (perText) CacheIdentity() string            { return "model" }
func (perText) CacheIdentityFor(t string) string { return "model|" + t }

type oneIdentity struct{ embedding.Embedder }

func (oneIdentity) CacheIdentity() string { return "model|q:" }

// The wrapper must not change what a model's vectors are cached under.
func TestInstrumentedKeepsCacheIdentity(t *testing.T) {
	type perTextIdentity = interface{ CacheIdentityFor(string) string }
	if got := InstrumentEmbedder(perText{}).(perTextIdentity).CacheIdentityFor("long"); got != "model|long" {
		t.Errorf("per text: %q", got)
	}
	if got := InstrumentEmbedder(oneIdentity{}).(perTextIdentity).CacheIdentityFor("long"); got != "model|q:" {
		t.Errorf("without one: %q", got)
	}
}
