package pdf

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"

	lpdf "github.com/shramanb113/ZENITH/internal/thirdparty/pdf"

	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
)

// A page's passages are slices of its text: joined, they give the page back.
func TestExtractChunks_PageRebuild(t *testing.T) {
	path := filepath.Join("testdata", "multipage.pdf")
	chunks, err := ExtractChunks(path, nil)
	if err != nil {
		t.Fatal(err)
	}
	f, r, err := lpdf.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	for n := 1; n <= r.NumPage(); n++ {
		page, err := r.Page(n).GetPlainText(nil)
		if err != nil {
			t.Fatal(err)
		}
		var got strings.Builder
		for _, c := range chunks {
			if c.Page == n && c.Kind == "text" {
				if c.Start != got.Len() || c.End != got.Len()+len(c.Text) || c.BBoxW <= 0 {
					t.Fatalf("page %d chunk %d: %d..%d, box %v", n, c.Index, c.Start, c.End, c.BBoxW)
				}
				got.WriteString(c.Text)
			}
		}
		if got.String() != page {
			t.Fatalf("page %d: passages give %d bytes, page has %d", n, got.Len(), len(page))
		}
	}
}

// ── allowed-root path restriction ───────────────────────────────────────────

func TestSetAllowedRoot_CreatesDirectory(t *testing.T) {
	base := t.TempDir()
	root := filepath.Join(base, "pdfs")

	p := NewIndexer(nil)
	if err := p.SetAllowedRoot(root); err != nil {
		t.Fatalf("SetAllowedRoot: %v", err)
	}
	if _, err := os.Stat(root); err != nil {
		t.Fatalf("allowed root not created: %v", err)
	}
}

func TestResolveWithinRoot_AllowsFileInsideRoot(t *testing.T) {
	root := t.TempDir()
	target := filepath.Join(root, "doc.pdf")
	if err := os.WriteFile(target, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	resolvedRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}

	got, err := ResolveWithinRoot(resolvedRoot, target)
	if err != nil {
		t.Fatalf("ResolveWithinRoot: unexpected error: %v", err)
	}
	if filepath.Base(got) != "doc.pdf" {
		t.Errorf("resolved path = %q, want basename doc.pdf", got)
	}
}

func TestResolveWithinRoot_RejectsParentTraversal(t *testing.T) {
	root := t.TempDir()
	pdfDir := filepath.Join(root, "pdfs")
	if err := os.MkdirAll(pdfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(root, "secret.pdf")
	if err := os.WriteFile(secret, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	traversal := filepath.Join(pdfDir, "..", "secret.pdf")
	if _, err := ResolveWithinRoot(pdfDir, traversal); err == nil {
		t.Fatalf("ResolveWithinRoot: expected error for path escaping root via ..")
	}
}

func TestResolveWithinRoot_RejectsSymlinkEscape(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("symlink creation requires elevated privileges on Windows")
	}
	root := t.TempDir()
	pdfDir := filepath.Join(root, "pdfs")
	if err := os.MkdirAll(pdfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	secret := filepath.Join(root, "secret.pdf")
	if err := os.WriteFile(secret, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(pdfDir, "escape.pdf")
	if err := os.Symlink(secret, link); err != nil {
		t.Fatal(err)
	}

	if _, err := ResolveWithinRoot(pdfDir, link); err == nil {
		t.Fatalf("ResolveWithinRoot: expected error for symlink escaping root")
	}
}

func TestIndex_RejectsPathOutsideAllowedRoot(t *testing.T) {
	root := t.TempDir()
	pdfDir := filepath.Join(root, "pdfs")
	if err := os.MkdirAll(pdfDir, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(root, "outside.pdf")
	if err := os.WriteFile(outside, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := NewIndexer(nil)
	if err := p.SetAllowedRoot(pdfDir); err != nil {
		t.Fatalf("SetAllowedRoot: %v", err)
	}

	_, err := p.Index(nil, "doc1", filepath.Join(pdfDir, "..", "outside.pdf"), nil)
	if err == nil {
		t.Fatalf("Index: expected error for path outside allowed root")
	}
	if !strings.Contains(err.Error(), "outside the allowed root") {
		t.Errorf("Index error = %v, want mention of allowed root", err)
	}
}

// ── real bounding boxes ──────────────────────────────────────────────────────

// TestIndex_RealPDF_ChunkBBoxesArePlausible indexes a real multi-page,
// multi-chunk PDF fixture (testdata/multipage.pdf: page 1 has 301 words —
// enough to split into 2 overlapping 300-word chunks — page 2 has 46,
// giving 1 more) and checks that the "x,y,w,h" field baked into each
// chunk's document ID (the field at internal/serve/server/server.go's
// parseChunkFields parts[4], and pkg/zenith/zenith.go's parseChunkID
// rest[3]) is a real, non-zero, on-page box rather than the old hardcoded
// "0.00,0.00,0.00,0.00".
func TestIndex_RealPDF_ChunkBBoxesArePlausible(t *testing.T) {
	cfg := config.DefaultConfig()
	eng := index.NewEngine(cfg, embedding.NewDeterministicEmbedder(32), ranking.NewRRFRanker(0, 0), analysis.NewStandardAnalyzer())
	defer eng.Close()

	idx := NewIndexer(eng)
	n, err := idx.Index(context.Background(), "doc1", filepath.Join("testdata", "multipage.pdf"), nil)
	if err != nil {
		t.Fatalf("Index: %v", err)
	}
	if n < 3 {
		t.Fatalf("got %d chunks, want >= 3 (2 from page 1's overlap split + 1 from page 2)", n)
	}

	// "word0000" is the first word of page 1 and appears nowhere else in
	// the fixture, so it uniquely identifies chunk p1/c0.
	results, err := eng.Search(context.Background(), "word0000")
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	var checked bool
	for _, r := range results {
		if !strings.HasPrefix(r.ID, "doc1||p1||c0||") {
			continue
		}
		checked = true
		assertPlausibleChunkBBox(t, r.ID, 612, 792)
	}
	if !checked {
		t.Fatalf("search for %q returned no hit for chunk doc1||p1||c0||...; results: %v", "word0000", results)
	}
}

// assertPlausibleChunkBBox parses id's "docID||p{page}||c{chunk}||{type}||x,y,w,h"
// fields (the same split every downstream consumer performs) and checks the
// box is non-zero, has positive width/height, and fits within a pageW x
// pageH page.
func assertPlausibleChunkBBox(t *testing.T, id string, pageW, pageH float64) {
	t.Helper()
	fields := strings.SplitN(id, "||", 5)
	if len(fields) != 5 {
		t.Fatalf("chunk ID %q does not split into 5 ||-separated fields", id)
	}
	if fields[3] != "text" {
		t.Errorf("source_type = %q, want %q", fields[3], "text")
	}
	coords := strings.Split(fields[4], ",")
	if len(coords) != 4 {
		t.Fatalf("bbox field %q does not split into 4 comma-separated values", fields[4])
	}
	var v [4]float64
	for i, c := range coords {
		f, err := strconv.ParseFloat(c, 64)
		if err != nil {
			t.Fatalf("bbox value %q is not a float: %v", c, err)
		}
		v[i] = f
	}
	x, y, w, h := v[0], v[1], v[2], v[3]
	if w == 0 && h == 0 && x == 0 && y == 0 {
		t.Errorf("chunk bbox for %q is the old hardcoded zero box", id)
	}
	if w <= 0 || h <= 0 {
		t.Errorf("chunk bbox for %q has non-positive size: w=%v h=%v", id, w, h)
	}
	if x < 0 || y < 0 {
		t.Errorf("chunk bbox for %q has a negative origin: x=%v y=%v", id, x, y)
	}
	if x+w > pageW+0.5 {
		t.Errorf("chunk bbox for %q extends past page width: x=%v w=%v pageW=%v", id, x, w, pageW)
	}
	if y+h > pageH+0.5 {
		t.Errorf("chunk bbox for %q extends past page height: y=%v h=%v pageH=%v", id, y, h, pageH)
	}
}

// ── helpers ───────────────────────────────────────────────────────────────────

// A root reached through a symlink (macOS /var -> /private/var, a linked data
// directory) must still accept the files inside it. Only the file was being
// resolved, so every legitimate path looked as if it escaped.
func TestResolveWithinRoot_RootThatIsItselfASymlink(t *testing.T) {
	real := t.TempDir()
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("cannot create symlinks here:", err)
	}
	file := filepath.Join(real, "doc.pdf")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	// File named through the real path, root named through the link, and the
	// other way round: both are inside the root.
	if _, err := ResolveWithinRoot(link, file); err != nil {
		t.Errorf("real file path with a symlinked root: %v", err)
	}
	if _, err := ResolveWithinRoot(real, filepath.Join(link, "doc.pdf")); err != nil {
		t.Errorf("symlinked file path with a real root: %v", err)
	}
	// And a genuine escape is still refused.
	outside := filepath.Join(t.TempDir(), "other.pdf")
	os.WriteFile(outside, []byte("x"), 0o644)
	if _, err := ResolveWithinRoot(link, outside); err == nil {
		t.Error("a file outside the root must be refused")
	}
}
