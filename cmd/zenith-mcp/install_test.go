package main

import (
	"encoding/json"
	"os"
	"path/filepath"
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
