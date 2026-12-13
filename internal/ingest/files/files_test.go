package files_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/files"
)

// A PDF becomes one document per chunk. Ids never contain the reserved "||";
// where a chunk sits is carried as attributes, so every surface that stores
// the result (HTTP ingest, gRPC IndexPDF) can use it as-is.
func TestExtract_PDFYieldsStorableChunks(t *testing.T) {
	docs, err := files.Extract("../pdf/testdata/multipage.pdf", ".pdf", "report")
	if err != nil {
		t.Fatal(err)
	}
	if len(docs) == 0 {
		t.Fatal("no chunks extracted")
	}
	pages := map[any]bool{}
	for _, d := range docs {
		if !strings.HasPrefix(d.ID, "report#p") || strings.Contains(d.ID, "||") {
			t.Errorf("chunk id %q is not a storable chunk id of document report", d.ID)
		}
		if strings.TrimSpace(d.Text) == "" {
			t.Errorf("chunk %q has no text", d.ID)
		}
		if _, ok := d.Attrs["_page"]; !ok {
			t.Errorf("chunk %q lost its page attribute", d.ID)
		}
		pages[d.Attrs["_page"]] = true
	}
	if len(pages) < 2 {
		t.Errorf("multipage.pdf produced chunks from %d page(s), want several", len(pages))
	}
}

func TestExtract_UnsupportedTypeIsReported(t *testing.T) {
	_, err := files.Extract("whatever.xyz", ".xyz", "d")
	if !errors.Is(err, files.ErrUnsupported) {
		t.Fatalf("got %v, want ErrUnsupported", err)
	}
}
