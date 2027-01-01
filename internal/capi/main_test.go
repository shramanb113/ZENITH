package capi

import (
	"os"
	"testing"
)

// The library keeps vectors on disk: never in the user's own cache from a test.
func TestMain(m *testing.M) {
	os.Exit(runWithOwnCache(m))
}

func runWithOwnCache(m *testing.M) int {
	dir, err := os.MkdirTemp("", "zenith-capi-cache")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	os.Setenv("LocalAppData", dir)
	os.Setenv("XDG_CACHE_HOME", dir)
	return m.Run()
}
