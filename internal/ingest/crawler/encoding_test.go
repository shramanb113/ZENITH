package crawler_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/shramanb113/ZENITH/internal/ingest/crawler"
)

// PowerShell's ">" writes UTF-16, and older editors write Windows-1252.
func TestExtractTextDecodesOtherEncodings(t *testing.T) {
	cases := map[string][]byte{
		"utf16le.txt": []byte("\xff\xfec\x00a\x00f\x00\xe9\x00"),
		"utf16be.txt": []byte("\xfe\xff\x00c\x00a\x00f\x00\xe9"),
		"bom.txt":     []byte("\xef\xbb\xbfcaf\xc3\xa9"),
		"latin1.txt":  []byte("caf\xe9"),
		"mixed.txt":   []byte("caf\xc3\xa9 caf\xe9"),
		"page.html":   []byte("<p>caf\xe9</p>"),
	}
	want := map[string]string{"mixed.txt": "café café"}
	for name, data := range cases {
		p := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		got, err := crawler.ExtractText(p)
		w := want[name]
		if w == "" {
			w = "café"
		}
		if err != nil || strings.TrimSpace(got) != w {
			t.Errorf("%s: got %q, %v; want %q", name, got, err, w)
		}
	}
}
