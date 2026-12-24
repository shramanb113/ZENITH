package main

import (
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func updateOutput(t *testing.T, current string, latest func() (string, error)) string {
	t.Helper()
	oldVersion, oldChecker, oldStdout := version, versionCheckerFn, os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	version, versionCheckerFn, os.Stdout = current, latest, w
	defer func() { version, versionCheckerFn, os.Stdout = oldVersion, oldChecker, oldStdout }()
	err = runUpdate()
	w.Close()
	out, _ := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// go install cannot build this module (it has a replace directive), so a newer
// release is downloaded.
func TestRunUpdatePointsToTheReleases(t *testing.T) {
	newer := func() (string, error) { return "v1.2.0", nil }
	down := func() (string, error) { return "", errors.New("network error") }
	for _, c := range []struct {
		current string
		latest  func() (string, error)
		want    bool
	}{{"v1.1.0", newer, true}, {"dev", newer, true}, {"v1.0.0", down, true}, {"v1.2.0", newer, false}} {
		out := updateOutput(t, c.current, c.latest)
		if strings.Contains(out, releasesPage) != c.want || strings.Contains(out, "go install") {
			t.Errorf("version %s: %q", c.current, out)
		}
	}
}
