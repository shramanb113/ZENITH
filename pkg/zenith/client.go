package zenith

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Client is a thin HTTP client for a running ZENITH sidecar's persistent
// collections API (internal/serve/sidecar's /v1/collections/* routes, documented
// in CLAUDE.md under "internal/serve/sidecar"). It is the supported way for an
// out-of-process application — in any language, but this is the Go
// convenience wrapper — to talk to ZENITH over the network instead of
// linking this package's embedded DB directly.
//
// A Client is safe for concurrent use by multiple goroutines; it holds no
// mutable state beyond its *http.Client.
type Client struct {
	baseURL string
	apiKey  string
	hc      *http.Client
}

// ClientOption configures optional Client behaviour.
type ClientOption func(*Client)

// WithHTTPClient overrides the *http.Client used for requests (default:
// http.DefaultClient). Use this to set timeouts, transports, or proxies.
func WithHTTPClient(hc *http.Client) ClientOption {
	return func(c *Client) {
		if hc != nil {
			c.hc = hc
		}
	}
}

// NewClient builds a Client for the sidecar at baseURL (e.g.
// "http://localhost:7700"). apiKey is sent as the X-Zenith-Key header on
// every request: pass the sidecar's admin key for management calls
// (create/list/delete collection, rotate-key), or a single collection's own
// key for data-plane calls scoped to that collection. Pass "" if the
// sidecar was started without --key.
func NewClient(baseURL, apiKey string, opts ...ClientOption) *Client {
	c := &Client{baseURL: strings.TrimRight(baseURL, "/"), apiKey: apiKey, hc: http.DefaultClient}
	for _, o := range opts {
		o(c)
	}
	return c
}

// APIError is returned for any non-2xx response from the sidecar. Code is
// the machine-readable error code from the JSON error body (see colErrBody
// in internal/serve/sidecar/collections_http.go), e.g. "not_found",
// "quota_exceeded", "invalid_request", "unauthorized".
type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	return fmt.Sprintf("zenith: sidecar returned %d (%s): %s", e.StatusCode, e.Code, e.Message)
}

// doJSON sends method+path with an optional JSON-encoded body and decodes a
// successful JSON response into out (which may be nil to discard the body).
func (c *Client) doJSON(ctx context.Context, method, path string, body, out any) error {
	var rdr io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return fmt.Errorf("zenith: encoding request body: %w", err)
		}
		rdr = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+path, rdr)
	if err != nil {
		return fmt.Errorf("zenith: building request: %w", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	return c.do(req, out)
}

// do attaches auth and decodes a successful JSON response into out (nil to
// discard the body); req's own Content-Type, if any, is left untouched, so
// callers sending a non-JSON body (e.g. IngestFile's multipart form) set it
// before calling this.
func (c *Client) do(req *http.Request, out any) error {
	if c.apiKey != "" {
		req.Header.Set("X-Zenith-Key", c.apiKey)
	}
	resp, err := c.hc.Do(req)
	if err != nil {
		return fmt.Errorf("zenith: request failed: %w", err)
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return fmt.Errorf("zenith: reading response: %w", err)
	}
	if resp.StatusCode >= 300 {
		var eb struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		_ = json.Unmarshal(data, &eb)
		return &APIError{StatusCode: resp.StatusCode, Code: eb.Code, Message: eb.Error}
	}
	if out == nil || len(data) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("zenith: decoding response: %w", err)
	}
	return nil
}

// CollectionInfo is a point-in-time snapshot of one collection's state, the
// same shape as internal/serve/collections.Info.
type CollectionInfo struct {
	ID            string    `json:"id"`
	Embedder      string    `json:"embedder"`
	CreatedAt     time.Time `json:"created_at"`
	LastUsed      time.Time `json:"last_used,omitempty"`
	DocCount      int       `json:"doc_count"`
	DocCountExact bool      `json:"doc_count_exact"`
	MaxDocs       int       `json:"max_docs"`
	MaxBodyBytes  int64     `json:"max_body_bytes"`
	Open          bool      `json:"open"`
	DiskBytes     int64     `json:"disk_bytes,omitempty"`
	WALBytes      int64     `json:"wal_bytes,omitempty"`
}

// CreateCollectionOptions configures CreateCollection. Zero values take the
// sidecar's configured defaults.
type CreateCollectionOptions struct {
	MaxDocs      int
	MaxBodyBytes int64
}

// CreateCollection creates a new persistent collection and returns its info
// plus a freshly generated API key (returned only once — the sidecar never
// stores the plaintext key). Requires the admin key.
func (c *Client) CreateCollection(ctx context.Context, id string, opts CreateCollectionOptions) (CollectionInfo, string, error) {
	body := map[string]any{"id": id}
	if opts.MaxDocs > 0 {
		body["max_docs"] = opts.MaxDocs
	}
	if opts.MaxBodyBytes > 0 {
		body["max_body_bytes"] = opts.MaxBodyBytes
	}
	var resp struct {
		CollectionInfo
		Key string `json:"key"`
	}
	if err := c.doJSON(ctx, http.MethodPost, "/v1/collections", body, &resp); err != nil {
		return CollectionInfo{}, "", err
	}
	return resp.CollectionInfo, resp.Key, nil
}

// ListCollections returns every collection's info, sorted by ID. Requires
// the admin key.
func (c *Client) ListCollections(ctx context.Context) ([]CollectionInfo, error) {
	var resp struct {
		Collections []CollectionInfo `json:"collections"`
	}
	if err := c.doJSON(ctx, http.MethodGet, "/v1/collections", nil, &resp); err != nil {
		return nil, err
	}
	return resp.Collections, nil
}

// DeleteCollection permanently deletes a collection and its documents.
// Requires the admin key.
func (c *Client) DeleteCollection(ctx context.Context, id string) error {
	return c.doJSON(ctx, http.MethodDelete, "/v1/collections/"+url.PathEscape(id), nil, nil)
}

// StatCollection returns one collection's current info, including
// disk/WAL size. Works with the admin key or the collection's own key.
func (c *Client) StatCollection(ctx context.Context, id string) (CollectionInfo, error) {
	var info CollectionInfo
	err := c.doJSON(ctx, http.MethodGet, "/v1/collections/"+url.PathEscape(id)+"/stats", nil, &info)
	return info, err
}

// RotateKey replaces a collection's API key and returns the new plaintext
// key. The old key stops working immediately. Requires the admin key.
func (c *Client) RotateKey(ctx context.Context, id string) (string, error) {
	var resp struct {
		Key string `json:"key"`
	}
	err := c.doJSON(ctx, http.MethodPost, "/v1/collections/"+url.PathEscape(id)+"/rotate-key", nil, &resp)
	return resp.Key, err
}

// Document is one document to upsert via UpsertDocuments.
type Document struct {
	ID    string `json:"id"`
	Text  string `json:"text"`
	Attrs Attrs  `json:"attrs,omitempty"`
}

// UpsertResult reports the outcome of UpsertDocuments.
type UpsertResult struct {
	Upserted int `json:"upserted"`
	New      int `json:"new"`
	DocCount int `json:"doc_count"`
}

// UpsertDocuments adds or replaces up to the sidecar's configured batch
// limit of documents in one call. Works with the admin key or the
// collection's own key.
func (c *Client) UpsertDocuments(ctx context.Context, collectionID string, docs []Document) (UpsertResult, error) {
	if len(docs) == 0 {
		return UpsertResult{}, errors.New("zenith: UpsertDocuments requires at least one document")
	}
	var res UpsertResult
	path := "/v1/collections/" + url.PathEscape(collectionID) + "/docs"
	err := c.doJSON(ctx, http.MethodPut, path, map[string]any{"docs": docs}, &res)
	return res, err
}

// IngestFile uploads the file at filePath (a .pdf or image — the same
// extensions `zenith index` extracts: .jpg/.jpeg/.png/.gif/.bmp/.webp/.tiff/
// .tif) to the sidecar's /v1/collections/{id}/ingest route, which runs it
// through the server-side PDF/image extractors and upserts the resulting
// chunks under docID (e.g. "doc1#p1#c0" for a PDF page chunk).
// attrs (nil for none) is applied to every resulting chunk. This is the
// counterpart to UpsertDocuments for raw files: UpsertDocuments only
// accepts text a caller has already extracted itself. Works with the admin
// key or the collection's own key.
func (c *Client) IngestFile(ctx context.Context, collectionID, docID, filePath string, attrs Attrs) (UpsertResult, error) {
	f, err := os.Open(filePath)
	if err != nil {
		return UpsertResult{}, fmt.Errorf("zenith: opening %s: %w", filePath, err)
	}
	defer f.Close()

	var body bytes.Buffer
	mw := multipart.NewWriter(&body)
	if err := mw.WriteField("id", docID); err != nil {
		return UpsertResult{}, fmt.Errorf("zenith: building upload: %w", err)
	}
	if len(attrs) > 0 {
		b, err := json.Marshal(attrs)
		if err != nil {
			return UpsertResult{}, fmt.Errorf("zenith: encoding attrs: %w", err)
		}
		if err := mw.WriteField("attrs", string(b)); err != nil {
			return UpsertResult{}, fmt.Errorf("zenith: building upload: %w", err)
		}
	}
	fw, err := mw.CreateFormFile("file", filepath.Base(filePath))
	if err != nil {
		return UpsertResult{}, fmt.Errorf("zenith: building upload: %w", err)
	}
	if _, err := io.Copy(fw, f); err != nil {
		return UpsertResult{}, fmt.Errorf("zenith: reading %s: %w", filePath, err)
	}
	if err := mw.Close(); err != nil {
		return UpsertResult{}, fmt.Errorf("zenith: building upload: %w", err)
	}

	path := "/v1/collections/" + url.PathEscape(collectionID) + "/ingest"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, &body)
	if err != nil {
		return UpsertResult{}, fmt.Errorf("zenith: building request: %w", err)
	}
	req.Header.Set("Content-Type", mw.FormDataContentType())

	var res UpsertResult
	err = c.do(req, &res)
	return res, err
}

// GetDocument fetches one document's full text by ID.
func (c *Client) GetDocument(ctx context.Context, collectionID, docID string) (string, error) {
	var resp struct {
		Text string `json:"text"`
	}
	path := "/v1/collections/" + url.PathEscape(collectionID) + "/docs/" + url.PathEscape(docID)
	err := c.doJSON(ctx, http.MethodGet, path, nil, &resp)
	return resp.Text, err
}

// DeleteDocument deletes one document by ID. Deleting a nonexistent
// document returns a *APIError with Code "doc_not_found".
func (c *Client) DeleteDocument(ctx context.Context, collectionID, docID string) error {
	path := "/v1/collections/" + url.PathEscape(collectionID) + "/docs/" + url.PathEscape(docID)
	return c.doJSON(ctx, http.MethodDelete, path, nil, nil)
}

// SearchQuery is one named query in a Search call. Running several queries
// in one call lets the sidecar amortise per-document work (span resolution)
// across them.
type SearchQuery struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// SearchTerm records how one analysed query term was matched in a result's
// document, including its character span in the original text.
type SearchTerm struct {
	Term    string `json:"term"`
	Matched string `json:"matched"`
	Dist    int    `json:"dist"`
	Synonym bool   `json:"synonym"`
	Start   int    `json:"start"`
	End     int    `json:"end"`
	Pos     int    `json:"pos"`
}

// SearchHit is one matched document.
type SearchHit struct {
	ID    string  `json:"id"`
	Score float64 `json:"score"`
	// Relevance (0 to 1) is how likely the hit truly answers the query.
	Relevance float64      `json:"relevance"`
	Lexical   float64      `json:"lexical"`
	Semantic  float64      `json:"semantic"`
	Terms     []SearchTerm `json:"terms"`
	// Attrs is the document's metadata, nil when it has none.
	Attrs Attrs `json:"attrs,omitempty"`
	// Text is the matched passage.
	Text string `json:"text,omitempty"`
}

// SearchResult is the result of one SearchQuery. Facets is present only
// when the request used WithSearchFacets.
type SearchResult struct {
	QueryTerms []string    `json:"query_terms"`
	Hits       []SearchHit `json:"hits"`
	Facets     Facets      `json:"facets,omitempty"`
}

// collectionSearchRequest is the wire shape of POST .../search, matching
// the request struct decoded in internal/serve/sidecar/collections_http.go's
// searchCollection (queries/limit/min_semantic/filter) plus the shared
// searchExtras fields from internal/serve/sidecar/search_opts.go (offset,
// weights, sort, facets) — both namespace and collection search accept all
// of these; this client only talks to the collection endpoint.
type collectionSearchRequest struct {
	Queries     []SearchQuery   `json:"queries"`
	Limit       int             `json:"limit,omitempty"`
	MinSemantic float64         `json:"min_semantic,omitempty"`
	Filter      json.RawMessage `json:"filter,omitempty"`
	Offset      int             `json:"offset,omitempty"`
	Weights     *searchWeights  `json:"weights,omitempty"`
	Sort        *searchSort     `json:"sort,omitempty"`
	Facets      *searchFacets   `json:"facets,omitempty"`
}

type searchWeights struct {
	Vector   float64 `json:"vector,omitempty"`
	Phonetic float64 `json:"phonetic,omitempty"`
	RRFK     float64 `json:"rrf_k,omitempty"`
}

type searchSort struct {
	Field string `json:"field"`
	Desc  bool   `json:"desc"`
}

type searchFacets struct {
	Fields []string `json:"fields"`
	TopK   int      `json:"top_k,omitempty"`
}

// CollectionSearchOption configures a Search call.
type CollectionSearchOption func(*collectionSearchRequest)

// WithSearchLimit caps the number of hits returned per query (sidecar
// default: 10; sidecar-side max is configurable, default 100).
func WithSearchLimit(n int) CollectionSearchOption {
	return func(r *collectionSearchRequest) { r.Limit = n }
}

// WithMinSemantic drops hits with no matched lexical term and a semantic
// score below threshold.
func WithMinSemantic(threshold float64) CollectionSearchOption {
	return func(r *collectionSearchRequest) { r.MinSemantic = threshold }
}

// WithSearchFilter restricts results to documents whose attrs match f (see
// Eq, In, Range, Prefix, Contains, Exists, And, Or, Not, and FilterFromJSON).
func WithSearchFilter(f Filter) CollectionSearchOption {
	return func(r *collectionSearchRequest) {
		if b, err := f.JSON(); err == nil {
			r.Filter = b
		}
	}
}

// WithSearchOffset skips the first n hits per query (the page is still
// fetched as offset+limit server-side, then trimmed).
func WithSearchOffset(n int) CollectionSearchOption {
	return func(r *collectionSearchRequest) { r.Offset = n }
}

// WithSearchWeights overrides the per-call ranking weights (RRF vector-list
// weight, phonetic match weight, RRF k constant); a zero argument keeps that
// weight's collection default. Mirrors zenith.WithWeights for the
// library-direct path.
func WithSearchWeights(vector, phonetic, rrfK float64) CollectionSearchOption {
	return func(r *collectionSearchRequest) {
		r.Weights = &searchWeights{Vector: vector, Phonetic: phonetic, RRFK: rrfK}
	}
}

// WithSearchSort orders results by the named attribute instead of score, as
// zenith.SortBy does for the library-direct path.
func WithSearchSort(field string, desc bool) CollectionSearchOption {
	return func(r *collectionSearchRequest) { r.Sort = &searchSort{Field: field, Desc: desc} }
}

// WithSearchFacets requests per-value document counts over each query's
// matches for the named attribute fields (topK <= 0 uses the sidecar's
// default of 10). Results land in SearchResult.Facets.
func WithSearchFacets(fields []string, topK int) CollectionSearchOption {
	return func(r *collectionSearchRequest) { r.Facets = &searchFacets{Fields: fields, TopK: topK} }
}

// Search runs one or more named queries against a collection and returns a
// map keyed by each query's ID. Works with the admin key or the
// collection's own key.
func (c *Client) Search(ctx context.Context, collectionID string, queries []SearchQuery, opts ...CollectionSearchOption) (map[string]SearchResult, error) {
	if len(queries) == 0 {
		return nil, errors.New("zenith: Search requires at least one query")
	}
	req := collectionSearchRequest{Queries: queries}
	for _, o := range opts {
		o(&req)
	}
	var resp struct {
		Results map[string]SearchResult `json:"results"`
	}
	path := "/v1/collections/" + url.PathEscape(collectionID) + "/search"
	if err := c.doJSON(ctx, http.MethodPost, path, req, &resp); err != nil {
		return nil, err
	}
	return resp.Results, nil
}

// Suggest returns indexed terms starting with prefix (analysed/stemmed,
// lexicographic order), n <= 0 uses the sidecar's default count. Works with
// the admin key or the collection's own key.
func (c *Client) Suggest(ctx context.Context, collectionID, prefix string, n int) ([]string, error) {
	q := url.Values{"q": {prefix}}
	if n > 0 {
		q.Set("n", strconv.Itoa(n))
	}
	var resp struct {
		Terms []string `json:"terms"`
	}
	path := "/v1/collections/" + url.PathEscape(collectionID) + "/suggest?" + q.Encode()
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Terms, nil
}

// Facets returns per-value document counts over the whole collection (no
// query) for the named attribute fields; topK <= 0 uses the sidecar's
// default of 10. Works with the admin key or the collection's own key.
func (c *Client) Facets(ctx context.Context, collectionID string, fields []string, topK int) (Facets, error) {
	if len(fields) == 0 {
		return nil, errors.New("zenith: Facets requires at least one field")
	}
	q := url.Values{"fields": {strings.Join(fields, ",")}}
	if topK > 0 {
		q.Set("top_k", strconv.Itoa(topK))
	}
	var resp struct {
		Facets Facets `json:"facets"`
	}
	path := "/v1/collections/" + url.PathEscape(collectionID) + "/facets?" + q.Encode()
	if err := c.doJSON(ctx, http.MethodGet, path, nil, &resp); err != nil {
		return nil, err
	}
	return resp.Facets, nil
}
