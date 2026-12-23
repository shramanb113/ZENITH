package main

import (
	"strings"
	"testing"
)

func TestRemoteSettingsWithoutARemoteEmbedderAreRefused(t *testing.T) {
	for _, name := range []string{"ZENITH_EMBED_URL", "ZENITH_EMBED_MODEL", "ZENITH_EMBED_QUERY_PREFIX", "ZENITH_EMBED_DOC_PREFIX"} {
		for _, kind := range []string{"", "local"} {
			t.Run(name+"/"+kind, func(t *testing.T) {
				t.Setenv("ZENITH_EMBEDDER", kind)
				t.Setenv(name, "x")
				_, _, err := buildEmbedder(nil)
				if err == nil || !strings.Contains(err.Error(), name) || !strings.Contains(err.Error(), "ZENITH_EMBEDDER=api") {
					t.Errorf("error = %v", err)
				}
			})
		}
	}
}
