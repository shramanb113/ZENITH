package relevance_test

import (
	"math"
	"math/rand"
	"testing"

	"github.com/shramanb113/ZENITH/internal/core/relevance"
)

// randomUnit embeds every text as a random unit vector: unrelated texts, so
// the cosine of any pair is noise centred on 0 with spread about 1/sqrt(dims).
func randomUnit(dims int, seed int64) func([]string) ([][]float32, error) {
	r := rand.New(rand.NewSource(seed))
	return func(texts []string) ([][]float32, error) {
		out := make([][]float32, len(texts))
		for i := range texts {
			v := make([]float32, dims)
			var n float64
			for j := range v {
				x := float32(r.NormFloat64())
				v[j] = x
				n += float64(x * x)
			}
			n = math.Sqrt(n)
			for j := range v {
				v[j] /= float32(n)
			}
			out[i] = v
		}
		return out, nil
	}
}

func TestCalibrate_FindsTheNoiseOfUnrelatedText(t *testing.T) {
	n, err := relevance.Calibrate(randomUnit(384, 1), randomUnit(384, 1))
	if err != nil {
		t.Fatal(err)
	}
	want := 1 / math.Sqrt(384)
	if math.Abs(n.Mean) > 0.02 || n.Std < want*0.7 || n.Std > want*1.4 {
		t.Fatalf("noise = %+v, want mean ~0, std ~%.3f", n, want)
	}
}

func TestConfidence_RisesWithCosineAndStaysInRange(t *testing.T) {
	n := relevance.Noise{Mean: 0.74, Std: 0.03}
	prev := -1.0
	for cos := 0.60; cos <= 1.0; cos += 0.01 {
		c := relevance.Confidence(n, cos, relevance.Lexical{})
		if c < 0 || c > 1 || math.IsNaN(c) {
			t.Fatalf("cos %.2f -> %v out of [0,1]", cos, c)
		}
		if c < prev-1e-12 {
			t.Fatalf("confidence fell from %.4f to %.4f as cosine rose to %.2f", prev, c, cos)
		}
		prev = c
	}
	if low := relevance.Confidence(n, 0.76, relevance.Lexical{}); low > 0.1 {
		t.Errorf("ordinary background similarity reads as %.2f confident", low)
	}
	if high := relevance.Confidence(n, 0.86, relevance.Lexical{}); high < 0.9 {
		t.Errorf("a strong match reads as only %.2f confident", high)
	}
}

// lex builds keyword evidence: the document explains matched terms out of a
// query of total terms, with the given raw BM25.
func lex(total int, bm25 float64, matches ...relevance.Match) relevance.Lexical {
	return relevance.Lexical{BM25: bm25, QueryTerms: total, Matches: matches}
}

var ex = relevance.Match{}

// Keyword evidence is judged by how much of the query a document explains,
// not by the mere presence of a match: every term matched is conclusive, one
// common word out of three is not, a synonym counts less than the word itself,
// and a two-edit typo match is barely evidence.
func TestConfidence_KeywordEvidenceIsJudgedByHowMuchOfTheQueryItExplains(t *testing.T) {
	n := relevance.Noise{Mean: 0.74, Std: 0.03}
	bg := 0.745 // what unrelated text scores
	c := func(l relevance.Lexical) float64 { return relevance.Confidence(n, bg, l) }

	if v := c(lex(3, 8, ex, ex, ex)); v < 0.85 {
		t.Errorf("all three terms matched = %.2f, want conclusive", v)
	}
	if v := c(lex(1, 2.5, ex)); v < 0.5 {
		t.Errorf("a one-word query matched exactly = %.2f, want a hit", v)
	}
	if v := c(lex(2, 3.5, ex)); v >= 0.5 {
		t.Errorf("one term of two with no support from meaning = %.2f, must not look relevant alone", v)
	}
	if v := relevance.Confidence(n, 0.85, lex(2, 3.5, ex)); v < 0.5 {
		t.Errorf("one term of two in a passage the model also finds similar = %.2f, want it to count", v)
	}
	if v := c(lex(3, 1.2, ex)); v >= 0.5 {
		t.Errorf("one common word of three = %.2f, must not look relevant alone", v)
	}
	if v := c(lex(2, 3.5, relevance.Match{Synonym: true})); v >= 0.5 {
		t.Errorf("a synonym-only match of one term in two = %.2f, must not look relevant alone", v)
	}
	if v := c(lex(1, 0, relevance.Match{Dist: 1})); v < 0.5 {
		t.Errorf("a lone one-typo word explains the whole query = %.2f, want a hit", v)
	}
	if v := c(lex(3, 0, relevance.Match{Dist: 1})); v >= 0.25 {
		t.Errorf("one typo match among three terms = %.2f, want weak", v)
	}
	if v := c(lex(2, 0, relevance.Match{Dist: 2})); v >= 0.25 {
		t.Errorf("a two-edit match = %.2f, want weak", v)
	}
}

// Keyword and meaning support each other: a weak keyword match in a document
// the model also finds similar is a real hit.
func TestConfidence_KeywordAndSemanticEvidenceAddUp(t *testing.T) {
	n := relevance.Noise{Mean: 0.74, Std: 0.03}
	alone := relevance.Confidence(n, 0.74, lex(3, 1.2, ex))
	both := relevance.Confidence(n, 0.81, lex(3, 1.2, ex))
	if both <= alone+0.2 {
		t.Errorf("semantic support added too little: %.2f -> %.2f", alone, both)
	}
}

func TestConfidence_WithoutACalibrationOnlyKeywordEvidenceCounts(t *testing.T) {
	var none relevance.Noise // zero value: nothing known about the embedder
	if c := relevance.Confidence(none, 0.99, relevance.Lexical{}); c != 0 {
		t.Errorf("an uncalibrated cosine must not be trusted, got %v", c)
	}
	if c := relevance.Confidence(none, 0, lex(2, 8, ex, ex)); c < 0.8 {
		t.Errorf("strong keyword evidence must still count, got %v", c)
	}
}

func TestCorpusNoise_IsTheTypicalBestCosineOfUnrelatedQueries(t *testing.T) {
	n, err := relevance.CorpusNoise([]float64{0.80, 0.82, 0.78, 0.81, 0.79})
	if err != nil {
		t.Fatal(err)
	}
	if math.Abs(n.Mean-0.80) > 1e-9 || n.Std < 0.01 {
		t.Fatalf("noise = %+v, want mean 0.80 and a spread of at least 0.01", n)
	}
	if _, err := relevance.CorpusNoise([]float64{0.8}); err == nil {
		t.Fatal("a single probe cannot calibrate")
	}
}

// A document that holds only some of the query's words, with the meaning
// model unconvinced, is a coincidence of vocabulary, not an answer.
func TestConfidence_PartialKeywordMatchNeedsTheMeaningToAgree(t *testing.T) {
	noise := relevance.Noise{Mean: 0.80, Std: 0.02}
	partial := relevance.Lexical{BM25: 15, QueryTerms: 3,
		Matches: []relevance.Match{{}, {Synonym: true}, {}}}
	weak := relevance.Confidence(noise, 0.81, partial)   // barely above the noise
	strong := relevance.Confidence(noise, 0.93, partial) // clearly the same subject
	if weak >= 0.5 {
		t.Fatalf("shared vocabulary alone scored %.2f, want < 0.5", weak)
	}
	if strong < 0.9 {
		t.Fatalf("shared vocabulary plus meaning scored %.2f, want >= 0.9", strong)
	}
	full := relevance.Lexical{BM25: 6, QueryTerms: 2, Matches: []relevance.Match{{}, {}}}
	if got := relevance.Confidence(noise, 0.81, full); got < 0.5 {
		t.Fatalf("every query word present scored %.2f, want >= 0.5 regardless of meaning", got)
	}
}
