package main

import (
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

func TestRemoteFlagsWithoutARemoteEmbedderAreRefused(t *testing.T) {
	prefix := ""
	for name, rc := range map[string]embedding.RemoteConfig{
		"--embed-url":          {URL: "http://localhost:1"},
		"--embed-model":        {Model: "m"},
		"--embed-query-prefix": {QueryPrefix: &prefix},
		"--embed-doc-prefix":   {DocumentPrefix: &prefix},
	} {
		for _, kind := range []string{"", "auto", "local", "deterministic", "bm25"} {
			err := checkRemoteFlags(kind, rc)
			if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "--embedder api") {
				t.Errorf("%s with --embedder %q: error = %v", name, kind, err)
			}
		}
		for _, kind := range []string{"ollama", "api"} {
			if err := checkRemoteFlags(kind, rc); err != nil {
				t.Errorf("%s with --embedder %s: %v", name, kind, err)
			}
		}
	}
	if err := checkRemoteFlags("auto", embedding.RemoteConfig{}); err != nil {
		t.Errorf("no remote flags: %v", err)
	}
}
