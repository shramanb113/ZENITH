package main

// dbadapters.go — the CLI's ingestion machinery (crawler, PDF, images) talks to
// small interfaces; these adapt the library's *zenith.DB to them, so the CLI
// has one durability path: the library's.

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/reconcile"
	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// dbIndexer is a crawler.Indexer (and PrefixRemover) over a DB. attrs, when
// set, are attached to every document it adds.
type dbIndexer struct {
	db    *zenith.DB
	attrs zenith.Attrs
}

func (d dbIndexer) Add(ctx context.Context, id, text string) error {
	return d.db.AddWithAttrs(ctx, id, text, d.attrs)
}

func (d dbIndexer) Remove(ctx context.Context, id string) error { return d.db.Delete(ctx, id) }

// RemoveByIDPrefix serves the watcher, which asks for "<file>#" to drop one
// file and for "<dir>/" to drop everything under a directory. A file is removed
// as a file, not by prefix: "<file>#x" may be another file or a caller's own.
func (d dbIndexer) RemoveByIDPrefix(ctx context.Context, prefix string) (int, error) {
	if file, ok := strings.CutSuffix(prefix, "#"); ok {
		return d.db.RemoveFile(ctx, file)
	}
	return d.db.RemoveByPrefix(ctx, prefix)
}

// Sweep drops the documents of vanished files under dir, for the watcher after
// it has lost events. Like search, it needs a certain "does not exist".
func (d dbIndexer) Sweep(ctx context.Context, dir string) ([]string, error) {
	res, err := reconcile.Sweep(ctx, d.db, dir, filePresent(os.Stat))
	return res.GoneSources, err
}

// dbFileIndexer is a crawler.FileIndexer for every supported file: AddFile cuts
// it into passages and replaces the earlier version in one step.
type dbFileIndexer struct {
	db    *zenith.DB
	attrs zenith.Attrs
	log   *activitylog.Logger
}

// ReplacesAtomically tells the watcher not to clear a file before indexing it.
func (dbFileIndexer) ReplacesAtomically() bool { return true }

func (f dbFileIndexer) Index(ctx context.Context, docID, filePath string) (int, error) {
	n, err := f.db.AddFile(ctx, filePath, zenith.FileID(docID), zenith.FileAttrs(f.attrs),
		zenith.FileOnWarning(func(err error) {
			if f.log != nil {
				f.log.Log("OCR", fmt.Sprintf("%s: %v (kept filename text only)", filepath.Base(filePath), err))
			}
		}))
	if errors.Is(err, crawler.ErrNotIndexable) {
		// The file on disk yields nothing any more: nothing else will drop what
		// it used to say.
		if _, rerr := f.db.RemoveFile(ctx, docID); rerr != nil {
			return 0, fmt.Errorf("index %s: remove its earlier version: %w", filepath.Base(filePath), rerr)
		}
		return 0, errors.Unwrap(err)
	}
	if err != nil {
		return 0, fmt.Errorf("index %s: %w", filepath.Base(filePath), err)
	}
	// An earlier release stored a text file as one document under its path.
	if _, found, _ := f.db.Get(docID); found {
		a, err := f.db.GetAttrs(docID)
		if err != nil {
			return n, err
		}
		if a["_source"] != "filename" {
			if err := f.db.Delete(ctx, docID); err != nil {
				return n, fmt.Errorf("index %s: remove its earlier copy: %w", filepath.Base(filePath), err)
			}
		}
	}
	if f.log != nil {
		f.log.Log("FILE", fmt.Sprintf("%s -> %d passage(s) indexed", filepath.Base(filePath), n))
	}
	return n, nil
}

// registerFileIndexers wires file ingestion into a watcher.
func registerFileIndexers(w *crawler.Watcher, fi dbFileIndexer) {
	for _, ext := range crawler.SupportedExts() {
		w.RegisterFileIndexer(ext, fi)
	}
}
