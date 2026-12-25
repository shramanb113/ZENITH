package server

import (
	"math"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"

	"github.com/shramanb113/ZENITH/gen/go/zenithproto"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/ingest/pdf"
	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
	"github.com/shramanb113/ZENITH/pkg/zenith"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"
)

// Store is what the gRPC service needs from an index. *zenith.DB satisfies
// it, so durability, recovery and atomic batches are the library's, not this
// package's.
type Store interface {
	AddWithAttrs(ctx context.Context, id, text string, attrs zenith.Attrs) error
	AddTransactionWithAttrs(ctx context.Context, docs map[string]string, attrs map[string]zenith.Attrs) error
	RemoveBatch(ctx context.Context, ids []string) error
	AddFile(ctx context.Context, path string, opts ...zenith.FileOption) (int, error)
	Delete(ctx context.Context, id string) error
	Get(id string) (text string, found bool, err error)
	GetAttrs(id string) (zenith.Attrs, error)
	SearchWithFacets(ctx context.Context, query string, facetFields []string, topK int, opts ...zenith.SearchOption) ([]zenith.Result, zenith.Facets, error)
	Facets(fields []string, topK int) (zenith.Facets, error)
	Suggest(prefix string, n int) ([]string, error)
}

var _ Store = (*zenith.DB)(nil)

// PDFIndexer serves IndexPDF. FileIndexer is the real one.
type PDFIndexer interface {
	Index(ctx context.Context, docID, filePath string, attrs map[string]any) (int, error)
}

// ZenithServer implements zenithproto.SearchServiceServer.
type ZenithServer struct {
	zenithproto.UnimplementedSearchServiceServer
	DB Store
	// PDFIndexer serves IndexPDF; nil makes IndexPDF return UNIMPLEMENTED.
	PDFIndexer PDFIndexer
	Logger     *activitylog.Logger
}

func (s *ZenithServer) logger() *activitylog.Logger {
	if s.Logger == nil {
		return activitylog.Noop()
	}
	return s.Logger
}

func (s *ZenithServer) IndexDocuments(
	ctx context.Context,
	req *zenithproto.IndexRequest,
) (*zenithproto.IndexResponse, error) {
	if req.GetId() == "" {
		return &zenithproto.IndexResponse{
			Status:  false,
			Message: "document id must not be empty",
		}, status.Error(codes.InvalidArgument, "document id must not be empty")
	}
	if req.GetData() == "" {
		return &zenithproto.IndexResponse{
			Status:  false,
			Message: "document data must not be empty",
		}, status.Error(codes.InvalidArgument, "document data must not be empty")
	}

	attrs, err := attrsFromProto(req.GetAttrs())
	if err != nil {
		return &zenithproto.IndexResponse{Status: false, Message: err.Error()}, status.Error(codes.InvalidArgument, err.Error())
	}
	if err = s.DB.AddWithAttrs(ctx, req.GetId(), req.GetData(), zenith.Attrs(index.AttrsToAny(attrs))); err != nil {
		if isInvalidInput(err) {
			return &zenithproto.IndexResponse{Status: false, Message: err.Error()}, status.Error(codes.InvalidArgument, err.Error())
		}
		slog.Error("Failed to index document", "id", req.GetId(), "error", err)
		msg := fmt.Sprintf("indexing failed: %v", err)
		return &zenithproto.IndexResponse{
			Status:  false,
			Message: msg,
		}, status.Error(serverCode(err), msg)
	}

	slog.Info("Document indexed", "id", req.GetId())
	return &zenithproto.IndexResponse{
		Status:  true,
		Message: fmt.Sprintf("document %s indexed successfully", req.GetId()),
	}, nil
}

func (s *ZenithServer) Search(
	ctx context.Context,
	req *zenithproto.SearchRequest,
) (*zenithproto.SearchResponse, error) {
	for _, f := range req.GetFacetFields() {
		if f == "" {
			return nil, status.Error(codes.InvalidArgument, "facet_fields must not contain an empty name")
		}
	}
	if req.GetFacetTopK() < 0 {
		return nil, status.Error(codes.InvalidArgument, "facet_top_k must not be negative")
	}
	facetTopK := int(req.GetFacetTopK())
	if facetTopK == 0 {
		facetTopK = zenith.DefaultFacetTopK
	}

	if req.GetQuery() == "" {
		// An empty query is only meaningful as a corpus-wide facet request.
		if len(req.GetFacetFields()) == 0 {
			return nil, status.Error(codes.InvalidArgument, "query must not be empty")
		}
		if req.GetFilter() != nil {
			return nil, status.Error(codes.InvalidArgument, "filter needs a query: corpus-wide facets (empty query) count every live document")
		}
		facets, err := s.DB.Facets(req.GetFacetFields(), facetTopK)
		if err != nil {
			return nil, status.Errorf(codes.InvalidArgument, "facets: %v", err)
		}
		return &zenithproto.SearchResponse{Facets: facetsToProto(req.GetFacetFields(), facets)}, nil
	}

	weights := index.Weights{
		Vector:   req.GetVectorWeight(),
		Phonetic: req.GetPhoneticWeight(),
		RRF:      req.GetRrfK(),
	}
	if err := weights.Validate(); err != nil {
		return nil, status.Errorf(codes.InvalidArgument, "invalid ranking weights: %v", err)
	}

	if req.GetLimit() < 0 || req.GetOffset() < 0 {
		return nil, status.Error(codes.InvalidArgument, "limit and offset must not be negative")
	}
	limit := int(req.GetLimit())
	if limit == 0 {
		limit = defaultSearchLimit
	}
	offset := int(req.GetOffset())
	opts := []zenith.SearchOption{
		zenith.Limit(offset + limit),
		zenith.WithWeights(weights.Vector, weights.Phonetic, weights.RRF),
	}
	if req.MinRelevance != nil {
		mr := req.GetMinRelevance()
		if math.IsNaN(mr) || mr < 0 || mr > 1 {
			return nil, status.Error(codes.InvalidArgument, "min_relevance must be between 0 and 1")
		}
		if mr > 0 {
			opts = append(opts, zenith.MinRelevance(mr))
		}
	}
	if req.GetSortField() != "" {
		opts = append(opts, zenith.SortBy(req.GetSortField(), req.GetSortDesc()))
	}
	if req.GetFilter() != nil {
		f, ferr := filterFromProto(req.GetFilter())
		if ferr != nil {
			return nil, status.Errorf(codes.InvalidArgument, "invalid filter: %v", ferr)
		}
		opts = append(opts, zenith.WithFilter(f))
	}
	// Facets describe the whole fused candidate list, not just the page.
	results, facets, err := s.DB.SearchWithFacets(ctx, req.GetQuery(), req.GetFacetFields(), facetTopK, opts...)
	if err != nil {
		if isInvalidInput(err) {
			return nil, status.Errorf(codes.InvalidArgument, "%v", err)
		}
		slog.Error("Search failed", "query", req.GetQuery(), "error", err)
		return nil, status.Errorf(serverCode(err), "search failed: %v", err)
	}
	var protoFacets []*zenithproto.FacetResult
	if len(req.GetFacetFields()) > 0 {
		protoFacets = facetsToProto(req.GetFacetFields(), facets)
	}

	if offset >= len(results) {
		results = nil
	} else {
		results = results[offset:]
	}
	protoResults := make([]*zenithproto.SearchResult, 0, len(results))
	for _, r := range results {
		text, _, _ := s.DB.Get(r.ID)
		protoResults = append(protoResults, &zenithproto.SearchResult{
			Id:           r.ID,
			Score:        r.Score,
			Relevance:    r.Relevance,
			Fields:       chunkFields(r.ID, r.Attrs),
			OriginalText: text,
			Attrs:        attrsToProto(r.Attrs),
		})
	}

	s.logger().Log("SEARCH", fmt.Sprintf("%q -> %d results", req.GetQuery(), len(protoResults)))

	slog.Info("Search complete", "query", req.GetQuery(), "hits", len(protoResults))
	return &zenithproto.SearchResponse{Results: protoResults, Facets: protoFacets}, nil
}


// facetsToProto flattens facets into one FacetResult per (field, value),
// grouped by field in the order fields lists them (each field once).
func facetsToProto(fields []string, f zenith.Facets) []*zenithproto.FacetResult {
	var out []*zenithproto.FacetResult
	done := make(map[string]bool, len(fields))
	for _, field := range fields {
		if done[field] {
			continue
		}
		done[field] = true
		for _, c := range f[field] {
			if pv := anyToProto(c.Value); pv != nil {
				out = append(out, &zenithproto.FacetResult{Field: field, Value: pv, Count: int64(c.Count)})
			}
		}
	}
	return out
}

func (s *ZenithServer) IndexPDF(
	ctx context.Context,
	req *zenithproto.IndexPDFRequest,
) (*zenithproto.IndexPDFResponse, error) {
	if req.GetDocumentId() == "" {
		return &zenithproto.IndexPDFResponse{Status: false, Message: "document_id must not be empty"},
			status.Error(codes.InvalidArgument, "document_id must not be empty")
	}
	if req.GetFilePath() == "" {
		return &zenithproto.IndexPDFResponse{Status: false, Message: "file_path must not be empty"},
			status.Error(codes.InvalidArgument, "file_path must not be empty")
	}
	if s.PDFIndexer == nil {
		return &zenithproto.IndexPDFResponse{Status: false, Message: "PDF indexing is not configured on this server"},
			status.Error(codes.Unimplemented, "PDF indexing is not configured on this server")
	}
	attrs, err := attrsFromProto(req.GetAttrs())
	if err != nil {
		return &zenithproto.IndexPDFResponse{Status: false, Message: err.Error()}, status.Error(codes.InvalidArgument, err.Error())
	}

	count, err := s.PDFIndexer.Index(ctx, req.GetDocumentId(), req.GetFilePath(), index.AttrsToAny(attrs))
	if err != nil {
		slog.Error("PDF indexing failed", "id", req.GetDocumentId(), "path", req.GetFilePath(), "error", err)
		code, why := pdfFailure(err)
		msg := "pdf indexing failed: " + why
		return &zenithproto.IndexPDFResponse{Status: false, Message: msg},
			status.Error(code, msg)
	}

	slog.Info("PDF indexed", "id", req.GetDocumentId(), "chunks", count)
	return &zenithproto.IndexPDFResponse{
		Status:        true,
		Message:       fmt.Sprintf("indexed %d chunks from %s", count, req.GetFilePath()),
		ChunksIndexed: int32(count),
	}, nil
}

func (s *ZenithServer) GetDocument(
	ctx context.Context,
	req *zenithproto.GetDocumentRequest,
) (*zenithproto.GetDocumentResponse, error) {
	if req.GetId() == "" {
		return nil, status.Error(codes.InvalidArgument, "id must not be empty")
	}

	text, found, err := s.DB.Get(req.GetId())
	if err != nil {
		return nil, status.Errorf(codes.Internal, "get failed: %v", err)
	}
	if !found {
		return &zenithproto.GetDocumentResponse{Found: false, Id: req.GetId()}, nil
	}
	attrs, _ := s.DB.GetAttrs(req.GetId())
	return &zenithproto.GetDocumentResponse{
		Found: true, Id: req.GetId(), Text: text, Attrs: attrsToProto(attrs),
	}, nil
}

func (s *ZenithServer) DeleteDocument(
	ctx context.Context,
	req *zenithproto.DeleteDocumentRequest,
) (*zenithproto.DeleteDocumentResponse, error) {
	if req.GetId() == "" {
		return &zenithproto.DeleteDocumentResponse{Status: false, Message: "id must not be empty"},
			status.Error(codes.InvalidArgument, "id must not be empty")
	}

	if err := s.DB.Delete(ctx, req.GetId()); err != nil {
		msg := fmt.Sprintf("delete failed: %v", err)
		code := codes.Internal
		if zenith.IsInvalidInput(err) {
			code = codes.InvalidArgument
		}
		return &zenithproto.DeleteDocumentResponse{Status: false, Message: msg}, status.Error(code, msg)
	}

	s.logger().Log("DELETE", req.GetId())

	slog.Info("Document deleted", "id", req.GetId())
	return &zenithproto.DeleteDocumentResponse{
		Status:  true,
		Message: fmt.Sprintf("document %s deleted", req.GetId()),
	}, nil
}

// IndexBatch indexes every document atomically: each one is validated
// exactly as IndexDocuments validates a single document, then all of them are
// staged into one storage transaction and committed together — either every
// document is durably indexed or none is.
func (s *ZenithServer) IndexBatch(
	ctx context.Context,
	req *zenithproto.IndexBatchRequest,
) (*zenithproto.IndexBatchResponse, error) {
	fail := func(code codes.Code, msg string) (*zenithproto.IndexBatchResponse, error) {
		return &zenithproto.IndexBatchResponse{Status: false, Message: msg}, status.Error(code, msg)
	}
	if len(req.GetDocs()) == 0 {
		return fail(codes.InvalidArgument, "docs must not be empty")
	}
	docs := make(map[string]string, len(req.GetDocs()))
	docAttrs := make(map[string]zenith.Attrs)
	for i, d := range req.GetDocs() {
		if d.GetId() == "" {
			return fail(codes.InvalidArgument, fmt.Sprintf("docs[%d]: document id must not be empty", i))
		}
		if d.GetData() == "" {
			return fail(codes.InvalidArgument, fmt.Sprintf("docs[%d] (%q): document data must not be empty", i, d.GetId()))
		}
		attrs, err := attrsFromProto(d.GetAttrs())
		if err != nil {
			return fail(codes.InvalidArgument, fmt.Sprintf("docs[%d] (%q): %v", i, d.GetId(), err))
		}
		docs[d.GetId()] = d.GetData()
		if len(attrs) > 0 {
			docAttrs[d.GetId()] = zenith.Attrs(index.AttrsToAny(attrs))
		}
	}

	if err := s.DB.AddTransactionWithAttrs(ctx, docs, docAttrs); err != nil {
		if isInvalidInput(err) {
			return fail(codes.InvalidArgument, err.Error())
		}
		slog.Error("Atomic batch index failed", "docs", len(docs), "error", err)
		return fail(serverCode(err), fmt.Sprintf("batch indexing failed: %v", err))
	}

	s.logger().Log("INDEX", fmt.Sprintf("%d documents (atomic batch)", len(docs)))
	slog.Info("Documents indexed atomically", "docs", len(docs))
	return &zenithproto.IndexBatchResponse{
		Status:  true,
		Message: fmt.Sprintf("%d documents indexed atomically", len(docs)),
		Indexed: int32(len(docs)),
	}, nil
}

// DeleteBatch removes every id atomically (one storage transaction). Like
// DeleteDocument, deleting an id that does not exist is not an error.
func (s *ZenithServer) DeleteBatch(
	ctx context.Context,
	req *zenithproto.DeleteBatchRequest,
) (*zenithproto.DeleteBatchResponse, error) {
	fail := func(code codes.Code, msg string) (*zenithproto.DeleteBatchResponse, error) {
		return &zenithproto.DeleteBatchResponse{Status: false, Message: msg}, status.Error(code, msg)
	}
	if len(req.GetIds()) == 0 {
		return fail(codes.InvalidArgument, "ids must not be empty")
	}
	for i, id := range req.GetIds() {
		if id == "" {
			return fail(codes.InvalidArgument, fmt.Sprintf("ids[%d] must not be empty", i))
		}
	}

	// Count what is there, not what was asked for.
	found := map[string]bool{}
	for _, id := range req.GetIds() {
		if _, ok, _ := s.DB.Get(id); ok {
			found[id] = true
		}
	}
	if err := s.DB.RemoveBatch(ctx, req.GetIds()); err != nil {
		if isInvalidInput(err) {
			return fail(codes.InvalidArgument, err.Error())
		}
		slog.Error("Atomic batch delete failed", "ids", len(req.GetIds()), "error", err)
		return fail(codes.Internal, fmt.Sprintf("batch delete failed: %v", err))
	}

	s.logger().Log("DELETE", fmt.Sprintf("%d documents (atomic batch)", len(found)))
	slog.Info("Documents deleted atomically", "ids", len(req.GetIds()))
	return &zenithproto.DeleteBatchResponse{
		Status:  true,
		Message: fmt.Sprintf("%d documents deleted atomically", len(found)),
		Deleted: int32(len(found)),
	}, nil
}

// Suggest returns indexed terms starting with a prefix. See
// index.Engine.Suggest for what the terms are (analysed and stemmed, in
// lexicographic order — not frequency-ranked surface forms).
func (s *ZenithServer) Suggest(
	ctx context.Context,
	req *zenithproto.SuggestRequest,
) (*zenithproto.SuggestResponse, error) {
	if req.GetPrefix() == "" {
		return nil, status.Error(codes.InvalidArgument, "prefix must not be empty")
	}
	if req.GetLimit() < 0 {
		return nil, status.Error(codes.InvalidArgument, "limit must not be negative")
	}
	terms, err := s.DB.Suggest(req.GetPrefix(), int(req.GetLimit()))
	if err != nil {
		return nil, status.Errorf(codes.Internal, "suggest failed: %v", err)
	}
	return &zenithproto.SuggestResponse{Terms: terms}, nil
}

// defaultSearchLimit mirrors pkg/zenith's default page size so the gRPC and
// embedded-library surfaces behave the same way when no limit is given.
const defaultSearchLimit = 10

// isInvalidInput reports whether err is the caller's fault (a bad id, text or
// attribute) rather than the server's.
func isInvalidInput(err error) bool { return zenith.IsInvalidInput(err) }

// serverCode is the status of a failure that is not the caller's: Unavailable,
// which invites a retry, when the embedding server did not answer.
func serverCode(err error) codes.Code {
	if errors.Is(err, zenith.ErrEmbedding) {
		return codes.Unavailable
	}
	return codes.Internal
}

// pdfFailure maps an IndexPDF error to a status, without the server's paths.
func pdfFailure(err error) (codes.Code, string) {
	switch {
	case errors.Is(err, pdf.ErrOutsideRoot):
		return codes.PermissionDenied, "the path is outside the server's PDF directory"
	case errors.Is(err, fs.ErrNotExist):
		return codes.NotFound, "no such file in the server's PDF directory"
	case errors.Is(err, zenith.ErrUnreadableFile):
		return codes.InvalidArgument, "the file could not be read: it may be corrupt, encrypted or not a PDF"
	case isInvalidInput(err):
		return codes.InvalidArgument, err.Error()
	}
	return serverCode(err), "see the server log"
}
