package main

// Tool surface exposed to MCP clients: small, well-documented tools
// backed directly by internal/serve/collections.Manager (no HTTP hop — this
// binary embeds the collection engine in-process, matching ZENITH's
// "zero-infra" pitch: there is no separate `zenith serve` to run first).

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// toolOptions is what the server was started with.
type toolOptions struct {
	// AllowDirs are the folders index_folder may read. With none the tool is
	// not offered.
	AllowDirs []string
	// AllowRemote offers index_address.
	AllowRemote bool
}

// filterHelp is what a model reads to write a filter, so it names every operator.
const filterHelp = "Optional filter on document attrs. Operators: {\"op\":\"eq\",\"field\":\"tenant\",\"value\":\"acme\"}; in with \"values\":[...]; range with \"min\" and/or \"max\" (numbers); prefix and contains with a string \"value\"; exists with only \"field\"; and, or, not with \"args\":[filters]."

func buildTools(mgr *collections.Manager) ([]toolDef, map[string]toolHandler) {
	return buildToolsWith(mgr, toolOptions{})
}

func buildToolsWith(mgr *collections.Manager, o toolOptions) ([]toolDef, map[string]toolHandler) {
	tools := []toolDef{
		{
			Name:        "list_collections",
			Description: "List every ZENITH collection managed by this server, with each collection's document count and creation time. Takes no arguments.",
			InputSchema: map[string]any{
				"type":                 "object",
				"properties":           map[string]any{},
				"additionalProperties": false,
			},
		},
		{
			Name: "search_collection",
			Description: "Run a hybrid lexical+semantic search over one collection's documents and return the best matches with their scores. " +
				"Use this to retrieve relevant memory/context before answering a question.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":    map[string]any{"type": "string", "description": "Collection ID to search."},
					"query":         map[string]any{"type": "string", "description": "Natural-language search query."},
					"limit":         map[string]any{"type": "integer", "description": "Maximum number of hits to return (default 10)."},
					"min_relevance": map[string]any{"type": "number", "description": "0-1: hide hits less likely than this to truly answer the query (0.5 is a good bar). Each hit shows its relevance."},
					"offset":        map[string]any{"type": "integer", "description": "Skip this many of the best hits, to page through results."},
					"sort":          map[string]any{"type": "string", "description": "Order the hits by this attribute instead of by score."},
					"desc":          map[string]any{"type": "boolean", "description": "With sort: largest first."},
					"facets":        map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "Attributes whose values to count over the matching documents."},
					"filter": map[string]any{
						"type":        "object",
						"description": filterHelp,
					},
				},
				"required":             []string{"collection", "query"},
				"additionalProperties": false,
			},
		},
		{
			Name: "retrieve",
			Description: "Retrieve ready-to-use context for a question: the best passages from one collection, near-duplicates removed, " +
				"packed into a token budget, numbered [1], [2]... with a Sources list. Prefer this over search_collection when you " +
				"need the actual text to answer from; cite the numbers in your answer. Passages can come back for a question the " +
				"documents do not answer: each source has a relevance from 0 to 1, and low values mean the answer is probably not there.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection":     map[string]any{"type": "string", "description": "Collection ID to retrieve from."},
					"query":          map[string]any{"type": "string", "description": "Natural-language question or search query."},
					"max_tokens":     map[string]any{"type": "integer", "description": "Upper bound on the returned context size (default 2000)."},
					"diversity":      map[string]any{"type": "number", "description": "0-1: 1 = pure relevance order, lower = fewer repeated passages (default 0.5)."},
					"min_relevance":  map[string]any{"type": "number", "description": "Leave out passages less likely than this to answer the question. Omit for the default: keep passages scoring at least 0.3 of the best one, and nothing when the best is below 0.05. A value replaces that with an absolute bar; -1 keeps every candidate."},
					"max_per_source": map[string]any{"type": "integer", "description": "Most passages to take from any one document (default 1; -1 is no limit)."},
					"filter": map[string]any{
						"type":        "object",
						"description": filterHelp,
					},
				},
				"required":             []string{"collection", "query"},
				"additionalProperties": false,
			},
		},
		{
			Name: "upsert_document",
			Description: "Add or overwrite a document in a collection, identified by an ID you choose. Creates the collection " +
				"automatically on first use — no separate setup step is required.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection ID (created automatically if it doesn't exist)."},
					"id":         map[string]any{"type": "string", "description": "Document ID; upserting an existing ID replaces its text."},
					"text":       map[string]any{"type": "string", "description": "Document text to index."},
					"attrs": map[string]any{
						"type":        "object",
						"description": "Optional flat metadata (string, number, or bool values only) usable later as a search filter.",
					},
				},
				"required":             []string{"collection", "id", "text"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "delete_document",
			Description: "Delete one document from a collection by its ID. Reports an error if the document does not exist.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection ID."},
					"id":         map[string]any{"type": "string", "description": "Document ID."},
				},
				"required":             []string{"collection", "id"},
				"additionalProperties": false,
			},
		},
		{
			Name:        "get_document",
			Description: "Fetch a document's full text from a collection by its ID.",
			InputSchema: map[string]any{
				"type": "object",
				"properties": map[string]any{
					"collection": map[string]any{"type": "string", "description": "Collection ID."},
					"id":         map[string]any{"type": "string", "description": "Document ID."},
				},
				"required":             []string{"collection", "id"},
				"additionalProperties": false,
			},
		},
	}

	handlers := map[string]toolHandler{
		"list_collections":  handleListCollections(mgr),
		"search_collection": handleSearchCollection(mgr),
		"retrieve":          handleRetrieve(mgr),
		"upsert_document":   handleUpsertDocument(mgr),
		"delete_document":   handleDeleteDocument(mgr),
		"get_document":      handleGetDocument(mgr),
	}
	tools = append(tools, readDocumentTool, listDocumentsTool)
	handlers["read_document"] = handleReadDocument(mgr)
	handlers["list_documents"] = handleListDocuments(mgr)
	if o.AllowRemote {
		tools = append(tools, indexAddressTool)
		handlers["index_address"] = handleIndexAddress(mgr)
	}
	if len(o.AllowDirs) > 0 {
		tools = append(tools, indexFolderTool)
		handlers["index_folder"] = handleIndexFolder(mgr, o.AllowDirs)
	}
	return tools, handlers
}

func handleListCollections(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, _ json.RawMessage) (string, bool) {
		list := mgr.List()
		if len(list) == 0 {
			return "No collections exist yet. upsert_document creates one automatically on first use.", false
		}
		sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
		var b strings.Builder
		fmt.Fprintf(&b, "%d collection(s):\n", len(list))
		for _, c := range list {
			fmt.Fprintf(&b, "- %s: %d document(s), embedder=%s, created=%s\n",
				c.ID, documentCount(ctx, mgr, c), c.Embedder, c.CreatedAt.Format("2006-01-02T15:04:05Z07:00"))
		}
		return b.String(), false
	}
}

// documentCount counts a file added in passages once. The collection's own
// DocCount counts every passage, which is what its quota is measured in; it is
// reported if the collection cannot be opened.
func documentCount(ctx context.Context, mgr *collections.Manager, c collections.Info) int {
	n := c.DocCount
	_ = mgr.With(ctx, c.ID, func(db *zenith.DB) error {
		files := map[string]bool{}
		plain := 0
		for _, id := range db.IDs("") {
			if ref, ok := chunkid.Parse(id); ok {
				attrs, err := db.GetAttrs(id)
				if err != nil {
					return err
				}
				if zenith.FileOf(attrs) != "" {
					files[ref.Doc] = true
					continue
				}
			}
			plain++
		}
		n = plain + len(files)
		return nil
	})
	return n
}

func handleSearchCollection(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string          `json:"collection"`
			Query      string          `json:"query"`
			Limit      int             `json:"limit"`
			MinRel     float64         `json:"min_relevance"`
			Filter     json.RawMessage `json:"filter"`
			Offset     int             `json:"offset"`
			Sort       string          `json:"sort"`
			Desc       bool            `json:"desc"`
			Facets     []string        `json:"facets"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" || strings.TrimSpace(req.Query) == "" {
			return "both \"collection\" and \"query\" are required", true
		}
		limit := req.Limit
		if limit <= 0 {
			limit = 10
		}
		offset := max(req.Offset, 0)
		opts := []zenith.SearchOption{zenith.Limit(addCapped(offset, limit))}
		if req.Sort != "" {
			opts = append(opts, zenith.SortBy(req.Sort, req.Desc))
		}
		if req.MinRel > 0 {
			opts = append(opts, zenith.MinRelevance(req.MinRel))
		}
		if len(req.Filter) > 0 && string(req.Filter) != "null" {
			f, err := zenith.FilterFromJSON(req.Filter)
			if err != nil {
				return "invalid filter: " + err.Error(), true
			}
			opts = append(opts, zenith.WithFilter(f))
		}
		var results []zenith.Result
		var facets zenith.Facets
		var err error
		if len(req.Facets) > 0 {
			results, facets, err = mgr.SearchWithFacets(ctx, req.Collection, req.Query, req.Facets, 0, opts...)
		} else {
			results, err = mgr.Search(ctx, req.Collection, req.Query, opts...)
		}
		if err != nil {
			return describeErr(err), true
		}
		note := keywordNote(ctx, mgr, req.Collection)
		results = results[min(offset, len(results)):]
		// Facets count every match, so they are shown for a page past the end too.
		counted := false
		for _, field := range req.Facets {
			counted = counted || len(facets[field]) > 0
		}
		if len(results) == 0 && !counted {
			return "No matches." + note, false
		}
		var b strings.Builder
		fmt.Fprintf(&b, "%d result(s):\n", len(results))
		for i, r := range results {
			fmt.Fprintf(&b, "%d. %s (relevance=%.2f, score=%.4f)", offset+i+1, r.ID, r.Relevance, r.Score)
			if at := zenith.Location(r.Attrs); at != "" {
				fmt.Fprintf(&b, " %s", at)
			}
			b.WriteByte('\n')
		}
		for _, field := range req.Facets {
			counts := make([]string, len(facets[field]))
			for i, c := range facets[field] {
				counts[i] = fmt.Sprintf("%v (%d)", c.Value, c.Count)
			}
			fmt.Fprintf(&b, "%s: %s\n", field, strings.Join(counts, ", "))
		}
		return b.String() + note, false
	}
}

// addCapped is offset+limit for two non-negative numbers, without wrapping.
func addCapped(offset, limit int) int {
	if sum := offset + limit; sum >= 0 {
		return sum
	}
	return math.MaxInt
}

// keywordNote tells the model reading a result that it was not searched by
// meaning, so a miss on a paraphrase is not taken as absence.
func keywordNote(ctx context.Context, mgr *collections.Manager, id string) string {
	if semantic, err := mgr.Semantic(ctx, id); err != nil || semantic {
		return ""
	}
	return "\n(keyword search only: no embedding model, so try the words the documents would use)\n"
}

func handleUpsertDocument(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string         `json:"collection"`
			ID         string         `json:"id"`
			Text       string         `json:"text"`
			Attrs      map[string]any `json:"attrs"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" || req.ID == "" || strings.TrimSpace(req.Text) == "" {
			return "\"collection\", \"id\", and non-empty \"text\" are required", true
		}
		docs := map[string]string{req.ID: req.Text}
		var attrs map[string]zenith.Attrs
		if len(req.Attrs) > 0 {
			attrs = map[string]zenith.Attrs{req.ID: zenith.Attrs(req.Attrs)}
		}

		created := false
		res, err := mgr.Upsert(ctx, req.Collection, docs, attrs)
		if errors.Is(err, collections.ErrNotFound) {
			// Zero-infra: auto-provision the collection on first write
			// instead of requiring a separate create step.
			_, _, cerr := mgr.Create(req.Collection, collections.CreateOptions{})
			if cerr != nil && !errors.Is(cerr, collections.ErrExists) {
				return "failed to auto-create collection " + req.Collection + ": " + cerr.Error(), true
			}
			created = cerr == nil
			res, err = mgr.Upsert(ctx, req.Collection, docs, attrs)
		}
		if err != nil {
			if created {
				dropIfEmpty(mgr, req.Collection)
			}
			return describeErr(err), true
		}
		said := fmt.Sprintf("upserted document %q into %q (collection now has %d document(s))", req.ID, req.Collection, res.DocCount)
		var passages int
		_ = mgr.With(ctx, req.Collection, func(db *zenith.DB) error {
			passages = db.Passages(req.ID)
			return nil
		})
		if passages > 1 {
			said += fmt.Sprintf("; it is long, so it is stored as %d passages and read back whole", passages)
		}
		return said, false
	}
}

func handleGetDocument(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string `json:"collection"`
			ID         string `json:"id"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" || req.ID == "" {
			return "both \"collection\" and \"id\" are required", true
		}
		text, err := mgr.GetDoc(ctx, req.Collection, req.ID)
		if err != nil {
			return describeErr(err), true
		}
		return text, false
	}
}

func handleDeleteDocument(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string `json:"collection"`
			ID         string `json:"id"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" || req.ID == "" {
			return "both \"collection\" and \"id\" are required", true
		}
		if err := mgr.DeleteDoc(ctx, req.Collection, req.ID); err != nil {
			return describeErr(err), true
		}
		return fmt.Sprintf("deleted document %q from %q", req.ID, req.Collection), false
	}
}

// dropIfEmpty removes a collection made for a write that then failed.
func dropIfEmpty(mgr *collections.Manager, id string) {
	if info, err := mgr.Stat(id); err == nil && info.DocCount == 0 {
		_ = mgr.Delete(id)
	}
}

// describeErr turns a collections/zenith package error into a short,
// model-readable message without leaking internal error wrapping.
func describeErr(err error) string {
	switch {
	case errors.Is(err, collections.ErrNotFound):
		return "collection not found"
	case errors.Is(err, zenith.ErrCorrupt):
		return "the collection's index is damaged: restore it from a backup, or run `zenith recover <collections-dir>/<id>/index.db`"
	case errors.Is(err, collections.ErrDocNotFound):
		return "document not found"
	case errors.Is(err, collections.ErrQuota):
		return "collection document quota exceeded"
	case errors.Is(err, collections.ErrInvalidID):
		return "invalid collection id"
	case errors.Is(err, zenith.ErrInvalidID), errors.Is(err, zenith.ErrIDTooLong):
		return "invalid document id"
	case errors.Is(err, zenith.ErrEmptyDocument):
		return "document text is empty"
	case errors.Is(err, zenith.ErrInvalidAttrs):
		return "invalid attrs: keys must be non-empty and values string, bool, or number"
	case errors.Is(err, zenith.ErrInvalidOption), errors.Is(err, zenith.ErrInvalidFilter):
		return "invalid option: " + strings.TrimPrefix(err.Error(), "zenith: ")
	default:
		return "error: " + err.Error()
	}
}

func handleRetrieve(mgr *collections.Manager) toolHandler {
	return func(ctx context.Context, args json.RawMessage) (string, bool) {
		var req struct {
			Collection string          `json:"collection"`
			Query      string          `json:"query"`
			MaxTokens  int             `json:"max_tokens"`
			Diversity  float64         `json:"diversity"`
			MinRel     float64         `json:"min_relevance"`
			PerSource  int             `json:"max_per_source"`
			Filter     json.RawMessage `json:"filter"`
		}
		if err := decodeArgs(args, &req); err != nil {
			return "invalid arguments: " + err.Error(), true
		}
		if req.Collection == "" || strings.TrimSpace(req.Query) == "" {
			return "both \"collection\" and \"query\" are required", true
		}
		var opts []zenith.SearchOption
		if len(req.Filter) > 0 && string(req.Filter) != "null" {
			f, err := zenith.FilterFromJSON(req.Filter)
			if err != nil {
				return "invalid filter: " + err.Error(), true
			}
			opts = append(opts, zenith.WithFilter(f))
		}
		pc, err := mgr.Retrieve(ctx, req.Collection, req.Query, zenith.RetrieveOptions{MaxTokens: req.MaxTokens, Diversity: req.Diversity, MinRelevance: req.MinRel, MaxPerSource: req.PerSource}, opts...)
		if err != nil {
			return describeErr(err), true
		}
		note := keywordNote(ctx, mgr, req.Collection)
		if len(pc.Citations) == 0 {
			return "No matching passages." + note, false
		}
		var b strings.Builder
		b.WriteString(pc.Text)
		b.WriteString("\n\nSources:\n")
		for _, c := range pc.Citations {
			src := zenith.Location(c.Attrs)
			if src == "" {
				src = c.Source
			}
			if src == "" {
				src = c.ID
			}
			fmt.Fprintf(&b, "[%d] %s (relevance %.2f)\n", c.N, src, c.Relevance)
		}
		if pc.Truncated {
			b.WriteString("(more matches were left out to fit max_tokens)\n")
		}
		return b.String() + note, false
	}
}

// decodeArgs reads a tool's arguments, refusing ones it does not take, so that
// a misspelt option is corrected rather than silently ignored.
func decodeArgs(args json.RawMessage, into any) error {
	if len(bytes.TrimSpace(args)) == 0 {
		return nil // the required-argument checks say what is missing
	}
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	return dec.Decode(into)
}
