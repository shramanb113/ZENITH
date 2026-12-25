package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Editors on Windows save a byte order mark, and a config can hold numbers
// larger than a float keeps exactly.
func TestInstallKeepsAnAwkwardConfigIntact(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, ".mcp.json")
	os.WriteFile(p, []byte("\xef\xbb\xbf{\"big\":9007199254740993,\"url\":\"a?b=1&c=2\"}"), 0o600)
	if _, err := install("claude-code", installEnv{Cwd: dir, Exe: "z"}, false); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(p)
	for _, want := range []string{"9007199254740993", "a?b=1&c=2", `"zenith"`} {
		if !strings.Contains(string(b), want) {
			t.Errorf("config lost %q: %s", want, b)
		}
	}
	if left, _ := filepath.Glob(filepath.Join(dir, "*.tmp*")); len(left) != 0 {
		t.Errorf("temporary files left: %v", left)
	}
}

// Install must not turn a config the agent can read into one it cannot.
func TestInstallNeverWritesABrokenConfig(t *testing.T) {
	for _, header := range []string{
		`[mcp_servers.zenith] # mine`, `[mcp_servers."zenith"]`, `[ mcp_servers . 'zenith' ]`,
	} {
		p := filepath.Join(t.TempDir(), "config.toml")
		os.WriteFile(p, []byte(header+"\r\ncommand = 'old'\r\n"), 0o644)
		if err := mergeCodexTOML(p, "new", nil); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(p)
		if strings.Count(string(b), "zenith") != 1 || !strings.Contains(string(b), "command = 'new'") {
			t.Errorf("%s: %q", header, b)
		}
	}

	got := mergeArgs([]string{"--embed-query-prefix", "", "--embed-allow-insecure-http=true"}, []string{"--embedder", "ollama"})
	want := []string{"--embed-query-prefix", "", "--embed-allow-insecure-http=true", "--embedder", "ollama"}
	if !slices.Equal(got, want) {
		t.Errorf("mergeArgs = %q, want %q", got, want)
	}

	for _, content := range []string{`null`, `[]`, `{} {"a":1}`, `{}x`, `{"mcpServers":[1]}`} {
		p := filepath.Join(t.TempDir(), "mcp.json")
		os.WriteFile(p, []byte(content), 0o644)
		if err := mergeMCPJSON(p, "new", nil); err == nil {
			t.Errorf("%s: install accepted it", content)
		}
		if b, _ := os.ReadFile(p); string(b) != content {
			t.Errorf("%s was rewritten as %s", content, b)
		}
	}
}
