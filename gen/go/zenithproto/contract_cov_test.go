package zenithproto_test

import (
	"context"
	"net"
	"slices"
	"testing"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
	"google.golang.org/protobuf/proto"

	pb "github.com/shramanb113/ZENITH/gen/go/zenithproto"
	"github.com/shramanb113/ZENITH/internal/serve/server"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func serve(t *testing.T, impl pb.SearchServiceServer, opts ...grpc.ServerOption) pb.SearchServiceClient {
	t.Helper()
	lis := bufconn.Listen(1 << 20)
	s := grpc.NewServer(opts...)
	pb.RegisterSearchServiceServer(s, impl)
	go s.Serve(lis)
	t.Cleanup(s.Stop)
	conn, err := grpc.NewClient("passthrough:///bufnet", grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	return pb.NewSearchServiceClient(conn)
}

func str(s string) *pb.AttrValue {
	return &pb.AttrValue{Kind: &pb.AttrValue_StringValue{StringValue: s}}
}
func num(n float64) *pb.AttrValue {
	return &pb.AttrValue{Kind: &pb.AttrValue_NumberValue{NumberValue: n}}
}
func yes() *pb.AttrValue { return &pb.AttrValue{Kind: &pb.AttrValue_BoolValue{BoolValue: true}} }
func list(v ...*pb.AttrValue) *pb.AttrValue {
	return &pb.AttrValue{Kind: &pb.AttrValue_ArrayValue{ArrayValue: &pb.AttrValueArray{Values: v}}}
}

func cond(field string, op pb.FilterCondition_Op, v ...*pb.AttrValue) *pb.FilterNode {
	return &pb.FilterNode{Node: &pb.FilterNode_Condition{Condition: &pb.FilterCondition{Field: field, Op: op, Values: v}}}
}

// Every RPC, end to end over a real connection against the real server.
func TestEveryRPCOverTheWire(t *testing.T) {
	db, err := zenith.Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	c := serve(t, &server.ZenithServer{DB: db})
	ctx := context.Background()

	attrs := map[string]*pb.AttrValue{"tenant": str("acme"), "year": num(2021), "open": yes(), "tags": list(str("a"), str("b"))}
	if r, err := c.IndexDocuments(ctx, &pb.IndexRequest{Id: "one", Data: "the refund window is thirty days", Attrs: attrs}); err != nil || !r.GetStatus() || r.GetMessage() == "" {
		t.Fatal(r, err)
	}
	batch, err := c.IndexBatch(ctx, &pb.IndexBatchRequest{Docs: []*pb.IndexRequest{
		{Id: "two", Data: "refund requests need a receipt", Attrs: map[string]*pb.AttrValue{"year": num(2019)}},
		{Id: "three", Data: "a refund takes a week"},
	}})
	if err != nil || batch.GetIndexed() != 2 || !batch.GetStatus() || batch.GetMessage() == "" {
		t.Fatal(batch, err)
	}

	doc, err := c.GetDocument(ctx, &pb.GetDocumentRequest{Id: "one"})
	if err != nil || !doc.GetFound() || doc.GetId() != "one" || doc.GetText() != "the refund window is thirty days" {
		t.Fatal(doc, err)
	}
	for k, want := range attrs {
		if !proto.Equal(doc.GetAttrs()[k], want) {
			t.Errorf("attr %s = %v, want %v", k, doc.GetAttrs()[k], want)
		}
	}

	group := &pb.FilterGroup{Nodes: []*pb.FilterNode{
		cond("year", pb.FilterCondition_EQ, num(2021)),
		cond("tags", pb.FilterCondition_IN, str("b"), str("z")),
		cond("tenant", pb.FilterCondition_PREFIX, str("ac")),
		cond("tenant", pb.FilterCondition_CONTAINS, str("cm")),
		cond("open", pb.FilterCondition_EXISTS),
		{Node: &pb.FilterNode_Not{Not: cond("tenant", pb.FilterCondition_EQ, str("other"))}},
		{Node: &pb.FilterNode_Condition{Condition: &pb.FilterCondition{Field: "year", Op: pb.FilterCondition_RANGE, Min: proto.Float64(2000), Max: proto.Float64(2030)}}},
	}}
	for name, filter := range map[string]*pb.FilterNode{
		"and": {Node: &pb.FilterNode_And{And: group}},
		"or":  {Node: &pb.FilterNode_Or{Or: &pb.FilterGroup{Nodes: []*pb.FilterNode{cond("year", pb.FilterCondition_EQ, num(2021))}}}},
	} {
		res, err := c.Search(ctx, &pb.SearchRequest{Query: "refund", Filter: filter, Limit: 5, VectorWeight: proto.Float64(1), PhoneticWeight: proto.Float64(1), RrfK: proto.Float64(20), MinRelevance: proto.Float64(0)})
		if err != nil || len(res.GetResults()) != 1 {
			t.Fatal(name, res, err)
		}
		r := res.GetResults()[0]
		if r.GetId() != "one" || r.GetScore() <= 0 || r.GetOriginalText() == "" || r.GetAttrs()["tenant"].GetStringValue() != "acme" {
			t.Errorf("%s: %v", name, r)
		}
		_, _ = r.GetFields(), r.GetRelevance()
	}

	sorted, err := c.Search(ctx, &pb.SearchRequest{Query: "refund", SortField: "year", SortDesc: false, Offset: 1, FacetFields: []string{"year"}, FacetTopK: 5})
	// By year: two, one, then three, which has none. The offset drops the first.
	if err != nil || len(sorted.GetResults()) != 2 || sorted.GetResults()[0].GetId() != "one" || sorted.GetResults()[1].GetId() != "three" {
		t.Fatal(sorted, err)
	}
	if f := sorted.GetFacets(); len(f) != 2 || f[0].GetField() != "year" || f[0].GetCount() != 1 || f[0].GetValue().GetNumberValue() == 0 {
		t.Errorf("facets = %v", sorted.GetFacets())
	}

	sug, err := c.Suggest(ctx, &pb.SuggestRequest{Prefix: "ref", Limit: 5})
	if err != nil || !slices.Contains(sug.GetTerms(), "refund") {
		t.Error(sug, err)
	}
	if r, err := c.DeleteDocument(ctx, &pb.DeleteDocumentRequest{Id: "one"}); err != nil || !r.GetStatus() || r.GetMessage() == "" {
		t.Fatal(r, err)
	}
	if r, err := c.DeleteBatch(ctx, &pb.DeleteBatchRequest{Ids: []string{"two", "three"}}); err != nil || r.GetDeleted() != 2 || !r.GetStatus() || r.GetMessage() == "" {
		t.Fatal(r, err)
	}
	if doc, err := c.GetDocument(ctx, &pb.GetDocumentRequest{Id: "two"}); err != nil || doc.GetFound() {
		t.Error("a deleted document is still there", doc, err)
	}
	if _, err := c.IndexPDF(ctx, &pb.IndexPDFRequest{DocumentId: "p", FilePath: "x.pdf"}); status.Code(err) != codes.Unimplemented {
		t.Errorf("IndexPDF without an indexer: %v", err)
	}
}

// A server that implements nothing answers Unimplemented to every RPC, and an
// interceptor sees each call with its method name.
func TestUnimplementedAndInterceptors(t *testing.T) {
	var seen []string
	c := serve(t, pb.UnimplementedSearchServiceServer{}, grpc.UnaryInterceptor(
		func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
			seen = append(seen, info.FullMethod)
			return next(ctx, req)
		}))
	ctx := context.Background()
	errs := []error{}
	add := func(_ any, err error) { errs = append(errs, err) }
	add(c.IndexDocuments(ctx, &pb.IndexRequest{}))
	add(c.Search(ctx, &pb.SearchRequest{}))
	add(c.IndexPDF(ctx, &pb.IndexPDFRequest{}))
	add(c.GetDocument(ctx, &pb.GetDocumentRequest{}))
	add(c.DeleteDocument(ctx, &pb.DeleteDocumentRequest{}))
	add(c.IndexBatch(ctx, &pb.IndexBatchRequest{}))
	add(c.DeleteBatch(ctx, &pb.DeleteBatchRequest{}))
	add(c.Suggest(ctx, &pb.SuggestRequest{}))
	for i, err := range errs {
		if status.Code(err) != codes.Unimplemented {
			t.Errorf("call %d: %v", i, err)
		}
	}
	if len(seen) != 8 || seen[0] != pb.SearchService_IndexDocuments_FullMethodName {
		t.Errorf("methods = %v", seen)
	}
}
