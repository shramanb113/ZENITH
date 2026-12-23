// Package files turns an uploaded or local file into documents ready to store.
//
// It is the one place that decides what a PDF page chunk or an OCR'd image is
// called and which attributes it carries, so every way of ingesting a file
// (HTTP upload, gRPC IndexPDF, the CLI) produces identical documents.
package files

import (
	"errors"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/ingest/chunk"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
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
	Embed string // what to embed for Text: it, preceded by its context
	Attrs map[string]any
}

// Splitter cuts a text into passages; path names the document in the context
// embedded with each one.
type Splitter func(text string, lang chunk.Lang, path string) []chunk.Chunk

// defaultTokens is the passage size when the caller gives no Splitter.
const defaultTokens = 200

// Extract reads path (of type ext, lower case with the dot, e.g. ".pdf") and
// returns its passages as documents named after docID. A nil split cuts
// passages by estimated size. For an image, ocrErr reports a failed OCR pass;
// the result then falls back to a filename-only document and ocrErr is
// informational, never fatal.
func Extract(path, ext, docID string, split Splitter) ([]Doc, error) {
	docs, _, err := ExtractWithOCRStatus(path, ext, docID, "", split)
	return docs, err
}

// Supports reports whether Extract reads files of type ext.
func Supports(ext string) bool {
	return crawler.SupportedExt(ext) || chunk.LangOf("x"+ext) != chunk.Prose
}

// ExtractWithOCRStatus is Extract that also reports a non-fatal OCR failure.
// An image's filename document is made from name, or from path's base name when
// name is empty: path may be a temporary copy of an upload.
func ExtractWithOCRStatus(path, ext, docID, name string, split Splitter) (docs []Doc, ocrErr error, err error) {
	if split == nil {
		split = func(text string, lang chunk.Lang, _ string) []chunk.Chunk {
			return chunk.Split(text, chunk.Options{MaxTokens: defaultTokens, Lang: lang, NoContext: true})
		}
	}
	// add appends one passage of the file.
	add := func(ref chunkid.Ref, text, embed string, attrs map[string]any) {
		attrs["source"] = docID
		docs = append(docs, Doc{ID: ref.String(), Text: text, Embed: embed, Attrs: attrs})
	}
	position := func(start, end, line, lineEnd int, heading string) map[string]any {
		a := map[string]any{"_start": start, "_end": end, "_line": line, "_line_end": lineEnd}
		if heading != "" {
			a["_heading"] = heading
		}
		return a
	}

	switch {
	case ext == ".pdf":
		chunks, err := pdf.ExtractChunks(path, func(page string) []chunk.Chunk {
			return split(page, chunk.Prose, docID)
		})
		if err != nil {
			return nil, nil, err
		}
		for _, c := range chunks {
			if c.Kind == "image" {
				if strings.TrimSpace(c.Text) != "" {
					add(chunkid.Ref{Doc: docID, Page: c.Page, Index: c.Index, Kind: "img"}, c.Text, c.Text,
						map[string]any{"page": c.Page, "_page": c.Page, "_image": c.Index, "_source": "ocr"})
				}
				continue
			}
			a := position(c.Start, c.End, c.Line, c.LineEnd, c.Heading)
			a["page"], a["_page"], a["_chunk"] = c.Page, c.Page, c.Index
			a["_bbox"] = fmt.Sprintf("%.2f,%.2f,%.2f,%.2f", c.BBoxX, c.BBoxY, c.BBoxW, c.BBoxH)
			add(chunkid.Ref{Doc: docID, Page: c.Page, Index: c.Index}, c.Text, c.Embed, a)
		}
		return docs, nil, nil

	case IsImageExt(ext):
		if name == "" {
			name = filepath.Base(path)
		}
		chunks, ocrErr := imageindexer.ExtractChunksNamed(path, name)
		n := 0
		for _, c := range chunks {
			if c.Kind == "path" {
				docs = append(docs, Doc{ID: docID, Text: c.Text, Embed: c.Text,
					Attrs: map[string]any{"source": docID, "_source": "filename"}})
				continue
			}
			for _, p := range split(c.Text, chunk.Prose, docID) {
				if strings.TrimSpace(p.Text) == "" {
					continue
				}
				add(chunkid.Ref{Doc: docID, Index: n}, p.Text, p.Embed, map[string]any{"_chunk": n, "_source": "ocr"})
				n++
			}
		}
		return docs, ocrErr, nil

	case Supports(ext):
		text, err := crawler.ExtractText(path)
		if err != nil {
			return nil, nil, err
		}
		n := 0
		for _, c := range split(text, chunk.LangOf("x"+ext), docID) {
			if strings.TrimSpace(c.Text) == "" {
				continue
			}
			a := position(c.Start, c.End, c.Line, c.LineEnd, c.Heading)
			a["_chunk"] = n
			add(chunkid.Ref{Doc: docID, Index: n}, c.Text, c.Embed, a)
			n++
		}
		return docs, nil, nil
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
