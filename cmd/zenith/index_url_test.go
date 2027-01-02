package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestIndexCommand_GitURL(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	up := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
			"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = up
		// An inherited GIT_DIR would send this to another repository.
		cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("init", "--quiet")
	for name, text := range map[string]string{"stays.md": "the kettle boils water", "goes.md": "the giraffe eats leaves"} {
		if err := os.WriteFile(filepath.Join(up, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-A")
	git("commit", "--quiet", "-m", "one")
	p := filepath.ToSlash(up)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	address := "file://" + p

	withTestCLIFlags(t)
	cliFlags.embedder = "deterministic"

	index := func() []string {
		t.Helper()
		if err := indexCmd.RunE(indexCmd, []string{address}); err != nil {
			t.Fatal(err)
		}
		db, _, teardown, err := buildDB()
		if err != nil {
			t.Fatal(err)
		}
		defer teardown()
		return db.IDs("")
	}
	holds := func(ids []string, name string) bool {
		for _, id := range ids {
			if strings.Contains(id, name) {
				// Results cite a real file inside the sources folder.
				file, _, _ := strings.Cut(id, "#")
				if _, err := os.Stat(file); err != nil || !strings.Contains(filepath.ToSlash(file), ".zenith/sources/") {
					t.Errorf("id %s does not cite a file in the sources folder: %v", id, err)
				}
				return true
			}
		}
		return false
	}

	ids := index()
	if !holds(ids, "stays.md") || !holds(ids, "goes.md") {
		t.Fatalf("indexed %v", ids)
	}
	git("rm", "--quiet", "goes.md")
	git("commit", "--quiet", "-m", "two")
	ids = index()
	if !holds(ids, "stays.md") || holds(ids, "goes.md") {
		t.Fatalf("after the file was removed at the source: %v", ids)
	}
}
