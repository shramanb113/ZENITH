// Package sidecar serves short-lived, per-request ZENITH namespaces over HTTP/JSON. Each namespace
// is an in-memory index built from one PUT; searches return raw Explain signals with character
// spans. It never logs document or query text.
package sidecar

import (
	"fmt"
	"container/list"
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/url"
	"net"
	"regexp"
	"runtime/debug"
	"strings"
	"sync"
	"time"

	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/serve/metrics"
	"github.com/shramanb113/ZENITH/pkg/zenith"

	"github.com/shramanb113/ZENITH/internal/panics"
)

// Config holds sidecar limits and identity. Zero values take the defaults noted.
type Config struct {
	Key        string          // required in X-Zenith-Key on /v1/* when non-empty
	TTL        time.Duration   // idle namespace lifetime; default 10m
	MaxNS      int             // namespace cap with LRU eviction; default 200
	MaxBody    int64           // request body cap in bytes; default 1 MiB
	MaxDocs    int             // documents per namespace; default 2000
	MaxQueries int             // queries per search; default 300
	Version    string          // ZENITH version reported by /healthz
	Model      string          // embedding model id, "none" or "deterministic"
	Synonyms   string          // short hash of the loaded synonyms file; "" if none
	Embedder   zenith.Embedder // shared across namespaces; nil means BM25-only
	Now        func() time.Time
	Log        *slog.Logger

	// LocalOnly refuses requests a web page could make: a Host or Origin that
	// is not this machine. Set it for a server with no key on a loopback
	// address, which any site the user visits could otherwise reach.
	LocalOnly bool
	// NoWebPages is for a server with no key on any other address. It refuses
	// a foreign Origin, and a Host that is a public-looking name, which is what
	// DNS rebinding sends. Programs calling by IP address or by a one-word
	// name, such as a compose service, are still answered.
	NoWebPages bool
	// CORSOrigins are the web origins (see ParseOrigin) whose pages may call
	// this server. Ignored without a Key: a keyless server never answers a
	// web page from elsewhere.
	CORSOrigins []string
	// Collections serves persistent, multi-tenant collections at
	// /v1/collections/*. nil (the default) leaves those routes unregistered;
	// the ephemeral /v1/ns/* routes above are unaffected either way.
	Collections *collections.Manager
	MaxBatch    int // docs per PUT .../docs; default 1000
	MaxLimit    int // max search limit; default 100

	// QueryCacheSize overrides the L1 entry count every ephemeral
	// namespace's zenith.DB uses (default: zenith's own default, 1000).
	// <= 0 leaves that default in place, the same "unconfigured" convention
	// collections.Config.QueryCacheSize uses.
	QueryCacheSize int
	// QueryCacheTTL overrides the L2 (Redis) entry TTL. Has no effect
	// unless a Redis addr is wired in by the caller — ephemeral namespaces
	// have no Redis option of their own today.
	QueryCacheTTL time.Duration
	// QueryCacheSemanticThreshold enables near-duplicate query-cache
	// matching for every namespace above this cosine similarity (default:
	// 0, disabled).
	QueryCacheSemanticThreshold float64
	// ANNThresholdBandPct enables latency-adaptive ANN-vs-exact banding for
	// every namespace (default: 0, disabled).
	ANNThresholdBandPct float64
}

type span struct{ start, end, pos int }

type namespace struct {
	db    *zenith.DB
	ndocs int
	spans map[string]map[string]span // doc id → analysed term → first span
	used  time.Time
	elem  *list.Element
}

// Server is an http.Handler factory plus the namespace table. Safe for concurrent use.
type Server struct {
	retired []*zenith.DB // dropped under mu, closed by unlockAndClose
	cfg Config
	ana *analysis.StandardAnalyzer
	mu  sync.Mutex
	ns  map[string]*namespace
	lru *list.List // front = most recently used; values are namespace names

	vectors vectorStore // embeddings Chroma clients sent with their documents
}

var nsName = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)

// New builds a Server, filling defaults.
func New(cfg Config) *Server {
	if cfg.TTL <= 0 {
		cfg.TTL = 10 * time.Minute
	}
	if cfg.MaxNS <= 0 {
		cfg.MaxNS = 200
	}
	if cfg.MaxBody <= 0 {
		cfg.MaxBody = 1 << 20
	}
	if cfg.MaxDocs <= 0 {
		cfg.MaxDocs = 2000
	}
	if cfg.MaxQueries <= 0 {
		cfg.MaxQueries = 300
	}
	if cfg.MaxBatch <= 0 {
		cfg.MaxBatch = 1000
	}
	if cfg.MaxLimit <= 0 {
		cfg.MaxLimit = 100
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	if cfg.Log == nil {
		cfg.Log = slog.Default()
	}
	return &Server{cfg: cfg, ana: analysis.NewStandardAnalyzer(), ns: map[string]*namespace{}, lru: list.New()}
}

// Handler returns the HTTP routes.
func (s *Server) Handler() http.Handler { return recoverHTTP(s.handler()) }

// recoverHTTP answers a panicking request with a 500. net/http would survive
// it, but only by dropping the connection without an answer.
func recoverHTTP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			v := recover()
			if v == nil {
				return
			}
			if v == http.ErrAbortHandler {
				panic(v)
			}
			slog.Error("sidecar: request panicked", "path", r.URL.Path, "panic", v, "stack", string(debug.Stack()))
			writeRouteErr(w, r, http.StatusInternalServerError, "internal", "internal error")
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) handler() http.Handler {
	mux := http.NewServeMux()
	s.Register(mux)
	if !s.cfg.LocalOnly && !s.cfg.NoWebPages {
		if s.cfg.Key != "" && len(s.cfg.CORSOrigins) > 0 {
			return cors(s.cfg.CORSOrigins, jsonMisses(mux))
		}
		return jsonMisses(mux)
	}
	routes := jsonMisses(mux)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !localRequest(r, !s.cfg.LocalOnly) {
			writeRouteErr(w, r, http.StatusForbidden, "refused", "refused: without --key this server answers no web page from elsewhere and no request addressed to it by a name that is not local; set a key")
			return
		}
		routes.ServeHTTP(w, r)
	})
}

// writeRouteErr answers, in the shape the path's clients read, a request no
// route handled.
func writeRouteErr(w http.ResponseWriter, r *http.Request, status int, code, msg string) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeChromaErr(w, status, msg)
		return
	}
	writeColErr(w, status, code, msg)
}

// jsonMisses makes the mux's plain-text 404 and 405 answers JSON.
func jsonMisses(mux *http.ServeMux) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, pattern := mux.Handler(r); pattern != "" {
			mux.ServeHTTP(w, r)
			return
		}
		miss := &missWriter{header: http.Header{}}
		mux.ServeHTTP(miss, r)
		switch miss.status {
		case http.StatusNotFound:
			writeRouteErr(w, r, miss.status, "not_found", "no such route: "+r.URL.Path)
		case http.StatusMethodNotAllowed:
			w.Header().Set("Allow", miss.header.Get("Allow"))
			writeRouteErr(w, r, miss.status, "method_not_allowed", r.Method+" is not allowed here")
		default:
			mux.ServeHTTP(w, r)
		}
	})
}

// missWriter keeps the status and headers of an answer and drops its body.
type missWriter struct {
	header http.Header
	status int
}

func (m *missWriter) Header() http.Header         { return m.header }
func (m *missWriter) Write(b []byte) (int, error) { return len(b), nil }
func (m *missWriter) WriteHeader(code int)        { m.status = code }

// embedDeadline is how long a request that embeds its body may take, in place
// of the server's read and write timeouts.
const embedDeadline = 30 * time.Minute

func untimed(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rc := http.NewResponseController(w)
		until := time.Now().Add(embedDeadline)
		_ = rc.SetReadDeadline(until)
		_ = rc.SetWriteDeadline(until)
		h(w, r)
	}
}

var errTrailingData = errors.New("data after the JSON value")

// decodeJSON reads exactly one JSON value.
func decodeJSON(dec *json.Decoder, v any) error {
	if err := dec.Decode(v); err != nil {
		return err
	}
	if _, err := dec.Token(); err != io.EOF {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			return err
		}
		return errTrailingData
	}
	return nil
}

// jsonProblem says what is wrong with a request body, naming the field.
func jsonProblem(err error) string {
	var typ *json.UnmarshalTypeError
	var syn *json.SyntaxError
	switch {
	case errors.Is(err, io.EOF):
		return "invalid JSON body: it is empty"
	case errors.Is(err, errTrailingData):
		return "invalid JSON body: " + errTrailingData.Error()
	case errors.As(err, &typ) && typ.Field != "":
		return fmt.Sprintf("invalid JSON body: field %q cannot be a %s", typ.Field, typ.Value)
	case errors.As(err, &typ):
		return "invalid JSON body: it cannot be a " + typ.Value
	case errors.As(err, &syn):
		return fmt.Sprintf("invalid JSON body: %v at byte %d", syn, syn.Offset)
	}
	return "invalid JSON body"
}

// localRequest reports whether r is addressed to this machine by a loopback
// name and, when a browser says where it comes from, comes from it too.
// network also lets it be addressed by an IP address or a private name, none of
// which a public web site can point at this server.
func localRequest(r *http.Request, network bool) bool {
	name := func(host string) string {
		if h, _, err := net.SplitHostPort(host); err == nil {
			host = h
		}
		return strings.ToLower(strings.Trim(host, "[]"))
	}
	local := func(host string) bool {
		host = name(host)
		if host == "localhost" || strings.HasSuffix(host, ".localhost") {
			return true
		}
		ip := net.ParseIP(host)
		return ip != nil && ip.IsLoopback()
	}
	private := func(host string) bool {
		host = name(host)
		return host != "" && (net.ParseIP(host) != nil || !strings.Contains(host, ".") ||
			strings.HasSuffix(host, ".local") || strings.HasSuffix(host, ".internal"))
	}
	if !local(r.Host) && !(network && private(r.Host)) {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	u, err := url.Parse(origin)
	return err == nil && local(u.Host)
}

// Register attaches every route this Server serves to mux: the ephemeral
// /v1/ns/* namespace routes, and, when Config.Collections is set, the
// persistent /v1/collections/* routes (collections_http.go).
func (s *Server) Register(mux *http.ServeMux) {
	route(mux, "GET /healthz", http.HandlerFunc(s.health))
	route(mux, "PUT /v1/ns/{ns}/docs", s.guard(untimed(s.putDocs)))
	route(mux, "POST /v1/ns/{ns}/search", s.guard(s.search))
	route(mux, "GET /v1/ns/{ns}/suggest", s.guard(s.suggestNS))
	route(mux, "GET /v1/ns/{ns}/facets", s.guard(s.facetsNS))
	route(mux, "DELETE /v1/ns/{ns}", s.guard(s.deleteNS))
	if s.cfg.Collections != nil {
		s.registerCollections(mux)
		s.registerChroma(mux)
	}
}

// namespaceOpts returns the zenith.Open options shared by every ephemeral
// namespace. Mirrors collections.Manager.openOpts's shape.
func (s *Server) namespaceOpts() []zenith.Option {
	opts := []zenith.Option{
		zenith.WithoutWordVectors(), zenith.WithLimit(s.cfg.MaxDocs),
		zenith.WithQueryCacheObserver(metrics.NewQueryCacheObserver()),
	}
	if s.cfg.QueryCacheSize > 0 {
		opts = append(opts, zenith.WithQueryCacheSize(s.cfg.QueryCacheSize))
	}
	if s.cfg.QueryCacheTTL > 0 {
		opts = append(opts, zenith.WithQueryCacheTTL(s.cfg.QueryCacheTTL))
	}
	if s.cfg.QueryCacheSemanticThreshold > 0 {
		opts = append(opts, zenith.WithQueryCacheSemanticThreshold(s.cfg.QueryCacheSemanticThreshold))
	}
	if s.cfg.ANNThresholdBandPct > 0 {
		opts = append(opts, zenith.WithANNThresholdBand(s.cfg.ANNThresholdBandPct))
	}
	if s.cfg.Embedder != nil {
		opts = append(opts, zenith.WithEmbedder(s.cfg.Embedder))
	} else {
		opts = append(opts, zenith.WithBM25Only())
	}
	return opts
}

// route registers h at pattern on mux, wrapped with metrics.Route so every
// HTTP route (ephemeral and, from collections_http.go, persistent) is
// counted and timed under the exact pattern string it was registered with.
func route(mux *http.ServeMux, pattern string, h http.Handler) {
	mux.Handle(pattern, metrics.Route(pattern, h))
}

// Run sweeps expired namespaces every interval until ctx is done.
func (s *Server) Run(ctx context.Context, interval time.Duration) {
	t := time.NewTicker(interval)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			func() {
				defer panics.Recover("sidecar: namespace sweep", nil)
				s.Sweep()
			}()
		}
	}
}

// Sweep closes namespaces idle for longer than TTL.
func (s *Server) Sweep() {
	s.mu.Lock()
	defer s.unlockAndClose()
	cutoff := s.cfg.Now().Add(-s.cfg.TTL)
	for name, n := range s.ns {
		if n.used.Before(cutoff) {
			s.dropLocked(name, "ttl")
		}
	}
}

// Close drops every namespace.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.unlockAndClose()
	for name := range s.ns {
		s.dropLocked(name, "shutdown")
	}
}

// unlockAndClose releases mu and then closes what dropLocked removed: closing
// waits for a namespace's searches, which must not stall the other namespaces.
func (s *Server) unlockAndClose() {
	old := s.retired
	s.retired = nil
	s.mu.Unlock()
	for _, db := range old {
		_ = db.Close()
	}
}

func (s *Server) dropLocked(name, reason string) {
	n, ok := s.ns[name]
	if !ok {
		return
	}
	delete(s.ns, name)
	s.lru.Remove(n.elem)
	s.retired = append(s.retired, n.db)
	metrics.NamespacesActive.Dec()
	metrics.NamespaceEvictionsTotal.WithLabelValues(reason).Inc()
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

func (s *Server) guard(h http.HandlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if s.cfg.Key != "" &&
			subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Zenith-Key")), []byte(s.cfg.Key)) != 1 {
			writeErr(w, http.StatusUnauthorized, "unauthorized")
			return
		}
		if !nsName.MatchString(r.PathValue("ns")) {
			writeErr(w, http.StatusBadRequest, "invalid namespace name")
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, s.cfg.MaxBody)
		h(w, r)
	})
}

// unknownField is encoding/json's complaint about a field v does not have.
const unknownField = "json: unknown field "

func decode(w http.ResponseWriter, r *http.Request, v any) bool {
	// Unknown fields are ignored here: /v1/ns clients send some.
	if err := decodeJSON(json.NewDecoder(r.Body), v); err != nil {
		var mbe *http.MaxBytesError
		if errors.As(err, &mbe) {
			writeErr(w, http.StatusRequestEntityTooLarge, "body too large")
		} else {
			writeErr(w, http.StatusBadRequest, jsonProblem(err))
		}
		return false
	}
	return true
}

func (s *Server) health(w http.ResponseWriter, _ *http.Request) {
	s.mu.Lock()
	n := len(s.ns)
	s.mu.Unlock()
	out := map[string]any{"status": "ok", "version": s.cfg.Version, "model": s.cfg.Model,
		"synonyms": s.cfg.Synonyms, "namespaces": n}
	if s.cfg.Collections != nil {
		total, open := s.cfg.Collections.Counts()
		out["collections"] = total
		out["collections_open"] = open
	}
	writeJSON(w, http.StatusOK, out)
}

type docIn struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// Attrs is optional metadata (string, number, bool, or an array of those —
	// never nested — values) that a search's "filter" can test. eq/in/range/
	// prefix/contains on an array-valued field mean "any element matches".
	Attrs map[string]any `json:"attrs,omitempty"`
}

func (s *Server) putDocs(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("ns")
	var req struct {
		Docs []docIn `json:"docs"`
	}
	if !decode(w, r, &req) {
		return
	}
	if len(req.Docs) == 0 || len(req.Docs) > s.cfg.MaxDocs {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("docs must contain 1..%d entries", s.cfg.MaxDocs))
		return
	}
	docs := make(map[string]string, len(req.Docs))
	attrs := make(map[string]zenith.Attrs)
	for _, d := range req.Docs {
		if d.ID == "" || strings.TrimSpace(d.Text) == "" {
			writeErr(w, http.StatusBadRequest, "every doc needs a non-empty id and text")
			return
		}
		if _, dup := docs[d.ID]; dup {
			writeErr(w, http.StatusBadRequest, "duplicate doc id")
			return
		}
		docs[d.ID] = d.Text
		if len(d.Attrs) > 0 {
			attrs[d.ID] = zenith.Attrs(d.Attrs)
		}
	}

	opts := s.namespaceOpts()
	start := time.Now()
	db, err := zenith.Open(":memory:", opts...)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, "open failed")
		return
	}
	if err := db.AddBatchWithAttrs(r.Context(), docs, attrs); err != nil {
		_ = db.Close()
		if errors.Is(err, zenith.ErrInvalidAttrs) {
			writeErr(w, http.StatusBadRequest, "attrs must be non-empty keys with string, number or bool values")
			return
		}
		if zenith.IsInvalidInput(err) {
			writeErr(w, http.StatusBadRequest, err.Error()) // names what was refused
			return
		}
		if errors.Is(err, zenith.ErrEmbedding) {
			writeErr(w, http.StatusBadGateway, err.Error())
			return
		}
		writeErr(w, http.StatusInternalServerError, "index failed")
		return
	}
	spans := make(map[string]map[string]span, len(docs))
	for id, text := range docs {
		spans[id] = firstSpans(s.ana, text)
	}

	s.mu.Lock()
	s.dropLocked(name, "replaced")
	for len(s.ns) >= s.cfg.MaxNS {
		oldest := s.lru.Back()
		s.dropLocked(oldest.Value.(string), "lru")
	}
	n := &namespace{db: db, ndocs: len(docs), spans: spans, used: s.cfg.Now()}
	n.elem = s.lru.PushFront(name)
	s.ns[name] = n
	s.unlockAndClose()
	metrics.NamespacesActive.Inc()

	s.cfg.Log.Info("namespace indexed", "ns", name, "docs", len(docs), "ms", time.Since(start).Milliseconds())
	writeJSON(w, http.StatusOK, map[string]int{"indexed": len(docs)})
}

func (s *Server) touch(name string) *namespace {
	s.mu.Lock()
	defer s.mu.Unlock()
	n, ok := s.ns[name]
	if !ok {
		return nil
	}
	n.used = s.cfg.Now()
	s.lru.MoveToFront(n.elem)
	return n
}

type queryIn struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

type termOut struct {
	Term    string `json:"term"`
	Matched string `json:"matched"`
	Dist    int    `json:"dist"`
	Synonym bool   `json:"synonym"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Pos     int    `json:"pos"`
}

type hitOut struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
	// Relevance (0-1) is how likely the hit truly answers the query.
	Relevance float64   `json:"relevance"`
	Lexical   float64   `json:"lexical"`
	Semantic  float64   `json:"semantic"`
	Terms     []termOut `json:"terms"`
	// Attrs is the document's metadata, omitted when it has none.
	Attrs map[string]any `json:"attrs,omitempty"`
	// Text is the matched passage (collections only).
	Text string `json:"text,omitempty"`
}

type queryOut struct {
	QueryTerms []string `json:"query_terms"`
	Hits       []hitOut `json:"hits"`
	// Facets is present only when the request asked for facets: per field,
	// value counts over every document the query matched (not just this
	// page), highest count first.
	Facets map[string][]facetOut `json:"facets,omitempty"`
	// IndexSemantic is set on a collection's single-query answer: false means
	// the search was by keywords only.
	IndexSemantic *bool `json:"semantic,omitempty"`
}

func (s *Server) search(w http.ResponseWriter, r *http.Request) {
	name := r.PathValue("ns")
	var req struct {
		Queries []queryIn `json:"queries"`
		// Query is the short form of one query; the answer is then that
		// query's result itself.
		Query string `json:"query"`
		Limit       int     `json:"limit"`
		MinSemantic float64 `json:"min_semantic"`
		// Filter restricts the search to documents whose attrs match; see
		// zenith.FilterFromJSON for the format.
		Filter json.RawMessage `json:"filter"`
		searchExtras
	}
	if !decode(w, r, &req) {
		return
	}
	searchOpts, facetFields, facetTopK, err := req.searchExtras.options()
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	if opt, ok, err := parseFilter(req.Filter); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	} else if ok {
		searchOpts = append(searchOpts, opt)
	}
	single := req.Query != ""
	if single {
		if len(req.Queries) > 0 {
			writeErr(w, http.StatusBadRequest, `give either "query" or "queries"`)
			return
		}
		req.Queries = []queryIn{{ID: "query", Text: req.Query}}
	}
	if len(req.Queries) == 0 || len(req.Queries) > s.cfg.MaxQueries {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf(`queries must contain 1..%d entries (or send one as {"query": "..."})`, s.cfg.MaxQueries))
		return
	}
	if msg := searchBounds(req.Limit, req.MinSemantic); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	seen := map[string]bool{}
	for _, q := range req.Queries {
		if q.ID == "" || strings.TrimSpace(q.Text) == "" || seen[q.ID] {
			writeErr(w, http.StatusBadRequest, "every query needs a unique id and non-empty text")
			return
		}
		seen[q.ID] = true
	}
	n := s.touch(name)
	if n == nil {
		writeErr(w, http.StatusNotFound, "unknown namespace")
		return
	}
	limit := req.Limit
	if limit <= 0 || limit > n.ndocs {
		limit = n.ndocs
	}

	start := time.Now()
	out := make(map[string]queryOut, len(req.Queries))
	spansFor := func(docID string) map[string]span { return n.spans[docID] }
	for _, q := range req.Queries {
		qStart := time.Now()
		res, facets, err := n.db.SearchWithFacets(r.Context(), q.Text, facetFields, facetTopK,
			append([]zenith.SearchOption{zenith.Explain(), zenith.Limit(req.Offset + limit)}, searchOpts...)...)
		metrics.NamespaceQueryDuration.Observe(time.Since(qStart).Seconds())
		metrics.NamespaceQueriesTotal.Inc()
		if err != nil {
			if errors.Is(err, zenith.ErrClosed) {
				writeErr(w, http.StatusNotFound, "namespace closed")
				return
			}
			if zenith.IsInvalidInput(err) {
				writeErr(w, http.StatusBadRequest, strings.TrimPrefix(err.Error(), "zenith: "))
				return
			}
			if errors.Is(err, zenith.ErrEmbedding) {
				writeErr(w, http.StatusBadGateway, err.Error())
				return
			}
			writeErr(w, http.StatusInternalServerError, "search failed")
			return
		}
		qo := buildQueryOut(skip(res, req.Offset), spansFor, req.MinSemantic)
		qo.Facets = facetsOut(facets)
		out[q.ID] = qo
	}
	s.cfg.Log.Info("namespace searched", "ns", name, "queries", len(req.Queries), "ms", time.Since(start).Milliseconds())
	if single {
		writeJSON(w, http.StatusOK, out["query"])
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"results": out})
}

// buildQueryOut converts raw Explain results into the wire shape, resolving
// each matched term's character span via spansFor (called at most once per
// document ID actually referenced by res, since callers that memoise it do
// the expensive lookup — GetDoc + AnalyzeSpans for collections — only once
// per document instead of once per matched term).
func buildQueryOut(res []zenith.Result, spansFor func(docID string) map[string]span, minSemantic float64) queryOut {
	qo := queryOut{QueryTerms: []string{}, Hits: []hitOut{}}
	for _, res1 := range res {
		sig := res1.Signals
		if sig == nil {
			continue
		}
		if len(qo.QueryTerms) == 0 && len(sig.QueryTerms) > 0 {
			qo.QueryTerms = sig.QueryTerms
		}
		spans := spansFor(res1.ID)
		terms := make([]termOut, 0, len(sig.Terms))
		for _, tm := range sig.Terms {
			sp, ok := spans[tm.Matched]
			if !ok {
				continue
			}
			terms = append(terms, termOut{tm.Term, tm.Matched, tm.Dist, tm.Synonym, sp.start, sp.end, sp.pos})
		}
		if len(terms) == 0 && sig.Semantic < minSemantic {
			continue
		}
		qo.Hits = append(qo.Hits, hitOut{ID: res1.ID, Score: res1.Score, Relevance: res1.Relevance,
			Lexical: sig.Lexical, Semantic: sig.Semantic, Terms: terms, Attrs: res1.Attrs})
	}
	return qo
}

// suggestNS serves GET /v1/ns/{ns}/suggest?q=<prefix>&n=<count>: indexed
// terms starting with the prefix (analysed/stemmed, lexicographic order — see
// zenith.DB.Suggest).
func (s *Server) suggestNS(w http.ResponseWriter, r *http.Request) {
	prefix, limit, err := suggestParams(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	n := s.touch(r.PathValue("ns"))
	if n == nil {
		writeErr(w, http.StatusNotFound, "unknown namespace")
		return
	}
	terms, err := n.db.Suggest(prefix, limit)
	if err != nil {
		if errors.Is(err, zenith.ErrClosed) {
			writeErr(w, http.StatusNotFound, "namespace closed")
			return
		}
		writeErr(w, http.StatusInternalServerError, "suggest failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"terms": terms})
}

// facetsNS serves GET /v1/ns/{ns}/facets?fields=a,b&top_k=<k>: per-value
// document counts over the whole namespace, with no query.
func (s *Server) facetsNS(w http.ResponseWriter, r *http.Request) {
	fields, topK, err := facetParams(r)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	n := s.touch(r.PathValue("ns"))
	if n == nil {
		writeErr(w, http.StatusNotFound, "unknown namespace")
		return
	}
	facets, err := n.db.Facets(fields, topK)
	if err != nil {
		if errors.Is(err, zenith.ErrClosed) {
			writeErr(w, http.StatusNotFound, "namespace closed")
			return
		}
		writeErr(w, http.StatusInternalServerError, "facets failed")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"facets": facetsOut(facets)})
}

func (s *Server) deleteNS(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.dropLocked(r.PathValue("ns"), "deleted")
	s.unlockAndClose()
	w.WriteHeader(http.StatusNoContent)
}
