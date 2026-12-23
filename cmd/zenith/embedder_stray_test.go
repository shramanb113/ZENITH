package main

import (
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
)

// A remote model's settings without a remote embedder must not be dropped
// silently: the user believes that model is in use.
func TestRemoteFlagsWithoutARemoteEmbedderAreRefused(t *testing.T) {
	alog := activitylog.Open()
	defer alog.Close()
	prefix := "query: "
	for name, set := range map[string]func(){
		"--embed-url":          func() { cliFlags.embedURL = "http://localhost:1" },
		"--embed-model":        func() { cliFlags.embedModel = "m" },
		"--embed-query-prefix": func() { cliFlags.embedQueryPrefix.v = &prefix },
		"--embed-doc-prefix":   func() { cliFlags.embedDocPrefix.v = &prefix },
	} {
		for _, kind := range []string{"", "auto", "local", "deterministic"} {
			withTestCLIFlags(t)
			cliFlags.embedder = kind
			cliFlags.embedURL, cliFlags.embedModel = "", ""
			cliFlags.embedQueryPrefix, cliFlags.embedDocPrefix = optionalString{}, optionalString{}
			set()
			_, _, err := resolveEmbedder(alog)
			_, _, serr := sidecarEmbedder(kind, "")
			for _, e := range []error{err, serr} {
				if e == nil || !strings.Contains(e.Error(), name) || !strings.Contains(e.Error(), "--embedder api") {
					t.Errorf("%s with --embedder %q: error = %v", name, kind, e)
				}
			}
		}
	}
	cliFlags.embedURL, cliFlags.embedModel = "", ""
	cliFlags.embedQueryPrefix, cliFlags.embedDocPrefix = optionalString{}, optionalString{}
}
