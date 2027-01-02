package zenith

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAddURL(t *testing.T) {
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

	db, err := Open(filepath.Join(t.TempDir(), "i.zdb"), WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx, cache := context.Background(), FileCacheDir(t.TempDir())

	rep, err := db.AddURL(ctx, address, cache)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Added != 2 || rep.Dir == "" {
		t.Fatalf("first run: %+v", rep)
	}
	git("rm", "--quiet", "goes.md")
	git("commit", "--quiet", "-m", "two")
	rep, err = db.AddURL(ctx, address, cache)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Removed != 1 || rep.Unchanged != 1 {
		t.Fatalf("after a file was removed at the source: %+v", rep)
	}

	if _, err := db.AddURL(ctx, "https://user:s3cret@host/repo", cache); !errors.Is(err, ErrInvalidOption) || strings.Contains(err.Error(), "s3cret") {
		t.Errorf("address with a password: %v", err)
	}
	if _, err := db.AddDir(ctx, up, FileRef("main")); !errors.Is(err, ErrInvalidOption) {
		t.Errorf("AddDir with FileRef: %v", err)
	}
}
