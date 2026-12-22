// Package files turns an uploaded or local file into documents ready to store.
//
// It is the one place that decides what a PDF page chunk or an OCR'd image is
// called and which attributes it carries, so every way of ingesting a file
// (HTTP upload, gRPC IndexPDF, the CLI) produces identical documents.
package files

import (
	"errors"
	"fmt"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	imageindexer "github.com/shramanb113/ZENITH/internal/ingest/image"
	"github.com/shramanb113/ZENITH/internal/ingest/pdf"
)

// ErrUnsupported means the file's type is not one Extract can read.
var ErrUnsupported = errors.New("files: unsupported file type")

// Doc is one storable piece of a file.
type Doc struct {
	// ID never contains "||": that sequence is reserved by the store.
	ID    string
	Text  string
	Attrs map[string]any
}

// Extract reads path (of type ext, lower case with the dot, e.g. ".pdf") and
// returns its chunks as documents named after docID. For an image, ocrErr
// reports a failed OCR pass; the result then falls back to a filename-only
// document and ocrErr is informational, never fatal.
func Extract(path, ext, docID string) ([]Doc, error) {
	docs, _, err := ExtractWithOCRStatus(path, ext, docID)
	return docs, err
}

// ExtractWithOCRStatus is Extract that also reports a non-fatal OCR failure.
func ExtractWithOCRStatus(path, ext, docID string) (docs []Doc, ocrErr error, err error) {
	switch {
	case ext == ".pdf":
		chunks, err := pdf.ExtractChunks(path)
		if err != nil {
			return nil, nil, err
		}
		for _, c := range chunks {
			if c.Kind == "image" {
				docs = append(docs, Doc{
					ID:    chunkid.Ref{Doc: docID, Page: c.Page, Index: c.Index, Kind: "img"}.String(),
					Text:  c.Text,
					Attrs: map[string]any{"_page": c.Page, "_image": c.Index, "_source": "ocr"},
				})
				continue
			}
			docs = append(docs, Doc{
				ID:   chunkid.Ref{Doc: docID, Page: c.Page, Index: c.Index}.String(),
				Text: c.Text,
				Attrs: map[string]any{
					"_page": c.Page, "_chunk": c.Index,
					"_bbox": fmt.Sprintf("%.2f,%.2f,%.2f,%.2f", c.BBoxX, c.BBoxY, c.BBoxW, c.BBoxH),
				},
			})
		}
		return docs, nil, nil
	case IsImageExt(ext):
		chunks, ocrErr := imageindexer.ExtractChunks(path)
		for _, c := range chunks {
			if c.Kind == "path" {
				docs = append(docs, Doc{ID: docID, Text: c.Text})
				continue
			}
			docs = append(docs, Doc{
				ID:    chunkid.Ref{Doc: docID, Index: c.Index, Kind: "ocr"}.String(),
				Text:  c.Text,
				Attrs: map[string]any{"_chunk": c.Index},
			})
		}
		return docs, ocrErr, nil
	}
	return nil, nil, fmt.Errorf("%w: %q", ErrUnsupported, strings.TrimPrefix(ext, "."))
}

// IsImageExt reports whether ext is an image type Extract can OCR.
func IsImageExt(ext string) bool {
	switch ext {
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tiff", ".tif":
		return true
	}
	return false
}
