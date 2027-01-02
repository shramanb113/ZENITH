package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
)

func TestRemoteTools_Refusals(t *testing.T) {
	mgr, err := collections.New(collections.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.CloseAll()
	index, list := handleIndexAddress(mgr), handleListDocuments(mgr)
	ctx := context.Background()
	run := func(h toolHandler, args string) (string, bool) { return h(ctx, json.RawMessage(args)) }
	for args, want := range map[string]string{
		`{"nonsense":1}`:                                  "invalid arguments",
		`{"collection":"c"}`:                              "required",
		`{"collection":"c","address":"./folder"}`:         "index_folder",
		`{"collection":"c","address":"FILE:///etc"}`:      "file: addresses",
		`{"collection":"../c","address":"s3://b/folder"}`: "",
	} {
		if said, isErr := run(index, args); !isErr || !strings.Contains(said, want) {
			t.Errorf("index_address %s: %v %q", args, isErr, said)
		}
	}
	// A fetch that fails leaves no collection behind that it made.
	if said, isErr := run(index, `{"collection":"new","address":"https://u:p@example.invalid/r"}`); !isErr || strings.Contains(said, ":p@") {
		t.Errorf("%v %q", isErr, said)
	}
	if n := len(mgr.List()); n != 0 {
		t.Errorf("%d collections left", n)
	}
	for args, want := range map[string]string{
		`{"nonsense":1}`:        "invalid arguments",
		`{}`:                    "required",
		`{"collection":"none"}`: "not found",
	} {
		if said, isErr := run(list, args); !isErr || !strings.Contains(said, want) {
			t.Errorf("list_documents %s: %v %q", args, isErr, said)
		}
	}
}

func TestListDocuments_EmptyAndCut(t *testing.T) {
	s := newTestMCPServer(t)
	run := func(name string, args map[string]any) string {
		text, isErr := toolCallResult(t, call(t, s, "tools/call", 1, map[string]any{"name": name, "arguments": args}))
		if isErr {
			t.Fatal(text)
		}
		return text
	}
	run("upsert_document", map[string]any{"collection": "c", "id": "a", "text": "one"})
	if got := run("list_documents", map[string]any{"collection": "c", "prefix": "zz"}); got != "No documents." {
		t.Error(got)
	}
	run("upsert_document", map[string]any{"collection": "c", "id": "b", "text": "two"})
	if got := run("list_documents", map[string]any{"collection": "c", "limit": 1}); !strings.Contains(got, "2 id(s), the first 1:\na") {
		t.Errorf("%q", got)
	}
}

func TestIndexAddress_SaysWhatFailed(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	// A repository behind an ssh address, with a command standing in for ssh.
	up := t.TempDir()
	os.WriteFile(filepath.Join(up, "a.md"), []byte("the kettle boils water"), 0o644)
	os.WriteFile(filepath.Join(up, "bad.pdf"), []byte("not a pdf"), 0o644)
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "-A"}, {"commit", "--quiet", "-m", "one"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
			"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = up
		cmd.Env = cleanGitEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	// git appends the host and its own command; # leaves them out.
	t.Setenv("GIT_SSH_COMMAND", "git upload-pack '"+strings.ReplaceAll(filepath.ToSlash(up), "'", `'\''`)+"' #")
	t.Setenv("GIT_SSH_VARIANT", "simple")
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	mgr, err := collections.New(collections.Config{Root: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.CloseAll()
	said, isErr := handleIndexAddress(mgr)(context.Background(), json.RawMessage(`{"collection":"c","address":"ssh://example.invalid/repo"}`))
	if isErr {
		t.Fatal(said)
	}
	if !strings.Contains(said, "1 added") || !strings.Contains(said, "file(s) failed") || !strings.Contains(said, "bad.pdf") {
		t.Error(said)
	}
}

func TestInstallAllowRemote(t *testing.T) {
	home, project := t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(project)
	for _, want := range []bool{false, true} {
		args := []string{"--client", "claude-code", "--no-instructions", "--embedder", "bm25"}
		if want {
			args = append(args, "--allow-remote")
		}
		if code := runInstall(args); code != 0 {
			t.Fatalf("exit %d", code)
		}
		b, err := os.ReadFile(filepath.Join(project, ".mcp.json"))
		if err != nil || strings.Contains(string(b), `"--allow-remote"`) != want {
			t.Errorf("allow-remote %v: %s %v", want, b, err)
		}
	}
	// Reinstalling with =false turns it off again.
	if code := runInstall([]string{"--client", "claude-code", "--no-instructions", "--allow-remote=false"}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	b, err := os.ReadFile(filepath.Join(project, ".mcp.json"))
	if err != nil || strings.Contains(string(b), `"--allow-remote"`) || !strings.Contains(string(b), `"--allow-remote=false"`) {
		t.Errorf("turning allow-remote off: %s %v", b, err)
	}
}
