package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstallCommand(t *testing.T) {
	home, project, allowed := t.TempDir(), t.TempDir(), t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Chdir(project)

	if code := runInstall([]string{"--embedder", "bm25", "--allow-dir", allowed}); code != 0 {
		t.Fatalf("install: exit %d", code)
	}
	for _, p := range []string{
		filepath.Join(project, ".mcp.json"),
		filepath.Join(project, ".cursor", "mcp.json"),
		filepath.Join(home, ".codex", "config.toml"),
	} {
		b, err := os.ReadFile(p)
		if err != nil || !strings.Contains(string(b), "zenith") || !strings.Contains(string(b), "bm25") || !strings.Contains(string(b), "--allow-dir") {
			t.Errorf("%s: %q %v", p, b, err)
		}
	}
	if _, err := os.Stat(filepath.Join(project, "CLAUDE.md")); err != nil {
		t.Error("no usage notes", err)
	}

	if code := runInstall([]string{"--client", "claude-code", "--global", "--no-instructions", "--embedder", "api", "--embed-model", "m"}); code != 0 {
		t.Errorf("global api install: exit %d", code)
	}
	if b, _ := os.ReadFile(filepath.Join(home, ".claude.json")); !strings.Contains(string(b), "--embed-model") {
		t.Errorf("global config: %q", b)
	}

	if code := runInstall([]string{"--embedder", "api"}); code != 2 {
		t.Errorf("api without a model: exit %d", code)
	}
	if code := runInstall([]string{"--client", "emacs"}); code != 1 {
		t.Errorf("unknown client: exit %d", code)
	}
	bad := filepath.Join(project, ".mcp.json")
	if err := os.WriteFile(bad, []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := runInstall([]string{"--client", "claude-code"}); code != 1 {
		t.Errorf("broken config: exit %d", code)
	}
	if b, _ := os.ReadFile(bad); string(b) != "{broken" {
		t.Errorf("a config it cannot read was rewritten: %q", b)
	}
}

func TestDirListTakesOnlyFolders(t *testing.T) {
	var d dirList
	dir := t.TempDir()
	if err := d.Set(dir); err != nil || d.String() != dir {
		t.Error(d, err)
	}
	file := filepath.Join(dir, "f")
	os.WriteFile(file, nil, 0o600)
	if d.Set(file) == nil || d.Set(filepath.Join(dir, "none")) == nil {
		t.Error("accepted something that is not a folder")
	}
}
