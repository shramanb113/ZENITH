package capi

// Named collections: the calls behind zenith.index, search, read and remove in
// the Node and Python packages. A collection is one index file, <dir>/<name>.zdb,
// opened on first use and kept open until collection_close.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/shramanb113/ZENITH/internal/core/retrieval"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

type collectionArgs struct {
	Collection string `json:"collection"`
	Dir        string `json:"dir"`      // default ~/.zenith/sdk
	Embedder   string `json:"embedder"` // "" (bundled model), "ollama" or "keyword"
	// APIEmbedder selects an OpenAI-compatible API instead; not with Embedder.
	APIEmbedder *apiOpts `json:"api_embedder"`

	// index, remove
	Path      string               `json:"path"`
	Documents []collectionDocument `json:"documents"`
	Metadata  zenith.Attrs         `json:"metadata"`
	ID        string               `json:"id"`

	// search
	Query         string         `json:"query"`
	Mode          string         `json:"mode"`
	TopK          int            `json:"top_k"`
	Filters       map[string]any `json:"filters"`
	ContextBudget int            `json:"context_budget"`
	MinRelevance  float64        `json:"min_relevance"`
	MaxPerSource  int            `json:"max_per_source"`

	// read
	StartLine int `json:"start_line"`
	EndLine   int `json:"end_line"`
	Page      int `json:"page"`
	MaxTokens int `json:"max_tokens"`
}

type collectionDocument struct {
	ID       string       `json:"id"`
	Text     string       `json:"text"`
	Metadata zenith.Attrs `json:"metadata"`
}

type openCollection struct {
	db    *zenith.DB
	model string // what the collection was opened with (collectionArgs.model)
}

var (
	collectionsMu sync.Mutex
	collections   = map[string]openCollection{} // by file path

	collectionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

func callCollection(method, optsJSON string) (any, error) {
	if method == "collection_close" {
		return true, closeCollections()
	}
	var a collectionArgs
	if err := decode(optsJSON, &a); err != nil {
		return nil, err
	}
	switch method {
	case "collection_index", "collection_search", "collection_read", "collection_remove":
	default:
		return nil, badArg("unknown method %q", method)
	}
	// Checked before opening, so that a call that cannot work creates nothing.
	if method == "collection_index" {
		if (a.Path == "") == (a.Documents == nil) {
			return nil, badArg("give either path or documents")
		}
		if a.Path != "" {
			if _, err := os.Stat(a.Path); errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%w: %s", errNotFound, a.Path)
			}
		}
	}
	// Held for the whole call: a collection is not closed under a user of it.
	collectionsMu.Lock()
	defer collectionsMu.Unlock()
	db, err := a.open(method == "collection_index")
	if err != nil {
		return nil, err
	}
	switch method {
	case "collection_index":
		return a.index(db)
	case "collection_search":
		return a.search(db)
	case "collection_read":
		return a.read(db)
	}
	return a.remove(db)
}

// model names the choice of model, to tell when an open collection has to be
// reopened. The API key is not part of it.
func (a *collectionArgs) model() string {
	b, _ := json.Marshal([]any{a.Embedder, a.APIEmbedder}) // strings and bools only
	return string(b)
}

// open returns the collection's database; only indexing creates one.
func (a *collectionArgs) open(create bool) (*zenith.DB, error) {
	if !collectionName.MatchString(a.Collection) {
		return nil, badArg("collection %q: use letters, digits, dot, dash and underscore, at most 64", a.Collection)
	}
	var opts []zenith.Option
	if a.Embedder != "" && a.APIEmbedder != nil {
		return nil, badArg("give either embedder or api_embedder, not both")
	}
	switch a.Embedder {
	case "":
		var err error
		if opts, err = remoteOptions(nil, a.APIEmbedder); err != nil {
			return nil, err
		}
	case "ollama":
		opts = append(opts, zenith.WithOllama("", "nomic-embed-text"))
	case "keyword":
		opts = append(opts, zenith.WithBM25Only())
	default:
		return nil, badArg("embedder %q: use \"ollama\", \"keyword\" or leave it out for the bundled model", a.Embedder)
	}
	dir := a.Dir
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return nil, fmt.Errorf("zenith: %w", err)
		}
		dir = filepath.Join(home, ".zenith", "sdk")
	}
	path, err := filepath.Abs(filepath.Join(dir, a.Collection+".zdb"))
	if err != nil {
		return nil, fmt.Errorf("zenith: %w", err)
	}
	model := a.model()
	if c, ok := collections[path]; ok {
		if c.model == model {
			return c.db, nil
		}
		delete(collections, path)
		if err := c.db.Close(); err != nil {
			return nil, err
		}
	}
	if !indexExists(path) {
		if !create {
			return nil, fmt.Errorf("%w: collection %q (index something into it first)", errNotFound, a.Collection)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, fmt.Errorf("zenith: %w", err)
		}
	}
	db, err := zenith.Open(path, opts...)
	if err != nil {
		return nil, err
	}
	collections[path] = openCollection{db, model}
	return db, nil
}

// indexExists reports whether there is an index at path. The index file itself is
// only written at a checkpoint or on close; until then, and after a process that
// exited without closing, everything is in the write-ahead log beside it.
func indexExists(path string) bool {
	entries, _ := os.ReadDir(filepath.Dir(path))
	base := filepath.Base(path)
	return slices.ContainsFunc(entries, func(e os.DirEntry) bool {
		n := e.Name()
		return n == base || n == base+".wal" || strings.HasPrefix(n, base+".wal.old-")
	})
}

func closeCollections() error {
	collectionsMu.Lock()
	defer collectionsMu.Unlock()
	var errs []error
	for path, c := range collections {
		errs = append(errs, c.db.Close())
		delete(collections, path)
	}
	return errors.Join(errs...)
}

func (a *collectionArgs) index(db *zenith.DB) (any, error) {
	ctx := context.Background()
	out := map[string]any{"added": 0, "updated": 0, "unchanged": 0, "removed": 0, "failed": []string{}}
	if a.Documents != nil {
		if len(a.Documents) == 0 {
			return out, nil
		}
		texts := make(map[string]string, len(a.Documents))
		attrs := make(map[string]zenith.Attrs, len(a.Documents))
		added, updated := 0, 0
		for _, d := range a.Documents {
			if _, twice := texts[d.ID]; twice {
				return nil, badArg("document id %q is given twice", d.ID)
			}
			if strings.TrimSpace(d.Text) == "" {
				return nil, badArg("document %q has no text", d.ID)
			}
			texts[d.ID] = d.Text
			merged := zenith.Attrs{}
			for _, m := range []zenith.Attrs{a.Metadata, d.Metadata} {
				for k, v := range m {
					merged[k] = v
				}
			}
			if len(merged) > 0 {
				attrs[d.ID] = merged
			}
			if _, found, err := db.Get(d.ID); err == nil && found {
				updated++
			} else {
				added++
			}
		}
		if err := db.AddTransactionWithAttrs(ctx, texts, attrs); err != nil {
			return nil, err
		}
		out["added"], out["updated"] = added, updated
		return out, nil
	}

	info, err := os.Stat(a.Path)
	if err != nil {
		return nil, fmt.Errorf("zenith: %w", err)
	}
	if info.IsDir() {
		rep, err := db.AddDir(ctx, a.Path, zenith.FileAttrs(a.Metadata))
		if err != nil {
			return nil, err
		}
		out["added"], out["updated"], out["unchanged"], out["removed"] = rep.Added, rep.Updated, rep.Unchanged, rep.Removed
		if len(rep.Failed) > 0 {
			out["failed"] = rep.Failed
		}
		return out, nil
	}
	abs, err := filepath.Abs(a.Path)
	if err != nil {
		return nil, fmt.Errorf("zenith: %w", err)
	}
	known := len(db.IDs(abs+"#")) > 0
	if _, err := db.AddFile(ctx, abs, zenith.FileAttrs(a.Metadata)); err != nil {
		return nil, fileError(a.Path, err)
	}
	if known {
		out["updated"] = 1
	} else {
		out["added"] = 1
	}
	return out, nil
}

// equalsSpec matches a field with a value, or with any of a list of them.
func equalsSpec(field string, v any) map[string]any {
	if list, ok := v.([]any); ok {
		return map[string]any{"op": "in", "field": field, "values": list}
	}
	return map[string]any{"op": "eq", "field": field, "value": v}
}

// filterSpec turns {field: value} into a ZENITH filter: a plain value means
// equals, a list any of, {"gte", "lte"} a range, {"not": value or list} none of,
// {"exists": bool} has the field or not. All fields must match.
func filterSpec(filters map[string]any) (zenith.Filter, bool, error) {
	var zero zenith.Filter
	if len(filters) == 0 {
		return zero, false, nil
	}
	fields := make([]string, 0, len(filters))
	for f := range filters {
		fields = append(fields, f)
	}
	slices.Sort(fields)
	all := make([]any, 0, len(fields))
	for _, field := range fields {
		v, ok := filters[field].(map[string]any)
		if !ok {
			all = append(all, equalsSpec(field, filters[field]))
			continue
		}
		rng := map[string]any{"op": "range", "field": field}
		for k, x := range v {
			switch k {
			case "gte":
				rng["min"] = x
			case "lte":
				rng["max"] = x
			case "not":
				all = append(all, map[string]any{"op": "not", "args": []any{equalsSpec(field, x)}})
			case "exists":
				want, ok := x.(bool)
				if !ok {
					return zero, false, badArg("filter on %q: exists takes true or false", field)
				}
				leaf := map[string]any{"op": "exists", "field": field}
				if !want {
					leaf = map[string]any{"op": "not", "args": []any{leaf}}
				}
				all = append(all, leaf)
			default:
				return zero, false, badArg("filter on %q: unknown operator %q; use a value, a list, or {gte, lte, not, exists}", field, k)
			}
		}
		// An empty object stays a range, which the filter parser refuses.
		if len(rng) > 2 || len(v) == 0 {
			all = append(all, rng)
		}
	}
	spec, err := marshal(map[string]any{"op": "and", "args": all})
	if err != nil {
		return zero, false, err
	}
	f, err := zenith.FilterFromJSON([]byte(spec))
	if err != nil {
		return zero, false, err
	}
	return f, true, nil
}

func (a *collectionArgs) search(db *zenith.DB) (any, error) {
	if a.Mode != "" && a.Mode != "hybrid" {
		return nil, badArg("mode %q: only \"hybrid\"; for keyword search only, configure the embedder as \"keyword\"", a.Mode)
	}
	if a.TopK < 0 || a.ContextBudget < 0 {
		return nil, badArg("top_k and context_budget must not be negative")
	}
	var opts []zenith.SearchOption
	f, ok, err := filterSpec(a.Filters)
	if err != nil {
		return nil, err
	}
	if ok {
		opts = append(opts, zenith.WithFilter(f))
	}
	ro := zenith.RetrieveOptions{MaxTokens: a.ContextBudget, MaxPassages: a.TopK,
		MinRelevance: a.MinRelevance, MaxPerSource: a.MaxPerSource}
	if a.TopK > 10 {
		ro.Candidates = 3 * a.TopK
	}
	// Citations carry no text, and cutting it out of the context by its "[n] "
	// marks is unsafe: a document may hold such a mark itself. So keep each
	// piece as the assembler measures it; the last one numbered n is the one
	// it put in.
	pieces := map[int]string{}
	ro.CountTokens = func(s string) int {
		if mark, body, ok := strings.Cut(s, " "); ok {
			if n, err := strconv.Atoi(strings.Trim(mark, "[]")); err == nil && mark == fmt.Sprintf("[%d]", n) {
				pieces[n] = body
			}
		}
		return retrieval.ApproxTokens(s)
	}
	pc, err := db.Retrieve(context.Background(), a.Query, ro, opts...)
	if err != nil {
		return nil, err
	}
	sources := make([]map[string]any, len(pc.Citations))
	for i, c := range pc.Citations {
		sources[i] = sourceOf(c)
		sources[i]["text"] = pieces[c.N]
	}
	return map[string]any{"context": pc.Text, "sources": sources, "tokens": pc.Tokens, "truncated": pc.Truncated}, nil
}

func (a *collectionArgs) read(db *zenith.DB) (any, error) {
	span, found, err := db.ReadRange(a.ID, zenith.ReadOptions{StartLine: a.StartLine, EndLine: a.EndLine, Page: a.Page, MaxTokens: a.MaxTokens})
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%w: %q", errNotFound, a.ID)
	}
	return map[string]any{"text": span.Text, "start_line": span.StartLine, "end_line": span.EndLine, "page": span.Page, "truncated": span.Truncated}, nil
}

// remove takes a document id, or the path of a file or folder, which need not
// exist any more.
func (a *collectionArgs) remove(db *zenith.DB) (any, error) {
	ctx := context.Background()
	if (a.Path == "") == (a.ID == "") {
		return nil, badArg("give either path or id")
	}
	if a.ID != "" {
		// The id of a file is its path, and Delete would leave its passages.
		n, err := db.RemoveFile(ctx, a.ID)
		return n > 0, err
	}
	abs, err := filepath.Abs(a.Path)
	if err != nil {
		return nil, fmt.Errorf("zenith: %w", err)
	}
	files := map[string]bool{abs: true}
	for _, id := range db.IDs(strings.TrimSuffix(abs, string(filepath.Separator)) + string(filepath.Separator)) {
		if attrs, err := db.GetAttrs(id); err == nil {
			if source, _ := attrs["source"].(string); source != "" {
				files[source] = true
			}
		}
	}
	removed := 0
	for file := range files {
		n, err := db.RemoveFile(ctx, file)
		if err != nil {
			return nil, err
		}
		removed += n
	}
	return removed > 0, nil
}

// sourceOf describes one cited passage for the collection API.
func sourceOf(c zenith.Citation) map[string]any {
	s := map[string]any{"n": c.N, "id": c.ID, "file": nil, "start_line": nil, "end_line": nil, "page": nil, "relevance": c.Relevance}
	if c.Source != "" {
		s["id"] = c.Source
	}
	if file := zenith.FileOf(c.Attrs); file != "" {
		s["file"], s["id"] = file, file
	}
	md := map[string]any{}
	for k, v := range c.Attrs {
		switch {
		case k == "_line":
			s["start_line"] = v
		case k == "_line_end":
			s["end_line"] = v
		case k == "_page":
			s["page"] = v
		case strings.HasPrefix(k, "_"), s["file"] != nil && (k == "source" || k == "page"):
		default:
			md[k] = v
		}
	}
	// A page's lines are lines of the text extracted from it, which a reader of
	// the document cannot use.
	if s["page"] != nil {
		s["start_line"], s["end_line"] = nil, nil
	}
	s["metadata"] = md
	return s
}
