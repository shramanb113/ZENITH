package server_test

import (
	"context"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/shramanb113/ZENITH/internal/serve/server"
	"github.com/shramanb113/ZENITH/pkg/zenith"
	"github.com/shramanb113/ZENITH/gen/go/zenithproto"
)

func TestDeleteOfAPassageIDIsInvalidArgument(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	srv := &server.ZenithServer{DB: db}
	_, err = srv.DeleteDocument(context.Background(), &zenithproto.DeleteDocumentRequest{Id: "doc||c1"})
	if c := status.Code(err); c != codes.InvalidArgument {
		t.Fatalf("code = %v (%v)", c, err)
	}
}
