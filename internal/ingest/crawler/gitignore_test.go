package crawler

import (
	"os"
	"path/filepath"
	"testing"
)

func TestIgnorer(t *testing.T) {
	root := t.TempDir()
	write := func(name, body string) {
		p := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(".gitignore", "# c\n*.log\n/build/\ndocs/**/draft-?.md\n!keep.log\nsecret\néco.md\n")
	write("sub/.gitignore", "local.txt\n!x.log\n")
	g := NewIgnorer(root)
	for name, want := range map[string]bool{
		"a.log": true, "sub/a.log": true, "keep.log": false, "sub/x.log": false,
		"build/o.txt": true, "sub/build/o.txt": false,
		"docs/draft-1.md": true, "docs/a/b/draft-2.md": true, "docs/draft-10.md": false,
		"secret/s.txt": true, "éco.md": true,
		"sub/local.txt": true, "local.txt": false,
		"dist/a.js": true, "target/a.rs": true, "node_modules/x.js": true, ".env": true,
		"main.go": false,
	} {
		p := filepath.Join(root, filepath.FromSlash(name))
		write(name, "x")
		if got := g.Excludes(p); got != want {
			t.Errorf("%s: excluded = %v, want %v", name, got, want)
		}
	}
}
