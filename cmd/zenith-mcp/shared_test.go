package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// TestMain lets the test binary stand in for zenith-mcp, so that a test can run
// two servers as the two processes two agents would.
func TestMain(m *testing.M) {
	if dir := os.Getenv("ZENITH_MCP_TEST_SERVE"); dir != "" {
		os.Args = []string{"zenith-mcp", "--embedder", "bm25", "--collections-dir", dir}
		main()
		return
	}
	if a := os.Getenv("ZENITH_MCP_TEST_ARGS"); a != "" {
		os.Args = append([]string{"zenith-mcp"}, testArgs(a)...)
		main()
		return
	}
	// Servers keep vectors on disk: never in the user's own cache from a test.
	os.Exit(runWithOwnCache(m))
}

// testArgs reads a JSON list, which keeps a path with spaces whole.
func testArgs(a string) []string {
	var args []string
	if err := json.Unmarshal([]byte(a), &args); err != nil {
		panic(err)
	}
	return args
}

func runWithOwnCache(m *testing.M) int {
	dir, err := os.MkdirTemp("", "zenith-mcp-cache")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	os.Setenv("LocalAppData", dir)
	os.Setenv("XDG_CACHE_HOME", dir)
	return m.Run()
}

type agent struct {
	t   *testing.T
	in  io.WriteCloser
	out *bufio.Reader
	id  int
}

func startAgent(t *testing.T, dir string) *agent {
	t.Helper()
	cmd := exec.Command(os.Args[0])
	cmd.Env = append(os.Environ(), "ZENITH_MCP_TEST_SERVE="+dir)
	in, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { in.Close(); _ = cmd.Wait() })
	return &agent{t: t, in: in, out: bufio.NewReader(out)}
}

// call runs one tool and returns its text, failing the test on a tool error.
func (a *agent) call(tool string, args map[string]any) string {
	a.t.Helper()
	a.id++
	req, _ := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": a.id, "method": "tools/call",
		"params": map[string]any{"name": tool, "arguments": args}})
	fmt.Fprintf(a.in, "%s\n", req)
	line, err := a.out.ReadString('\n')
	if err != nil {
		a.t.Fatal(err)
	}
	var resp struct {
		Result struct {
			IsError bool `json:"isError"`
			Content []struct {
				Text string `json:"text"`
			} `json:"content"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(line), &resp); err != nil || len(resp.Result.Content) == 0 {
		a.t.Fatalf("%s: bad response %q", tool, line)
	}
	if resp.Result.IsError {
		a.t.Fatalf("%s: %s", tool, resp.Result.Content[0].Text)
	}
	return resp.Result.Content[0].Text
}

// Two agents registered with the same memory must both be able to use it,
// each seeing what the other stored, including collections made after it
// started.
func TestTwoServersShareOneCollectionsDir(t *testing.T) {
	dir := t.TempDir()
	a, b := startAgent(t, dir), startAgent(t, dir)
	b.call("list_collections", map[string]any{})

	a.call("upsert_document", map[string]any{"collection": "c1", "id": "one", "text": "the walrus sleeps"})
	if got := b.call("search_collection", map[string]any{"collection": "c1", "query": "walrus"}); !strings.Contains(got, "one") {
		t.Fatalf("second server search: %s", got)
	}
	b.call("upsert_document", map[string]any{"collection": "c1", "id": "two", "text": "the otter swims"})
	if got := a.call("search_collection", map[string]any{"collection": "c1", "query": "otter"}); !strings.Contains(got, "two") {
		t.Fatalf("first server search: %s", got)
	}
	if got := a.call("list_collections", map[string]any{}); !strings.Contains(got, `2`) {
		t.Errorf("first server's count is stale: %s", got)
	}
}
