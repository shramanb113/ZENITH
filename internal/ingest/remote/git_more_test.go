package remote

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A user's url.insteadOf may turn https into ssh or the other way round.
func TestGitEnv_AllowsTheUsersRewrites(t *testing.T) {
	t.Setenv("GIT_SSH_COMMAND", "")
	t.Setenv("GIT_SSH", "")
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	for protocol, want := range map[string]string{"https": "https:ssh", "ssh": "ssh:https", "file": "file"} {
		env := gitEnv(context.Background(), protocol)
		if !slices.Contains(env, "GIT_ALLOW_PROTOCOL="+want) {
			t.Errorf("%s: transports not %s", protocol, want)
		}
		batch := slices.Contains(env, "GIT_SSH_COMMAND=ssh -o BatchMode=yes")
		if batch != (protocol != "file") {
			t.Errorf("%s: ssh batch mode %v", protocol, batch)
		}
	}
}

func TestRedactOutput_UserInAnAddress(t *testing.T) {
	got := redactOutput("fatal: unable to access 'https://me:s3cretTOKEN@github.com/o/r/': 403", "")
	if strings.Contains(got, "s3cretTOKEN") || !strings.Contains(got, "github.com/o/r") {
		t.Errorf("redacted to %s", got)
	}
}

// An init that was stopped partway leaves a .git folder that is not a
// repository yet.
func TestFetch_RepairsAHalfMadeCopy(t *testing.T) {
	_, address := testRepo(t, map[string]string{"a.md": "text"})
	o := Options{Root: t.TempDir()}
	src, err := parse(address)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(append([]string{o.Root}, src.segments...)...)
	if err := os.MkdirAll(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := Fetch(context.Background(), address, o); err != nil {
		t.Fatal(err)
	}
}

func TestFetch_LockLeftBehindSaysWhatToDo(t *testing.T) {
	up, address := testRepo(t, map[string]string{"a.md": "text"})
	o := Options{Root: t.TempDir()}
	dir, err := Fetch(context.Background(), address, o)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(up, "a.md"), []byte("more"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, up, "commit", "--quiet", "-am", "two")
	lock := filepath.Join(dir, ".git", "index.lock")
	if err := os.WriteFile(lock, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err = Fetch(context.Background(), address, o); err == nil || !strings.Contains(err.Error(), "delete "+dir) {
		t.Fatalf("error: %v", err)
	}
}

func TestFetch_ARefThatIsNotThereKeepsTheCopy(t *testing.T) {
	_, address := testRepo(t, map[string]string{"a.md": "text"})
	o := Options{Root: t.TempDir()}
	dir, err := Fetch(context.Background(), address, o)
	if err != nil {
		t.Fatal(err)
	}
	o.Ref = "nothing-here"
	if _, err := Fetch(context.Background(), address, o); err == nil {
		t.Fatal("a missing ref gave no error")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "a.md")); string(b) != "text" {
		t.Errorf("the copy holds %q", b)
	}
	o = Options{Root: t.TempDir(), Ref: "nothing-here"}
	dir, err = Fetch(context.Background(), address, o)
	if err == nil {
		t.Fatal("a missing ref gave no error")
	}
	if _, err := os.Stat(dir); err == nil {
		t.Error("a failed first fetch left its folder")
	}
}
