package main

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Only a file that is certainly not there counts as gone. An unreadable folder,
// a drive that is not ready or a share that does not answer says nothing.
func TestFilePresent_OnlyNotExistMeansGone(t *testing.T) {
	root := string(filepath.Separator)
	path := filepath.Join(root, "docs", "a.txt")
	for name, tc := range map[string]struct {
		file, volume error
		want         bool
	}{
		"there":            {nil, nil, true},
		"not there":        {fs.ErrNotExist, nil, false},
		"parent is a file": {syscall.ENOTDIR, nil, false},
		"volume unknown":   {syscall.ENOTDIR, fs.ErrNotExist, true},
		"no permission":    {fs.ErrPermission, nil, true},
		"drive not ready":  {errors.New("the device is not ready"), nil, true},
		"volume not there": {fs.ErrNotExist, fs.ErrNotExist, true},
	} {
		stat := func(p string) (os.FileInfo, error) {
			err := tc.volume
			if p == path {
				err = tc.file
			}
			if err != nil {
				return nil, &fs.PathError{Op: "stat", Path: p, Err: err}
			}
			return nil, nil
		}
		if got := filePresent(stat)(path); got != tc.want {
			t.Errorf("%s: present = %v, want %v", name, got, tc.want)
		}
	}
}

// A folder replaced by a file of the same name takes its files with it.
func TestPathExists_FolderReplacedByFile(t *testing.T) {
	folder := filepath.Join(t.TempDir(), "notes")
	writeFile(t, folder, "now a file")
	if pathExists(filepath.Join(folder, "a.txt")) {
		t.Fatal("a file under what is now a file still counts as there")
	}
}

// Files are only looked at until the page is full: on a dead network share
// every look can take many seconds.
func TestDropGone_LooksOnlyAsFarAsThePage(t *testing.T) {
	var results []zenith.Result
	for _, n := range []string{"gone1", "a", "b", "c", "d", "gone2"} {
		results = append(results, zenith.Result{ID: n})
	}
	var looked []string
	gone := func(id string) bool {
		looked = append(looked, id)
		return strings.HasPrefix(id, "gone")
	}

	kept, hidden := dropGone(results, 2, gone)
	if hidden != 1 || len(looked) != 3 {
		t.Fatalf("hidden %d after looking at %q, want 1 after three", hidden, looked)
	}
	if page := pageOf(kept, 0, 2); len(page) != 2 || page[0].ID != "a" || page[1].ID != "b" {
		t.Fatalf("page = %v", page)
	}
	if len(kept) != 5 {
		t.Fatalf("the rest must still be counted: %v", kept)
	}

	kept, hidden = dropGone(results, 0, gone) // no limit: all are looked at
	if hidden != 2 || len(kept) != 4 {
		t.Fatalf("hidden %d, kept %v", hidden, kept)
	}
}

// A caller's own id may look like a path. Without the attributes of an indexed
// file it names no file, so it cannot have gone missing.
func TestSearch_ShowsPathLikeIdsOfCallers(t *testing.T) {
	withTestCLIFlags(t)
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	id := filepath.ToSlash(filepath.Join(t.TempDir(), "plan.md"))
	for _, i := range []string{"/notes/plan.md", id} {
		if err := db.Add(context.Background(), i, "zebra plan"); err != nil {
			t.Fatal(err)
		}
	}
	// "source" is a name callers use for their own purposes.
	if err := db.AddWithAttrs(context.Background(), "/wiki/zebra.md", "zebra wiki", zenith.Attrs{"source": "wiki"}); err != nil {
		t.Fatal(err)
	}
	teardown()

	out := runSearch(t, "zebra", 10, 0)
	for _, want := range []string{"/notes/plan.md", "/wiki/zebra.md", "3 of 3 results"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "hidden") {
		t.Errorf("nothing should be hidden:\n%s", out)
	}
}

// After lost events the watcher drops documents of vanished files under a root.
func TestDBIndexer_SweepsVanishedFiles(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	keep, drop := filepath.Join(docs, "keep.txt"), filepath.Join(docs, "drop.txt")
	writeFile(t, keep, "kept body")
	writeFile(t, drop, "dropped body")
	runIndex(t, docs)
	os.Remove(drop)

	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	s, ok := any(dbIndexer{db: db}).(crawler.Sweeper)
	if !ok {
		t.Fatal("dbIndexer cannot sweep")
	}
	gone, err := s.Sweep(context.Background(), docs)
	if err != nil || len(gone) != 1 || gone[0] != drop {
		t.Fatalf("Sweep = %q, %v", gone, err)
	}
	if len(db.IDs(drop)) != 0 || len(db.IDs(keep)) == 0 {
		t.Fatalf("left: %q", db.IDs(""))
	}
}
