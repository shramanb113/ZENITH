package remote

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func testGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	all := append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
		"-c", "core.autocrlf=false", "-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)
	cmd := exec.Command("git", all...)
	cmd.Dir = dir
	// An inherited GIT_DIR would send this to another repository.
	cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// testRepo makes a repository and returns its folder and file:// address.
func testRepo(t *testing.T, files map[string]string) (string, string) {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := filepath.Join(t.TempDir(), "upstream repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	testGit(t, dir, "init", "--quiet", "--initial-branch=main")
	for name, text := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	testGit(t, dir, "add", "-A")
	testGit(t, dir, "commit", "--quiet", "-m", "one")
	p := filepath.ToSlash(dir)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return dir, "file://" + p
}

func TestParse_Git(t *testing.T) {
	for arg, want := range map[string]string{
		"https://github.com/Owner/repo":       "github.com/Owner/repo",
		"https://GitHub.com/Owner/repo.git/":  "github.com/Owner/repo",
		"ssh://git@github.com/Owner/repo.git": "github.com/Owner/repo",
		"git@github.com:Owner/repo.git":       "github.com/Owner/repo",
		"https://gitlab.com/group/sub/repo":   "gitlab.com/group/sub/repo",
		"https://github.com/owner/.github":    "github.com/owner/.github",
	} {
		src, err := parse(arg)
		if err != nil {
			t.Errorf("%s: %v", arg, err)
		} else if got := strings.Join(src.segments, "/"); got != want {
			t.Errorf("%s: folder %s, want %s", arg, got, want)
		}
	}
	for _, arg := range []string{
		"https://github.com/owner/../../etc",
		"https://github.com/%2e%2e/%2e%2e",
		"https://github.com/owner/..%5c..%5cx",
		"https://github.com",
		"https://-oProxyCommand=x/repo",
		"ssh://-oProxyCommand=x/repo",
		"-x@host:repo",
		"git@-host:repo",
		"git@host:-repo",
		"http://github.com/o/r",
		"git://github.com/o/r",
		"ext::sh -c id://x",
		"https://github.com/o/r?ref=x",
	} {
		if src, err := parse(arg); err == nil {
			t.Errorf("%s accepted as %v", arg, src.segments)
		}
	}
	for _, s := range []string{"nul", "com1.txt", "a:b", "trail."} {
		got := safeSegment(s)
		if got == s || strings.ContainsAny(got, `:\/`) || strings.HasSuffix(got, ".") {
			t.Errorf("safeSegment(%q) = %q", s, got)
		}
	}
}

func TestFetch_ErrorsNeverShowCredentials(t *testing.T) {
	for _, arg := range []string{
		"https://s3cretTOKEN@github.com/o/r",
		"https://user:s3cretTOKEN@github.com/o/r",
		"ssh://user:s3cretTOKEN@github.com/o/r",
		"http://user:s3cretTOKEN@github.com/o/r",
		"https://user:s3cretTOKEN@github.com/%zz",
	} {
		_, err := Fetch(context.Background(), arg, Options{Root: t.TempDir()})
		if err == nil || strings.Contains(err.Error(), "s3cretTOKEN") {
			t.Errorf("error for an address with a token: %v", err)
		}
	}
}

func TestFetch_RefsAndUpdates(t *testing.T) {
	up, address := testRepo(t, map[string]string{"a.md": "first version", "b.md": "second file"})
	testGit(t, up, "tag", "v1")
	if err := os.WriteFile(filepath.Join(up, "a.md"), []byte("second version"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGit(t, up, "rm", "--quiet", "b.md")
	testGit(t, up, "commit", "--quiet", "-am", "two")
	o := Options{Root: t.TempDir()}
	fetch := func(ref string) (string, string) {
		o.Ref = ref
		dir, err := Fetch(context.Background(), address, o)
		if err != nil {
			t.Fatal(err)
		}
		b, err := os.ReadFile(filepath.Join(dir, "a.md"))
		if err != nil {
			t.Fatal(err)
		}
		return dir, string(b)
	}
	if _, got := fetch("v1"); got != "first version" {
		t.Errorf("tag v1 holds %q", got)
	}
	dir, got := fetch("")
	if got != "second version" {
		t.Errorf("default branch holds %q", got)
	}
	if _, err := os.Stat(filepath.Join(dir, "b.md")); err == nil {
		t.Error("a file removed at the source is still there")
	}
	if _, got := fetch("main"); got != "second version" {
		t.Errorf("main holds %q", got)
	}
	for _, ref := range []string{"--upload-pack=x", "-x", "+main", "a:b", "a..b", "a b"} {
		o.Ref = ref
		if _, err := Fetch(context.Background(), address, o); err == nil {
			t.Errorf("ref %q accepted", ref)
		}
	}
}

// A symbolic link in a repository must not pull a file from outside it.
func TestFetch_LinksAreCheckedOutAsText(t *testing.T) {
	secret := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(secret, []byte("outside the repository"), 0o644); err != nil {
		t.Fatal(err)
	}
	up, address := testRepo(t, map[string]string{"a.md": "text", "target": filepath.ToSlash(secret)})
	// Recorded as a link without needing permission to create one here.
	hashIt := exec.Command("git", "-C", up, "hash-object", "target")
	hashIt.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
	out, err := hashIt.Output()
	if err != nil {
		t.Fatal(err)
	}
	testGit(t, up, "update-index", "--add", "--cacheinfo", "120000,"+strings.TrimSpace(string(out))+",link.md")
	testGit(t, up, "commit", "--quiet", "-m", "link")

	dir, err := Fetch(context.Background(), address, Options{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	info, err := os.Lstat(filepath.Join(dir, "link.md"))
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&fs.ModeSymlink != 0 {
		t.Fatal("link.md was checked out as a symbolic link")
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "link.md")); strings.Contains(string(b), "outside the repository") {
		t.Fatal("link.md holds the outside file")
	}
}

// git must never touch a repository named by the environment.
func TestFetch_IgnoresGitDirFromTheEnvironment(t *testing.T) {
	_, address := testRepo(t, map[string]string{"a.md": "text"})
	mine, _ := testRepo(t, map[string]string{"keep.md": "my own work"})
	t.Setenv("GIT_DIR", filepath.Join(mine, ".git"))
	t.Setenv("GIT_WORK_TREE", mine)
	if _, err := Fetch(context.Background(), address, Options{Root: t.TempDir()}); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(mine, "keep.md")); err != nil {
		t.Fatalf("the user's repository was changed: %v", err)
	}
}

func TestFetch_RefusesAFolderItDidNotMake(t *testing.T) {
	_, address := testRepo(t, map[string]string{"a.md": "text"})
	root := t.TempDir()
	src, err := parse(address)
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(append([]string{root}, src.segments...)...)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	keep := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(keep, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Fetch(context.Background(), address, Options{Root: root}); err == nil {
		t.Fatal("fetched over a folder with files in it")
	}
	if _, err := os.Stat(keep); err != nil {
		t.Fatal(err)
	}
}
