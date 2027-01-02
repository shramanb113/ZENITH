package main

import (
	"os"
	"slices"
	"strings"
)

// cleanGitEnv drops an inherited GIT_DIR, which would send a test's git to
// another repository.
func cleanGitEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
}
