package main

import (
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

func TestInsecureHTTPFlagNeedsARemoteEmbedder(t *testing.T) {
	if err := checkRemoteFlags("auto", embedding.RemoteConfig{AllowInsecureHTTP: true}); err == nil {
		t.Error("--embed-allow-insecure-http without a remote embedder was accepted")
	}
}
