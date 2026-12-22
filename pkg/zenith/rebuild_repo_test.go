package zenith

import (
	"bytes"
	"context"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Every source and Markdown file of this repository must come back from its
// passages byte for byte: nothing lost, nothing altered, nothing repeated.
func TestRebuild_RepoFiles(t *testing.T) {
	root := filepath.Join("..", "..")
	embed := newTokenEmbedder()
	embed.budget = 254 // the bundled model's
	db, err := Open(":memory:", WithEmbedder(embed))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()

	ctx := context.Background()
	var files, passages int
	err = filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); path != root && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(path); ext != ".go" && ext != ".md" {
			return nil
		}
		want, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		if len(bytes.TrimSpace(want)) == 0 {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		id := filepath.ToSlash(rel)
		n, err := db.AddFile(ctx, path, FileID(id))
		if err != nil {
			t.Errorf("%s: %v", id, err)
			return nil
		}
		files++
		passages += n

		type passage struct {
			start, end int
			text       string
		}
		var got []passage
		for _, pid := range db.engine.IDsWithPrefix(id + "#") {
			a := db.engine.GetAttrs(pid)
			text, _ := db.engine.GetText(pid)
			got = append(got, passage{int(a["_start"].N), int(a["_end"].N), text})
		}
		slices.SortFunc(got, func(a, b passage) int { return a.start - b.start })
		at := 0
		for _, p := range got {
			// Only blank stretches may be left out between passages.
			if p.start < at || p.end > len(want) || len(bytes.TrimSpace(want[at:p.start])) != 0 || string(want[p.start:p.end]) != p.text {
				t.Errorf("%s: passage at %d:%d does not rebuild the file", id, p.start, p.end)
				return nil
			}
			at = p.end
		}
		if len(bytes.TrimSpace(want[at:])) != 0 {
			t.Errorf("%s: the last %d bytes are in no passage", id, len(want)-at)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 100 {
		t.Fatalf("only %d files found; is the repository root right?", files)
	}
	t.Logf("%d files, %d passages", files, passages)
}
