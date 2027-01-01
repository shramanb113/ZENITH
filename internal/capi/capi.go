// Package capi is the language-neutral face of the library: every call takes
// and returns strings and integers, so a thin C export (cmd/libzenith) can
// carry it into Python, Node, Java, Rust, .NET and anything else with a C FFI.
//
// Structured input and output travel as JSON, which keeps the C surface a
// dozen functions that never need to change when the library grows options.
package capi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

var (
	mu     sync.RWMutex
	dbs    = map[int64]*zenith.DB{}
	nextID int64
)

func lookup(h int64) (*zenith.DB, error) {
	mu.RLock()
	defer mu.RUnlock()
	db, ok := dbs[h]
	if !ok {
		return nil, fmt.Errorf("zenith: %w %d", errClosed, h)
	}
	return db, nil
}

type openOpts struct {
	BM25Only        bool   `json:"bm25_only"`
	RequireSemantic bool   `json:"require_semantic"`
	Limit           int    `json:"limit"`
	Model           string `json:"model"`
	// Ollama or APIEmbedder selects a remote model (see remote.go).
	Ollama      *remoteOpts `json:"ollama"`
	APIEmbedder *apiOpts    `json:"api_embedder"`
}

// Open opens (or creates) the index at path (":memory:" for a temporary one)
// and returns a handle. optsJSON may be empty.
func Open(path, optsJSON string) (int64, error) {
	if strings.TrimSpace(path) == "" {
		return 0, badArg("path must not be empty (use \":memory:\" for an in-memory index)")
	}
	var o openOpts
	if err := decode(optsJSON, &o); err != nil {
		return 0, err
	}
	if o.Limit < 0 {
		return 0, badArg("limit must not be negative")
	}
	var opts []zenith.Option
	if o.BM25Only {
		opts = append(opts, zenith.WithBM25Only())
	}
	if o.RequireSemantic {
		opts = append(opts, zenith.WithRequireSemantic())
	}
	if o.Limit > 0 {
		opts = append(opts, zenith.WithLimit(o.Limit))
	}
	if o.Model != "" {
		opts = append(opts, zenith.WithModel(o.Model))
	}
	remote, err := remoteOptions(o.Ollama, o.APIEmbedder)
	if err != nil {
		return 0, err
	}
	opts = append(opts, zenith.WithEmbeddingCache(vectorCache()))
	db, err := zenith.Open(path, append(opts, remote...)...)
	if err != nil {
		return 0, err
	}
	mu.Lock()
	defer mu.Unlock()
	nextID++
	dbs[nextID] = db
	return nextID, nil
}

// Close releases the handle. Closing an unknown or already closed handle is an
// error.
func Close(h int64) error {
	mu.Lock()
	db, ok := dbs[h]
	delete(dbs, h)
	mu.Unlock()
	if !ok {
		return fmt.Errorf("zenith: %w %d", errClosed, h)
	}
	defer vectorCache().Release()
	return db.Close()
}

// Add stores a document. attrsJSON is a flat JSON object or empty.
func Add(h int64, id, text, attrsJSON string) error {
	db, err := lookup(h)
	if err != nil {
		return err
	}
	var attrs zenith.Attrs
	if err := decode(attrsJSON, &attrs); err != nil {
		return err
	}
	return db.AddWithAttrs(context.Background(), id, text, attrs)
}

// BatchDoc is one document of an AddMany call.
type BatchDoc struct {
	ID    string          `json:"id"`
	Text  string          `json:"text"`
	Attrs json.RawMessage `json:"attrs"`
}

// AddMany stores every document in one atomic step: all of them are stored or,
// if any is invalid, none. It is the fast way to load many documents, since the
// log is written and flushed once for the whole batch.
func AddMany(h int64, docs []BatchDoc) (int, error) {
	return addMany(context.Background(), h, docs)
}

func addMany(ctx context.Context, h int64, docs []BatchDoc) (int, error) {
	db, err := lookup(h)
	if err != nil {
		return 0, err
	}
	texts := make(map[string]string, len(docs))
	attrs := make(map[string]zenith.Attrs, len(docs))
	for _, d := range docs {
		texts[d.ID] = d.Text
		if len(d.Attrs) > 0 && string(d.Attrs) != "null" {
			var a zenith.Attrs
			if err := decode(string(d.Attrs), &a); err != nil {
				return 0, err
			}
			attrs[d.ID] = a
		}
	}
	if err := db.AddTransactionWithAttrs(ctx, texts, attrs); err != nil {
		return 0, err
	}
	return len(texts), nil
}

// Delete removes a document, or what AddFile stored under id; an unknown id is
// not an error.
func Delete(h int64, id string) error {
	db, err := lookup(h)
	if err != nil {
		return err
	}
	// DB.Delete knows nothing of a file's passages, which would stay searchable.
	_, err = db.RemoveFile(context.Background(), id)
	return err
}

// Get returns {"id","text","attrs"} for a document, or an error if absent.
func Get(h int64, id string) (string, error) {
	db, err := lookup(h)
	if err != nil {
		return "", err
	}
	text, found, err := db.Get(id)
	if err != nil {
		return "", err
	}
	if !found {
		return "", fmt.Errorf("zenith: document %q: %w", id, errNotFound)
	}
	attrs, _ := db.GetAttrs(id)
	return marshal(map[string]any{"id": id, "text": text, "attrs": attrs})
}

// Count returns the number of documents.
func Count(h int64) (int, error) {
	db, err := lookup(h)
	if err != nil {
		return 0, err
	}
	return db.Count(), nil
}

// Semantic reports whether meaning-based search is active.
func Semantic(h int64) (bool, error) {
	db, err := lookup(h)
	if err != nil {
		return false, err
	}
	return db.Semantic(), nil
}

type searchOpts struct {
	Limit  int             `json:"limit"`
	Filter json.RawMessage `json:"filter"`
	Sort   string          `json:"sort"`
	Desc   bool            `json:"desc"`
	// MinRelevance hides results less relevant than this (0 keeps all).
	MinRelevance float64 `json:"min_relevance"`
}

func (s searchOpts) options() ([]zenith.SearchOption, error) {
	var opts []zenith.SearchOption
	if s.Limit > 0 {
		opts = append(opts, zenith.Limit(s.Limit))
	}
	if s.MinRelevance != 0 {
		opts = append(opts, zenith.MinRelevance(s.MinRelevance))
	}
	if s.Sort != "" {
		opts = append(opts, zenith.SortBy(s.Sort, s.Desc))
	}
	if len(s.Filter) > 0 && string(s.Filter) != "null" {
		f, err := zenith.FilterFromJSON(s.Filter)
		if err != nil {
			return nil, err
		}
		opts = append(opts, zenith.WithFilter(f))
	}
	return opts, nil
}

// Search returns a JSON array of {"id","score","text","attrs"}, best first.
func Search(h int64, query, optsJSON string) (string, error) {
	db, err := lookup(h)
	if err != nil {
		return "", err
	}
	var so searchOpts
	if err := decode(optsJSON, &so); err != nil {
		return "", err
	}
	opts, err := so.options()
	if err != nil {
		return "", err
	}
	res, err := db.Search(context.Background(), query, opts...)
	if err != nil {
		return "", err
	}
	out := make([]map[string]any, len(res))
	for i, r := range res {
		text, _, _ := db.Get(r.ID)
		out[i] = map[string]any{"id": r.ID, "score": r.Score, "relevance": r.Relevance, "text": text, "attrs": r.Attrs}
	}
	return marshal(out)
}

// Retrieve returns {"context","citations","tokens","truncated"}: prompt-ready,
// numbered, de-duplicated passages within a token budget.
func Retrieve(h int64, query, optsJSON string) (string, error) {
	db, err := lookup(h)
	if err != nil {
		return "", err
	}
	var ro struct {
		searchOpts
		MaxTokens int     `json:"max_tokens"`
		Diversity float64 `json:"diversity"`
		PerSource int     `json:"max_per_source"`
	}
	if err := decode(optsJSON, &ro); err != nil {
		return "", err
	}
	// Retrieve takes its own relevance bar (0 = default, negative = keep all),
	// so it is not also passed down as a search option.
	minRel := ro.MinRelevance
	if minRel > 1 {
		return "", badArg("min_relevance must be at most 1 (a negative value keeps every passage)")
	}
	ro.MinRelevance = 0
	opts, err := ro.options()
	if err != nil {
		return "", err
	}
	pc, err := db.Retrieve(context.Background(), query,
		zenith.RetrieveOptions{MaxTokens: ro.MaxTokens, Diversity: ro.Diversity, MinRelevance: minRel, MaxPerSource: ro.PerSource}, opts...)
	if err != nil {
		return "", err
	}
	cites := make([]map[string]any, len(pc.Citations))
	for i, c := range pc.Citations {
		cites[i] = map[string]any{"n": c.N, "id": c.ID, "source": c.Source, "attrs": c.Attrs, "relevance": c.Relevance}
	}
	return marshal(map[string]any{"context": pc.Text, "citations": cites, "tokens": pc.Tokens, "truncated": pc.Truncated})
}

func decode(s string, into any) error {
	if s == "" {
		return nil
	}
	dec := json.NewDecoder(strings.NewReader(s))
	dec.DisallowUnknownFields()
	if err := dec.Decode(into); err != nil {
		return fmt.Errorf("zenith: %w: JSON: %v", errBadArg, err)
	}
	return nil
}

func marshal(v any) (string, error) {
	b, err := json.Marshal(v)
	if err != nil {
		return "", err
	}
	return string(b), nil
}

// AddFile reads a PDF or text file, cuts it into passages and stores them all
// at once. id names the file in the index (default: its absolute path). It
// returns how many passages were stored.
func AddFile(h int64, path, id, attrsJSON string) (int, error) {
	return addFile(context.Background(), h, path, id, attrsJSON)
}

func addFile(ctx context.Context, h int64, path, id, attrsJSON string) (int, error) {
	db, err := lookup(h)
	if err != nil {
		return 0, err
	}
	if strings.TrimSpace(path) == "" {
		return 0, badArg("path is required")
	}
	var attrs zenith.Attrs
	if err := decode(attrsJSON, &attrs); err != nil {
		return 0, err
	}
	opts := []zenith.FileOption{zenith.FileAttrs(attrs)}
	if id != "" {
		opts = append(opts, zenith.FileID(id))
	}
	if info, err := os.Stat(path); err == nil && info.IsDir() {
		return 0, badArg("%s is a folder; add_file reads one file (to index a folder, use the collection call index with a path)", path)
	}
	n, err := db.AddFile(ctx, path, opts...)
	return n, fileError(path, err)
}

// fileError gives AddFile's errors the codes the bindings switch on.
func fileError(path string, err error) error {
	switch {
	case errors.Is(err, os.ErrNotExist):
		return fmt.Errorf("%w: file %s", errNotFound, path)
	case errors.Is(err, crawler.ErrNotIndexable), errors.Is(err, crawler.ErrUnsupported):
		return fmt.Errorf("%w: %v", errBadArg, err)
	}
	return err
}
