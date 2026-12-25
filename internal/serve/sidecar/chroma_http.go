package sidecar

// A Chroma-compatible REST shim over the same persistent collections engine
// registerCollections wires up (internal/serve/collections.Manager): a Chroma
// collection and a ZENITH collection are literally the same object here —
// creating one through either route family makes it visible through both.
//
// It speaks both Chroma's v1 protocol (/api/v1/collections/{name}/...) and
// the v2 one current clients use (/api/v2/tenants/{t}/databases/{d}/
// collections/{id}/...), checked against the chromadb 3.5.0 JavaScript
// client. There is one tenant, one database, and a collection's id is its
// name. The v2 routes are in chroma_v2.go.
//
// What's implemented: collection create/get/list/delete (with
// get_or_create), add/upsert (always upsert semantics — see below), get
// (by ids only), query (nearest-neighbour search by query_texts, with
// `where` metadata filters translated to zenith.Filter), delete (by ids
// and/or where), count, heartbeat, version.
//
// What's deliberately left out, and why:
//   - query by vector: ZENITH searches text with its own embedder. A client
//     that embeds queries itself (chromadb does) is served from the vectors it
//     sent beside its documents, ranked by cosine as Chroma does, without
//     ZENITH's keyword matching; see chroma_vectors.go. Vectors holding the
//     bytes of "zenith:" and UTF-8 text (textFromVector) are read as text.
//     Documents are required: vectors without text are refused.
//   - add vs. upsert: real Chroma's /add fails on a duplicate id; ZENITH's
//     Manager.Upsert always replaces. Both routes here just upsert — a
//     second /add with the same id succeeds instead of erroring.
//   - whereDocument (full-text filter on document content), $contains/
//     $not_contains, and `ids` on query: refused.
//   - a where clause with an empty $and/$or/$in/$nin, or an operand that is
//     not a string, number or boolean, is refused.
//   - embeddings are never returned by get/query (ZENITH's public API has
//     no accessor for the stored vector, only for text and attrs); the
//     field is always null, even if explicitly included.
//   - collection metadata and configuration: accepted, not stored.
//   - multi-tenancy/auth: one shared token (X-Chroma-Token, checked against
//     Config.Key) across every collection, not Config.Collections' real
//     per-collection keys — Chroma's own wire protocol has no per-collection
//     credential to carry one.

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

const chromaBodyCap = 8 << 20 // 8 MiB, matching collections.Config.DefaultMaxBody

// registerChroma attaches the Chroma-compatible routes to mux. Called from
// Register only when Config.Collections is set — same gate as the native
// /v1/collections/* routes, since both share the same Manager.
func (s *Server) registerChroma(mux *http.ServeMux) {
	route(mux, "GET /api/v1/heartbeat", http.HandlerFunc(s.chromaHeartbeat))
	route(mux, "GET /api/v1/version", http.HandlerFunc(s.chromaVersion))

	route(mux, "POST /api/v1/collections", s.chromaGuard(s.chromaCreateCollection))
	route(mux, "GET /api/v1/collections", s.chromaGuard(s.chromaListCollections))
	route(mux, "GET /api/v1/collections/{name}", s.chromaGuard(s.chromaGetCollection))
	route(mux, "DELETE /api/v1/collections/{name}", s.chromaGuard(s.chromaDeleteCollection))
	route(mux, "GET /api/v1/collections/{name}/count", s.chromaGuard(s.chromaCount))

	route(mux, "POST /api/v1/collections/{name}/add", s.chromaGuard(untimed(s.chromaAdd)))
	route(mux, "POST /api/v1/collections/{name}/upsert", s.chromaGuard(untimed(s.chromaAdd)))
	route(mux, "POST /api/v1/collections/{name}/update", s.chromaGuard(untimed(s.chromaUpdate)))
	route(mux, "POST /api/v1/collections/{name}/get", s.chromaGuard(s.chromaGet))
	route(mux, "POST /api/v1/collections/{name}/query", s.chromaGuard(s.chromaQuery))
	route(mux, "POST /api/v1/collections/{name}/delete", s.chromaGuard(s.chromaDelete))

	s.registerChromaV2(mux)
}

func writeChromaErr(w http.ResponseWriter, code int, msg string) {
	// Clients read "message". "error" is the name the Python client picks its
	// exception class by.
	name := msg
	switch code {
	case http.StatusNotFound:
		name = "NotFoundError"
	case http.StatusConflict:
		name = "UniqueConstraintError"
	}
	writeJSON(w, code, map[string]string{"error": name, "message": msg})
}

// chromaGuard checks the single shared token (if Config.Key is set) and
// caps the request body. Unlike colGuard, there is no per-collection key:
// Chroma's wire protocol carries no such credential.
func (s *Server) chromaGuard(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Key != "" && subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Chroma-Token")), []byte(s.cfg.Key)) != 1 {
			writeChromaErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if name := r.PathValue("name"); name != "" && !collections.ValidID(name) {
			writeChromaErr(w, http.StatusBadRequest, "invalid collection name: must match ZENITH collection id rules (lowercase alphanumeric, '_', '-')")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, chromaBodyCap)
		h(w, r)
	})
}

func (s *Server) chromaHeartbeat(w http.ResponseWriter, _ *http.Request) {
	// Matches real Chroma's exact response key; some clients check for its
	// presence as a liveness probe on construction.
	writeJSON(w, http.StatusOK, map[string]int64{"nanosecond heartbeat": time.Now().UnixNano()})
}

func (s *Server) chromaVersion(w http.ResponseWriter, _ *http.Request) {
	v := s.cfg.Version
	if v == "" {
		v = "0.0.0"
	}
	writeJSON(w, http.StatusOK, v+"-zenith-chroma-shim")
}

type chromaCollection struct {
	ID       string         `json:"id"`
	Name     string         `json:"name"`
	Metadata map[string]any `json:"metadata"`
}

func toChromaCollection(info collections.Info) chromaCollection {
	return chromaCollection{ID: info.ID, Name: info.ID, Metadata: nil}
}

func (s *Server) chromaCreateCollection(w http.ResponseWriter, r *http.Request) {
	if c, ok := s.chromaCreate(w, r); ok {
		writeJSON(w, http.StatusOK, c)
	}
}

// chromaCreate creates (or, with get_or_create, finds) the requested
// collection; on failure it has written the answer and returns false.
func (s *Server) chromaCreate(w http.ResponseWriter, r *http.Request) (none chromaCollection, _ bool) {
	var req struct {
		Name        string         `json:"name"`
		Metadata    map[string]any `json:"metadata"`
		GetOrCreate bool           `json:"get_or_create"`
	}
	if !decodeCol(w, r, &req) {
		return none, false
	}
	if req.Name == "" {
		writeChromaErr(w, http.StatusBadRequest, "name is required")
		return none, false
	}
	if !collections.ValidID(req.Name) {
		writeChromaErr(w, http.StatusBadRequest, "invalid collection name: must match ZENITH collection id rules (lowercase alphanumeric, '_', '-')")
		return none, false
	}
	info, _, err := s.cfg.Collections.Create(req.Name, collections.CreateOptions{})
	if err != nil {
		if errors.Is(err, collections.ErrExists) && req.GetOrCreate {
			info, err = s.cfg.Collections.Stat(req.Name)
		}
		if err != nil {
			s.chromaErr(w, err)
			return none, false
		}
	}
	return toChromaCollection(info), true
}

func (s *Server) chromaListCollections(w http.ResponseWriter, _ *http.Request) {
	list := s.cfg.Collections.List()
	out := make([]chromaCollection, len(list))
	for i, info := range list {
		out[i] = toChromaCollection(info)
	}
	writeJSON(w, http.StatusOK, out) // a bare array, matching Chroma's wire shape (not {"collections":[...]})
}

func (s *Server) chromaGetCollection(w http.ResponseWriter, r *http.Request) {
	info, err := s.cfg.Collections.Stat(r.PathValue("name"))
	if err != nil {
		s.chromaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, toChromaCollection(info))
}

func (s *Server) chromaDeleteCollection(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	if err := s.cfg.Collections.Delete(name); err != nil {
		s.chromaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}

func (s *Server) chromaCount(w http.ResponseWriter, r *http.Request) {
	info, err := s.cfg.Collections.Stat(r.PathValue("name"))
	if err != nil {
		s.chromaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, info.DocCount)
}

// chromaErr maps a collections/zenith error to a Chroma-shaped {"error":
// "..."} body. Unlike colErr (the native route's richer {"error","code"}
// shape), Chroma clients generally only look at the HTTP status and a
// human string, so there is no separate machine code here.
func (s *Server) chromaErr(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, collections.ErrInvalidID):
		writeChromaErr(w, http.StatusBadRequest, err.Error())
	case errors.Is(err, collections.ErrNotFound):
		writeChromaErr(w, http.StatusNotFound, "Collection not found: "+err.Error())
	case errors.Is(err, collections.ErrDocNotFound):
		writeChromaErr(w, http.StatusNotFound, err.Error())
	case errors.Is(err, collections.ErrExists):
		writeChromaErr(w, http.StatusConflict, err.Error())
	case errors.Is(err, collections.ErrQuota), errors.Is(err, collections.ErrTooManyCollections):
		writeChromaErr(w, http.StatusForbidden, err.Error())
	case errors.Is(err, zenith.ErrCorrupt):
		s.cfg.Log.Error("chroma shim: damaged index", "error", err)
		writeChromaErr(w, http.StatusInternalServerError, corruptAdvice)
	case errors.Is(err, zenith.ErrEmbedding):
		writeChromaErr(w, http.StatusBadGateway, err.Error())
	case errors.Is(err, collections.ErrShuttingDown), errors.Is(err, zenith.ErrLocked), errors.Is(err, zenith.ErrClosed):
		writeChromaErr(w, http.StatusServiceUnavailable, err.Error())
	case zenith.IsInvalidInput(err):
		writeChromaErr(w, http.StatusBadRequest, err.Error())
	default:
		s.cfg.Log.Error("chroma shim: request failed", "error", err)
		writeChromaErr(w, http.StatusInternalServerError, "internal error")
	}
}

// chromaAddRequest is the wire shape POST .../add and .../upsert share.
type chromaAddRequest struct {
	IDs        []string         `json:"ids"`
	Embeddings [][]float32      `json:"embeddings"`
	Documents  []*string        `json:"documents"`
	Metadatas  []map[string]any `json:"metadatas"`
}

func (s *Server) chromaAdd(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req chromaAddRequest
	if !decodeCol(w, r, &req) {
		return
	}
	if len(req.IDs) == 0 {
		writeChromaErr(w, http.StatusBadRequest, "ids is required and must be non-empty")
		return
	}
	if len(req.IDs) > s.cfg.MaxBatch {
		writeChromaErr(w, http.StatusBadRequest, fmt.Sprintf("at most %d records per request", s.cfg.MaxBatch))
		return
	}
	if len(req.Documents) == 0 {
		writeChromaErr(w, http.StatusBadRequest,
			"this shim requires \"documents\" (ZENITH embeds text server-side and has no API to index a caller-supplied raw vector); "+
				"add/upsert with embeddings only is not supported")
		return
	}
	if len(req.Documents) != len(req.IDs) {
		writeChromaErr(w, http.StatusBadRequest, "documents must be the same length as ids")
		return
	}
	if len(req.Metadatas) > 0 && len(req.Metadatas) != len(req.IDs) {
		writeChromaErr(w, http.StatusBadRequest, "metadatas must be the same length as ids")
		return
	}

	if len(req.Embeddings) > 0 && len(req.Embeddings) != len(req.IDs) {
		writeChromaErr(w, http.StatusBadRequest, "embeddings must be the same length as ids")
		return
	}

	docs := make(map[string]string, len(req.IDs))
	attrs := make(map[string]zenith.Attrs)
	for i, id := range req.IDs {
		if id == "" {
			writeChromaErr(w, http.StatusBadRequest, "every id must be non-empty")
			return
		}
		if req.Documents[i] == nil || strings.TrimSpace(*req.Documents[i]) == "" {
			writeChromaErr(w, http.StatusBadRequest, fmt.Sprintf("document for id %q is empty; this shim cannot index embeddings-only records", id))
			return
		}
		docs[id] = *req.Documents[i]
		if len(req.Metadatas) > 0 && len(req.Metadatas[i]) > 0 {
			attrs[id] = zenith.Attrs(req.Metadatas[i])
		}
	}

	if _, err := s.cfg.Collections.Upsert(r.Context(), name, docs, attrs); err != nil {
		s.chromaErr(w, err)
		return
	}
	if err := s.keepVectors(r.Context(), name, req.IDs, req.Embeddings); err != nil {
		s.chromaErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, true)
}

type chromaGetRequest struct {
	IDs           []string       `json:"ids"`
	Where         map[string]any `json:"where"`
	WhereDocument map[string]any `json:"where_document"`
	Limit         int            `json:"limit"`
	Offset        int            `json:"offset"`
	Include       []string       `json:"include"`
}

type chromaGetResponse struct {
	IDs        []string         `json:"ids"`
	Embeddings any              `json:"embeddings"`
	Documents  []*string        `json:"documents,omitempty"`
	Metadatas  []map[string]any `json:"metadatas,omitempty"`
	Include    []string         `json:"include"`
}

func (s *Server) chromaGet(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req chromaGetRequest
	if !decodeCol(w, r, &req) {
		return
	}
	if len(req.WhereDocument) > 0 {
		writeChromaErr(w, http.StatusBadRequest, "where_document is not supported")
		return
	}
	include := req.Include
	if len(include) == 0 {
		include = []string{"metadatas", "documents"}
	}
	wantDocs, wantMeta := chromaIncludes(include)

	var filter *zenith.Filter
	if len(req.Where) > 0 {
		f, err := chromaWhereToFilter(req.Where)
		if err != nil {
			writeChromaErr(w, http.StatusBadRequest, err.Error())
			return
		}
		filter = &f
	}
	ids, err := s.chromaMatching(r.Context(), name, req.IDs, filter, req.Offset, req.Limit)
	if err != nil {
		s.chromaErr(w, err)
		return
	}

	resp := chromaGetResponse{IDs: []string{}, Include: include}
	for _, id := range ids {
		text, attrs := s.fetchDocForQuery(r.Context(), name, id)
		resp.IDs = append(resp.IDs, id)
		if wantDocs {
			resp.Documents = append(resp.Documents, &text)
		}
		if wantMeta {
			resp.Metadatas = append(resp.Metadatas, map[string]any(attrs))
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// chromaMatching lists the documents a get or delete is about: those of ids
// (all of the collection's when there are none) that exist and pass filter,
// after skipping offset of them and no more than limit (0: no limit).
func (s *Server) chromaMatching(ctx context.Context, name string, ids []string, filter *zenith.Filter, offset, limit int) ([]string, error) {
	out := []string{}
	err := s.cfg.Collections.With(ctx, name, func(db *zenith.DB) error {
		if len(ids) == 0 {
			ids = db.IDs("")
		}
		for _, id := range ids {
			if limit > 0 && len(out) >= limit {
				break
			}
			_, found, err := db.Get(id)
			if err != nil {
				return err
			}
			if !found {
				continue // Chroma silently skips missing ids
			}
			if filter != nil {
				attrs, err := db.GetAttrs(id)
				if err != nil {
					return err
				}
				if !filter.Matches(attrs) {
					continue
				}
			}
			if offset > 0 {
				offset--
				continue
			}
			out = append(out, id)
		}
		return nil
	})
	return out, err
}

type chromaQueryRequest struct {
	QueryEmbeddings [][]float32    `json:"query_embeddings"`
	QueryTexts      []string       `json:"query_texts"`
	NResults        int            `json:"n_results"`
	Where           map[string]any `json:"where"`
	WhereDocument   map[string]any `json:"where_document"`
	IDs             []string       `json:"ids"`
	Include         []string       `json:"include"`
}

type chromaQueryResponse struct {
	IDs        [][]string         `json:"ids"`
	Embeddings any                `json:"embeddings"`
	Documents  [][]*string        `json:"documents,omitempty"`
	Metadatas  [][]map[string]any `json:"metadatas,omitempty"`
	Distances  [][]float64        `json:"distances,omitempty"`
	Include    []string           `json:"include"`
}

func (s *Server) chromaQuery(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("name")
	var req chromaQueryRequest
	if !decodeCol(w, r, &req) {
		return
	}
	if len(req.IDs) > 0 || len(req.WhereDocument) > 0 {
		writeChromaErr(w, http.StatusBadRequest, "ids and where_document are not supported on query")
		return
	}
	var byVector [][]float32
	if len(req.QueryTexts) == 0 {
		for _, v := range req.QueryEmbeddings {
			if text, ok := textFromVector(v); ok {
				req.QueryTexts = append(req.QueryTexts, text)
			} else {
				byVector = append(byVector, v)
			}
		}
		if len(req.QueryEmbeddings) == 0 {
			writeChromaErr(w, http.StatusBadRequest, "query_texts or query_embeddings is required")
			return
		}
		if len(byVector) > 0 && len(req.QueryTexts) > 0 {
			writeChromaErr(w, http.StatusBadRequest, "query_embeddings mixes text and vectors")
			return
		}
	}
	if max(len(req.QueryTexts), len(byVector)) > s.cfg.MaxQueries {
		writeChromaErr(w, http.StatusBadRequest, fmt.Sprintf("at most %d queries per request", s.cfg.MaxQueries))
		return
	}
	n := req.NResults
	if n <= 0 {
		n = 10
	}
	n = min(n, s.cfg.MaxLimit)
	include := req.Include
	if len(include) == 0 {
		include = []string{"metadatas", "documents", "distances"}
	}
	wantDocs, wantMeta := chromaIncludes(include)
	wantDist := chromaIncludesOne(include, "distances")

	var opts []zenith.SearchOption
	var filter *zenith.Filter
	opts = append(opts, zenith.Limit(n))
	if len(req.Where) > 0 {
		f, err := chromaWhereToFilter(req.Where)
		if err != nil {
			writeChromaErr(w, http.StatusBadRequest, err.Error())
			return
		}
		filter = &f
		opts = append(opts, zenith.WithFilter(f))
	}

	// One ranked list per query, by text or by vector.
	var lists [][]vectorHit
	for _, qt := range req.QueryTexts {
		results, err := s.cfg.Collections.Search(r.Context(), name, qt, opts...)
		if err != nil {
			s.chromaErr(w, err)
			return
		}
		hits := make([]vectorHit, len(results))
		for i, res := range results {
			// approximate: ZENITH's normalised [0,1] similarity, not a metric distance
			hits[i] = vectorHit{res.ID, 1 - res.Score}
		}
		lists = append(lists, hits)
	}
	for _, v := range byVector {
		hits, err := s.nearest(r.Context(), name, v, filter, n)
		if errors.Is(err, errNoVectors) {
			writeChromaErr(w, http.StatusBadRequest, err.Error())
			return
		}
		if err != nil {
			s.chromaErr(w, err)
			return
		}
		lists = append(lists, hits)
	}

	resp := chromaQueryResponse{IDs: [][]string{}, Include: include}
	for _, hits := range lists {
		ids := make([]string, 0, len(hits))
		var docs []*string
		var metas []map[string]any
		var dists []float64
		for _, res := range hits {
			ids = append(ids, res.id)
			if wantDist {
				dists = append(dists, res.distance)
			}
			if wantDocs || wantMeta {
				text, attrs := s.fetchDocForQuery(r.Context(), name, res.id)
				if wantDocs {
					docs = append(docs, &text)
				}
				if wantMeta {
					metas = append(metas, map[string]any(attrs))
				}
			}
		}
		resp.IDs = append(resp.IDs, ids)
		if wantDocs {
			resp.Documents = append(resp.Documents, docs)
		}
		if wantMeta {
			resp.Metadatas = append(resp.Metadatas, metas)
		}
		if wantDist {
			resp.Distances = append(resp.Distances, dists)
		}
	}
	writeJSON(w, http.StatusOK, resp)
}

// vectorTextMark starts a vector that carries a query's text (see textFromVector).
const vectorTextMark = "zenith:"

// textFromVector reads the text out of a vector whose numbers are the bytes of
// "zenith:" and the text in UTF-8: how a Chroma client that embeds queries
// itself, and sends only vectors, can still hand ZENITH the question.
func textFromVector(v []float32) (string, bool) {
	b := make([]byte, len(v))
	for i, x := range v {
		if x < 0 || x > 255 || x != float32(byte(x)) {
			return "", false
		}
		b[i] = byte(x)
	}
	text, ok := strings.CutPrefix(string(b), vectorTextMark)
	return text, ok && utf8.ValidString(text) && strings.TrimSpace(text) != ""
}

// fetchDocForQuery best-efforts a doc's text/attrs for a query result; a
// failure (e.g. the document was deleted a moment ago) degrades to empty
// values instead of failing the whole query response.
func (s *Server) fetchDocForQuery(ctx context.Context, collectionID, docID string) (string, zenith.Attrs) {
	text, _ := s.cfg.Collections.GetDoc(ctx, collectionID, docID)
	attrs, _ := s.cfg.Collections.GetDocAttrs(ctx, collectionID, docID)
	return text, attrs
}

type chromaDeleteRequest struct {
	IDs           []string       `json:"ids"`
	Where         map[string]any `json:"where"`
	WhereDocument map[string]any `json:"where_document"`
	Limit         int            `json:"limit"`
}

func (s *Server) chromaDelete(w http.ResponseWriter, r *http.Request) {
	if deleted, ok := s.chromaDeleteMatching(w, r); ok {
		writeJSON(w, http.StatusOK, deleted)
	}
}

// chromaDeleteMatching deletes what the request names and returns the ids it
// removed; on failure it has written the answer and returns false.
func (s *Server) chromaDeleteMatching(w http.ResponseWriter, r *http.Request) ([]string, bool) {
	name := r.PathValue("name")
	var req chromaDeleteRequest
	if !decodeCol(w, r, &req) {
		return nil, false
	}
	// An empty request must not mean "everything".
	if len(req.WhereDocument) > 0 || len(req.IDs) == 0 && len(req.Where) == 0 {
		writeChromaErr(w, http.StatusBadRequest, "delete needs \"ids\" or \"where\"; where_document is not supported")
		return nil, false
	}
	var filter *zenith.Filter
	if len(req.Where) > 0 {
		f, err := chromaWhereToFilter(req.Where)
		if err != nil {
			writeChromaErr(w, http.StatusBadRequest, err.Error())
			return nil, false
		}
		filter = &f
	}
	ids, err := s.chromaMatching(r.Context(), name, req.IDs, filter, 0, req.Limit)
	if err != nil {
		s.chromaErr(w, err)
		return nil, false
	}
	deleted := make([]string, 0, len(ids))
	for _, id := range ids {
		if err := s.cfg.Collections.DeleteDoc(r.Context(), name, id); err != nil {
			if errors.Is(err, collections.ErrDocNotFound) {
				continue
			}
			s.chromaErr(w, err)
			return nil, false
		}
		deleted = append(deleted, id)
	}
	return deleted, true
}

func chromaIncludes(include []string) (docs, meta bool) {
	for _, s := range include {
		switch s {
		case "documents":
			docs = true
		case "metadatas":
			meta = true
		}
	}
	return
}

func chromaIncludesOne(include []string, want string) bool {
	for _, s := range include {
		if s == want {
			return true
		}
	}
	return false
}

// chromaWhereToFilter translates a Chroma `where` metadata filter object
// into a zenith.Filter. Supported: implicit equality ({"field": value}),
// {"field": {"$eq"|"$ne"|"$gt"|"$gte"|"$lt"|"$lte"|"$in"|"$nin": value}},
// and {"$and"|"$or": [...]} at any nesting level. See the file-level
// comment for what's deliberately not translated.
func chromaWhereToFilter(where map[string]any) (zenith.Filter, error) {
	nodes := 0
	return chromaWhere(where, 1, &nodes)
}

// A where document has the limits of ZENITH's own JSON filters.
const (
	chromaMaxDepth = 16
	chromaMaxNodes = 512
)

func chromaWhere(where map[string]any, depth int, nodes *int) (zenith.Filter, error) {
	*nodes += 1 + len(where)
	if depth > chromaMaxDepth || *nodes > chromaMaxNodes {
		return zenith.Filter{}, fmt.Errorf("chroma: where is too deep or too large (limits: depth %d, %d clauses)", chromaMaxDepth, chromaMaxNodes)
	}
	var clauses []zenith.Filter
	for key, val := range where {
		switch key {
		case "$and", "$or":
			subs, ok := val.([]any)
			if !ok || len(subs) == 0 {
				return zenith.Filter{}, fmt.Errorf("chroma: %q must be a non-empty list", key)
			}
			fs := make([]zenith.Filter, 0, len(subs))
			for _, sub := range subs {
				sm, ok := sub.(map[string]any)
				if !ok {
					return zenith.Filter{}, fmt.Errorf("chroma: %q entries must be objects", key)
				}
				f, err := chromaWhere(sm, depth+1, nodes)
				if err != nil {
					return zenith.Filter{}, err
				}
				fs = append(fs, f)
			}
			if key == "$and" {
				clauses = append(clauses, zenith.And(fs...))
			} else {
				clauses = append(clauses, zenith.Or(fs...))
			}
		default:
			f, err := chromaFieldFilter(key, val)
			if err != nil {
				return zenith.Filter{}, err
			}
			clauses = append(clauses, f)
		}
	}
	// zenith.And of nothing matches every document, which a delete must not.
	if len(clauses) == 0 {
		return zenith.Filter{}, fmt.Errorf("chroma: empty where clause")
	}
	if len(clauses) == 1 {
		return clauses[0], nil
	}
	return zenith.And(clauses...), nil
}

func chromaFieldFilter(field string, val any) (zenith.Filter, error) {
	m, ok := val.(map[string]any)
	if !ok {
		m = map[string]any{"$eq": val}
	}
	if len(m) != 1 {
		return zenith.Filter{}, fmt.Errorf("chroma: operator object for %q must have exactly one operator", field)
	}
	for op, v := range m {
		// A null or missing operand, as a client with an unset variable sends
		// it, would turn $ne and $nin into "every document".
		operands := []any{v}
		if op == "$in" || op == "$nin" {
			operands, _ = v.([]any)
			if len(operands) == 0 {
				return zenith.Filter{}, fmt.Errorf("chroma: %s value for %q must be a non-empty list", op, field)
			}
		}
		for _, o := range operands {
			switch o.(type) {
			case string, float64, bool:
			default:
				return zenith.Filter{}, fmt.Errorf("chroma: %s value for %q must be a string, number or boolean", op, field)
			}
		}
		switch op {
		case "$eq":
			return zenith.Eq(field, v), nil
		case "$ne":
			return zenith.Not(zenith.Eq(field, v)), nil
		case "$in":
			return zenith.In(field, operands...), nil
		case "$nin":
			return zenith.Not(zenith.In(field, operands...)), nil
		case "$gt", "$gte":
			f, ok := chromaNum(v)
			if !ok {
				return zenith.Filter{}, fmt.Errorf("chroma: %s value for %q must be numeric", op, field)
			}
			if op == "$gt" {
				f = math.Nextafter(f, math.Inf(1))
			}
			return zenith.Range(field, f, math.Inf(1)), nil
		case "$lt", "$lte":
			f, ok := chromaNum(v)
			if !ok {
				return zenith.Filter{}, fmt.Errorf("chroma: %s value for %q must be numeric", op, field)
			}
			if op == "$lt" {
				f = math.Nextafter(f, math.Inf(-1))
			}
			return zenith.Range(field, math.Inf(-1), f), nil
		default:
			return zenith.Filter{}, fmt.Errorf("chroma: unsupported operator %q", op)
		}
	}
	panic("unreachable: len(m) == 1 guaranteed a single iteration")
}

func chromaNum(v any) (float64, bool) {
	f, ok := v.(float64) // encoding/json decodes every JSON number as float64 into `any`
	return f, ok
}
