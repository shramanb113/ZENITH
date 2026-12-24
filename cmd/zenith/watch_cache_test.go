package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/fileindex"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// `watch run --index-first` skips unchanged files. A file or folder that is
// removed while watched must not still count as indexed when it comes back.
func TestWatchHashCache_ForgetsWhatTheWatcherRemoves(t *testing.T) {
	withTestCLIFlags(t)
	docs, outside := t.TempDir(), t.TempDir()
	file := filepath.Join(docs, "a.txt")
	folder := filepath.Join(docs, "dir")
	writeFile(t, file, "alpha body")
	writeFile(t, filepath.Join(folder, "b.txt"), "beta body")

	db, alog, teardown, err := buildDB()
	if err != nil {
		t.Fatal(err)
	}
	defer teardown()
	hashes, err := fileindex.Open(effectiveFileHashPath())
	if err != nil {
		t.Fatal(err)
	}
	w, err := crawler.NewWatcher(dbIndexer{db: db}, alog)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	registerFileIndexers(w, dbFileIndexer{db: db, log: alog})
	useHashCache(w, db, docs, hashes)
	w.SetOnFileError(func(path string, err error) { t.Logf("could not index %s: %v", path, err) })
	if err := w.IndexDir(context.Background(), docs); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- w.Watch(ctx, docs) }()
	defer func() { cancel(); <-done }()

	waitHeld := func(path string, want bool) bool {
		deadline := time.Now().Add(10 * time.Second)
		for (len(db.IDs(path)) > 0) != want {
			if time.Now().After(deadline) {
				return false
			}
			time.Sleep(20 * time.Millisecond)
		}
		return true
	}
	// Events are being handled once a new file shows up.
	ready := filepath.Join(docs, "ready.txt")
	for start := time.Now(); len(db.IDs(ready)) == 0; time.Sleep(50 * time.Millisecond) {
		if time.Since(start) > 10*time.Second {
			t.Fatal("watcher never started")
		}
		writeFile(t, ready, "ready")
	}

	// Away and back with the same content.
	for _, path := range []string{file, folder} {
		away := filepath.Join(outside, filepath.Base(path))
		if err := os.Rename(path, away); err != nil {
			t.Fatal(err)
		}
		if !waitHeld(path, false) {
			t.Fatalf("%s: still indexed after it left", path)
		}
		if err := os.Rename(away, path); err != nil {
			t.Fatal(err)
		}
		if !waitHeld(path, true) {
			t.Fatalf("%s: came back unchanged and was skipped", path)
		}
	}
}

// `watch run --index-first` indexes an unchanged file again when what is stored
// for it lacks the sentence vectors it should have.
func TestWatchHashCache_AddsMissingSentenceVectors(t *testing.T) {
	// Loaded before the test's directories replace the cache ones, as in
	// TestIndexDirectory_AddsMissingSentenceVectors.
	if _, err := localembedder.New(); err != nil {
		t.Skip("no embedding model in this build")
	}
	withTestCLIFlags(t)
	cliFlags.embedder = "" // the bundled model, so that there are vectors
	docs := t.TempDir()
	file := filepath.Join(docs, "a.txt")
	writeFile(t, file,
		strings.Repeat("The committee met again on Tuesday to talk about the allotment gate. ", 10))

	run := func(wantLacking bool, opts ...zenith.Option) {
		t.Helper()
		db, alog, teardown, err := buildDB(opts...)
		if err != nil {
			t.Fatal(err)
		}
		defer teardown()
		hashes, err := fileindex.Open(effectiveFileHashPath())
		if err != nil {
			t.Fatal(err)
		}
		w, err := crawler.NewWatcher(dbIndexer{db: db}, alog)
		if err != nil {
			t.Fatal(err)
		}
		defer w.Close()
		registerFileIndexers(w, dbFileIndexer{db: db, log: alog})
		useHashCache(w, db, docs, hashes)
		if err := w.IndexDir(context.Background(), docs); err != nil {
			t.Fatal(err)
		}
		if err := hashes.Save(); err != nil {
			t.Fatal(err)
		}
		if got := db.LacksSentenceVectors(file); got != wantLacking {
			t.Fatalf("LacksSentenceVectors = %v, want %v", got, wantLacking)
		}
	}

	run(false, zenith.WithoutSentenceVectors()) // reports nothing with the option
	run(false)
}
