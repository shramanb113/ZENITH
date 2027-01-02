package capi

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectionIndex_URL(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	up := t.TempDir()
	if err := os.WriteFile(filepath.Join(up, "a.md"), []byte("the kettle boils water"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "--quiet"}, {"add", "-A"}, {"commit", "--quiet", "-m", "one"}} {
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.invalid",
			"-c", "commit.gpgsign=false", "-c", "core.hooksPath=" + os.DevNull}, args...)...)
		cmd.Dir = up
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	p := filepath.ToSlash(up)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	home := t.TempDir()
	t.Cleanup(func() { _ = closeCollections() })
	call := func(args map[string]any) (map[string]any, error) {
		args["dir"], args["embedder"] = home, "keyword"
		b, _ := json.Marshal(args)
		out, err := callCollection(context.Background(), "collection_index", string(b))
		m, _ := out.(map[string]any)
		return m, err
	}
	out, err := call(map[string]any{"collection": "c", "path": "file://" + p})
	if err != nil {
		t.Fatal(err)
	}
	dir, _ := out["path"].(string)
	if out["added"] != 1 || !strings.HasPrefix(dir, filepath.Join(home, "sources")) {
		t.Fatalf("index: %v", out)
	}
	if _, err := call(map[string]any{"collection": "d", "path": "http://example.invalid/x"}); err == nil {
		t.Error("a web page address was accepted")
	}
	if indexExists(filepath.Join(home, "d.zdb")) {
		t.Error("a refused address left a collection behind")
	}
	if _, err := call(map[string]any{"collection": "c", "path": up, "ref": "main"}); err == nil {
		t.Error("ref was accepted for a folder")
	}
}
