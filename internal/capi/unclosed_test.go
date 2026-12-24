package capi

import (
	"bufio"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// A program that exits, or is killed, without closing has written nothing but the
// write-ahead log. Its collection is still there, and while it runs the
// collection is locked, not missing.
func TestCollectionNotClosed(t *testing.T) {
	args := func(dir, query string) map[string]any {
		return map[string]any{"collection": "c", "dir": dir, "embedder": "keyword", "query": query}
	}
	if dir := os.Getenv("ZENITH_UNCLOSED_DIR"); dir != "" {
		a := args(dir, "")
		a["documents"] = []any{map[string]any{"id": "a", "text": "refunds are accepted for thirty days"}}
		do(t, "collection_index", a)
		os.Stdout.WriteString("indexed\n")
		io.Copy(io.Discard, os.Stdin) // hold the collection until the parent says
		os.Exit(0)                    // without closing
	}
	dir := t.TempDir()
	cmd := exec.Command(os.Args[0], "-test.run=^TestCollectionNotClosed$")
	cmd.Env = append(os.Environ(), "ZENITH_UNCLOSED_DIR="+dir)
	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer cmd.Process.Kill()
	lines := bufio.NewScanner(stdout)
	for lines.Scan() && lines.Text() != "indexed" {
	}

	held := raw(t, "collection_search", args(dir, "refunds"))
	if held["code"] != "locked" {
		t.Errorf("while another process holds it: %v", held)
	}

	stdin.Close()
	if err := cmd.Wait(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "c.zdb")); !os.IsNotExist(err) {
		t.Fatalf("expected only a journal, stat c.zdb: %v", err)
	}
	t.Cleanup(func() { closeCollections() })
	got := do(t, "collection_search", args(dir, "refunds"))
	if sources, _ := got["sources"].([]any); len(sources) != 1 {
		t.Fatalf("after an exit without close: %v", got)
	}
}
