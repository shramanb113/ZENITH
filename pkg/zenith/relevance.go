package zenith

import (
	"strings"
	"math"
	"context"
	"errors"
	"fmt"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/relevance"
)

// WithoutRelevance skips the relevance judgement: every Result.Relevance is 0.
// It is for callers that only need the ranking (bulk scans, their own scoring),
// since judging relevance is most of the cost of a plain keyword search. It
// cannot be combined with MinRelevance.
func WithoutRelevance() SearchOption {
	return func(o *searchOptions) { o.noRelevance = true }
}

// MinRelevance drops results whose Relevance is below min (0 to 1) and lets
// the next best results fill the page, so a question the index cannot answer
// returns nothing rather than its least-bad guesses. 0.5 is a good default for
// "show only what actually matches".
func MinRelevance(min float64) SearchOption {
	return func(o *searchOptions) {
		if min < 0 || min > 1 || min != min {
			o.setErr(fmt.Errorf("%w: MinRelevance must be between 0 and 1, got %v", ErrInvalidOption, min))
			return
		}
		o.minRelevance = min
	}
}

// maxRelevanceIDs bounds how many passages one search explains. It is large
// enough that a CLI listing of 1000 results is annotated in full.
const maxRelevanceIDs = 5000

const (
	// minCorpusDocs is the index size from which the noise is measured against
	// the index itself; a handful of documents says nothing about "unrelated".
	minCorpusDocs = 50
	// maxCorpusSample bounds how many passages the probes are compared with.
	maxCorpusSample = 3000
)

// noiseFloor says how similar this index's embedder finds unrelated text. It is
// first measured on generic probe sentences. Once the index holds enough
// documents it is measured again as the best cosine unrelated probes reach
// against the indexed passages themselves, because a corpus on one subject is
// closer to everything than generic sentences are to each other (a database
// book gives "capital city of Australia" a cosine far above the generic floor).
// The corpus figure is redone when the index grows or shrinks by half. It is
// zero (uncalibrated) without an embedding model, in which case only keyword
// evidence counts.
func (db *DB) noiseFloor(ctx context.Context) relevance.Noise {
	if !db.semantic {
		return relevance.Noise{}
	}
	db.noiseMu.Lock()
	defer db.noiseMu.Unlock()
	// Calibration is for the whole DB's lifetime, so it must not be tied to
	// whichever search happened to run first: a cancelled or short-lived
	// context there would leave relevance uncalibrated for good.
	ctx = context.WithoutCancel(ctx)
	if !db.noiseDone {
		db.noiseDone = true
		n, err := relevance.Calibrate(func(texts []string) ([][]float32, error) {
			vecs := db.engine.EmbedTexts(ctx, texts)
			for _, v := range vecs {
				if len(v) == 0 {
					return nil, errors.New("embedding failed")
				}
			}
			return vecs, nil
		})
		if err == nil {
			db.noise = n
		}
	}
	docs := db.engine.Count()
	if docs < minCorpusDocs {
		db.corpus, db.corpusDocs = relevance.Noise{}, 0
		return db.noise
	}
	if db.corpusDocs == 0 || docs*2 > db.corpusDocs*3 || docs*3 < db.corpusDocs*2 {
		db.corpusDocs = docs
		db.corpus = db.measureCorpusNoise(ctx)
	}
	if db.corpus.Valid() {
		return db.corpus
	}
	return db.noise
}

// measureCorpusNoise finds the best cosine each probe sentence reaches against
// a sample of the indexed passages. A zero Noise means it could not.
func (db *DB) measureCorpusNoise(ctx context.Context) relevance.Noise {
	ids := db.engine.IDsWithPrefix("")
	if len(ids) > maxCorpusSample {
		step := float64(len(ids)) / maxCorpusSample
		sample := make([]string, 0, maxCorpusSample)
		for i := 0; i < maxCorpusSample; i++ {
			sample = append(sample, ids[int(float64(i)*step)])
		}
		ids = sample
	}
	best := make([]float64, 0, len(relevance.Probes))
	for _, probe := range relevance.Probes {
		_, hits, err := db.engine.ExplainIDs(ctx, probe, ids, nil)
		if err != nil {
			return relevance.Noise{}
		}
		top := math.Inf(-1)
		for _, h := range hits {
			top = math.Max(top, h.Semantic)
		}
		if !math.IsInf(top, -1) {
			best = append(best, top)
		}
	}
	n, err := relevance.CorpusNoise(best)
	if err != nil {
		return relevance.Noise{}
	}
	return n
}

// annotateRelevance sets Result.Relevance for the first n results, from the
// keyword and semantic evidence the engine can explain for each. A document
// stored as several chunks takes its best chunk's relevance.
func (db *DB) annotateRelevance(ctx context.Context, query string, f *index.Filter, raw []index.SearchResponse, results []Result, n int) error {
	if n > len(results) {
		n = len(results)
	}
	if n == 0 {
		return nil
	}
	want := make(map[string]bool, n)
	for _, r := range results[:n] {
		want[r.ID] = true
	}
	var ids []string
	for _, r := range raw {
		if parent, _ := parseChunkID(r.ID); want[parent] {
			ids = append(ids, r.ID)
			if len(ids) >= maxRelevanceIDs {
				break
			}
		}
	}
	per, err := db.passageRelevance(ctx, query, f, ids)
	if err != nil {
		return err
	}
	best := make(map[string]float64, n)
	for id, c := range per {
		parent, _ := parseChunkID(id)
		if c > best[parent] {
			best[parent] = c
		}
	}
	for i := 0; i < n; i++ {
		results[i].Relevance = best[results[i].ID]
	}
	return nil
}

// passageRelevance returns the confidence (0 to 1) that each stored passage
// answers the query, from the keyword and semantic evidence the engine can
// explain for it. Ids the engine does not return evidence for score 0.
func (db *DB) passageRelevance(ctx context.Context, query string, f *index.Filter, ids []string) (map[string]float64, error) {
	lex, cos, err := db.passageEvidence(ctx, query, f, ids)
	if err != nil {
		return nil, err
	}
	noise := db.noiseFloor(ctx)
	out := make(map[string]float64, len(lex))
	for id, l := range lex {
		out[id] = relevance.Confidence(noise, cos[id], l)
	}
	return out, nil
}

// passageEvidence returns each passage's keyword evidence and its cosine to the
// query, for the ids the engine can explain.
func (db *DB) passageEvidence(ctx context.Context, query string, f *index.Filter, ids []string) (map[string]relevance.Lexical, map[string]float64, error) {
	terms, hits, err := db.engine.ExplainIDs(ctx, query, ids, f)
	if err != nil {
		return nil, nil, fmt.Errorf("zenith: %w", err)
	}
	lex := make(map[string]relevance.Lexical, len(hits))
	cos := make(map[string]float64, len(hits))
	for _, h := range hits {
		l := relevance.Lexical{BM25: h.Lexical, QueryTerms: len(terms)}
		for _, tm := range h.Terms {
			l.Matches = append(l.Matches, relevance.Match{Dist: tm.Dist, Synonym: tm.Synonym})
		}
		lex[h.ID], cos[h.ID] = l, h.Semantic
	}
	return lex, cos, nil
}

// questionVectorWeight is the weight of the semantic result list for a
// question-like query, in Search and Retrieve alike. A question rarely shares
// its words with the passage that answers it, so meaning should lead; one or
// two words are keywords and keep the engine's balance.
//
// 8 is the value of {2, 3, 4, 6, 8} with the smallest worst-case loss, and it is
// a trade, not a win everywhere (design/EVAL.md). On two labelled documents it
// puts the right passage first most often (87% and 78% of questions, against
// 78% and 74% at 2). On SciFact's train split it gives up recall@10 that 2
// keeps (0.8385 against 0.8555).
const questionVectorWeight = 8

// questionWords is how many words a query needs to count as a question.
const questionWords = 3

// weightsFor fills in the ranking weights a search does not set itself.
func weightsFor(query string, w index.Weights) index.Weights {
	if w.Vector == 0 && len(strings.Fields(query)) >= questionWords {
		w.Vector = questionVectorWeight
	}
	return w
}
