package main

import (
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
)

func TestInsecureHTTPNeedsTheFlag(t *testing.T) {
	alog := activitylog.Open()
	defer alog.Close()
	useAPI(t, "http://example.test")
	t.Setenv("ZENITH_EMBED_API_KEY", "k")
	if _, _, err := resolveEmbedder(alog); err == nil {
		t.Fatal("the key would go over plain http")
	}
	cliFlags.embedInsecureHTTP = true
	defer func() { cliFlags.embedInsecureHTTP = false }()
	if _, _, err := resolveEmbedder(alog); err != nil {
		t.Fatalf("with --embed-allow-insecure-http: %v", err)
	}
	cliFlags.embedder, cliFlags.embedURL, cliFlags.embedModel = "local", "", ""
	if _, _, err := resolveEmbedder(alog); err == nil {
		t.Error("--embed-allow-insecure-http without a remote embedder was accepted")
	}
}
