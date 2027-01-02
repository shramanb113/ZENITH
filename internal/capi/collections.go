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
	"strings"
	"sync"

	"github.com/shramanb113/ZENITH/internal/serve/filterform"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

type collectionArgs struct {
	Collection string `json:"collection"`
	Dir        string `json:"dir"`      // default ~/.zenith/sdk
	Embedder   string `json:"embedder"` // "" (bundled model), "ollama" or "keyword"
	// APIEmbedder selects an OpenAI-compatible API instead; not with Embedder.
	APIEmbedder *apiOpts `json:"api_embedder"`
	// RequireSemantic fails instead of searching by keywords only.
	RequireSemantic bool `json:"require_semantic"`

	// index, remove
	Path      string               `json:"path"` // a file, a folder, or an address for AddURL
	Ref       string               `json:"ref"`  // index: git branch or tag of an address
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

// openCollection is one collection's state. Each has its own locks, so that a
// long index call does not hold up work on another collection.
type openCollection struct {
	life  sync.RWMutex // held for reading while db is in use, for writing to open or close it
	write sync.Mutex   // one index or remove at a time
	db    *zenith.DB
	model string // what the collection was opened with (collectionArgs.model)
	dead  bool   // dropped from collections; look the path up again
}

var (
	collectionsMu   sync.Mutex                     // guards the map only
	openCollections = map[string]*openCollection{} // by file path

	collectionName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

func callCollection(ctx context.Context, method, optsJSON string) (any, error) {
	if method == "collection_close" {
		return true, closeCollections()
	}
	var a collectionArgs
	if err := decode(optsJSON, &a); err != nil {
		return nil, err
	}
	switch method {
	case "collection_index", "collection_search", "collection_read", "collection_remove", "collection_status":
	default:
		return nil, badArg("unknown method %q", method)
	}
	// Checked before opening, so that a call that cannot work creates nothing.
	if method == "collection_index" {
		if (a.Path == "") == (a.Documents == nil) {
			return nil, badArg("give either path or documents")
		}
		isURL := a.Path != "" && zenith.IsURL(a.Path)
		if a.Ref != "" && !isURL {
			return nil, badArg("ref applies to a git address")
		}
		if a.Path != "" && !isURL {
			if _, err := os.Stat(a.Path); errors.Is(err, os.ErrNotExist) {
				return nil, fmt.Errorf("%w: %s", errNotFound, a.Path)
			}
		}
	}
	c, path, created, err := a.acquire(method == "collection_index")
	if err != nil {
		return nil, err
	}
	out, err := a.run(ctx, method, c)
	c.life.RUnlock()
	if err != nil && created {
		dropEmpty(path, c)
	}
	return out, err
}

// run does the call on an acquired collection.
func (a *collectionArgs) run(ctx context.Context, method string, c *openCollection) (any, error) {
	switch method {
	case "collection_search":
		return a.search(c.db)
	case "collection_read":
		return a.read(c.db)
	case "collection_status":
		return a.status(c.db), nil
	}
	c.write.Lock()
	defer c.write.Unlock()
	if method == "collection_index" {
		return a.index(ctx, c.db)
	}
	return a.remove(c.db)
}

// dropEmpty removes a collection that a failed index call created and left empty.
func dropEmpty(path string, c *openCollection) {
	collectionsMu.Lock()
	defer collectionsMu.Unlock()
	c.life.Lock()
	defer c.life.Unlock()
	if c.dead || c.db == nil || c.db.Count() > 0 {
		return
	}
	c.dead = true
	delete(openCollections, path)
	if c.db.Close() != nil {
		return
	}
	files, _ := filepath.Glob(path + "*")
	for _, f := range files {
		// A name may hold dots, so "a.zdb-copy.zdb" shares the prefix of "a.zdb".
		if sidecar.MatchString(strings.TrimPrefix(f, path)) {
			_ = os.Remove(f)
		}
	}
}

// sidecar matches what follows an index's path in the names of its own files.
var sidecar = regexp.MustCompile(`^(\.(wal(\.old-\d+|\.damaged-\d+|\.repair)?|lock|ann(\.tmp)?|tmp|fst|seg-\d+(\.tmp)?|export-tmp\d+))?$`)

// model names the choice of model, to tell when an open collection has to be
// reopened. The API key is not part of it.
func (a *collectionArgs) model() string {
	b, _ := json.Marshal([]any{a.Embedder, a.APIEmbedder, a.RequireSemantic}) // strings and bools only
	return string(b)
}

// acquire returns the collection with life held for reading, opening it first if
// need be; only indexing creates one. created reports that this call did.
func (a *collectionArgs) acquire(create bool) (c *openCollection, path string, created bool, err error) {
	path, opts, err := a.settings()
	if err != nil {
		return nil, "", false, err
	}
	model := a.model()
	for {
		collectionsMu.Lock()
		c = openCollections[path]
		if c == nil {
			c = &openCollection{}
			openCollections[path] = c
		}
		collectionsMu.Unlock()

		c.life.RLock()
		if !c.dead && c.db != nil && c.model == model {
			return c, path, created, nil
		}
		c.life.RUnlock()

		made, err := a.openInto(c, path, model, opts, create)
		if err != nil {
			return nil, "", false, err
		}
		created = created || made
	}
}

// openInto opens c's database, reopening it when the model choice changed.
func (a *collectionArgs) openInto(c *openCollection, path, model string, opts []zenith.Option, create bool) (created bool, err error) {
	c.life.Lock()
	defer c.life.Unlock()
	if c.dead || (c.db != nil && c.model == model) {
		return false, nil
	}
	if c.db != nil {
		db := c.db
		c.db = nil
		if err := db.Close(); err != nil {
			return false, err
		}
	}
	if !indexExists(path) {
		if !create {
			return false, fmt.Errorf("%w: collection %q (index something into it first)", errNotFound, a.Collection)
		}
		if other := sameNameOtherCase(path); other != "" {
			return false, badArg("collection %q: %q already exists, and names may not differ only in case", a.Collection, other)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return false, fmt.Errorf("zenith: %w", err)
		}
		created = true
	}
	db, err := zenith.Open(path, append(opts, zenith.WithEmbeddingCache(vectorCache()))...)
	if err != nil {
		return false, err
	}
	c.db, c.model = db, model
	return created, nil
}

// sameNameOtherCase returns the name of a collection beside path whose name
// differs only in case: on Windows and macOS both would be the same file.
func sameNameOtherCase(path string) string {
	entries, _ := os.ReadDir(filepath.Dir(path))
	base := filepath.Base(path)
	for _, e := range entries {
		for _, suffix := range []string{"", ".wal"} {
			n := e.Name()
			if n != base+suffix && strings.EqualFold(n, base+suffix) {
				return strings.TrimSuffix(strings.TrimSuffix(n, ".wal"), ".zdb")
			}
		}
	}
	return ""
}

// settings checks the arguments that choose a collection, and returns its file
// and how to open it.
func (a *collectionArgs) settings() (string, []zenith.Option, error) {
	if !collectionName.MatchString(a.Collection) {
		return "", nil, badArg("collection %q: use letters, digits, dot, dash and underscore, at most 64", a.Collection)
	}
	var opts []zenith.Option
	if a.Embedder != "" && a.APIEmbedder != nil {
		return "", nil, badArg("give either embedder or api_embedder, not both")
	}
	switch a.Embedder {
	case "":
		var err error
		if opts, err = remoteOptions(nil, a.APIEmbedder); err != nil {
			return "", nil, err
		}
	case "ollama":
		opts = append(opts, zenith.WithOllama("", "nomic-embed-text"))
	case "keyword":
		opts = append(opts, zenith.WithBM25Only())
	default:
		return "", nil, badArg("embedder %q: use \"ollama\", \"keyword\" or leave it out for the bundled model", a.Embedder)
	}
	if a.RequireSemantic {
		opts = append(opts, zenith.WithRequireSemantic())
	}
	dir := a.Dir
	if dir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", nil, fmt.Errorf("zenith: %w", err)
		}
		dir = filepath.Join(home, ".zenith", "sdk")
	}
	path, err := filepath.Abs(filepath.Join(dir, a.Collection+".zdb"))
	if err != nil {
		return "", nil, fmt.Errorf("zenith: %w", err)
	}
	return path, opts, nil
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
	// A dashboard left running would open the collections again.
	stopUIs()
	defer vectorCache().Release()
	collectionsMu.Lock()
	defer collectionsMu.Unlock()
	var errs []error
	for path, c := range openCollections {
		c.life.Lock()
		if c.db != nil {
			errs = append(errs, c.db.Close())
			c.db = nil
		}
		c.dead = true
		c.life.Unlock()
		delete(openCollections, path)
	}
	return errors.Join(errs...)
}

func (a *collectionArgs) index(ctx context.Context, db *zenith.DB) (any, error) {
	out := map[string]any{"added": 0, "updated": 0, "unchanged": 0, "removed": 0, "failed": []string{}, "semantic": db.Semantic()}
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

	if zenith.IsURL(a.Path) {
		opts := []zenith.FileOption{zenith.FileAttrs(a.Metadata), zenith.FileRef(a.Ref)}
		if cache := a.sourcesDir(); cache != "" {
			opts = append(opts, zenith.FileCacheDir(cache))
		}
		rep, err := db.AddURL(ctx, a.Path, opts...)
		if err != nil {
			return nil, err
		}
		dirCounts(out, rep)
		out["path"] = rep.Dir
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
		dirCounts(out, rep)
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

// sourcesDir is where copies of addresses go for a folder of collections of the
// caller's own; "" leaves ~/.zenith/sources, also when Dir names the default.
func (a *collectionArgs) sourcesDir() string {
	if a.Dir == "" {
		return ""
	}
	dir, err := filepath.Abs(a.Dir)
	if err != nil {
		dir = a.Dir
	}
	if home, err := os.UserHomeDir(); err == nil {
		def := filepath.Join(home, ".zenith", "sdk")
		given, e1 := os.Stat(dir)
		standard, e2 := os.Stat(def)
		if dir == def || (e1 == nil && e2 == nil && os.SameFile(given, standard)) {
			return ""
		}
	}
	return filepath.Join(dir, "sources")
}

// dirCounts puts a folder's report into an index reply.
func dirCounts(out map[string]any, rep zenith.DirReport) {
	out["added"], out["updated"], out["unchanged"], out["removed"] = rep.Added, rep.Updated, rep.Unchanged, rep.Removed
	if len(rep.Failed) > 0 {
		out["failed"] = rep.Failed
	}
}

// filterSpec turns the simple filter form into a ZENITH filter; see
// filterform.Parse.
func filterSpec(filters map[string]any) (zenith.Filter, bool, error) {
	f, ok, err := filterform.Parse(filters)
	var shape filterform.Error
	if errors.As(err, &shape) {
		return f, ok, badArg("%s", string(shape))
	}
	return f, ok, err
}

func (a *collectionArgs) search(db *zenith.DB) (any, error) {
	if a.Mode != "" && a.Mode != "hybrid" {
		return nil, badArg("mode %q: only \"hybrid\"; for keyword search only, configure the embedder as \"keyword\"", a.Mode)
	}
	if a.MinRelevance > 1 {
		return nil, badArg("min_relevance must be at most 1")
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
	pc, err := db.Retrieve(context.Background(), a.Query, ro, opts...)
	if err != nil {
		return nil, err
	}
	sources := make([]map[string]any, len(pc.Citations))
	for i, c := range pc.Citations {
		sources[i] = sourceOf(c)
		sources[i]["text"] = c.Text
	}
	return map[string]any{"context": pc.Text, "sources": sources, "tokens": pc.Tokens, "truncated": pc.Truncated, "semantic": db.Semantic()}, nil
}

func (a *collectionArgs) read(db *zenith.DB) (any, error) {
	ro := zenith.ReadOptions{StartLine: a.StartLine, EndLine: a.EndLine, Page: a.Page, MaxTokens: a.MaxTokens}
	span, found, err := db.ReadRange(a.ID, ro)
	// A file indexed by a relative path is stored under its absolute one.
	if err == nil && !found && !filepath.IsAbs(a.ID) {
		if abs, aerr := filepath.Abs(a.ID); aerr == nil {
			span, found, err = db.ReadRange(abs, ro)
		}
	}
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
