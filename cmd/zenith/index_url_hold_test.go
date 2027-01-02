package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/internal/ingest/remote"
)

// A copy somebody else is reading is not checked out again under them.
func TestIndexCommand_WaitsForTheCopy(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	up := t.TempDir()
	if err := os.WriteFile(filepath.Join(up, "a.md"), []byte("the kettle boils water"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "-A"}, {"commit", "--quiet", "-m", "one"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
			"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = up
		cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	p := filepath.ToSlash(up)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	address := "file://" + p
	withTestCLIFlags(t)
	cliFlags.embedder = "deterministic"

	_, release, err := remote.FetchHeld(context.Background(), address, remote.Options{Root: zenithDataPath("sources")})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- indexCmd.RunE(indexCmd, []string{address}) }()
	select {
	case err := <-done:
		release()
		t.Fatalf("indexed a copy that was held: %v", err)
	case <-time.After(time.Second):
	}
	release()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
