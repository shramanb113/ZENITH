package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func readJSON(t *testing.T, p string) map[string]any {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatalf("%s: %v", p, err)
	}
	return m
}

// One command registers ZENITH with an agent. It adds to what is already
// configured and never drops the user's other servers.
func TestInstall_ClaudeCodeAndCursorKeepExistingServers(t *testing.T) {
	for client, rel := range map[string]string{"claude-code": ".mcp.json", "cursor": filepath.Join(".cursor", "mcp.json")} {
		dir := t.TempDir()
		p := filepath.Join(dir, rel)
		os.MkdirAll(filepath.Dir(p), 0o755)
		os.WriteFile(p, []byte(`{"mcpServers":{"other":{"command":"x"}}}`), 0o644)

		got, err := install(client, installEnv{Cwd: dir, Home: t.TempDir(), Exe: "/bin/zenith-mcp"}, false)
		if err != nil || got != p {
			t.Fatalf("%s: path=%q err=%v, want %q", client, got, err, p)
		}
		servers := readJSON(t, p)["mcpServers"].(map[string]any)
		if servers["other"] == nil {
			t.Errorf("%s: the user's other server was dropped", client)
		}
		z, _ := servers["zenith"].(map[string]any)
		if z == nil || z["command"] != "/bin/zenith-mcp" {
			t.Errorf("%s: zenith entry = %v", client, servers["zenith"])
		}
		if _, err := install(client, installEnv{Cwd: dir, Home: t.TempDir(), Exe: "/bin/zenith-mcp"}, false); err != nil {
			t.Errorf("%s: second install: %v", client, err)
		}
	}
}

func TestInstall_GlobalScopeWritesToHome(t *testing.T) {
	home := t.TempDir()
	got, err := install("cursor", installEnv{Cwd: t.TempDir(), Home: home, Exe: "zenith-mcp"}, true)
	if err != nil || got != filepath.Join(home, ".cursor", "mcp.json") {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestInstall_CodexAppendsOnceToToml(t *testing.T) {
	home := t.TempDir()
	env := installEnv{Cwd: t.TempDir(), Home: home, Exe: `C:\bin\zenith-mcp.exe`}
	p := filepath.Join(home, ".codex", "config.toml")
	os.MkdirAll(filepath.Dir(p), 0o755)
	os.WriteFile(p, []byte("model = \"x\"\n"), 0o644)
	for i := 0; i < 2; i++ {
		if _, err := install("codex", env, true); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := os.ReadFile(p)
	s := string(b)
	if !strings.Contains(s, `model = "x"`) || strings.Count(s, "[mcp_servers.zenith]") != 1 {
		t.Fatalf("config.toml = %q", s)
	}
	if !strings.Contains(s, `command = 'C:\bin\zenith-mcp.exe'`) {
		t.Errorf("command not written literally: %q", s)
	}
}

func TestInstall_UnknownClientIsRefused(t *testing.T) {
	if _, err := install("emacs", installEnv{}, false); err == nil {
		t.Fatal("want an error")
	}
}

func TestInstall_WritesTheServerArguments(t *testing.T) {
	want := []string{"--embedder", "ollama", "--allow-dir", `C:\my repos\a`}
	home := t.TempDir()
	env := installEnv{Cwd: t.TempDir(), Home: home, Exe: "zenith-mcp", Args: want}

	p, err := install("claude-code", env, false)
	if err != nil {
		t.Fatal(err)
	}
	z := readJSON(t, p)["mcpServers"].(map[string]any)["zenith"].(map[string]any)
	got, _ := z["args"].([]any)
	if len(got) != len(want) || got[3] != want[3] {
		t.Errorf("json args = %v", z["args"])
	}

	p, err = install("codex", env, true)
	if err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	if !strings.Contains(string(b), `args = ['--embedder', 'ollama', '--allow-dir', 'C:\my repos\a']`) {
		t.Errorf("config.toml = %s", b)
	}
	// An existing codex entry takes the new arguments.
	env.Args = []string{"--embedder", "bm25"}
	if _, err := install("codex", env, true); err != nil {
		t.Fatal(err)
	}
	if b, _ = os.ReadFile(p); !strings.Contains(string(b), `args = ['--allow-dir', 'C:\my repos\a', '--embedder', 'bm25']`) {
		t.Errorf("config.toml = %s", b)
	}
	// An apostrophe cannot be written in a TOML literal string.
	env = installEnv{Home: t.TempDir(), Exe: "zenith-mcp", Args: []string{"--allow-dir", "/home/o'neil"}}
	p, err = install("codex", env, true)
	if b, _ = os.ReadFile(p); err != nil || !strings.Contains(string(b), `"/home/o'neil"`) {
		t.Errorf("apostrophe: %v %s", err, b)
	}
}

func TestInstall_AgainKeepsTheServerArguments(t *testing.T) {
	env := installEnv{Cwd: t.TempDir(), Exe: "zenith-mcp", Args: []string{"--embedder", "ollama"}}
	if _, err := install("claude-code", env, false); err != nil {
		t.Fatal(err)
	}
	env.Args = nil
	p, err := install("claude-code", env, false)
	if err != nil {
		t.Fatal(err)
	}
	z := readJSON(t, p)["mcpServers"].(map[string]any)["zenith"].(map[string]any)
	if got, _ := z["args"].([]any); len(got) != 2 {
		t.Errorf("args = %v", z["args"])
	}
}

// The api embedder's model and URL are written; the key never is.
func TestInstall_APIEmbedderArguments(t *testing.T) {
	got, err := embedderArgs("api", "https://example.test", "m1")
	want := []string{"--embedder", "api", "--embed-url", "https://example.test", "--embed-model", "m1"}
	if err != nil || !slices.Equal(got, want) {
		t.Fatalf("got %q, %v; want %q", got, err, want)
	}
	if got, err := embedderArgs("api", "", "m1"); err != nil || !slices.Equal(got, []string{"--embedder", "api", "--embed-model", "m1"}) {
		t.Fatalf("default url: got %q, %v", got, err)
	}
	for _, bad := range [][3]string{{"api", "", ""}, {"ollama", "u", ""}, {"", "", "m1"}, {"nope", "", ""}} {
		if _, err := embedderArgs(bad[0], bad[1], bad[2]); err == nil {
			t.Errorf("%q: want an error", bad)
		}
	}
}
