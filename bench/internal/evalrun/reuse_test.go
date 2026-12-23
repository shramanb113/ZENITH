package evalrun

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func writeTemp(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "f.txt")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestReuse_StampMismatchRebuilds(t *testing.T) {
	set, err := dataset.LoadBEIR("../dataset/testdata/tiny", "test")
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	db := filepath.Join(work, "tiny-bm25.db")
	var log strings.Builder
	o := Options{Set: set, WorkDir: work, Configs: []string{"bm25"}, Reuse: true, Commit: "aaa",
		Log: func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) }}
	run := func(what string, reused bool) {
		t.Helper()
		log.Reset()
		rep, err := Run(context.Background(), o)
		if err != nil {
			t.Fatalf("%s: %v", what, err)
		}
		if got := strings.Contains(log.String(), "reusing"); got != reused {
			t.Errorf("%s: reused = %v, want %v\n%s", what, got, reused, log.String())
		}
		r := rep.Results[0]
		if r.Mean[Recall10] != 1 || r.IndexSeconds <= 0 || r.Bytes <= 0 {
			t.Errorf("%s: recall %v, index %v s, %d bytes", what, r.Mean[Recall10], r.IndexSeconds, r.Bytes)
		}
	}
	run("first", false)
	run("same again", true)
	o.Chunking = zenith.ChunkOptions{MaxTokens: 100}
	run("other chunking", false)
	run("other chunking again", true)
	o.Commit = "bbb"
	run("other commit", false)
	o.Commit = ""
	run("unknown commit", false)
	run("unknown commit again", false)
	o.Commit = "bbb"
	run("known again", false) // the unknown build left no stamp
	o.Model = "some-other-model"
	run("other model", false)
	o.Model = ""
	run("model back", false)
	set.Docs["d9"] = "a document added to the collection"
	run("other documents", false)
	files, err := filepath.Glob(db + ".seg-*")
	if err != nil || len(files) == 0 {
		t.Fatalf("segments %v, %v", files, err)
	}
	if err := os.Truncate(files[0], 1); err != nil {
		t.Fatal(err)
	}
	run("damaged index", false)
	o.Reuse = false
	run("without -reuse", false)
}

func TestReuse_Files(t *testing.T) {
	code, err := dataset.LoadCode("../dataset/testdata/code", "test")
	if err != nil {
		t.Fatal(err)
	}
	// A copy, so that a file can be edited.
	for id, root := range code.Snapshots {
		dir := t.TempDir()
		if err := os.CopyFS(dir, os.DirFS(root)); err != nil {
			t.Fatal(err)
		}
		code.Snapshots[id] = dir
	}
	var log strings.Builder
	o := FileOptions{Code: code, WorkDir: t.TempDir(), Configs: []string{"bm25"}, Reuse: true, Commit: "aaa",
		Log: func(f string, a ...any) { fmt.Fprintf(&log, f+"\n", a...) }}
	run := func() (int, int) {
		t.Helper()
		log.Reset()
		rep, err := RunFiles(context.Background(), o)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(log.String(), "reusing"), rep.Docs
	}
	if n, docs := run(); n != 0 || docs != 4 {
		t.Errorf("first: %d reused, %d files", n, docs)
	}
	if n, docs := run(); n != 2 || docs != 4 {
		t.Errorf("again: %d reused, %d files, want both snapshots and 4 files", n, docs)
	}
	if err := os.WriteFile(filepath.Join(code.Snapshots["v1"], "billing.md"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if n, _ := run(); n != 1 {
		t.Errorf("after an edit: %d reused, want only the unchanged snapshot", n)
	}
}
