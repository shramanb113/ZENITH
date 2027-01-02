package capi

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
		// An inherited GIT_DIR would send this to another repository.
		cmd.Env = slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "GIT_") })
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
	method := func(name string, args map[string]any) (any, error) {
		args["dir"], args["embedder"] = home, "keyword"
		b, _ := json.Marshal(args)
		return callCollection(context.Background(), name, string(b))
	}
	call := func(args map[string]any) (map[string]any, error) {
		out, err := method("collection_index", args)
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
	// The returned path is what remove takes for a fetched address.
	if removed, err := method("collection_remove", map[string]any{"collection": "c", "path": dir}); err != nil || removed != true {
		t.Errorf("remove of the copy: %v %v", removed, err)
	}
}
