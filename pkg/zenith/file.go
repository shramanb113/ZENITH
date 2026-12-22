package zenith

import (
	"context"
	"fmt"
	"path/filepath"
	"sort"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/internal/ingest/pdf"
)

// FileOption customises AddFile.
type FileOption func(*fileOptions)

type fileOptions struct {
	id    string
	attrs Attrs
}

// FileID names the file inside the index. The default is its absolute path.
// Its passages are stored as "<id>#p<page>#c<n>" (PDF) or "<id>#c<n>" (other
// files), so RemoveByPrefix(id + "#") removes the whole file.
func FileID(id string) FileOption { return func(o *fileOptions) { o.id = id } }

// FileAttrs attaches attributes to every passage of the file. AddFile also sets
// "source" (the file's path) and, for a PDF, "page"; those two cannot be overridden.
func FileAttrs(a Attrs) FileOption { return func(o *fileOptions) { o.attrs = a } }

// AddFile reads a PDF or text file, cuts it into passages and adds them all as
// one atomic batch, so a search finds the passage (and its page) instead of one
// huge document. It returns how many passages it added.
//
// Adding a file that is already in the index replaces it: the new passages go
// in first, then any passage of the earlier version that no longer exists is
// removed, so a failure never leaves the file half-indexed. Empty files,
// binary files, files over 32 MB and unsupported types are an error.
func (db *DB) AddFile(ctx context.Context, path string, opts ...FileOption) (n int, err error) {
	if strings.TrimSpace(path) == "" {
		return 0, fmt.Errorf("zenith: %w: file path is empty", ErrInvalidOption)
	}
	abs, aerr := filepath.Abs(path)
	if aerr != nil {
		abs = path
	}
	o := fileOptions{id: abs}
	for _, fn := range opts {
		fn(&o)
	}
	if strings.TrimSpace(o.id) == "" || strings.Contains(o.id, "#") {
		return 0, fmt.Errorf("zenith: %w: FileID must be non-empty and must not contain '#'", ErrInvalidID)
	}

	type passage struct {
		id, text string
		page     int
	}
	var ps []passage
	if strings.EqualFold(filepath.Ext(abs), ".pdf") {
		chunks, err := pdf.ExtractChunks(abs)
		if err != nil {
			return 0, fmt.Errorf("zenith: %w", err)
		}
		for _, c := range chunks {
			if strings.TrimSpace(c.Text) == "" {
				continue
			}
			ref := chunkid.Ref{Doc: o.id, Page: c.Page, Index: c.Index}
			if c.Kind == "image" {
				ref.Kind = "ocr"
			}
			ps = append(ps, passage{ref.String(), c.Text, c.Page})
		}
	} else {
		text, err := crawler.ExtractText(abs)
		if err != nil {
			return 0, fmt.Errorf("zenith: %s: %w", filepath.Base(abs), err)
		}
		for i, t := range pdf.SplitPassages(text) {
			ps = append(ps, passage{chunkid.Ref{Doc: o.id, Index: i}.String(), t, 0})
		}
	}
	if len(ps) == 0 {
		return 0, fmt.Errorf("zenith: %s: %w", filepath.Base(abs), crawler.ErrNotIndexable)
	}

	docs := make(map[string]string, len(ps))
	attrs := make(map[string]Attrs, len(ps))
	for _, p := range ps {
		a := Attrs{}
		for k, v := range o.attrs {
			a[k] = v
		}
		a["source"] = abs
		if p.page > 0 {
			a["page"] = float64(p.page)
		}
		docs[p.id] = p.text
		attrs[p.id] = a
	}
	if err := db.AddBatchWithAttrs(ctx, docs, attrs); err != nil {
		return 0, err
	}
	// The earlier version may have had passages this one lacks.
	var stale []string
	for _, id := range db.IDs(o.id + "#") {
		if _, keep := docs[id]; !keep {
			stale = append(stale, id)
		}
	}
	if len(stale) > 0 {
		sort.Strings(stale)
		if err := db.RemoveBatch(ctx, stale); err != nil {
			return len(docs), fmt.Errorf("zenith: file added, but removing the earlier version's passages failed: %w", err)
		}
	}
	return len(docs), nil
}

