package main

import (
	"strings"
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
)

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

func searchIDs(t *testing.T, term string) map[string]bool {
	t.Helper()
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	rs, err := db.Search(context.Background(), term)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]bool{}
	for _, r := range rs {
		out[r.ID] = true
	}
	return out
}

func runIndex(t *testing.T, dir string) indexSummary {
	t.Helper()
	db, alog, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	hashes, err := fileindex.Open(effectiveFileHashPath())
	if err != nil {
		t.Fatal(err)
	}
	sum, err := indexDirectory(context.Background(), db, alog, dir, nil, hashes, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = hashes.Save()
	return sum
}

// The index converges to the directory: what is on disk is searchable, what
// was deleted is not, and running it again changes nothing.
func TestIndexDirectory_ConvergesToTheFilesOnDisk(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	a, b := filepath.Join(docs, "a.txt"), filepath.Join(docs, "sub", "b.txt")
	writeFile(t, a, "zebra stripes are unique")
	writeFile(t, b, "zebra herds migrate")

	s1 := runIndex(t, docs)
	if s1.Indexed != 2 || s1.Removed != 0 || s1.Unchanged != 0 {
		t.Fatalf("first run = %+v", s1)
	}
	if got := searchIDs(t, "zebra"); !got[a] || !got[b] {
		t.Fatalf("after first run: %v", got)
	}

	s2 := runIndex(t, docs)
	if s2.Indexed != 0 || s2.Unchanged != 2 || s2.Removed != 0 {
		t.Fatalf("an unchanged directory must be a no-op, got %+v", s2)
	}

	if err := os.Remove(b); err != nil {
		t.Fatal(err)
	}
	s3 := runIndex(t, docs)
	if s3.Removed != 1 || len(s3.GoneSources) != 1 || s3.GoneSources[0] != b {
		t.Fatalf("after deleting b: %+v", s3)
	}
	if got := searchIDs(t, "zebra"); got[b] || !got[a] {
		t.Fatalf("deleted file still searchable, or the kept one lost: %v", got)
	}
}

// A file that disappears and later returns with the same content must be
// indexed again; trusting the old content hash would leave it missing forever.
func TestIndexDirectory_ARestoredFileIsIndexedAgain(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	f := filepath.Join(docs, "a.txt")
	writeFile(t, f, "giraffe necks are long")
	runIndex(t, docs)

	os.Remove(f)
	runIndex(t, docs)
	if got := searchIDs(t, "giraffe"); len(got) != 0 {
		t.Fatalf("still searchable after removal: %v", got)
	}

	writeFile(t, f, "giraffe necks are long") // identical content
	s := runIndex(t, docs)
	if s.Indexed != 1 {
		t.Fatalf("restored file was not indexed again: %+v", s)
	}
	if got := searchIDs(t, "giraffe"); !got[f] {
		t.Fatalf("restored file is not searchable: %v", got)
	}
}

// Another directory's documents are none of this run's business.
func TestIndexDirectory_LeavesOtherDirectoriesAlone(t *testing.T) {
	withTestCLIFlags(t)
	one, two := t.TempDir(), t.TempDir()
	f1, f2 := filepath.Join(one, "x.txt"), filepath.Join(two, "y.txt")
	writeFile(t, f1, "okapi forest dwellers")
	writeFile(t, f2, "okapi zoo residents")
	runIndex(t, one)
	runIndex(t, two)
	os.Remove(f1)
	runIndex(t, one) // sweeping `one` must not touch `two`
	if got := searchIDs(t, "okapi"); got[f1] || !got[f2] {
		t.Fatalf("got %v", got)
	}
}

// One unreadable file must not abort the run or hide the others.
func TestIndexDirectory_AFailingFileIsCountedNotFatal(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "good.txt"), "narwhal tusks")
	writeFile(t, filepath.Join(docs, "broken.pdf"), "this is not a pdf")
	s := runIndex(t, docs)
	if s.Indexed != 1 || s.Failed != 1 || len(s.Failures) != 1 {
		t.Fatalf("summary = %+v", s)
	}
}

// An empty file or a binary file with a text extension is skipped with a
// reason, not reported as a failure: the run is still a clean one.
func TestIndex_SkipsUnindexableFilesInsteadOfFailingThem(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "good.txt"), "kubernetes operators")
	writeFile(t, filepath.Join(docs, "empty.txt"), "")
	writeFile(t, filepath.Join(docs, "blob.md"), "\x00\x01\x02 not text")

	sum := runIndex(t, docs)
	if sum.Indexed != 1 || sum.Failed != 0 || sum.Skipped != 2 {
		t.Fatalf("summary = %+v, want 1 indexed, 2 skipped, 0 failed", sum)
	}
	for _, s := range sum.SkippedNotes {
		if !strings.Contains(s, "empty") && !strings.Contains(s, "binary") {
			t.Errorf("a skip must say why, got %q", s)
		}
	}
}
