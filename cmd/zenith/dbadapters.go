package main

// dbadapters.go — the CLI's ingestion machinery (crawler, PDF, images) talks to
// small interfaces; these adapt the library's *zenith.DB to them, so the CLI
// has one durability path: the library's.

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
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

// RemoveByIDPrefix removes a file's chunks ("<file>#...") and, when the prefix
// is exactly "<file>#", the file's own path-only document too.
func (d dbIndexer) RemoveByIDPrefix(ctx context.Context, prefix string) (int, error) {
	n, err := d.db.RemoveByPrefix(ctx, prefix)
	if err != nil {
		return n, err
	}
	if self := strings.TrimSuffix(prefix, "#"); self != prefix {
		if _, found, _ := d.db.Get(self); found {
			if err := d.db.Delete(ctx, self); err != nil {
				return n, err
			}
			n++
		}
	}
	return n, nil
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
		// The file was emptied. AddFile dropped its passages; an earlier
		// release's whole document under its path is left to drop.
		if _, found, _ := f.db.Get(docID); found {
			if derr := f.db.Delete(ctx, docID); derr != nil {
				return 0, fmt.Errorf("index %s: remove its earlier copy: %w", filepath.Base(filePath), derr)
			}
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
