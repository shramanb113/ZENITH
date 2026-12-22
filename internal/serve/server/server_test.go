package server_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/shramanb113/ZENITH/gen/go/zenithproto"
	"github.com/shramanb113/ZENITH/internal/serve/server"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

type mockPDFIndexer struct {
	lastDocID   string
	lastPath    string
	lastAttrs   map[string]any
	returnCount int
	returnErr   error
}

func (m *mockPDFIndexer) Index(ctx context.Context, docID, filePath string, attrs map[string]any) (int, error) {
	m.lastDocID = docID
	m.lastPath = filePath
	m.lastAttrs = attrs
	return m.returnCount, m.returnErr
}

func TestZenithServer_IndexPDF_Success(t *testing.T) {
	mock := &mockPDFIndexer{returnCount: 5}
	srv := &server.ZenithServer{PDFIndexer: mock}

	resp, err := srv.IndexPDF(context.Background(), &zenithproto.IndexPDFRequest{
		DocumentId: "report2024",
		FilePath:   "/data/report.pdf",
	})
	if err != nil {
		t.Fatalf("IndexPDF error: %v", err)
	}
	if !resp.Status {
		t.Errorf("expected Status=true, got false: %s", resp.Message)
	}
	if resp.ChunksIndexed != 5 {
		t.Errorf("ChunksIndexed = %d, want 5", resp.ChunksIndexed)
	}
	if mock.lastDocID != "report2024" {
		t.Errorf("docID not forwarded: got %q", mock.lastDocID)
	}
	if mock.lastPath != "/data/report.pdf" {
		t.Errorf("filePath not forwarded: got %q", mock.lastPath)
	}
}

func TestZenithServer_IndexPDF_EmptyDocID(t *testing.T) {
	srv := &server.ZenithServer{PDFIndexer: &mockPDFIndexer{}}
	resp, err := srv.IndexPDF(context.Background(), &zenithproto.IndexPDFRequest{
		DocumentId: "",
		FilePath:   "/data/report.pdf",
	})
	if err == nil {
		t.Fatal("expected error for empty document_id")
	}
	if resp != nil && resp.Status {
		t.Error("expected Status=false for empty document_id")
	}
}

func TestZenithServer_IndexPDF_EmptyFilePath(t *testing.T) {
	srv := &server.ZenithServer{PDFIndexer: &mockPDFIndexer{}}
	resp, err := srv.IndexPDF(context.Background(), &zenithproto.IndexPDFRequest{
		DocumentId: "doc1",
		FilePath:   "",
	})
	if err == nil {
		t.Fatal("expected error for empty file_path")
	}
	if resp != nil && resp.Status {
		t.Error("expected Status=false for empty file_path")
	}
}

// A hit that came from a file chunk says where in the file it sits, taken
// from the attributes stored with the chunk.
func TestChunkFields_DescribeFileChunks(t *testing.T) {
	f := server.ChunkFieldsForTest("report2024#p3#c1", zenith.Attrs{"_page": 3, "_chunk": 1, "_bbox": "42.00,100.50,300.00,20.00"})
	want := map[string]string{"pdf_source": "report2024", "page": "3", "chunk": "1", "source_type": "text", "bbox": "42.00,100.50,300.00,20.00"}
	for k, v := range want {
		if f[k] != v {
			t.Errorf("%s = %q, want %q (all: %v)", k, f[k], v, f)
		}
	}
}

func TestChunkFields_OrdinaryDocumentHasNone(t *testing.T) {
	if f := server.ChunkFieldsForTest("regular-doc-id", nil); f != nil {
		t.Errorf("got %v, want nil", f)
	}
}

// IndexPDF stores a real PDF's chunks and they become searchable.
func TestFileIndexer_IndexesPDFAtomicallyAndConfined(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	data, err := os.ReadFile("../../ingest/pdf/testdata/multipage.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m.pdf"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	fi, err := server.NewFileIndexer(db, root)
	if err != nil {
		t.Fatal(err)
	}
	n, err := fi.Index(context.Background(), "m", filepath.Join(root, "m.pdf"), map[string]any{"tenant": "acme"})
	if err != nil || n == 0 {
		t.Fatalf("Index = %d, %v", n, err)
	}
	if _, err := fi.Index(context.Background(), "x", "../../ingest/pdf/testdata/multipage.pdf", nil); err == nil {
		t.Fatal("a path outside the root must be refused")
	}
}

// Re-indexing a file that now yields fewer chunks must not leave the old
// chunks of the earlier version searchable.
func TestFileIndexer_ReindexDropsChunksOfTheEarlierVersion(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	data, err := os.ReadFile("../../ingest/pdf/testdata/multipage.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m.pdf"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	fi, err := server.NewFileIndexer(db, root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n, err := fi.Index(ctx, "m", filepath.Join(root, "m.pdf"), nil)
	if err != nil || n == 0 {
		t.Fatalf("Index = %d, %v", n, err)
	}
	// An earlier, longer version left a chunk the new extraction does not have.
	if err := db.AddWithAttrs(ctx, "m#p99#c0", "ghost page from an older version", zenith.Attrs{"_page": 99, "source": "m"}); err != nil {
		t.Fatal(err)
	}
	if _, err := fi.Index(ctx, "m", filepath.Join(root, "m.pdf"), nil); err != nil {
		t.Fatal(err)
	}
	if _, found, _ := db.Get("m#p99#c0"); found {
		t.Fatal("a chunk the new version does not have is still indexed")
	}
	if got := len(db.IDs("m#")); got != n {
		t.Fatalf("index holds %d chunks of m, want %d", got, n)
	}
}

// filesSpy records what the indexer asks of its store.
type filesSpy struct {
	*zenith.DB
	calls int
}

func (s *filesSpy) AddFile(ctx context.Context, path string, opts ...zenith.FileOption) (int, error) {
	s.calls++
	return s.DB.AddFile(ctx, path, opts...)
}

func TestFileIndexer_UsesAddFile(t *testing.T) {
	db, err := zenith.Open(":memory:", zenith.WithBM25Only())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	root := t.TempDir()
	data, err := os.ReadFile("../../ingest/pdf/testdata/multipage.pdf")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "m.pdf"), data, 0o644); err != nil {
		t.Fatal(err)
	}
	spy := &filesSpy{DB: db}
	fi, err := server.NewFileIndexer(spy, root)
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	n, err := fi.Index(ctx, "m", filepath.Join(root, "m.pdf"), map[string]any{"tenant": "acme"})
	if err != nil || n == 0 || spy.calls != 1 {
		t.Fatalf("Index = %d, %v, %d AddFile calls", n, err, spy.calls)
	}
	a, err := db.GetAttrs("m#p1#c0")
	if err != nil || a["tenant"] != "acme" || a["source"] != "m" {
		t.Fatalf("attrs %v, %v", a, err)
	}
	if err := os.WriteFile(filepath.Join(root, "notes.txt"), []byte("plain"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := fi.Index(ctx, "n", filepath.Join(root, "notes.txt"), nil); err == nil {
		t.Fatal("IndexPDF must refuse a file that is not a PDF")
	}
}
