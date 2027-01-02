package pdf

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/ingest/chunk"
	"github.com/shramanb113/ZENITH/internal/ingest/sharedfile"
	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
	lpdf "github.com/shramanb113/ZENITH/internal/thirdparty/pdf"
)

// defaultChunkTokens is the passage size used when no splitter is given.
const defaultChunkTokens = 200

// PDFIndexer extracts text from PDF files and indexes them into the engine.
// The engine's wired embedder handles vector computation automatically.
type PDFIndexer struct {
	engine      *index.Engine
	logger      *activitylog.Logger
	allowedRoot string // if set, Index rejects any path resolving outside this directory
}

// WithAttrs returns a view of p whose Index(ctx, docID, filePath) attaches
// attrs to every chunk — the three-argument shape crawler.FileIndexer expects
// (used by `zenith index --attr`). attrs is bound to the returned value, not
// stored on p, so concurrent callers with different attrs never interfere.
func (p *PDFIndexer) WithAttrs(attrs index.Attrs) AttrBoundIndexer {
	return AttrBoundIndexer{p: p, attrs: attrs}
}

// AttrBoundIndexer is a PDFIndexer with fixed per-chunk attributes.
type AttrBoundIndexer struct {
	p     *PDFIndexer
	attrs index.Attrs
}

// Index is PDFIndexer.Index with the bound attributes.
func (b AttrBoundIndexer) Index(ctx context.Context, docID, filePath string) (int, error) {
	return b.p.Index(ctx, docID, filePath, b.attrs)
}

// NewIndexer creates a PDFIndexer. An optional logger may be supplied.
func NewIndexer(e *index.Engine, logger ...*activitylog.Logger) *PDFIndexer {
	var l *activitylog.Logger
	if len(logger) > 0 && logger[0] != nil {
		l = logger[0]
	} else {
		l = activitylog.Noop()
	}
	return &PDFIndexer{engine: e, logger: l}
}

// SetAllowedRoot restricts Index to files that resolve (after following ../
// segments and symlinks) inside root. It creates root if missing.
//
// This is intended for indexers reachable from an untrusted, network-facing
// caller (e.g. the gRPC server's IndexPDF RPC), where filePath is
// attacker-controlled and must not be able to reach arbitrary files on the
// host. CLI-driven indexers that only ever receive local, operator-supplied
// paths can leave this unset.
func (p *PDFIndexer) SetAllowedRoot(root string) error {
	abs, err := filepath.Abs(root)
	if err != nil {
		return fmt.Errorf("pdf: resolve allowed root: %w", err)
	}
	if err := os.MkdirAll(abs, 0o755); err != nil {
		return fmt.Errorf("pdf: create allowed root: %w", err)
	}
	p.allowedRoot = filepath.Clean(abs)
	return nil
}

// ResolveWithinRoot returns filePath's real, absolute path if and only if it
// falls inside root once symlinks are resolved. Resolving symlinks (rather
// than just filepath.Clean-ing the ".." segments) matters because a symlink
// placed inside an otherwise in-bounds directory could still point outside
// root, and Clean alone would not catch that.
func ResolveWithinRoot(root, filePath string) (string, error) {
	abs, err := filepath.Abs(filePath)
	if err != nil {
		return "", fmt.Errorf("resolve path: %w", err)
	}
	resolved, err := filepath.EvalSymlinks(abs)
	if err != nil {
		// Whether a file outside root exists is not the caller's to learn.
		realRoot, rootErr := filepath.EvalSymlinks(root)
		if !within(root, abs) && (rootErr != nil || !within(realRoot, abs)) {
			return "", fmt.Errorf("%w: %q", ErrOutsideRoot, filePath)
		}
		return "", fmt.Errorf("resolve path: %w", err)
	}
	// The root can itself be reached through a symlink (macOS /var is
	// /private/var) or a Windows short name; compare like with like.
	if r, err := filepath.EvalSymlinks(root); err == nil {
		root = r
	}
	if !within(root, resolved) {
		return "", fmt.Errorf("%w: %q", ErrOutsideRoot, filePath)
	}
	return resolved, nil
}

// ErrOutsideRoot matches a path that is not inside the allowed directory.
var ErrOutsideRoot = errors.New("path is outside the allowed root")

func within(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// Chunk is one chunk of a PDF's extracted content — either a windowed
// slice of a page's native text (Kind "text") or OCR'd text from one of a
// page's embedded images (Kind "image", see images.go) — with structured
// position fields rather than an opaque ID string. A caller indexing
// through the raw engine wants the baked-in ID format Index has always
// used (see ID below); a caller indexing through zenith.DB
// (internal/serve/sidecar's file-ingest route) cannot use that format at all
// (zenith.DB reserves "||" for its own internal chunk-ID parsing, see
// pkg/zenith/zenith.go's parseChunkID, and rejects any caller-supplied ID
// containing it) and needs Page/Index/Kind/BBox as separate values to
// build a safe ID and/or attrs instead.
type Chunk struct {
	Page  int    // 1-based page number
	Index int    // 0-based index within Kind on this page
	Kind  string // "text" or "image"
	Text  string // a slice of the page's text, for Kind=="text"

	// Where Text sits in its page's text, and what to embed for it (Text
	// preceded by its context). Set for Kind=="text".
	Start, End    int
	Line, LineEnd int
	Heading       string
	Embed         string

	// BBox fields are only meaningful for Kind=="text" (the chunk's
	// position on the page); an "image" chunk's bbox is not computed — no
	// demand yet to highlight an embedded image's own page position.
	BBoxX, BBoxY, BBoxW, BBoxH float32
}

// ID returns the format Index has always stored a chunk under:
// docID||p{page}||c{index}||text||x,y,w,h for Kind=="text",
// docID||p{page}||img{index}||ocr for Kind=="image".
func (c Chunk) ID(docID string) string {
	if c.Kind == "image" {
		return fmt.Sprintf("%s||p%d||img%d||ocr", docID, c.Page, c.Index)
	}
	return fmt.Sprintf("%s||p%d||c%d||text||%.2f,%.2f,%.2f,%.2f",
		docID, c.Page, c.Index, c.BBoxX, c.BBoxY, c.BBoxW, c.BBoxH)
}

// ExtractChunks parses filePath and returns its page-chunked native text
// plus OCR'd text from embedded images large enough to be worth it (see
// images.go's minImageArea) — a page with little or no native text still
// yields its image chunks, which is the point of the feature: a
// screenshot-only or diagram-only page is otherwise invisible to search.
// It applies no root confinement and touches no engine — callers that need
// SetAllowedRoot's confinement or want the result persisted do that
// themselves (Index wraps this for the local-engine path; internal/serve/sidecar's
// file-ingest route wraps it for the collections path).
func ExtractChunks(filePath string, split func(page string) []chunk.Chunk) ([]Chunk, error) {
	if split == nil {
		split = func(page string) []chunk.Chunk {
			return chunk.Split(page, chunk.Options{MaxTokens: defaultChunkTokens, NoContext: true})
		}
	}
	f, size, err := sharedfile.OpenSized(filePath)
	if err != nil {
		return nil, fmt.Errorf("pdf: open %s: %w", filePath, err)
	}
	defer f.Close()
	r, err := lpdf.NewReader(f, size)
	if err != nil {
		return nil, fmt.Errorf("pdf: open %s: %w", filePath, err)
	}

	var chunks []Chunk
	for pageNum := 1; pageNum <= r.NumPage(); pageNum++ {
		page := r.Page(pageNum)
		if page.V.IsNull() {
			continue
		}
		if text, err := page.GetPlainText(nil); err == nil && strings.TrimSpace(text) != "" {
			var parts []chunk.Chunk
			for _, c := range split(text) {
				if strings.TrimSpace(c.Text) != "" {
					parts = append(parts, c)
				}
			}
			boxes := pageChunkBoxes(page, wordRanges(text, parts), len(strings.Fields(text)))
			for i, c := range parts {
				bx := boxes[i]
				chunks = append(chunks, Chunk{
					Page: pageNum, Index: i, Kind: "text", Text: c.Text,
					Start: c.Start, End: c.End, Line: c.Line, LineEnd: c.LineEnd, Heading: c.Heading, Embed: c.Embed,
					BBoxX: bx.x, BBoxY: bx.y, BBoxW: bx.w, BBoxH: bx.h,
				})
			}
		}
		chunks = append(chunks, extractPageImageChunks(page, pageNum)...)
	}
	return chunks, nil
}

// Index extracts text from filePath and stores it in the engine, attaching
// attrs (nil for none) to every chunk. Returns the number of chunks indexed.
// attrs is a parameter rather than indexer state so one PDFIndexer can serve
// concurrent requests (the gRPC IndexPDF handler) with different metadata.
func (p *PDFIndexer) Index(ctx context.Context, docID, filePath string, attrs index.Attrs) (int, error) {
	if p.allowedRoot != "" {
		resolved, err := ResolveWithinRoot(p.allowedRoot, filePath)
		if err != nil {
			return 0, fmt.Errorf("pdf: %w", err)
		}
		filePath = resolved
	}

	chunks, err := ExtractChunks(filePath, nil)
	if err != nil {
		return 0, err
	}
	if len(chunks) == 0 {
		return 0, nil
	}

	docs := make([]index.BatchDoc, len(chunks))
	for i, c := range chunks {
		docs[i] = index.BatchDoc{ID: c.ID(docID), Text: c.Text, Attrs: attrs}
	}
	if err := p.engine.AddBatch(ctx, docs); err != nil {
		return 0, fmt.Errorf("pdf: index %s: %w", docID, err)
	}
	p.logger.Log("PDF", fmt.Sprintf("%s → %d chunks indexed", docID, len(docs)))
	return len(docs), nil
}

// wordRange is the half-open range of indexes into strings.Fields(page) that
// a chunk's words occupy, used to find the chunk's box on the page.
type wordRange struct{ start, end int }

// wordRanges places each chunk among the words of the page it was cut from. A
// word cut in two belongs to both chunks.
func wordRanges(page string, chunks []chunk.Chunk) []wordRange {
	var words []wordRange // byte ranges of the page's words
	start := -1
	for i, r := range page {
		switch space := unicode.IsSpace(r); {
		case space && start >= 0:
			words = append(words, wordRange{start, i})
			start = -1
		case !space && start < 0:
			start = i
		}
	}
	if start >= 0 {
		words = append(words, wordRange{start, len(page)})
	}
	out := make([]wordRange, len(chunks))
	first := 0
	for i, c := range chunks {
		for first < len(words) && words[first].end <= c.Start {
			first++
		}
		last := first
		for last < len(words) && words[last].start < c.End {
			last++
		}
		out[i] = wordRange{first, last}
	}
	return out
}

// bbox is a chunk's bounding box on its page, in the same units emitted in
// the chunk ID: top-left origin, Y increasing downward (see pageChunkBoxes).
// The zero value is the "no position data" box ("0.00,0.00,0.00,0.00"),
// used whenever real coordinates can't be computed for a chunk.
type bbox struct{ x, y, w, h float32 }

// contentWord is one word reconstructed from the page's content stream
// (lpdf.Page.Content(), which — unlike GetPlainText — exposes one Text
// entry per decoded character, each with its own X/Y/width/font size),
// together with the union box of the characters that made it up. Boxes are
// in the PDF's native coordinate space: bottom-left origin, Y increasing
// upward (see lpdf.Text's doc comment).
type contentWord struct {
	minX, minY, maxX, maxY float64
}

// contentWords walks a page's Content() character stream and groups
// consecutive non-whitespace characters into words, splitting purely on
// literal whitespace characters — the same rule GetPlainText uses to
// separate words in its own output (it never inserts whitespace for a
// position gap between runs). Using the same rule here is what lets
// pageChunkBoxes line this word list up 1:1 with strings.Fields(text) from
// GetPlainText: both merge or split words identically, including PDF
// quirks like two words on adjacent content-stream lines running together
// with no space when the text operator between them is a bare position
// move (Td) rather than a newline op (T*/BT).
func contentWords(c lpdf.Content) []contentWord {
	var words []contentWord
	var cur contentWord
	open := false
	flush := func() {
		if open {
			words = append(words, cur)
			open = false
		}
	}
	for _, t := range c.Text {
		if t.S == "" {
			continue
		}
		r, _ := utf8.DecodeRuneInString(t.S)
		if unicode.IsSpace(r) {
			flush()
			continue
		}
		// Approximate each character's height as its font size: Content()
		// gives only a baseline Y and a width, no ascent/descent metrics.
		h := t.FontSize
		if h <= 0 {
			h = 1
		}
		x0, y0, x1, y1 := t.X, t.Y, t.X+t.W, t.Y+h
		if !open {
			cur = contentWord{x0, y0, x1, y1}
			open = true
			continue
		}
		if x0 < cur.minX {
			cur.minX = x0
		}
		if y0 < cur.minY {
			cur.minY = y0
		}
		if x1 > cur.maxX {
			cur.maxX = x1
		}
		if y1 > cur.maxY {
			cur.maxY = y1
		}
	}
	flush()
	return words
}

// mediaBoxHeight returns a page's MediaBox height in PDF points, walking
// the inherited /Parent chain the way lpdf's own (unexported)
// Page.findInherited does — MediaBox is commonly set once on the Pages
// root and inherited by every leaf page rather than repeated per page.
// Returns 0 if no usable MediaBox is found.
func mediaBoxHeight(v lpdf.Value) float64 {
	// The depth limit stops a Parent chain that loops.
	for depth := 0; !v.IsNull() && depth < 1000; v, depth = v.Key("Parent"), depth+1 {
		mb := v.Key("MediaBox")
		if mb.IsNull() || mb.Len() != 4 {
			continue
		}
		if h := mb.Index(3).Float64() - mb.Index(1).Float64(); h > 0 {
			return h
		}
	}
	return 0
}

// unionBox merges a contiguous slice of a page's content-stream words into
// one box and converts it from PDF's native bottom-left-origin, Y-up space
// to a top-left-origin, Y-down space.
//
// Coordinate-system choice: lpdf.Text documents its X/Y as PDF-native
// (origin bottom-left, Y increasing upward — the PDF spec's default user
// space). That's the wrong space for this feature's actual consumer: a
// bbox exists so a UI can draw a highlight rectangle over a *rendered*
// page image, and every common rendering/display surface (HTML, canvas,
// browser PDF viewers' overlay coordinates) places (0,0) at the top-left
// with Y increasing downward. Flipping once here, at the one place that
// has both the raw box and the page height needed to flip it, means every
// downstream consumer (server.go, zenith.go, result.go) can treat bbox.y
// as "distance down from the top of the page" with no further conversion.
func unionBox(words []contentWord, pageHeight float64) bbox {
	if len(words) == 0 {
		return bbox{}
	}
	minX, minY, maxX, maxY := words[0].minX, words[0].minY, words[0].maxX, words[0].maxY
	for _, w := range words[1:] {
		if w.minX < minX {
			minX = w.minX
		}
		if w.minY < minY {
			minY = w.minY
		}
		if w.maxX > maxX {
			maxX = w.maxX
		}
		if w.maxY > maxY {
			maxY = w.maxY
		}
	}
	x := minX
	y := pageHeight - maxY
	w := maxX - minX
	h := maxY - minY
	if y < 0 {
		// Font-size-based height is an estimate, not real glyph ascent, so
		// it can push a box's top very slightly above the page edge for
		// text near the top margin; clamp rather than emit a negative
		// coordinate a consumer wouldn't expect.
		y = 0
	}
	return bbox{float32(x), float32(y), float32(w), float32(h)}
}

// pageChunkBoxes computes a real union bounding box for every chunk range
// on a page, falling back to the zero bbox (same "0.00,0.00,0.00,0.00" a
// chunk got unconditionally before this feature existed) for every chunk
// on that page whenever the computation can't be trusted:
//
//   - no MediaBox (or a degenerate one) — can't convert to top-left space.
//   - the word count contentWords(page.Content()) produces doesn't match
//     the word count GetPlainText/strings.Fields produced (the word list
//     splitChunkRanges actually chunked). A mismatch means some PDF quirk
//     made the two extraction paths disagree on where word boundaries
//     fall, and lining chunk index ranges up against the wrong word
//     stream would silently attach a plausible-looking but wrong box to a
//     chunk — worse than an honest zero.
//   - page.Content() panics on a malformed content stream. Unlike
//     GetPlainText, Content() has no built-in recover(), so one is applied
//     here: a bad page degrades to zero boxes for that page rather than
//     aborting indexing of the rest of the PDF.
//
// The returned slice is always len(ranges) long and index-aligned with it.
func pageChunkBoxes(page lpdf.Page, ranges []wordRange, total int) []bbox {
	zero := make([]bbox, len(ranges))
	if len(ranges) == 0 {
		return zero
	}

	boxes := zero
	func() {
		defer func() {
			if recover() != nil {
				boxes = zero
			}
		}()

		height := mediaBoxHeight(page.V)
		if height <= 0 {
			return
		}
		words := contentWords(page.Content())
		// total is the word count of the text that was chunked.
		if len(words) != total {
			return
		}
		out := make([]bbox, len(ranges))
		for i, cr := range ranges {
			out[i] = unionBox(words[cr.start:cr.end], height)
		}
		boxes = out
	}()
	return boxes
}
