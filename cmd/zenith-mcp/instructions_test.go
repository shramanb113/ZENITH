package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestInstructions_AppendOnceAndKeepUserText(t *testing.T) {
	cases := []struct {
		client string
		global bool
		rel    string
		inHome bool
	}{
		{"claude-code", false, "CLAUDE.md", false},
		{"claude-code", true, filepath.Join(".claude", "CLAUDE.md"), true},
		{"cursor", false, "AGENTS.md", false},
		{"codex", true, filepath.Join(".codex", "AGENTS.md"), true},
	}
	for _, c := range cases {
		env := installEnv{Cwd: t.TempDir(), Home: t.TempDir()}
		base := env.Cwd
		if c.inHome {
			base = env.Home
		}
		want := filepath.Join(base, c.rel)
		os.MkdirAll(filepath.Dir(want), 0o755)
		os.WriteFile(want, []byte("# Mine\nkeep this"), 0o644)
		for i := 0; i < 2; i++ {
			got, err := writeInstructions(c.client, env, c.global)
			if err != nil || got != want {
				t.Fatalf("%s global=%v: path=%q err=%v, want %q", c.client, c.global, got, err, want)
			}
		}
		b, _ := os.ReadFile(want)
		s := string(b)
		if !strings.HasPrefix(s, "# Mine\nkeep this\n") {
			t.Errorf("%s: user text changed: %q", c.client, s)
		}
		if n := strings.Count(s, instructionsMarker); n != 1 {
			t.Errorf("%s: %d blocks, want 1", c.client, n)
		}
		if !strings.Contains(s, "retrieve") {
			t.Errorf("%s: block names no tool: %q", c.client, s)
		}
	}
}

// Cursor keeps its user-wide rules inside the app, so there is no file to write.
func TestInstructions_NoFileForGlobalCursor(t *testing.T) {
	env := installEnv{Cwd: t.TempDir(), Home: t.TempDir()}
	got, err := writeInstructions("cursor", env, true)
	if err != nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
}
