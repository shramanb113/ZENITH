package capi

// The rest of the library behind the same Call: listing, facets, suggestions,
// reading, folders and addresses, maintenance, models and the dashboard.

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/ai/modelpull"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// extraArgs are the arguments of the calls in this file.
type extraArgs struct {
	Handle int64    `json:"handle"`
	Path   string   `json:"path"`
	ID     string   `json:"id"`
	Query  string   `json:"query"`
	Prefix string   `json:"prefix"`
	IDs    []string `json:"ids"`
	Fields []string `json:"fields"`
	TopK   int      `json:"top_k"`
}

var extraMethods = map[string]bool{
	"facets": true, "search_facets": true, "suggest": true, "ids": true, "remove_many": true,
	"remove_prefix": true, "read": true, "add_dir": true, "add_url": true, "passages": true,
	"indexed_root": true, "status": true, "compact": true, "migrate": true, "models": true,
	"pull_model": true,
}

// folderOpts tunes add_dir, add_url and add_file.
type folderOpts struct {
	Attrs zenith.Attrs `json:"attrs"`
	// MaxNew caps how many documents the call may add.
	MaxNew *int `json:"max_new"`
	// Ref and CacheDir apply to add_url.
	Ref      string `json:"ref"`
	CacheDir string `json:"cache_dir"`
}

func (o folderOpts) options() []zenith.FileOption {
	opts := []zenith.FileOption{zenith.FileAttrs(o.Attrs), zenith.FileRef(o.Ref)}
	if o.CacheDir != "" {
		opts = append(opts, zenith.FileCacheDir(o.CacheDir))
	}
	if o.MaxNew != nil {
		opts = append(opts, zenith.FileMaxNew(*o.MaxNew))
	}
	return opts
}

func reportOf(rep zenith.DirReport) map[string]any {
	list := func(s []string) []string {
		if s == nil {
			return []string{}
		}
		return s
	}
	return map[string]any{"added": rep.Added, "updated": rep.Updated, "unchanged": rep.Unchanged, "removed": rep.Removed,
		"failed": list(rep.Failed), "skipped": list(rep.Skipped), "path": rep.Dir}
}

func facetsOf(f zenith.Facets) map[string]any {
	out := map[string]any{}
	for field, counts := range f {
		values := make([]map[string]any, len(counts))
		for i, c := range counts {
			values[i] = map[string]any{"value": c.Value, "count": c.Count}
		}
		out[field] = values
	}
	return out
}

func callExtra(ctx context.Context, method, argsJSON, optsJSON string) (any, error) {
	var a extraArgs
	// The envelope was already checked against the fields of every call.
	if err := json.Unmarshal([]byte(argsJSON), &a); err != nil {
		return nil, badArg("%v", err)
	}
	switch method {
	case "compact":
		before, after, err := zenith.Compact(a.Path)
		return map[string]any{"before": before, "after": after}, err
	case "migrate":
		var o struct {
			Embedder string `json:"embedder"`
		}
		if err := decode(optsJSON, &o); err != nil {
			return nil, err
		}
		r, err := zenith.Migrate(a.Path, o.Embedder)
		return map[string]any{"from_version": r.FromVersion, "docs": r.Docs, "embedder": r.Embedder, "backup": r.Backup}, err
	case "models":
		return listModels(optsJSON)
	case "pull_model":
		dir, err := modelsDir(optsJSON)
		if err != nil {
			return nil, err
		}
		path, err := modelpull.Pull(ctx, a.ID, dir)
		return map[string]any{"path": path}, err
	}

	db, err := lookup(a.Handle)
	if err != nil {
		return nil, err
	}
	switch method {
	case "facets":
		f, err := db.Facets(a.Fields, a.TopK)
		return facetsOf(f), err
	case "search_facets":
		var so searchOpts
		if err := decode(optsJSON, &so); err != nil {
			return nil, err
		}
		so.usePageSize(a.Handle)
		opts, err := so.options()
		if err != nil {
			return nil, err
		}
		res, f, err := db.SearchWithFacets(ctx, a.Query, a.Fields, a.TopK, opts...)
		if err != nil {
			return nil, err
		}
		return map[string]any{"results": resultsOf(db, so.page(res)), "facets": facetsOf(f)}, nil
	case "suggest":
		terms, err := db.Suggest(a.Prefix, a.TopK)
		if terms == nil {
			terms = []string{}
		}
		return terms, err
	case "ids":
		ids := db.IDs(a.Prefix)
		if ids == nil {
			ids = []string{}
		}
		return ids, nil
	case "remove_many":
		return true, db.RemoveBatch(ctx, a.IDs)
	case "remove_prefix":
		if a.Prefix == "" {
			return nil, badArg("prefix must not be empty")
		}
		return db.RemoveByPrefix(ctx, a.Prefix)
	case "passages":
		return db.Passages(a.ID), nil
	case "indexed_root":
		return db.IndexedRoot(a.ID), nil
	case "status":
		stale, checked := db.StaleLayout(a.TopK)
		return map[string]any{"count": db.Count(), "semantic": db.Semantic(), "stale": stale, "checked": checked,
			"lacks_sentence_vectors": a.ID != "" && db.LacksSentenceVectors(a.ID)}, nil
	case "read":
		var o struct {
			StartLine int `json:"start_line"`
			EndLine   int `json:"end_line"`
			Page      int `json:"page"`
			MaxTokens int `json:"max_tokens"`
		}
		if err := decode(optsJSON, &o); err != nil {
			return nil, err
		}
		span, found, err := db.ReadRange(a.ID, zenith.ReadOptions{StartLine: o.StartLine, EndLine: o.EndLine, Page: o.Page, MaxTokens: o.MaxTokens})
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, errNotFoundf(a.ID)
		}
		return map[string]any{"text": span.Text, "start_line": span.StartLine, "end_line": span.EndLine,
			"page": span.Page, "truncated": span.Truncated}, nil
	}

	var o folderOpts
	if err := decode(optsJSON, &o); err != nil {
		return nil, err
	}
	if method == "add_url" {
		if !zenith.IsURL(a.Path) {
			return nil, badArg("%q is not a git or bucket address", a.Path)
		}
		rep, err := db.AddURL(ctx, a.Path, o.options()...)
		if err != nil {
			return nil, err
		}
		return reportOf(rep), nil
	}
	if o.Ref != "" || o.CacheDir != "" {
		return nil, badArg("ref and cache_dir apply to add_url")
	}
	if info, err := os.Stat(a.Path); err != nil {
		return nil, fileError(a.Path, err)
	} else if !info.IsDir() {
		return nil, badArg("%s is not a folder; use add_file", a.Path)
	}
	rep, err := db.AddDir(ctx, a.Path, o.options()...)
	if err != nil {
		return nil, err
	}
	return reportOf(rep), nil
}

func modelsDir(optsJSON string) (string, error) {
	var o struct {
		Dir string `json:"dir"`
	}
	if err := decode(optsJSON, &o); err != nil {
		return "", err
	}
	if o.Dir != "" {
		return o.Dir, nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".zenith", "models"), nil
}

// listModels is `zenith models list`, rerankers included.
func listModels(optsJSON string) (any, error) {
	dir, err := modelsDir(optsJSON)
	if err != nil {
		return nil, err
	}
	installed := func(id string, more ...string) bool {
		for _, name := range append(more, "model.onnx") {
			if _, err := os.Stat(filepath.Join(dir, id, name)); err != nil {
				return false
			}
		}
		return true
	}
	out := []map[string]any{}
	for _, m := range localembedder.Models() {
		bundled := localembedder.Bundled() && strings.EqualFold(m.ID, localembedder.BundledID())
		// What the model cannot be loaded, or read right, without.
		var more []string
		if m.VocabURL != "" {
			more = append(more, "vocab.txt")
		}
		if m.DenseURL != "" {
			more = append(more, "dense.safetensors")
		}
		out = append(out, map[string]any{"id": m.ID, "kind": "embedding", "dims": m.Dims, "size_mb": m.SizeMB,
			"description": m.Description, "languages": m.Languages, "bundled": bundled, "installed": bundled || installed(m.ID, more...)})
	}
	for _, m := range localembedder.RerankerModels() {
		out = append(out, map[string]any{"id": m.ID, "kind": "reranker", "size_mb": m.SizeMB,
			"description": m.Description, "bundled": false, "installed": installed(m.ID)})
	}
	return out, nil
}

// seconds is a duration given as a number of seconds.
func seconds(s float64) time.Duration { return time.Duration(s * float64(time.Second)) }

// status is `zenith ls` and `zenith status` for a named collection.
func (a *collectionArgs) status(db *zenith.DB) any {
	ids := db.IDs(a.ID)
	if ids == nil {
		ids = []string{}
	}
	stale, checked := db.StaleLayout(0)
	return map[string]any{"ids": ids, "count": db.Count(), "semantic": db.Semantic(), "stale": stale, "checked": checked}
}
