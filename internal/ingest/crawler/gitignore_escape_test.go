package crawler

import (
	"os"
	"path/filepath"
	"testing"
)

func TestGitignoreBackslashEscapes(t *testing.T) {
	root := t.TempDir()
	rules := "a\\ b.md\nend\\ \n\\#hash\n\\!bang\nstar\\*.md\r\n"
	if err := os.WriteFile(filepath.Join(root, ".gitignore"), []byte(rules), 0o644); err != nil {
		t.Fatal(err)
	}
	g := NewIgnorer(root)
	for name, want := range map[string]bool{
		"a b.md": true, "ab.md": false,
		"end ": true, "end": false,
		"#hash": true, "!bang": true,
		"star*.md": true, "starx.md": false,
	} {
		if got := g.Skip(filepath.Join(root, name), false); got != want {
			t.Errorf("Skip(%q) = %v, want %v", name, got, want)
		}
	}
}
