package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
)

// harness serves the tools over one temporary collections root.
func harness(t *testing.T, o toolOptions) (*collections.Manager, func(name string, args map[string]any) (string, bool)) {
	t.Helper()
	mgr, err := collections.New(collections.Config{Root: t.TempDir(), Embedder: windowed{}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = mgr.CloseAll() })
	tools, handlers := buildToolsWith(mgr, o)
	s := &server{name: "test", version: "0.0.0", tools: tools, handlers: handlers}
	n := 0
	return mgr, func(name string, args map[string]any) (string, bool) {
		n++
		return toolCallResult(t, call(t, s, "tools/call", n, map[string]any{"name": name, "arguments": args}))
	}
}

// writeSource writes a file of 60 short functions; function i is on line 3i+1.
func writeSource(t *testing.T, dir, name string) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < 60; i++ {
		fmt.Fprintf(&b, "func handler%d() {\n\tuse(token%d)\n}\n", i, i)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(b.String()), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func addFile(t *testing.T, mgr *collections.Manager, collection, path string) {
	t.Helper()
	if _, _, err := mgr.Create(collection, collections.CreateOptions{}); err != nil {
		t.Fatal(err)
	}
	if _, err := mgr.AddFile(context.Background(), collection, path); err != nil {
		t.Fatal(err)
	}
}

func TestResultsNameFileAndLines(t *testing.T) {
	mgr, tool := harness(t, toolOptions{})
	p := writeSource(t, t.TempDir(), "auth.go")
	addFile(t, mgr, "c", p)

	want := regexp.MustCompile(regexp.QuoteMeta(p) + `:\d+-\d+`)
	for _, name := range []string{"retrieve", "search_collection"} {
		got, isErr := tool(name, map[string]any{"collection": "c", "query": "token42"})
		if isErr || !want.MatchString(got) {
			t.Errorf("%s does not name file and lines: %q", name, got)
		}
	}
}

// link makes a folder link that needs no privileges: a junction on Windows.
func link(t *testing.T, target, at string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", at, target).CombinedOutput(); err != nil {
			t.Skipf("mklink: %v %s", err, out)
		}
		return
	}
	if err := os.Symlink(target, at); err != nil {
		t.Skip(err)
	}
}

func TestIndexFolderThenReadWhatWasCited(t *testing.T) {
	dir := t.TempDir()
	_, tool := harness(t, toolOptions{AllowDirs: []string{dir}})
	p := writeSource(t, dir, "auth.go")

	said, isErr := tool("index_folder", map[string]any{"collection": "repo", "path": dir})
	if isErr || !strings.Contains(said, "1 added") {
		t.Fatalf("index_folder: %q", said)
	}
	id := p
	if real, err := filepath.EvalSymlinks(p); err == nil {
		id = real
	}
	got, isErr := tool("read_document", map[string]any{"collection": "repo", "id": id, "start_line": 127, "end_line": 129})
	if isErr || !strings.Contains(got, "lines 127-129") || !strings.HasSuffix(got, "func handler42() {\n\tuse(token42)\n}") {
		t.Errorf("read_document: %q", got)
	}
	if got, isErr := tool("read_document", map[string]any{"collection": "repo", "id": "nope"}); !isErr {
		t.Errorf("unknown id: %q", got)
	}
}

func TestIndexFolderStaysInside(t *testing.T) {
	base := t.TempDir()
	allowed, outside := filepath.Join(base, "allowed"), filepath.Join(base, "outside")
	for _, d := range []string{allowed, filepath.Join(outside, "sub"), filepath.Join(base, "allowed-not")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeSource(t, filepath.Join(outside, "sub"), "secret.go")
	writeSource(t, outside, "secret.go")
	link(t, outside, filepath.Join(allowed, "door"))
	mgr, tool := harness(t, toolOptions{AllowDirs: []string{allowed}})

	for _, path := range []string{
		outside,
		base,
		filepath.Join(base, "allowed-not"),
		allowed + string(filepath.Separator) + ".." + string(filepath.Separator) + "outside",
		filepath.Join(allowed, "door"),
		filepath.Join(allowed, "door", "sub"),
	} {
		said, isErr := tool("index_folder", map[string]any{"collection": "repo", "path": path})
		if !isErr {
			t.Errorf("%s was accepted: %q", path, said)
		}
	}
	// Indexing the allowed folder does not go through the link either.
	if said, isErr := tool("index_folder", map[string]any{"collection": "repo", "path": allowed}); isErr || !strings.Contains(said, "0 added") {
		t.Errorf("allowed: %q", said)
	}
	for _, c := range mgr.List() {
		if c.DocCount != 0 {
			t.Errorf("%d documents were read from outside", c.DocCount)
		}
	}
}

func TestIndexFolderNeedsAnAllowedFolder(t *testing.T) {
	tools, handlers := buildTools(nil)
	if _, ok := handlers["index_folder"]; ok {
		t.Error("index_folder is served without --allow-dir")
	}
	for _, d := range tools {
		if d.Name == "index_folder" {
			t.Error("index_folder is listed without --allow-dir")
		}
	}
}

func TestIndexFolderRefusesAHiddenFolder(t *testing.T) {
	dir := t.TempDir()
	hidden := filepath.Join(dir, ".secret")
	if err := os.MkdirAll(hidden, 0o755); err != nil {
		t.Fatal(err)
	}
	writeSource(t, hidden, "key.go")
	_, tool := harness(t, toolOptions{AllowDirs: []string{dir}})
	if said, isErr := tool("index_folder", map[string]any{"collection": "repo", "path": hidden}); !isErr {
		t.Errorf("indexed a hidden folder: %q", said)
	}
}
