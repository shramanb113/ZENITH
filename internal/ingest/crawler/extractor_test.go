package crawler

import (
	"archive/zip"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// ─── SupportedExt ─────────────────────────────────────────────────────────────

func TestSupportedExt(t *testing.T) {
	supported := []string{
		".txt", ".md", ".go", ".py", ".html", ".htm", ".json", ".yaml", ".log",
		".docx",
		".pdf",
		".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tiff", ".tif",
	}
	for _, ext := range supported {
		if !SupportedExt(ext) {
			t.Errorf("SupportedExt(%q) = false, want true", ext)
		}
	}
	unsupported := []string{".exe", ".zip", ".mp4"}
	for _, ext := range unsupported {
		if SupportedExt(ext) {
			t.Errorf("SupportedExt(%q) = true, want false", ext)
		}
	}
}

// ─── Raw text extraction ─────────────────────────────────────────────────────

func TestExtractText_PlainText(t *testing.T) {
	content := "hello world this is a test file"
	f := writeTempFile(t, "test.txt", content)

	got, err := ExtractText(f)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got != content {
		t.Errorf("ExtractText(.txt) = %q, want %q", got, content)
	}
}

func TestExtractText_Markdown(t *testing.T) {
	content := "# Heading\n\nSome paragraph text."
	f := writeTempFile(t, "test.md", content)

	got, err := ExtractText(f)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "Heading") || !strings.Contains(got, "paragraph") {
		t.Errorf("markdown extraction lost content: %q", got)
	}
}

// ─── Go AST extraction ────────────────────────────────────────────────────────

func TestExtractText_Go(t *testing.T) {
	src := `package foo

// ComputeSum adds two integers.
func ComputeSum(a, b int) int {
	return a + b
}
`
	f := writeTempFile(t, "test.go", src)
	got, err := ExtractText(f)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	for _, want := range []string{"ComputeSum", "foo", "adds two integers"} {
		if !strings.Contains(got, want) {
			t.Errorf("Go extraction missing %q in output: %q", want, got)
		}
	}
}

func TestExtractText_Go_FallbackOnParseError(t *testing.T) {
	// Syntactically invalid Go should fall back to raw extraction without error.
	bad := `package ??? this is not valid go`
	f := writeTempFile(t, "broken.go", bad)
	got, err := ExtractText(f)
	if err != nil {
		t.Fatalf("expected fallback on parse error, got error: %v", err)
	}
	if !strings.Contains(got, "not valid go") {
		t.Errorf("fallback extraction lost content: %q", got)
	}
}

// ─── HTML extraction ──────────────────────────────────────────────────────────

func TestExtractText_HTML(t *testing.T) {
	html := `<html><head><title>My Page</title></head>
<body>
<p>Hello <b>World</b></p>
<script>var x = 1;</script>
<style>body{color:red}</style>
</body></html>`
	f := writeTempFile(t, "test.html", html)

	got, err := ExtractText(f)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !strings.Contains(got, "Hello") || !strings.Contains(got, "World") {
		t.Errorf("HTML extraction missing visible text: %q", got)
	}
	if strings.Contains(got, "var x") {
		t.Error("HTML extraction should strip <script> content")
	}
	if strings.Contains(got, "color:red") {
		t.Error("HTML extraction should strip <style> content")
	}
}

// ─── PDF ──────────────────────────────────────────────────────────────────────

func TestExtractText_PDF_Unsupported(t *testing.T) {
	f := writeTempFile(t, "test.pdf", "%PDF-1.4 fake content")
	_, err := ExtractText(f)
	if !errors.Is(err, ErrUnsupported) {
		t.Errorf("expected ErrUnsupported for .pdf, got %v", err)
	}
}

// ─── Unknown extension ────────────────────────────────────────────────────────

func TestExtractText_UnknownExtFallback(t *testing.T) {
	content := "some raw content"
	f := writeTempFile(t, "test.xyz", content)
	got, err := ExtractText(f)
	if err != nil {
		t.Fatalf("unexpected error for unknown ext: %v", err)
	}
	if got != content {
		t.Errorf("unknown ext fallback = %q, want %q", got, content)
	}
}

// ─── Missing file ─────────────────────────────────────────────────────────────

func TestExtractText_MissingFile(t *testing.T) {
	_, err := ExtractText(filepath.Join(t.TempDir(), "does_not_exist.txt"))
	if err == nil {
		t.Error("expected error for missing file")
	}
}

// ─── helper ───────────────────────────────────────────────────────────────────

func writeTempFile(t *testing.T, name, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatalf("write temp file: %v", err)
	}
	return path
}

// Files that cannot be searched are not errors in the file: an empty file, a
// binary file with a text extension and an enormous file are all "not
// indexable", and say why.
func TestExtractText_NotIndexableFilesSayWhy(t *testing.T) {
	dir := t.TempDir()
	cases := map[string][]byte{
		"empty.txt":  {},
		"spaces.md":  []byte("  \n\t \n"),
		"binary.md":  append([]byte{0x00, 0x01, 0x02}, []byte("looks like text after")...),
		"binary.txt": bytesRepeat(0x00, 100),
	}
	for name, data := range cases {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := ExtractText(p)
		if !errors.Is(err, ErrNotIndexable) {
			t.Errorf("%s: err = %v, want ErrNotIndexable", name, err)
		}
	}
	ok := filepath.Join(dir, "fine.txt")
	os.WriteFile(ok, []byte("plain words"), 0o644)
	if txt, err := ExtractText(ok); err != nil || txt != "plain words" {
		t.Errorf("a normal file must still extract, got %q, %v", txt, err)
	}
}

func bytesRepeat(b byte, n int) []byte {
	out := make([]byte, n)
	for i := range out {
		out[i] = b
	}
	return out
}

// Go source is indexed as written, so that messages inside string literals can
// be found.
func TestExtractText_GoIsRawSource(t *testing.T) {
	src := "package lease\n\nvar errRevoked = errors.New(\"zorblax lease revoked: status 401\")\n"
	path := filepath.Join(t.TempDir(), "lease.go")
	if err := os.WriteFile(path, []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := ExtractText(path)
	if err != nil || got != src {
		t.Fatalf("got %q, %v", got, err)
	}
}

// ─── Word (.docx) extraction ─────────────────────────────────────────────────

// writeDocx builds a minimal .docx in a temp file: a zip holding the given
// word/document.xml body. An empty body omits the entry entirely.
func writeDocx(t *testing.T, name, documentXML string) string {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	if documentXML != "" {
		w, err := zw.Create("word/document.xml")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write([]byte(documentXML)); err != nil {
			t.Fatal(err)
		}
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExtractText_Docx(t *testing.T) {
	body := `<?xml version="1.0" encoding="UTF-8"?>
<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>` +
		`<w:p><w:r><w:t>Quarterly</w:t></w:r><w:r><w:t xml:space="preserve"> report</w:t></w:r></w:p>` +
		`<w:p><w:r><w:t>Revenue grew</w:t></w:r><w:r><w:tab/></w:r><w:r><w:t>zorblax</w:t></w:r></w:p>` +
		`<w:p><w:r><w:instrText> PAGE </w:instrText></w:r></w:p>` +
		`</w:body></w:document>`
	f := writeDocx(t, "report.docx", body)

	got, err := ExtractText(f)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	want := "Quarterly report\nRevenue grew\tzorblax"
	if got != want {
		t.Errorf("ExtractText(.docx) = %q, want %q", got, want)
	}
}

// A broken .docx is skipped with a reason, like an empty or binary file:
// not a zip at all, a zip without word/document.xml, and malformed XML.
func TestExtractText_DocxBrokenIsSkippedWithReason(t *testing.T) {
	cases := map[string]string{
		"notzip.docx": writeTempFile(t, "notzip.docx", "this is not a zip"),
		"nodoc.docx":  writeDocx(t, "nodoc.docx", ""),
		"badxml.docx": writeDocx(t, "badxml.docx", "<w:document><w:p>"),
		"empty.docx":  writeDocx(t, "empty.docx", `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p/></w:body></w:document>`),
	}
	for name, path := range cases {
		_, err := ExtractText(path)
		if !errors.Is(err, ErrNotIndexable) {
			t.Errorf("%s: err = %v, want ErrNotIndexable", name, err)
		}
	}
}

// How much is unzipped is capped: a small .docx whose document.xml expands
// past the plain-text limit is skipped instead of swelling the index.
func TestExtractText_DocxOversizedIsSkipped(t *testing.T) {
	huge := `<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>` +
		strings.Repeat("word ", (maxPlainBytes/5)+1) +
		`</w:t></w:r></w:p></w:body></w:document>`
	f := writeDocx(t, "huge.docx", huge)

	_, err := ExtractText(f)
	if !errors.Is(err, ErrNotIndexable) {
		t.Errorf("oversized .docx: err = %v, want ErrNotIndexable", err)
	}
}

// Cases from files Microsoft Word itself writes: text boxes, tracked moves,
// Strict Open XML, and non-breaking hyphens.
func TestExtractText_DocxWordCases(t *testing.T) {
	const w = `xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"`
	const mc = `xmlns:mc="http://schemas.openxmlformats.org/markup-compatibility/2006"`
	box := `<w:r><mc:AlternateContent><mc:Choice><w:drawing><w:txbxContent>` +
		`<w:p><w:r><w:t>box text</w:t></w:r></w:p>` +
		`</w:txbxContent></w:drawing></mc:Choice>` +
		`<mc:Fallback><w:pict><v:textbox><w:txbxContent>` +
		`<w:p><w:r><w:t>box text</w:t></w:r></w:p>` +
		`</w:txbxContent></v:textbox></w:pict></mc:Fallback></mc:AlternateContent></w:r>`
	cases := []struct {
		name string
		body string
		want string
	}{
		{
			// The text box's own </w:p> must not end the host paragraph:
			// text after the box stays, the box keeps its own line.
			name: "text box keeps host paragraph text",
			body: `<w:document ` + w + ` ` + mc + `><w:body><w:p>` +
				`<w:r><w:t xml:space="preserve">before </w:t></w:r>` + box +
				`<w:r><w:t>after</w:t></w:r>` +
				`</w:p></w:body></w:document>`,
			want: "box text\nbefore after",
		},
		{
			// Word repeats the box under mc:Fallback; index it once.
			name: "text box fallback not indexed twice",
			body: `<w:document ` + w + ` ` + mc + `><w:body><w:p>` + box +
				`</w:p></w:body></w:document>`,
			want: "box text",
		},
		{
			// A tracked move carries the text in both w:moveFrom and
			// w:moveTo; index it once.
			name: "tracked move not indexed twice",
			body: `<w:document ` + w + `><w:body><w:p>` +
				`<w:moveFrom><w:r><w:t>moved words</w:t></w:r></w:moveFrom>` +
				`<w:moveTo><w:r><w:t>moved words</w:t></w:r></w:moveTo>` +
				`</w:p></w:body></w:document>`,
			want: "moved words",
		},
		{
			name: "strict open xml namespace",
			body: `<w:document xmlns:w="http://purl.oclc.org/ooxml/wordprocessingml/main"><w:body>` +
				`<w:p><w:r><w:t>strict text</w:t></w:r></w:p>` +
				`</w:body></w:document>`,
			want: "strict text",
		},
		{
			name: "no-break hyphen",
			body: `<w:document ` + w + `><w:body><w:p><w:r><w:t>e</w:t><w:noBreakHyphen/><w:t>mail</w:t></w:r></w:p></w:body></w:document>`,
			want: "e-mail",
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := writeDocx(t, "case.docx", c.body)
			got, err := ExtractText(f)
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if got != c.want {
				t.Errorf("ExtractText(.docx) = %q, want %q", got, c.want)
			}
		})
	}
}

// A .docx that cannot be opened is a read failure, not empty content:
// ErrNotIndexable would make callers drop already-indexed passages.
func TestExtractText_DocxMissingFileIsReadError(t *testing.T) {
	_, err := ExtractText(filepath.Join(t.TempDir(), "gone.docx"))
	if err == nil {
		t.Fatal("missing .docx: no error")
	}
	if errors.Is(err, ErrNotIndexable) {
		t.Errorf("missing .docx: err = %v, must not be ErrNotIndexable", err)
	}
	if !errors.Is(err, os.ErrNotExist) {
		t.Errorf("missing .docx: err = %v, want it to wrap os.ErrNotExist", err)
	}
}
