package main

import (
	"strings"
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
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

// searchIDs is the files (or documents) a search finds, whatever passage matched.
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
		if ref, ok := chunkid.Parse(r.ID); ok {
			r.ID = ref.Doc
		}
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

// Text files are stored as passages that know their file, replacing the single
// document an earlier release stored, and an emptied file loses them.
func TestIndexDirectory_TextFilesBecomePassages(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	md, src := filepath.Join(docs, "guide.md"), filepath.Join(docs, "lease.go")
	writeFile(t, md, "# Guide\n\nzebra stripes are unique\n")
	writeFile(t, src, "package lease\n\nvar msg = \"zorblax lease revoked\"\n")

	func() {
		db, _, teardown, err := buildDB()
		if err != nil {
			t.Fatal(err)
		}
		defer teardown()
		if err := db.Add(context.Background(), md, "zebra as one whole document"); err != nil {
			t.Fatal(err)
		}
	}()

	if s := runIndex(t, docs); s.Indexed != 2 || s.Failed != 0 {
		t.Fatalf("first run = %+v", s)
	}
	if got := searchIDs(t, "zorblax"); !got[src] {
		t.Fatalf("go string not found as a passage: %v", got)
	}
	if got := searchIDs(t, "zebra"); !got[md] {
		t.Fatalf("old whole document kept: %v", got)
	}
	func() {
		db, _, teardown, err := buildDB()
		if err != nil {
			t.Fatal(err)
		}
		defer teardown()
		if _, found, _ := db.Get(md); found {
			t.Fatal("the old whole document is still there")
		}
		a, err := db.GetAttrs(md + "#c0")
		if err != nil || a["source"] != md {
			t.Fatalf("attrs %v, %v", a, err)
		}
	}()

	writeFile(t, md, "")
	if s := runIndex(t, docs); s.Skipped != 1 {
		t.Fatalf("emptied file = %+v", s)
	}
	if got := searchIDs(t, "zebra"); len(got) != 0 {
		t.Fatalf("emptied file still searchable: %v", got)
	}
}

// Emptying "a.md" leaves the file "a.md#x" alone, though its passages' ids
// start with "a.md#".
func TestIndexDirectory_EmptiedFileKeepsSiblingHashFile(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	md, sibling := filepath.Join(docs, "a.md"), filepath.Join(docs, "a.md#x")
	writeFile(t, md, "zebra stripes are unique\n")
	func() {
		db, _, teardown, err := buildDB()
		if err != nil {
			t.Fatal(err)
		}
		defer teardown()
		writeFile(t, sibling, "zorblax lease revoked\n")
		// The crawler skips unknown extensions, so the sibling is added directly.
		if _, err := db.AddFile(context.Background(), sibling); err != nil {
			t.Fatal(err)
		}
	}()
	if s := runIndex(t, docs); s.Indexed != 1 || s.Failed != 0 {
		t.Fatalf("first run = %+v", s)
	}

	writeFile(t, md, "")
	if s := runIndex(t, docs); s.Skipped != 1 {
		t.Fatalf("emptied file = %+v", s)
	}
	if got := searchIDs(t, "zebra"); got[md] {
		t.Fatalf("emptied file still searchable: %v", got)
	}
	if got := searchIDs(t, "zorblax"); !got[sibling] {
		t.Fatalf("sibling file was removed: %v", got)
	}
}

// A deleted file takes its passages with it, and nothing else: not the file
// "a.md#x" beside it, nor a caller's document whose id starts "a.md#".
func TestWatcher_DeletedFileKeepsSiblingsAndCallerDocs(t *testing.T) {
	withTestCLIFlags(t)
	ctx := context.Background()
	docs := t.TempDir()
	md, sibling := filepath.Join(docs, "a.md"), filepath.Join(docs, "a.md#x")
	sub := filepath.Join(docs, "sub")
	under := filepath.Join(sub, "b.md")
	if err := os.Mkdir(sub, 0o700); err != nil {
		t.Fatal(err)
	}
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	for _, p := range []string{md, sibling, under} {
		writeFile(t, p, "zebra stripes are unique\n")
		if _, err := db.AddFile(ctx, p); err != nil {
			t.Fatal(err)
		}
	}
	if err := db.Add(ctx, md+"#draft", "my own note"); err != nil {
		t.Fatal(err)
	}
	// What the watcher calls for a deleted file and for a deleted directory.
	idx := dbIndexer{db: db}
	if err := os.Remove(md); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.RemoveByIDPrefix(ctx, md+"#"); err != nil {
		t.Fatal(err)
	}
	want := []string{md + "#draft", sibling + "#c0", under + "#c0"}
	slices.Sort(want)
	if got := db.IDs(""); !slices.Equal(got, want) {
		t.Fatalf("after deleting a.md: %v, want %v", got, want)
	}

	if err := os.RemoveAll(sub); err != nil {
		t.Fatal(err)
	}
	if _, err := idx.RemoveByIDPrefix(ctx, sub+string(filepath.Separator)); err != nil {
		t.Fatal(err)
	}
	if got := db.IDs(sub); len(got) != 0 {
		t.Fatalf("after deleting the directory: %v", got)
	}
}

// A file on disk that no longer yields anything loses its passages on sync,
// whatever kind it is.
func TestFileIndexer_TextlessPDFLosesItsPassages(t *testing.T) {
	withTestCLIFlags(t)
	ctx := context.Background()
	raw, err := os.ReadFile("../../internal/ingest/pdf/testdata/multipage.pdf")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "report.pdf")
	writeFile(t, path, string(raw))
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	fi := dbFileIndexer{db: db}
	if n, err := fi.Index(ctx, path, path); err != nil || n == 0 {
		t.Fatalf("Index = %d, %v", n, err)
	}
	writeFile(t, path, "%PDF-1.4\n1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n2 0 obj\n<< /Type /Pages /Kids [] /Count 0 >>\nendobj\n"+
		"xref\n0 3\n0000000000 65535 f \n0000000009 00000 n \n0000000058 00000 n \ntrailer\n<< /Size 3 /Root 1 0 R >>\nstartxref\n110\n%%EOF")
	if _, err := fi.Index(ctx, path, path); !errors.Is(err, crawler.ErrNotIndexable) {
		t.Fatalf("Index of a textless PDF = %v, want ErrNotIndexable", err)
	}
	if got := db.IDs(""); len(got) != 0 {
		t.Fatalf("left %v", got)
	}
}
