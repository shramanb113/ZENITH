package main

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// A mistyped argument must be reported, not ignored.
func TestUnknownToolArgumentIsAnError(t *testing.T) {
	s := newTestMCPServer(t)
	resp := call(t, s, "tools/call", 1, map[string]any{"name": "search_collection",
		"arguments": map[string]any{"collection": "kb", "query": "x", "topk": 3}})
	text, isErr := toolCallResult(t, resp)
	if !isErr || !strings.Contains(text, "topk") {
		t.Fatalf("got %v %q, want an error naming topk", isErr, text)
	}
}

func TestUnknownCommandDoesNotStartTheServer(t *testing.T) {
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), `ZENITH_MCP_TEST_ARGS=["bogus"]`)
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), `"bogus"`) {
		t.Fatalf("err=%v out=%s", err, out)
	}
}
