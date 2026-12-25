// Package relevance turns raw search evidence into an absolute confidence.
//
// A ranked list says which result is best, not whether any result is good:
// the best of a hopeless list still comes first. Confidence answers the second
// question. The evidence is a keyword match (exact, typo, sound-alike) and the
// cosine between the query and the document. A cosine only means something
// next to what that embedding model gives unrelated text, because small
// sentence models return 0.7 or more for texts with nothing in common. So the
// model's own background noise is measured once (Calibrate) and a cosine is
// judged by how far above that noise it sits.
package relevance

import (
	"errors"
	"math"
	"sort"
)

// Noise is the distribution of cosines an embedder gives unrelated texts.
// The zero value means "not calibrated".
type Noise struct {
	Mean, Std float64
}

// Valid reports whether n carries a usable calibration.
func (n Noise) Valid() bool { return n.Std > 0 }

// Probes are short texts on unrelated subjects. The cosine one, asked as a
// query, reaches against another, stored as a document, is the background
// similarity of the embedder. They are fixed so the calibration is repeatable.
var Probes = []string{
	"The committee postponed the budget vote until next quarter.",
	"Slow roasting tomatoes concentrates their sweetness.",
	"A glacier retreats a few metres every summer.",
	"The goalkeeper saved two penalties in the final minute.",
	"Compile the project with the release flag before shipping.",
	"She repaired the violin with hide glue and patience.",
	"Heavy rain closed the mountain pass overnight.",
	"The telescope captured light from a distant galaxy.",
	"Tenants must give sixty days notice before moving out.",
	"A sourdough starter needs feeding twice a day.",
	"The patient reported mild headaches after the new medication.",
	"Volunteers planted three hundred oak trees along the river.",
	"The museum added a gallery of medieval tapestries.",
	"Interest rates rose again despite falling inflation.",
	"Their cat refuses to sleep anywhere except the keyboard.",
	"The recipe calls for two cups of flour and a pinch of salt.",
	"Engineers tested the bridge cables under extreme wind loads.",
	"The orchestra rehearsed the second movement all afternoon.",
	"Migrating geese crossed the lake at dawn in perfect formation.",
	"The firewall blocks every inbound connection by default.",
	"A new bus route connects the airport to the old town.",
	"The chemist weighed the sample on a balance accurate to a milligram.",
	"Protesters gathered outside the town hall holding handmade signs.",
	"He learned to surf during a summer on the Portuguese coast.",
}

// Calibrate measures an embedder's background noise: the median and spread of
// the cosine between each of Probes as a query and every other as a document,
// which is the comparison a search makes. A model that prefixes the two sides
// differently gives other figures for document against document. Each function
// must return one vector per text; vectors are normalised here.
func Calibrate(documents, queries func([]string) ([][]float32, error)) (Noise, error) {
	embed := func(f func([]string) ([][]float32, error)) ([][]float32, error) {
		vecs, err := f(Probes)
		if err != nil {
			return nil, err
		}
		if len(vecs) != len(Probes) {
			return nil, errors.New("relevance: embedder returned the wrong number of vectors")
		}
		out := make([][]float32, len(vecs))
		for i := range vecs {
			if out[i] = unit(vecs[i]); len(out[i]) == 0 {
				return nil, errors.New("relevance: embedder returned an empty vector")
			}
		}
		return out, nil
	}
	docs, err := embed(documents)
	if err != nil {
		return Noise{}, err
	}
	asked, err := embed(queries)
	if err != nil {
		return Noise{}, err
	}
	var cos []float64
	for i, q := range asked {
		for j, d := range docs {
			if i != j {
				cos = append(cos, dot(q, d))
			}
		}
	}
	// Median and MAD are robust to the odd pair of probes that happen to be
	// related; they would drag a plain mean and standard deviation.
	med := median(cos)
	dev := make([]float64, len(cos))
	for i, c := range cos {
		dev[i] = math.Abs(c - med)
	}
	std := 1.4826 * median(dev)
	if std <= 0 || math.IsNaN(std) {
		return Noise{}, errors.New("relevance: embedder gave identical similarities; cannot calibrate")
	}
	return Noise{Mean: med, Std: std}, nil
}

// CorpusNoise turns the best cosine each unrelated probe query reached
// against an index's own documents into that index's noise. A technical
// corpus is closer to everything technical than generic sentences are to each
// other, so "unrelated" has to be measured against what is actually indexed.
func CorpusNoise(bestCosines []float64) (Noise, error) {
	if len(bestCosines) < 2 {
		return Noise{}, errors.New("relevance: need at least two probes to calibrate")
	}
	var sum float64
	for _, c := range bestCosines {
		sum += c
	}
	mean := sum / float64(len(bestCosines))
	var v float64
	for _, c := range bestCosines {
		v += (c - mean) * (c - mean)
	}
	std := math.Sqrt(v / float64(len(bestCosines)))
	if std < minCorpusStd {
		std = minCorpusStd
	}
	return Noise{Mean: mean, Std: std}, nil
}

// minCorpusStd keeps one lucky set of probes from making the scale hair-thin.
const minCorpusStd = 0.01

// Match says how one query term was found in a document.
type Match struct {
	Dist    int  // edit distance of a typo match; 0 for an exact or synonym match
	Synonym bool // the document holds a synonym of the term, not the term
}

// Lexical is the keyword evidence for one document.
type Lexical struct {
	BM25       float64 // raw BM25 over the query terms and their synonyms; 0 if none occur
	QueryTerms int     // how many analysed terms the query has
	Matches    []Match // how each query term was found in this document
}

// Confidence is the belief, in [0, 1], that a result answers the query.
// cosine is the query/document cosine (0 when the index has no vectors).
//
// Meaning: a logistic curve in standard deviations above the embedder's noise,
// 50% at about 2.6 deviations.
//
// Keywords: judged by how much of the query the document explains. Each
// matched term counts by how it matched (exact 1, one typo 0.7, two typos
// 0.35, synonym 0.4); their sum over the query's terms is the coverage, and
// support grows as coverage^1.5, so one common word of a long question is
// weak while a fully matched query is conclusive. BM25 adds a smaller signal
// for how rare the matched terms are (halved when only synonyms matched).
//
// The two kinds of evidence combine as independent: either can carry a result,
// and both together are stronger than either.
func Confidence(n Noise, cosine float64, lex Lexical) float64 {
	var sem float64
	if n.Valid() && !math.IsNaN(cosine) {
		z := (cosine - n.Mean) / n.Std
		sem = 1 / (1 + math.Exp(-(z-midpointZ)/curveWidth))
	}
	l, found := lexicalStrength(lex)
	// Some of the query's words turning up is cheap: common words recur in
	// unrelated passages. Unless every query word is found, the keyword
	// evidence only counts as far as the meaning model agrees.
	if n.Valid() && found < 1 {
		l *= 1 - partialGate*(1-math.Min(1, 2*sem))
	}
	c := 1 - (1-sem)*(1-l)
	switch {
	case math.IsNaN(c) || c < 0:
		return 0
	case c > 1:
		return 1
	}
	return c
}

const (
	midpointZ  = 2.6  // standard deviations above noise where meaning support reaches 50%
	curveWidth = 0.45 // steepness of that curve
	bm25Scale  = 4.0  // BM25 at which rarity support reaches 63% of its cap
	bm25Cap    = 0.1  // most that rarity alone can contribute (raw BM25 grows with passage length, so it is weak evidence)
	partialGate = 0.7 // how much a partial keyword match is discounted when the meaning model sees nothing
	coverCap   = 0.9  // support when the whole query is explained exactly
)

// lexicalStrength is the keyword support in [0, 0.95] and the fraction of the
// query's words found in the document as written or as a typo (a synonym does not count).
func lexicalStrength(l Lexical) (strength, found float64) {
	total := l.QueryTerms
	if total < len(l.Matches) {
		total = len(l.Matches)
	}
	if total == 0 {
		return 0, 0
	}
	var covered float64
	allSynonyms := len(l.Matches) > 0
	literal := 0 // words found as written or as a typo, not through a synonym
	for _, m := range l.Matches {
		switch {
		case m.Synonym:
			covered += 0.4
		case m.Dist == 0:
			covered += 1
			literal++
			allSynonyms = false
		case m.Dist == 1:
			covered += 0.7
			literal++
			allSynonyms = false
		default:
			covered += 0.35
			literal++
			allSynonyms = false
		}
	}
	cov := covered / float64(total)
	if cov > 1 {
		cov = 1
	}
	byCoverage := coverCap * math.Pow(cov, 1.5)

	var byRarity float64
	if l.BM25 > 0 {
		byRarity = bm25Cap * (1 - math.Exp(-l.BM25/bm25Scale))
		if allSynonyms {
			byRarity *= 0.5
		}
	}
	s := 1 - (1-byCoverage)*(1-byRarity)
	if s > 0.95 {
		s = 0.95
	}
	return s, math.Min(1, float64(literal)/float64(total))
}

func unit(v []float32) []float32 {
	var n float64
	for _, x := range v {
		n += float64(x) * float64(x)
	}
	n = math.Sqrt(n)
	if n == 0 {
		return v
	}
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = float32(float64(x) / n)
	}
	return out
}

func dot(a, b []float32) float64 {
	var s float64
	for i := range a {
		if i < len(b) {
			s += float64(a[i]) * float64(b[i])
		}
	}
	return s
}

func median(x []float64) float64 {
	if len(x) == 0 {
		return 0
	}
	c := append([]float64(nil), x...)
	sort.Float64s(c)
	m := len(c) / 2
	if len(c)%2 == 1 {
		return c[m]
	}
	return (c[m-1] + c[m]) / 2
}
