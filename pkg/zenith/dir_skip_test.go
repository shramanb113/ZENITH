package zenith

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestAddDirLeavesOutIgnoredFilesAndSaysSo(t *testing.T) {
	root := t.TempDir()
	for name, body := range map[string]string{
		".gitignore": "*.log\n", "keep.md": "zebra one", "a.log": "zebra two",
		"dist/b.md": "zebra three", "empty.md": "", "bin.dat": "zebra",
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	db, err := Open(":memory:", WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	rep, err := db.AddDir(context.Background(), root)
	if err != nil {
		t.Fatal(err)
	}
	if rep.Added != 1 || len(rep.Failed) != 0 {
		t.Errorf("report: %+v", rep)
	}
	for _, name := range []string{".gitignore", "a.log", "dist", "empty.md", "bin.dat"} {
		if !slices.ContainsFunc(rep.Skipped, func(s string) bool {
			return strings.HasPrefix(s, filepath.Join(root, name)+": ")
		}) {
			t.Errorf("%s not reported as skipped: %v", name, rep.Skipped)
		}
	}
}
