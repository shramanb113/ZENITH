package main

// dbadapters.go — the CLI's ingestion machinery (crawler, PDF, images) talks to
// small interfaces; these adapt the library's *zenith.DB to them, so the CLI
// has one durability path: the library's.

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/files"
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

// dbFileIndexer is a crawler.FileIndexer for PDFs and images: it extracts the
// file's chunks and stores them in one atomic transaction, so a file is either
// fully indexed or not at all.
type dbFileIndexer struct {
	db    *zenith.DB
	attrs zenith.Attrs
	log   *activitylog.Logger
}

func (f dbFileIndexer) Index(ctx context.Context, docID, filePath string) (int, error) {
	ext := strings.ToLower(filepath.Ext(filePath))
	extracted, ocrErr, err := files.ExtractWithOCRStatus(filePath, ext, docID, nil)
	if err != nil {
		return 0, err
	}
	if ocrErr != nil && f.log != nil {
		f.log.Log("OCR", fmt.Sprintf("%s: %v (kept filename text only)", filepath.Base(filePath), ocrErr))
	}
	if len(extracted) == 0 {
		return 0, nil
	}
	docs := make(map[string]string, len(extracted))
	attrs := make(map[string]zenith.Attrs, len(extracted))
	for _, d := range extracted {
		docs[d.ID] = d.Text
		merged := make(zenith.Attrs, len(f.attrs)+len(d.Attrs))
		for k, v := range f.attrs {
			merged[k] = v
		}
		for k, v := range d.Attrs {
			merged[k] = v
		}
		attrs[d.ID] = merged
	}
	if err := f.db.AddTransactionWithAttrs(ctx, docs, attrs); err != nil {
		return 0, fmt.Errorf("index %s: %w", filepath.Base(filePath), err)
	}
	if f.log != nil {
		f.log.Log("FILE", fmt.Sprintf("%s -> %d chunk(s) indexed", filepath.Base(filePath), len(docs)))
	}
	return len(docs), nil
}

// fileExts are the extensions handled by dbFileIndexer.
var fileExts = []string{".pdf", ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tiff", ".tif"}

// registerFileIndexers wires PDF and image extraction into a watcher.
func registerFileIndexers(w *crawler.Watcher, fi dbFileIndexer) {
	for _, ext := range fileExts {
		w.RegisterFileIndexer(ext, fi)
	}
}
