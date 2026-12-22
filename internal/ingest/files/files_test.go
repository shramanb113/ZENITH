package files_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/files"
)

// A PDF becomes one document per chunk. Ids never contain the reserved "||";
// where a chunk sits is carried as attributes, so every surface that stores
// the result (HTTP ingest, gRPC IndexPDF) can use it as-is.
func TestExtract_PDFYieldsStorableChunks(t *testing.T) {
	docs, err := files.Extract("../pdf/testdata/multipage.pdf", ".pdf", "report", nil)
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
	_, err := files.Extract("whatever.xyz", ".xyz", "d", nil)
	if !errors.Is(err, files.ErrUnsupported) {
		t.Fatalf("got %v, want ErrUnsupported", err)
	}
}

func TestExtract_TextPassagesCarryPositions(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 80; i++ {
		b.WriteString("## Part\n\nalpha beta gamma delta epsilon zeta eta theta\n")
	}
	path := filepath.Join(t.TempDir(), "doc.md")
	if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}
	docs, err := files.Extract(path, ".md", "doc.md", nil)
	if err != nil || len(docs) < 2 {
		t.Fatalf("%d docs, %v", len(docs), err)
	}
	var got strings.Builder
	for i, d := range docs {
		a := d.Attrs
		if d.ID != fmt.Sprintf("doc.md#c%d", i) || a["source"] != "doc.md" || a["_chunk"] != i ||
			a["_start"] != got.Len() || a["_end"] != got.Len()+len(d.Text) || a["_line"].(int) < 1 {
			t.Fatalf("doc %d: %q %v", i, d.ID, a)
		}
		got.WriteString(d.Text)
	}
	if got.String() != b.String() {
		t.Fatal("passages do not rebuild the file")
	}
}
