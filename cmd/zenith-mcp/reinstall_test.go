package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A repeat install updates what it was told to and leaves the rest of the
// user's settings alone.
func TestReinstallKeepsEnvAndOtherArgs(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".cursor", "mcp.json")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte(`{"mcpServers":{"zenith":{"command":"old","args":["--embedder","ollama","--allow-dir","/a"],"env":{"ZENITH_EMBED_API_KEY":"k"}}}}`), 0o644)
	if _, err := install("cursor", installEnv{Cwd: dir, Home: t.TempDir(), Exe: "new", Args: []string{"--allow-dir", "/b"}}, false); err != nil {
		t.Fatal(err)
	}
	z := readJSON(t, p)["mcpServers"].(map[string]any)["zenith"].(map[string]any)
	var args []string
	for _, a := range z["args"].([]any) {
		args = append(args, a.(string))
	}
	want := []string{"--embedder", "ollama", "--allow-dir", "/a", "--allow-dir", "/b"}
	if z["command"] != "new" || !slices.Equal(args, want) || z["env"] == nil {
		t.Errorf("entry = %v, want command new, args %v and the env kept", z, want)
	}
}

func TestMergeArgs(t *testing.T) {
	for _, c := range []struct{ old, new, want string }{
		{"--embedder api --embed-url u --embed-model m", "--embedder ollama", "--embedder ollama"},
		{"--embedder ollama", "--embedder api --embed-model m", "--embedder api --embed-model m"},
		{"--collections-dir d --allow-dir /a", "--allow-dir /a", "--collections-dir d --allow-dir /a"},
		{"--embedder=ollama", "--embedder bm25", "--embedder bm25"},
	} {
		got := strings.Join(mergeArgs(strings.Fields(c.old), strings.Fields(c.new)), " ")
		if got != c.want {
			t.Errorf("mergeArgs(%q, %q) = %q, want %q", c.old, c.new, got, c.want)
		}
	}
}

// Codex has one user-wide config, so a second project's install must add its
// folder rather than give up.
func TestCodexSecondProjectAddsItsFolder(t *testing.T) {
	home := t.TempDir()
	p := filepath.Join(home, ".codex", "config.toml")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("model = 'x'\n\n[mcp_servers.zenith]\ncommand = 'old'\nargs = ['--allow-dir', 'C:\\a']\nstartup_timeout_sec = 30\n\n[mcp_servers.zenith.env]\nK = 'v'\n\n[mcp_servers.other]\ncommand = 'o'\nargs = []\n"), 0o644)
	env := installEnv{Cwd: t.TempDir(), Home: home, Exe: "new", Args: []string{"--allow-dir", `C:\b`}}
	for range 2 {
		if _, err := install("codex", env, true); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(p)
	want := "model = 'x'\n\n[mcp_servers.zenith]\ncommand = 'new'\nargs = ['--allow-dir', 'C:\\a', '--allow-dir', 'C:\\b']\nstartup_timeout_sec = 30\n\n[mcp_servers.zenith.env]\nK = 'v'\n\n[mcp_servers.other]\ncommand = 'o'\nargs = []\n"
	if string(b) != want {
		t.Errorf("config.toml =\n%s\nwant\n%s", b, want)
	}
}
