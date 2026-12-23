package server

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/pdf"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// FileIndexer is the real PDFIndexer: it reads a PDF from a confined
// directory and stores it with Store.AddFile, so a PDF is either fully
// searchable or not there at all.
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

// Index stores the PDF's passages, each carrying attrs plus its position.
// A PDF with no text stores nothing.
func (f *FileIndexer) Index(ctx context.Context, docID, filePath string, attrs map[string]any) (int, error) {
	resolved, err := pdf.ResolveWithinRoot(f.root, filePath)
	if err != nil {
		return 0, fmt.Errorf("pdf: %w", err)
	}
	if !strings.EqualFold(filepath.Ext(resolved), ".pdf") {
		return 0, fmt.Errorf("pdf: %w: %q is not a .pdf file", zenith.ErrInvalidOption, filepath.Base(resolved))
	}
	n, err := f.store.AddFile(ctx, resolved, zenith.FileID(docID), zenith.FileSource(docID), zenith.FileAttrs(attrs))
	if errors.Is(err, crawler.ErrNotIndexable) {
		return 0, nil
	}
	if err != nil {
		return 0, fmt.Errorf("pdf: index %s: %w", docID, err)
	}
	return n, nil
}

func mkdirAll(p string) error { return os.MkdirAll(p, 0o755) }
