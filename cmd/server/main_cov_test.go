package main

import (
	"os"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/store/storage"
)

func clearEmbedEnv(t *testing.T) {
	for _, n := range []string{"ZENITH_EMBEDDER", "ZENITH_EMBED_URL", "ZENITH_EMBED_MODEL", "ZENITH_EMBED_API_KEY",
		"ZENITH_EMBED_QUERY_PREFIX", "ZENITH_EMBED_DOC_PREFIX", "ZENITH_EMBED_ALLOW_INSECURE_HTTP"} {
		t.Setenv(n, "") // restores the caller's value afterwards
		os.Unsetenv(n)
	}
}

// A remote setting that cannot take effect stops the server instead of being
// ignored. Nothing here reaches a network.
func TestBuildEmbedderFromTheEnvironment(t *testing.T) {
	for name, c := range map[string]struct {
		env  map[string]string
		want string
	}{
		"url without remote":  {map[string]string{"ZENITH_EMBED_URL": "http://x"}, "no effect"},
		"empty prefix counts": {map[string]string{"ZENITH_EMBED_QUERY_PREFIX": ""}, "no effect"},
		"unknown kind":        {map[string]string{"ZENITH_EMBEDDER": "magic"}, "unknown ZENITH_EMBEDDER"},
		"bad insecure flag":   {map[string]string{"ZENITH_EMBEDDER": "api", "ZENITH_EMBED_ALLOW_INSECURE_HTTP": "maybe"}, "must be 1 or 0"},
		"api without a model": {map[string]string{"ZENITH_EMBEDDER": "api"}, "model"},
	} {
		t.Run(name, func(t *testing.T) {
			clearEmbedEnv(t)
			for k, v := range c.env {
				t.Setenv(k, v)
			}
			_, ok, err := buildEmbedder(nil)
			if ok || err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("ok=%v err=%v, want %q", ok, err, c.want)
			}
		})
	}
	t.Run("remote", func(t *testing.T) {
		clearEmbedEnv(t)
		t.Setenv("ZENITH_EMBEDDER", "api")
		t.Setenv("ZENITH_EMBED_URL", "https://example.invalid")
		t.Setenv("ZENITH_EMBED_MODEL", "m")
		t.Setenv("ZENITH_EMBED_API_KEY", "test-key")
		t.Setenv("ZENITH_EMBED_ALLOW_INSECURE_HTTP", "0")
		t.Setenv("ZENITH_EMBED_QUERY_PREFIX", "q: ")
		t.Setenv("ZENITH_EMBED_DOC_PREFIX", "d: ")
		cache, err := storage.OpenEmbeddingCache(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		defer cache.Close()
		emb, ok, err := buildEmbedder(cache)
		if err != nil || !ok || !embedding.IsRemote(emb) {
			t.Fatalf("ok=%v err=%v", ok, err)
		}
	})
	t.Run("local", func(t *testing.T) {
		clearEmbedEnv(t)
		emb, ok, err := buildEmbedder(nil)
		// Without a model the library decides; that is not an error.
		if err != nil || ok != (emb != nil) {
			t.Fatalf("ok=%v err=%v", ok, err)
		}
	})
}
