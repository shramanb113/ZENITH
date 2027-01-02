package crawler

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ingest/sharedfile"
	"golang.org/x/net/html"
)

// ExtractText reads the file at path and returns its indexable text content.
// Extraction is dispatched by file extension:
//
//	.txt .md .log .csv .json .yaml .yml  → raw UTF-8 content
//	.go .py .ts .js .jsx .tsx .rs .java .c .cpp .h → raw source (tokeniser handles the rest)
//	.html .htm                           → tag-stripped visible text
//	.docx                                → Word paragraphs, one per line
//	.pdf                                 → unsupported (returns ErrUnsupported)
//
// Unknown extensions fall back to raw content.
func ExtractText(path string) (string, error) {
	ext := strings.ToLower(filepath.Ext(path))
	switch ext {
	case ".html", ".htm":
		return extractHTML(path)
	case ".docx":
		return extractDocx(path)
	case ".pdf":
		return "", fmt.Errorf("%w: .pdf is read by the PDF extractor", ErrUnsupported)
	case ".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tiff", ".tif":
		return "", fmt.Errorf("%w: image files are read by the image extractor", ErrUnsupported)
	default:
		return extractRaw(path)
	}
}

// ErrUnsupported is returned for file types that cannot be extracted.
var ErrUnsupported = fmt.Errorf("extractor: unsupported file type")

// SupportedExt reports whether ext is a known indexable file extension.
// ext must include the leading dot (e.g. ".go").
// Only extensions whose content can meaningfully be full-text-indexed are
// accepted; binary/media formats are rejected so that Remove events for image,
// archive, or other binary files are silently ignored by the Watcher.
func SupportedExt(ext string) bool {
	return slices.Contains(supportedExts, strings.ToLower(ext))
}

// SupportedExts lists the extensions SupportedExt accepts.
func SupportedExts() []string { return slices.Clone(supportedExts) }

var supportedExts = []string{
	".txt", ".md", ".rst", ".log", ".csv",
	".json", ".yaml", ".yml",
	".go",
	".py", ".ts", ".js", ".jsx", ".tsx", ".rs", ".java", ".c", ".cpp", ".h",
	".html", ".htm",
	".docx",
	".pdf",
	".jpg", ".jpeg", ".png", ".gif", ".bmp", ".webp", ".tiff", ".tif",
}

// ─── Implementations ─────────────────────────────────────────────────────────

// extractRaw reads the entire file as UTF-8 text.
// Used for .txt, .md, .rst, .log, .csv, .json, .yaml, .yml, .py, .ts, .js, and any
// unknown extension. The analysis pipeline tokenises the result.
// ErrNotIndexable marks a file that is fine as a file but holds nothing worth
// searching: it is empty, binary, or too large. It is a skip, not a failure,
// and its message says which.
var ErrNotIndexable = errors.New("not indexable")

// maxPlainBytes bounds a plain-text file read into memory. Larger files are
// almost always logs or dumps that would swamp the index.
const maxPlainBytes = 32 << 20

func extractRaw(path string) (string, error) {
	f, err := sharedfile.Open(path)
	if err != nil {
		return "", fmt.Errorf("extractor: read %s: %w", path, err)
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > maxPlainBytes {
		return "", fmt.Errorf("%w: file is larger than %d MB", ErrNotIndexable, maxPlainBytes>>20)
	}
	data, err := io.ReadAll(f)
	if err != nil {
		return "", fmt.Errorf("extractor: read %s: %w", path, err)
	}
	data = decodeText(data)
	if looksBinary(data) {
		return "", fmt.Errorf("%w: looks like a binary file", ErrNotIndexable)
	}
	if len(bytes.TrimSpace(data)) == 0 {
		return "", fmt.Errorf("%w: file is empty", ErrNotIndexable)
	}
	return string(data), nil
}

// looksBinary reports whether data is not text: a NUL byte in its first 8 KB
// (text never has one once UTF-16 has been decoded).
func looksBinary(data []byte) bool {
	head := data
	if len(head) > 8192 {
		head = head[:8192]
	}
	return bytes.IndexByte(head, 0) >= 0
}

// extractHTML strips HTML tags and returns the visible text content.
// Uses golang.org/x/net/html which is already a transitive dependency via gRPC.
func extractHTML(path string) (string, error) {
	data, err := sharedfile.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("extractor: read %s: %w", path, err)
	}

	doc, err := html.Parse(bytes.NewReader(decodeText(data)))
	if err != nil {
		// Fall back to raw if parse fails.
		return string(data), nil
	}

	var sb strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			text := strings.TrimSpace(n.Data)
			if text != "" {
				sb.WriteString(text)
				sb.WriteByte('\n')
			}
		}
		// Skip <script> and <style> subtrees — they're code/CSS, not content.
		if n.Type == html.ElementNode && (n.Data == "script" || n.Data == "style") {
			return
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(doc)

	return sb.String(), nil
}

// extractDocx returns the paragraph text of a Word (.docx) file, one
// paragraph per line. A .docx is a zip whose body text lives in
// word/document.xml, so the standard library is enough: only that one entry
// is read, and how much of it is unzipped is capped at maxPlainBytes so a
// tiny file cannot expand into gigabytes. A file that is not a readable
// .docx is skipped with a reason (ErrNotIndexable), not indexed as garbage.
func extractDocx(path string) (string, error) {
	f, size, err := sharedfile.OpenSized(path)
	var r *zip.Reader
	if err == nil {
		defer f.Close()
		r, err = zip.NewReader(f, size)
	}
	if err != nil {
		// A file that cannot be opened (missing, locked, no permission) is
		// a read failure, not empty content: callers drop indexed passages
		// on ErrNotIndexable, and a transient read error must not do that.
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return "", fmt.Errorf("extractor: read %s: %w", path, err)
		}
		return "", fmt.Errorf("%w: not a readable .docx file: %v", ErrNotIndexable, err)
	}

	var doc *zip.File
	for _, f := range r.File {
		if f.Name == "word/document.xml" {
			doc = f
			break
		}
	}
	if doc == nil {
		return "", fmt.Errorf("%w: .docx file has no word/document.xml", ErrNotIndexable)
	}
	if doc.UncompressedSize64 > maxPlainBytes {
		return "", fmt.Errorf("%w: .docx document is larger than %d MB unzipped", ErrNotIndexable, maxPlainBytes>>20)
	}
	rc, err := doc.Open()
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return "", fmt.Errorf("extractor: read %s: %w", path, err)
		}
		return "", fmt.Errorf("%w: cannot read word/document.xml: %v", ErrNotIndexable, err)
	}
	defer rc.Close()
	// The header size above can lie; cap the actual read too.
	data, err := io.ReadAll(io.LimitReader(rc, maxPlainBytes+1))
	if err != nil {
		var pathErr *os.PathError
		if errors.As(err, &pathErr) {
			return "", fmt.Errorf("extractor: read %s: %w", path, err)
		}
		return "", fmt.Errorf("%w: cannot read word/document.xml: %v", ErrNotIndexable, err)
	}
	if len(data) > maxPlainBytes {
		return "", fmt.Errorf("%w: .docx document is larger than %d MB unzipped", ErrNotIndexable, maxPlainBytes>>20)
	}

	text, err := docxParagraphs(data)
	if err != nil {
		return "", fmt.Errorf("%w: cannot parse word/document.xml: %v", ErrNotIndexable, err)
	}
	if strings.TrimSpace(text) == "" {
		return "", fmt.Errorf("%w: file is empty", ErrNotIndexable)
	}
	return text, nil
}

// docxParagraphs streams word/document.xml and returns its paragraphs, one
// per line. Only w:t runs carry visible text; w:tab and w:br/w:cr inside a
// paragraph become a tab and a line break, and w:noBreakHyphen becomes "-".
// Field codes (w:instrText) and deleted text (w:delText) are not w:t, so
// they are left out. A text box nests its own w:p inside the host paragraph,
// so open paragraphs form a stack and each is emitted when it closes.
// mc:Fallback repeats the text box content Word already gave under
// mc:Choice, and w:moveFrom repeats text that w:moveTo carries, so both
// subtrees are skipped rather than indexed twice.
func docxParagraphs(data []byte) (string, error) {
	dec := xml.NewDecoder(bytes.NewReader(data))
	var lines []string
	var open []*strings.Builder
	inText := false
	current := func() *strings.Builder {
		if n := len(open); n > 0 {
			return open[n-1]
		}
		return nil
	}
	for {
		tok, err := dec.Token()
		if err == io.EOF {
			break
		}
		if err != nil {
			return "", err
		}
		switch t := tok.(type) {
		case xml.StartElement:
			if isFallbackElement(t.Name) || (isWordElement(t.Name) && t.Name.Local == "moveFrom") {
				if err := dec.Skip(); err != nil {
					return "", err
				}
				continue
			}
			if !isWordElement(t.Name) {
				continue
			}
			switch t.Name.Local {
			case "p":
				open = append(open, &strings.Builder{})
			case "t":
				inText = len(open) > 0
			case "tab":
				if b := current(); b != nil {
					b.WriteByte('\t')
				}
			case "br", "cr":
				if b := current(); b != nil {
					b.WriteByte('\n')
				}
			case "noBreakHyphen":
				if b := current(); b != nil {
					b.WriteByte('-')
				}
			}
		case xml.EndElement:
			if !isWordElement(t.Name) {
				continue
			}
			switch t.Name.Local {
			case "p":
				if b := current(); b != nil {
					open = open[:len(open)-1]
					if line := strings.TrimSpace(b.String()); line != "" {
						lines = append(lines, line)
					}
				}
				inText = false
			case "t":
				inText = false
			}
		case xml.CharData:
			if inText {
				if b := current(); b != nil {
					b.Write(t)
				}
			}
		}
	}
	return strings.Join(lines, "\n"), nil
}

// isWordElement reports whether name is in the WordprocessingML namespace
// (or carries no namespace, as some generators emit). Both the Transitional
// namespace and the Strict Open XML one count.
func isWordElement(name xml.Name) bool {
	return name.Space == "" ||
		strings.HasSuffix(name.Space, "wordprocessingml/2006/main") ||
		name.Space == "http://purl.oclc.org/ooxml/wordprocessingml/main"
}

// isFallbackElement reports whether name is mc:Fallback, the duplicate
// rendering of an mc:AlternateContent block.
func isFallbackElement(name xml.Name) bool {
	return name.Local == "Fallback" &&
		(name.Space == "" || strings.Contains(name.Space, "markup-compatibility"))
}
