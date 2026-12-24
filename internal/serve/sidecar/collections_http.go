package sidecar

import (
	"fmt"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/retrieval"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

const adminBodyCap = 64 << 10

// registerCollections attaches the persistent-collection routes to mux.
// Called from Register only when Config.Collections is set.
func (s *Server) registerCollections(mux *http.ServeMux) {
	route(mux, "POST /v1/collections", s.adminGuard(s.createCollection))
	route(mux, "GET /v1/collections", s.adminGuard(s.listCollections))
	route(mux, "DELETE /v1/collections/{id}", s.adminGuard(s.deleteCollection))
	route(mux, "POST /v1/collections/{id}/rotate-key", s.adminGuard(s.rotateKey))

	route(mux, "PUT /v1/collections/{id}/docs", s.colGuard(s.putCollectionDocs))
	route(mux, "POST /v1/collections/{id}/ingest", s.colGuard(s.ingestCollection))
	route(mux, "GET /v1/collections/{id}/docs/{doc...}", s.colGuard(s.getCollectionDoc))
	route(mux, "DELETE /v1/collections/{id}/docs/{doc...}", s.colGuard(s.deleteCollectionDoc))
	route(mux, "POST /v1/collections/{id}/search", s.colGuard(s.searchCollection))
	route(mux, "POST /v1/collections/{id}/retrieve", s.colGuard(s.retrieveCollection))
	route(mux, "GET /v1/collections/{id}/suggest", s.colGuard(s.suggestCollection))
	route(mux, "GET /v1/collections/{id}/facets", s.colGuard(s.facetsCollection))
	route(mux, "GET /v1/collections/{id}/stats", s.colGuard(s.statCollection))
}

type colErrBody struct {
	Error string `json:"error"`
	Code  string `json:"code"`
}

func writeColErr(w http.ResponseWriter, code int, errCode, msg string) {
	writeJSON(w, code, colErrBody{Error: msg, Code: errCode})
}

// colErr maps an error from the collections package or pkg/zenith to the
// wire error shape. The catch-all branch logs err (never request text, since
// err never carries doc or query bodies) before reporting a generic 500.
func (s *Server) colErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, collections.ErrInvalidID):
		writeColErr(w, http.StatusBadRequest, "invalid_id", err.Error())
	case errors.Is(err, collections.ErrNotFound):
		writeColErr(w, http.StatusNotFound, "not_found", err.Error())
	case errors.Is(err, collections.ErrDocNotFound):
		writeColErr(w, http.StatusNotFound, "doc_not_found", err.Error())
	case errors.Is(err, collections.ErrExists):
		writeColErr(w, http.StatusConflict, "exists", err.Error())
	case errors.Is(err, zenith.ErrEmbedding):
		// Carries no key, text or response body (see embedding.Remote).
		s.cfg.Log.Error("collections: embedding model failed", "error", err)
		writeColErr(w, http.StatusBadGateway, "embedding_failed", err.Error())
	case errors.Is(err, zenith.ErrEmbedderMismatch):
		writeColErr(w, http.StatusConflict, "embedder_mismatch", err.Error())
	case errors.Is(err, zenith.ErrIncompatibleVersion):
		writeColErr(w, http.StatusConflict, "incompatible_format", err.Error())
	case errors.Is(err, collections.ErrQuota):
		writeColErr(w, http.StatusForbidden, "quota_exceeded", err.Error())
	case errors.Is(err, collections.ErrTooManyCollections):
		writeColErr(w, http.StatusForbidden, "collection_limit", err.Error())
	case errors.Is(err, collections.ErrShuttingDown), errors.Is(err, zenith.ErrLocked), errors.Is(err, zenith.ErrClosed):
		writeColErr(w, http.StatusServiceUnavailable, "unavailable", err.Error())
	case zenith.IsInvalidInput(err):
		writeColErr(w, http.StatusBadRequest, "invalid_request", err.Error())
	default:
		s.cfg.Log.Error("collections: request failed", "error", err)
		writeColErr(w, http.StatusInternalServerError, "internal", "internal error")
	}
}

// decodeCol reads a request body, ignoring fields it does not know: Chroma
// clients send some. The native routes use decodeStrict.
func decodeCol(w http.ResponseWriter, r *http.Request, v any) bool {
	return decodeBody(w, json.NewDecoder(r.Body), v)
}

func decodeStrict(w http.ResponseWriter, r *http.Request, v any) bool {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	return decodeBody(w, dec, v)
}

func decodeBody(w http.ResponseWriter, dec *json.Decoder, v any) bool {
	if err := dec.Decode(v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeColErr(w, http.StatusRequestEntityTooLarge, "body_too_large", "body too large")
		} else if name, ok := strings.CutPrefix(err.Error(), unknownField); ok {
			writeColErr(w, http.StatusBadRequest, "invalid_request", "unknown field "+name)
		} else {
			writeColErr(w, http.StatusBadRequest, "invalid_json", "invalid JSON body")
		}
		return false
	}
	return true
}

func (s *Server) adminKeyOK(r *http.Request) bool {
	return s.cfg.Key == "" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Zenith-Key")), []byte(s.cfg.Key)) == 1
}

// adminGuard protects the management routes (create/list/delete/rotate-key).
// Open when Config.Key is empty, matching the ephemeral routes' behavior.
func (s *Server) adminGuard(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !s.adminKeyOK(r) {
			writeColErr(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, adminBodyCap)
		h(w, r)
	})
}

// colGuard protects the data-plane routes. The admin key always works; a
// collection's own key works only for that collection. CheckKey returns
// false for a missing collection, so an unauthenticated or wrongly-keyed
// request to a nonexistent id gets the same 401 as a real one — only an
// admin caller can tell the difference (via the 404 that follows).
func (s *Server) colGuard(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		id := r.PathValue("id")
		if !collections.ValidID(id) {
			writeColErr(w, http.StatusBadRequest, "invalid_id", "invalid collection id")
			return
		}
		isAdmin := s.cfg.Key != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Zenith-Key")), []byte(s.cfg.Key)) == 1
		if !isAdmin && !s.cfg.Collections.CheckKey(id, r.Header.Get("X-Zenith-Key")) {
			writeColErr(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
			return
		}
		maxBody, err := s.cfg.Collections.MaxBody(id)
		if err != nil {
			if isAdmin {
				s.colErr(w, err)
			} else {
				writeColErr(w, http.StatusUnauthorized, "unauthorized", "unauthorized")
			}
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxBody)
		h(w, r)
	})
}

func (s *Server) createCollection(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID           string `json:"id"`
		MaxDocs      int    `json:"max_docs"`
		MaxBodyBytes int64  `json:"max_body_bytes"`
	}
	if !decodeStrict(w, r, &req) {
		return
	}
	if req.ID == "" {
		writeColErr(w, http.StatusBadRequest, "invalid_request", "id is required")
		return
	}
	info, key, err := s.cfg.Collections.Create(req.ID, collections.CreateOptions{
		MaxDocs: req.MaxDocs, MaxBodyBytes: req.MaxBodyBytes,
	})
	if err != nil {
		switch {
		case errors.Is(err, collections.ErrInvalidID):
			writeColErr(w, http.StatusBadRequest, "invalid_id", err.Error())
		case errors.Is(err, collections.ErrExists):
			writeColErr(w, http.StatusConflict, "exists", err.Error())
		case errors.Is(err, collections.ErrTooManyCollections):
			writeColErr(w, http.StatusForbidden, "collection_limit", err.Error())
		case errors.Is(err, collections.ErrShuttingDown):
			writeColErr(w, http.StatusServiceUnavailable, "unavailable", err.Error())
		default:
			writeColErr(w, http.StatusBadRequest, "invalid_request", err.Error())
		}
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"id": info.ID, "key": key, "embedder": info.Embedder,
		"max_docs": info.MaxDocs, "max_body_bytes": info.MaxBodyBytes, "created_at": info.CreatedAt,
	})
}

func (s *Server) listCollections(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"collections": s.cfg.Collections.List()})
}

func (s *Server) deleteCollection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !collections.ValidID(id) {
		writeColErr(w, http.StatusBadRequest, "invalid_id", "invalid collection id")
		return
	}
	if err := s.cfg.Collections.Delete(id); err != nil {
		s.colErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) rotateKey(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	if !collections.ValidID(id) {
		writeColErr(w, http.StatusBadRequest, "invalid_id", "invalid collection id")
		return
	}
	key, err := s.cfg.Collections.RotateKey(id)
	if err != nil {
		s.colErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"key": key})
}

type colDocIn struct {
	ID    string         `json:"id"`
	Text  string         `json:"text"`
	Attrs map[string]any `json:"attrs,omitempty"`
}

func (s *Server) putCollectionDocs(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Docs []colDocIn `json:"docs"`
	}
	if !decodeStrict(w, r, &req) {
		return
	}
	if len(req.Docs) == 0 || len(req.Docs) > s.cfg.MaxBatch {
		writeColErr(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf("docs must contain 1..%d entries", s.cfg.MaxBatch))
		return
	}
	docs := make(map[string]string, len(req.Docs))
	attrs := make(map[string]zenith.Attrs)
	for _, d := range req.Docs {
		if d.ID == "" || strings.TrimSpace(d.Text) == "" {
			writeColErr(w, http.StatusBadRequest, "invalid_request", "every doc needs a non-empty id and text")
			return
		}
		if _, dup := docs[d.ID]; dup {
			writeColErr(w, http.StatusBadRequest, "invalid_request", "duplicate doc id")
			return
		}
		docs[d.ID] = d.Text
		if len(d.Attrs) > 0 {
			attrs[d.ID] = zenith.Attrs(d.Attrs)
		}
	}

	start := time.Now()
	res, err := s.cfg.Collections.Upsert(r.Context(), id, docs, attrs)
	if err != nil {
		s.colErr(w, err)
		return
	}
	s.cfg.Log.Info("collection upsert", "id", id, "docs", len(docs), "ms", time.Since(start).Milliseconds())
	writeJSON(w, http.StatusOK, map[string]int{"upserted": res.Upserted, "new": res.New, "doc_count": res.DocCount})
}

func (s *Server) getCollectionDoc(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	docID := r.PathValue("doc")
	var text string
	var attrs zenith.Attrs
	err := s.cfg.Collections.With(r.Context(), id, func(db *zenith.DB) error {
		t, found, err := db.Get(docID)
		if err != nil {
			return err
		}
		if !found {
			return collections.ErrDocNotFound
		}
		text = t
		attrs, err = db.GetAttrs(docID)
		return err
	})
	if err != nil {
		s.colErr(w, err)
		return
	}
	out := map[string]any{"id": docID, "text": text}
	if len(attrs) > 0 {
		out["attrs"] = attrs
	}
	writeJSON(w, http.StatusOK, out)
}

// suggestCollection serves GET /v1/collections/{id}/suggest?q=<prefix>&n=<count>:
// indexed terms starting with the prefix (analysed/stemmed, lexicographic
// order — see zenith.DB.Suggest).
func (s *Server) suggestCollection(w http.ResponseWriter, r *http.Request) {
	prefix, n, err := suggestParams(r)
	if err != nil {
		writeColErr(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	var terms []string
	err = s.cfg.Collections.With(r.Context(), r.PathValue("id"), func(db *zenith.DB) error {
		var err error
		terms, err = db.Suggest(prefix, n)
		return err
	})
	if err != nil {
		s.colErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"terms": terms})
}

// facetsCollection serves GET /v1/collections/{id}/facets?fields=a,b&top_k=<k>:
// per-value document counts over the whole collection, with no query.
func (s *Server) facetsCollection(w http.ResponseWriter, r *http.Request) {
	fields, topK, err := facetParams(r)
	if err != nil {
		writeColErr(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	var facets zenith.Facets
	err = s.cfg.Collections.With(r.Context(), r.PathValue("id"), func(db *zenith.DB) error {
		var err error
		facets, err = db.Facets(fields, topK)
		return err
	})
	if err != nil {
		s.colErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"facets": facetsOut(facets)})
}

func (s *Server) deleteCollectionDoc(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	docID := r.PathValue("doc")
	if err := s.cfg.Collections.DeleteDoc(r.Context(), id, docID); err != nil {
		s.colErr(w, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) searchCollection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Queries []queryIn `json:"queries"`
		// Query is the short form of one query; the answer is then that
		// query's result itself.
		Query string `json:"query"`
		Limit       int             `json:"limit"`
		MinSemantic float64         `json:"min_semantic"`
		Filter      json.RawMessage `json:"filter"`
		searchExtras
	}
	if !decodeStrict(w, r, &req) {
		return
	}
	searchOpts, facetFields, facetTopK, err := req.searchExtras.options()
	if err != nil {
		writeColErr(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if opt, ok, err := parseFilter(req.Filter); err != nil {
		writeColErr(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	} else if ok {
		searchOpts = append(searchOpts, opt)
	}
	single := req.Query != ""
	if single {
		if len(req.Queries) > 0 {
			writeColErr(w, http.StatusBadRequest, "invalid_request", `give either "query" or "queries"`)
			return
		}
		req.Queries = []queryIn{{ID: "query", Text: req.Query}}
	}
	if len(req.Queries) == 0 || len(req.Queries) > s.cfg.MaxQueries {
		writeColErr(w, http.StatusBadRequest, "invalid_request", fmt.Sprintf(`queries must contain 1..%d entries (or send one as {"query": "..."})`, s.cfg.MaxQueries))
		return
	}
	seen := make(map[string]bool, len(req.Queries))
	for _, q := range req.Queries {
		if q.ID == "" || strings.TrimSpace(q.Text) == "" || seen[q.ID] {
			writeColErr(w, http.StatusBadRequest, "invalid_request", "every query needs a unique id and non-empty text")
			return
		}
		seen[q.ID] = true
	}

	limit := req.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > s.cfg.MaxLimit {
		limit = s.cfg.MaxLimit
	}

	start := time.Now()
	out := make(map[string]queryOut, len(req.Queries))
	docs := memoDocs(r.Context(), s.cfg.Collections, id, s.ana)
	spansFor := func(docID string) map[string]span { return docs(docID).spans }
	for _, q := range req.Queries {
		res, facets, err := s.cfg.Collections.SearchWithFacets(r.Context(), id, q.Text, facetFields, facetTopK,
			append([]zenith.SearchOption{zenith.Explain(), zenith.Limit(req.Offset + limit)}, searchOpts...)...)
		if err != nil {
			s.colErr(w, err)
			return
		}
		qo := buildQueryOut(skip(res, req.Offset), spansFor, req.MinSemantic)
		for i := range qo.Hits {
			qo.Hits[i].Text = passageText(docs(qo.Hits[i].ID).text, qo.Hits[i].Attrs)
		}
		qo.Facets = facetsOut(facets)
		out[q.ID] = qo
	}
	s.cfg.Log.Info("collection searched", "id", id, "queries", len(req.Queries), "ms", time.Since(start).Milliseconds())
	if single {
		writeJSON(w, http.StatusOK, out["query"])
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

func (s *Server) statCollection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	info, err := s.cfg.Collections.Stat(id)
	if err != nil {
		s.colErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info)
}

type docMemo struct {
	text  string
	spans map[string]span
}

// memoDocs returns a lookup of a collection document's text and term spans,
// fetching and analysing each document at most once, no matter how many
// queries or matched terms in this request reference it.
func memoDocs(ctx context.Context, mgr *collections.Manager, colID string, ana *analysis.StandardAnalyzer) func(docID string) docMemo {
	cache := make(map[string]docMemo)
	return func(docID string) docMemo {
		if m, ok := cache[docID]; ok {
			return m
		}
		var m docMemo
		if text, err := mgr.GetDoc(ctx, colID, docID); err == nil {
			m = docMemo{text, firstSpans(ana, text)}
		}
		cache[docID] = m
		return m
	}
}

// passageText is the part of doc a hit is about: for a document stored in
// parts, the best part, which the hit's attributes place; else all of it.
func passageText(doc string, attrs map[string]any) string {
	if _, part := attrs["_part"]; !part {
		return doc
	}
	start, ok1 := attrs["_start"].(float64)
	end, ok2 := attrs["_end"].(float64)
	if ok1 && ok2 && start >= 0 && start <= end && int(end) <= len(doc) {
		return doc[int(start):int(end)]
	}
	return doc
}

// firstSpans returns, for each analysed term in text, the character span of
// its first occurrence.
func firstSpans(ana *analysis.StandardAnalyzer, text string) map[string]span {
	m := map[string]span{}
	for _, sp := range ana.AnalyzeSpans(text) {
		if _, seen := m[sp.Term]; !seen {
			m[sp.Term] = span{sp.Start, sp.End, sp.Pos}
		}
	}
	return m
}

// retrieveCollection serves POST /v1/collections/{id}/retrieve: the best
// passages for a question, de-duplicated, packed into a token budget and
// numbered, ready to paste into a prompt. Body: {"query", "max_tokens",
// "diversity", "min_relevance", "max_per_source", "filter"}. min_relevance
// omitted keeps passages scoring at least 0.3 of the best one (nothing when the
// best is below 0.05); max_per_source omitted means 1, -1 is no limit.
func (s *Server) retrieveCollection(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Query     string          `json:"query"`
		MaxTokens int             `json:"max_tokens"`
		Diversity float64         `json:"diversity"`
		MinRel    float64         `json:"min_relevance"` // as in MCP: 0 = relative to the best, -1 keeps all
		PerSource int             `json:"max_per_source"`
		Filter    json.RawMessage `json:"filter"`
	}
	if !decodeStrict(w, r, &req) {
		return
	}
	if strings.TrimSpace(req.Query) == "" {
		writeColErr(w, http.StatusBadRequest, "invalid_request", "query is required")
		return
	}
	var opts []zenith.SearchOption
	if opt, ok, err := parseFilter(req.Filter); err != nil {
		writeColErr(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	} else if ok {
		opts = append(opts, opt)
	}
	// Citations carry no text, and cutting it out of the context by its "[n] "
	// marks is unsafe: a document may hold such a mark itself. So keep each
	// piece as the assembler measures it; the last one numbered n is the one
	// it put in.
	pieces := map[int]string{}
	ro := zenith.RetrieveOptions{MaxTokens: req.MaxTokens, Diversity: req.Diversity, MinRelevance: req.MinRel, MaxPerSource: req.PerSource,
		CountTokens: func(s string) int {
			if mark, body, ok := strings.Cut(s, " "); ok {
				if n, err := strconv.Atoi(strings.Trim(mark, "[]")); err == nil && mark == fmt.Sprintf("[%d]", n) {
					pieces[n] = body
				}
			}
			return retrieval.ApproxTokens(s)
		}}
	pc, err := s.cfg.Collections.Retrieve(r.Context(), id, req.Query, ro, opts...)
	if err != nil {
		s.colErr(w, err)
		return
	}
	cites := make([]cite, len(pc.Citations))
	for i, c := range pc.Citations {
		cites[i] = citeOf(c, pieces[c.N])
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"context": pc.Text, "citations": cites, "tokens": pc.Tokens, "truncated": pc.Truncated,
	})
}

// cite is one numbered passage of a /retrieve answer.
type cite struct {
	N         int     `json:"n"`
	ID        string  `json:"id"`
	Source    string  `json:"source"`
	Text      string  `json:"text"`
	Relevance float64 `json:"relevance"`
	// StartLine, EndLine and Page are null when the passage has none.
	StartLine any            `json:"start_line"`
	EndLine   any            `json:"end_line"`
	Page      any            `json:"page"`
	Attrs     map[string]any `json:"attrs,omitempty"`
}

func citeOf(c zenith.Citation, text string) cite {
	out := cite{N: c.N, ID: c.ID, Source: c.Source, Text: text, Relevance: c.Relevance,
		StartLine: c.Attrs["_line"], EndLine: c.Attrs["_line_end"], Page: c.Attrs["_page"], Attrs: c.Attrs}
	// A page's lines are lines of the text extracted from it, which a reader of
	// the document cannot use.
	if out.Page != nil {
		out.StartLine, out.EndLine = nil, nil
	}
	return out
}
