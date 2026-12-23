package main

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// runSearch runs `zenith search` over every candidate and returns what it printed.
func runSearch(t *testing.T, query string, max, offset int) string {
	t.Helper()
	prev := searchFlags
	t.Cleanup(func() { searchFlags = prev })
	searchFlags.showAll, searchFlags.maxResults, searchFlags.offset = true, max, offset

	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	done := make(chan struct{})
	go func() { _, _ = io.Copy(&out, r); close(done) }()
	os.Stdout = w
	err = searchCmd.RunE(searchCmd, []string{query})
	os.Stdout = old
	w.Close()
	<-done
	r.Close()
	if err != nil {
		t.Fatal(err)
	}
	return out.String()
}

// A file deleted while nothing was watching must not be shown, must not shrink
// the page, and must stay in the index: its drive may only be unmounted.
func TestSearch_HidesResultsWhoseFileIsGone(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	gone := filepath.Join(docs, "vanished.txt")
	writeFile(t, filepath.Join(docs, "kept.txt"), "zebra migration notes")
	writeFile(t, gone, "zebra zebra zebra")
	runIndex(t, docs)

	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	// Ids that are not file paths are never hidden.
	for _, id := range []string{"my-note", "/api/v1/zebra"} {
		if err := db.Add(context.Background(), id, "zebra facts"); err != nil {
			t.Fatal(err)
		}
	}
	goneIDs := db.IDs(gone)
	teardown()
	if len(goneIDs) != 1 {
		t.Fatalf("documents of %s = %q", gone, goneIDs)
	}

	if out := runSearch(t, "zebra", 10, 0); strings.Contains(out, "hidden") || !strings.Contains(out, "vanished.txt") {
		t.Fatalf("nothing is missing yet:\n%s", out)
	}
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}

	out := runSearch(t, "zebra", 10, 0)
	if strings.Contains(out, "vanished.txt") {
		t.Fatalf("a deleted file is still shown:\n%s", out)
	}
	for _, want := range []string{"1 result hidden", "If the files are really gone, 'zenith prune'", "kept.txt", "my-note", "/api/v1/zebra", "3 of 3 results"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if out := runSearch(t, "zebra", 3, 0); !strings.Contains(out, "3 of ") || strings.Contains(out, "vanished.txt") {
		t.Errorf("the page must stay full:\n%s", out)
	}
	if out := runSearch(t, "zebra", 3, 5); !strings.Contains(out, "past offset 5 (3 total)") || !strings.Contains(out, "1 result hidden") {
		t.Errorf("past the end:\n%s", out)
	}

	db, _, teardown, err = buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	if _, found, _ := db.Get(goneIDs[0]); !found {
		t.Fatal("search removed the document from the index")
	}
}

func TestSearch_SaysSoWhenEveryResultIsGone(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	a, b := filepath.Join(docs, "a.txt"), filepath.Join(docs, "b.txt")
	writeFile(t, a, "zebra one")
	writeFile(t, b, "zebra two")
	runIndex(t, docs)
	os.Remove(a)
	os.Remove(b)

	out := runSearch(t, "zebra", 10, 0)
	for _, want := range []string{"2 results hidden", "zenith prune", "no results"} {
		if !strings.Contains(out, want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "--all") {
		t.Errorf("--all would not bring them back:\n%s", out)
	}
}
