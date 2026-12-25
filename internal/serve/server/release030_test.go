package server_test

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"google.golang.org/grpc/codes"

	"github.com/shramanb113/ZENITH/gen/go/zenithproto"
	"github.com/shramanb113/ZENITH/internal/serve/server"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func TestGRPC_CallerMistakesAreNotInternal(t *testing.T) {
	ctx := context.Background()
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	fi, err := server.NewFileIndexer(db, filepath.Join(root, "pdfs"))
	if err != nil {
		t.Fatal(err)
	}
	s := &server.ZenithServer{DB: db, PDFIndexer: fi}

	_, err = s.DeleteBatch(ctx, &zenithproto.DeleteBatchRequest{Ids: []string{"a||c0"}})
	if codeOf(err) != codes.InvalidArgument {
		t.Errorf("part id: %v", err)
	}
	_, err = s.DeleteBatch(ctx, &zenithproto.DeleteBatchRequest{Ids: []string{strings.Repeat("x", 600)}})
	if codeOf(err) != codes.InvalidArgument {
		t.Errorf("long id: %v", err)
	}
	if err := db.Add(ctx, "there", "hello"); err != nil {
		t.Fatal(err)
	}
	res, err := s.DeleteBatch(ctx, &zenithproto.DeleteBatchRequest{Ids: []string{"there", "absent", "there"}})
	if err != nil || res.GetDeleted() != 1 {
		t.Errorf("deleted = %d, %v", res.GetDeleted(), err)
	}
	for path, want := range map[string]codes.Code{
		filepath.Join(root, "pdfs", "missing.pdf"): codes.NotFound,
		filepath.Join(root, "missing.pdf"):         codes.PermissionDenied,
	} {
		_, err := s.IndexPDF(ctx, &zenithproto.IndexPDFRequest{DocumentId: "d", FilePath: path})
		if codeOf(err) != want {
			t.Errorf("%s: %v", path, err)
		} else if strings.Contains(err.Error(), root) {
			t.Errorf("leaks the server path: %v", err)
		}
	}
	_, err = s.Search(ctx, &zenithproto.SearchRequest{Query: "x", Limit: -1})
	if codeOf(err) != codes.InvalidArgument {
		t.Errorf("negative limit: %v", err)
	}
}
