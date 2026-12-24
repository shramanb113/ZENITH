package main

import (
	"os"
	"path/filepath"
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
