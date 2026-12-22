package localembedder

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/shramanb113/ZENITH/internal/ingest/chunk"
)

func vocabFile(t testing.TB) []byte {
	t.Helper()
	b, err := os.ReadFile("assets/vocab.txt")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// repoFiles returns the Go and markdown files of this repository.
func repoFiles(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..", "..")
	out := map[string]string{}
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if n := d.Name(); p != root && (strings.HasPrefix(n, ".") || n == "node_modules" || n == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if ext := filepath.Ext(p); ext == ".go" || ext == ".md" {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			out[filepath.ToSlash(p)] = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(out) < 50 {
		t.Fatalf("only %d repository files found", len(out))
	}
	return out
}

func TestWordPieceCounter_MatchesEncodeIDs(t *testing.T) {
	tok, err := newTokenizerFromBytes(vocabFile(t), false)
	if err != nil {
		t.Fatal(err)
	}
	count, err := NewWordPieceCounter(vocabFile(t), false)
	if err != nil {
		t.Fatal(err)
	}
	texts := []string{"", "Hello, World!", "func (db *DB) AddFile(ctx context.Context)", "漢字テキスト café", strings.Repeat("x", 150)}
	for _, src := range repoFiles(t) {
		if len(texts) == 50 {
			break
		}
		texts = append(texts, src[:min(len(src), 2000)])
	}
	for _, s := range texts {
		if got, want := count(s), len(tok.encodeIDs(s, 1<<20))-2; got != want {
			t.Fatalf("count(%.40q) = %d, want %d", s, got, want)
		}
	}
}

func TestWordPieceCounter_LongWordIsLinear(t *testing.T) {
	count, err := NewWordPieceCounter(vocabFile(t), false)
	if err != nil {
		t.Fatal(err)
	}
	word := strings.Repeat("ab", 100_000)
	start := time.Now()
	n := count(word)
	if d := time.Since(start); d > 2*time.Second { // quadratic work would take minutes
		t.Fatalf("took %v", d)
	}
	if n != 1 {
		t.Fatalf("a word over 100 runes counts %d tokens, want 1 ([UNK])", n)
	}
	if count(strings.Repeat("a", 100)) == 1 {
		t.Fatal("a 100-rune word must still be split into pieces")
	}
}

func TestEstimate_Calibration(t *testing.T) {
	count, err := NewWordPieceCounter(vocabFile(t), false)
	if err != nil {
		t.Fatal(err)
	}
	var ratios []float64
	for p, src := range repoFiles(t) {
		for _, c := range chunk.Split(src, chunk.Options{MaxTokens: 200, Lang: chunk.LangOf(p)}) {
			if n := count(c.Text); n >= 50 {
				ratios = append(ratios, float64(chunk.Estimate(c.Text))/float64(n))
			}
		}
	}
	sort.Float64s(ratios)
	within := 0
	for _, r := range ratios {
		if r >= 0.8 && r <= 1.6 {
			within++
		}
	}
	share := float64(within) / float64(len(ratios))
	t.Logf("n=%d p5=%.2f p50=%.2f p95=%.2f within=%.3f", len(ratios), ratios[len(ratios)/20], ratios[len(ratios)/2], ratios[len(ratios)*19/20], share)
	if share < 0.9 {
		t.Fatalf("only %.1f%% of windows have Estimate/WordPiece within [0.8, 1.6]", 100*share)
	}
}

// No chunk, with its path and heading, may be longer than the model window.
func TestSplit_FitsWindow_RepoFiles(t *testing.T) {
	count, err := NewWordPieceCounter(vocabFile(t), false)
	if err != nil {
		t.Fatal(err)
	}
	const window = defaultWindow - 2
	for p, src := range repoFiles(t) {
		o := chunk.Options{MaxTokens: 200, Window: window, Count: count, Lang: chunk.LangOf(p), Path: p}
		for i, c := range chunk.Split(src, o) {
			if n := count(c.Embed); n > window {
				t.Fatalf("%s chunk %d embeds %d tokens", p, i, n)
			}
		}
	}
}
