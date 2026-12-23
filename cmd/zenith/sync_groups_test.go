package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// An unchanged file is indexed again when what is stored for it lacks the
// sentence vectors it should have.
func TestIndexDirectory_AddsMissingSentenceVectors(t *testing.T) {
	// Loaded before the test's directories replace the cache ones: the runtime
	// library stays loaded and could not be removed with them.
	if _, err := localembedder.New(); err != nil {
		t.Skip("no embedding model in this build")
	}
	withTestCLIFlags(t)
	cliFlags.embedder = "" // the bundled model, so that there are vectors
	docs := t.TempDir()
	writeFile(t, filepath.Join(docs, "a.txt"),
		strings.Repeat("The committee met again on Tuesday to talk about the allotment gate. ", 10))
	writeFile(t, filepath.Join(docs, "b.txt"), "zebra herds migrate")

	run := func(opts ...zenith.Option) indexSummary {
		t.Helper()
		db, alog, teardown, err := buildDB(opts...)
		if err != nil {
			t.Fatal(err)
		}
		defer teardown()
		if !db.Semantic() {
			t.Skip("no embedding model in this build")
		}
		hashes, err := fileindex.Open(effectiveFileHashPath())
		if err != nil {
			t.Fatal(err)
		}
		sum, err := indexDirectory(context.Background(), db, alog, docs, nil, hashes, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err := hashes.Save(); err != nil {
			t.Fatal(err)
		}
		return sum
	}

	if s := run(zenith.WithoutSentenceVectors()); s.Indexed != 2 {
		t.Fatalf("first run = %+v", s)
	}
	if s := run(zenith.WithoutSentenceVectors()); s.Indexed != 0 || s.Unchanged != 2 {
		t.Fatalf("without sentence vectors = %+v", s)
	}
	if s := run(); s.Indexed != 1 || s.Unchanged != 1 {
		t.Fatalf("with sentence vectors = %+v, want the long file indexed again", s)
	}
	if s := run(); s.Indexed != 0 || s.Unchanged != 2 {
		t.Fatalf("last run = %+v", s)
	}
}
