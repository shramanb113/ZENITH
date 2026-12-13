package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
)

// status tells the truth about the index: how much it holds, how much of that
// is stale, and what it costs on disk.
func TestStatus_ReportsDocumentsStaleFilesAndDiskUse(t *testing.T) {
	withTestCLIFlags(t)
	docs := t.TempDir()
	keep, drop := filepath.Join(docs, "keep.txt"), filepath.Join(docs, "drop.txt")
	writeFile(t, keep, "kept document body")
	writeFile(t, drop, "dropped document body")
	runIndex(t, docs)
	os.Remove(drop) // gone from disk, still in the index until pruned

	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	st := collectStatus(db)
	if st.Documents != 2 || st.Files != 2 || st.MissingFiles != 1 {
		t.Fatalf("status = %+v", st)
	}
	if st.DiskBytes <= 0 {
		t.Fatalf("disk use = %d, want > 0", st.DiskBytes)
	}
	out := formatStatus(st)
	for _, want := range []string{"2 documents", "1 file", "missing", "zenith prune"} {
		if !strings.Contains(out, want) {
			t.Errorf("status output lacks %q:\n%s", want, out)
		}
	}
}

func TestPrune_RemovesEverythingWhoseFileIsGoneAndForgetsItsHash(t *testing.T) {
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
	hashes, _ := fileindex.Open(effectiveFileHashPath())
	res, err := pruneIndex(context.Background(), db, hashes, false)
	if err != nil {
		t.Fatal(err)
	}
	if res.RemovedDocs != 1 || len(res.GoneSources) != 1 || res.GoneSources[0] != drop {
		t.Fatalf("prune = %+v", res)
	}
	teardown()
	if got := searchIDs(t, "body"); got[drop] || !got[keep] {
		t.Fatalf("after prune: %v", got)
	}
	if hashes.IsUpToDate(drop) {
		t.Error("the pruned file is still trusted by the hash cache")
	}
}

func TestPrune_DryRunReportsButChangesNothing(t *testing.T) {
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
	res, err := pruneIndex(context.Background(), db, nil, true)
	if err != nil {
		t.Fatal(err)
	}
	teardown()
	if len(res.GoneSources) != 1 || res.GoneSources[0] != drop {
		t.Fatalf("the preview must name the vanished file, got %+v", res)
	}
	if got := searchIDs(t, "body"); !got[drop] {
		t.Fatal("a dry run removed documents")
	}
}

func TestRemove_ByFilePathRemovesAllItsChunks(t *testing.T) {
	withTestCLIFlags(t)
	db, _, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	ctx := context.Background()
	db.AddBatch(ctx, map[string]string{"/x/r.pdf#p1#c0": "alpha", "/x/r.pdf#p1#c1": "beta", "/x/r.pdf.bak": "keep me", "other": "keep too"})

	n, err := removeTarget(ctx, db, nil, "/x/r.pdf")
	if err != nil || n != 2 {
		t.Fatalf("removed %d, %v; want 2", n, err)
	}
	if db.Count() != 2 {
		t.Fatalf("count = %d, want 2", db.Count())
	}
	if n, _ := removeTarget(ctx, db, nil, "other"); n != 1 {
		t.Fatalf("removing a plain id removed %d, want 1", n)
	}
	if _, err := removeTarget(ctx, db, nil, "never-existed"); err == nil {
		t.Fatal("removing something that is not indexed must say so")
	}
}
