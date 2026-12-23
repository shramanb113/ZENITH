package main

import "testing"

func TestInsecureHTTPNeedsTheSetting(t *testing.T) {
	t.Setenv("ZENITH_EMBEDDER", "api")
	t.Setenv("ZENITH_EMBED_MODEL", "m")
	t.Setenv("ZENITH_EMBED_URL", "http://example.test")
	t.Setenv("ZENITH_EMBED_API_KEY", "k")
	if _, _, err := buildEmbedder(nil); err == nil {
		t.Fatal("the key would go over plain http")
	}
	t.Setenv("ZENITH_EMBED_ALLOW_INSECURE_HTTP", "1")
	if _, _, err := buildEmbedder(nil); err != nil {
		t.Fatalf("with the opt-in: %v", err)
	}
	t.Setenv("ZENITH_EMBED_ALLOW_INSECURE_HTTP", "yes please")
	if _, _, err := buildEmbedder(nil); err == nil {
		t.Error("an unreadable opt-in value was accepted")
	}
}
