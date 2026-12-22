package server

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/shramanb113/ZENITH/internal/ingest/files"
	"github.com/shramanb113/ZENITH/internal/ingest/pdf"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// FileIndexer is the real PDFIndexer: it reads a PDF from a confined
// directory and stores every chunk in one atomic transaction, so a PDF is
// either fully searchable or not there at all.
type FileIndexer struct {
	store Store
	root  string
}

// NewFileIndexer confines Index to files inside root (created if missing).
// IndexPDF is reachable from the network with a caller-chosen path, so
// without confinement any client could make the server read any file.
func NewFileIndexer(store Store, root string) (*FileIndexer, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, fmt.Errorf("pdf: resolve allowed root: %w", err)
	}
	if err := mkdirAll(abs); err != nil {
		return nil, fmt.Errorf("pdf: create allowed root: %w", err)
	}
	return &FileIndexer{store: store, root: filepath.Clean(abs)}, nil
}

// Index stores the PDF's chunks, each carrying attrs plus its position.
func (f *FileIndexer) Index(ctx context.Context, docID, filePath string, attrs map[string]any) (int, error) {
	resolved, err := pdf.ResolveWithinRoot(f.root, filePath)
	if err != nil {
		return 0, fmt.Errorf("pdf: %w", err)
	}
	extracted, err := files.Extract(resolved, ".pdf", docID, nil)
	if err != nil {
		return 0, err
	}
	if len(extracted) == 0 {
		return 0, nil
	}
	docs := make(map[string]string, len(extracted))
	docAttrs := make(map[string]zenith.Attrs, len(extracted))
	for _, d := range extracted {
		docs[d.ID] = d.Text
		merged := make(zenith.Attrs, len(attrs)+len(d.Attrs))
		for k, v := range attrs {
			merged[k] = v
		}
		for k, v := range d.Attrs {
			merged[k] = v
		}
		docAttrs[d.ID] = merged
	}
	if err := f.store.AddTransactionWithAttrs(ctx, docs, docAttrs); err != nil {
		return 0, fmt.Errorf("pdf: index %s: %w", docID, err)
	}
	// A shorter version of the file must not leave its old pages searchable.
	// The new chunks are in first, so a failure here loses nothing.
	var stale []string
	for _, id := range f.store.IDs(docID + "#") {
		if _, kept := docs[id]; !kept {
			stale = append(stale, id)
		}
	}
	if len(stale) > 0 {
		if err := f.store.RemoveBatch(ctx, stale); err != nil {
			return len(docs), fmt.Errorf("pdf: remove old chunks of %s: %w", docID, err)
		}
	}
	return len(docs), nil
}

func mkdirAll(p string) error { return os.MkdirAll(p, 0o755) }
