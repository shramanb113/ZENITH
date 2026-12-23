package main

import (
	"path/filepath"
	"strings"
	"testing"
)

// The activity log and default paths live under the home directory, which is
// HOME on Unix and USERPROFILE on Windows.
func TestCLITestFlags_RedirectTheHomeDirectory(t *testing.T) {
	dir := withTestCLIFlags(t)
	if got := zenithDataPath("zenith.log"); !strings.HasPrefix(got, filepath.Clean(dir)) {
		t.Fatalf("tests would write to %s, outside %s", got, dir)
	}
}
