package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// instructionsMarker opens the block install adds, so a repeat install finds it.
const instructionsMarker = "<!-- zenith-mcp -->"

// instructionsBlock tells an agent when to reach for ZENITH. Without it agents
// tend to keep using grep even with the tools registered.
const instructionsBlock = instructionsMarker + `
## Searching with ZENITH

The ` + "`zenith`" + ` MCP server searches indexed code, documents and PDFs by meaning and by words.

- To answer a question, or to find where something is described or implemented when you do not know the exact string, call ` + "`retrieve`" + ` first. It returns cited passages; ` + "`read_document`" + ` shows more of one.
- For an exact string or symbol name you already know, plain text search is fine.
- Each passage carries a relevance score. A returned passage does not prove the answer is in it: read it before relying on it.
- If nothing is indexed yet, check ` + "`list_collections`" + `; ` + "`index_folder`" + ` indexes a folder when the server allows it.
<!-- /zenith-mcp -->
`

// writeInstructions appends the block to the file the client reads its standing
// instructions from and returns that file, or "" when the client has none for
// this scope. Text already there is left as it is.
func writeInstructions(client string, env installEnv, global bool) (string, error) {
	var p string
	switch {
	case client == "claude-code" && global:
		p = filepath.Join(env.Home, ".claude", "CLAUDE.md")
	case client == "claude-code":
		p = filepath.Join(env.Cwd, "CLAUDE.md")
	case client == "codex":
		p = filepath.Join(env.Home, ".codex", "AGENTS.md")
	case client == "cursor" && !global:
		p = filepath.Join(env.Cwd, "AGENTS.md")
	default:
		return "", nil
	}
	b, err := os.ReadFile(p)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	existing := string(b)
	if strings.Contains(existing, instructionsMarker) {
		return p, nil
	}
	if existing != "" {
		if !strings.HasSuffix(existing, "\n") {
			existing += "\n"
		}
		existing += "\n"
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return "", err
	}
	return p, os.WriteFile(p, []byte(existing+instructionsBlock), 0o644)
}
