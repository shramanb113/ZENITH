package zenith

import (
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

// noiseFloor measures, once per DB, how similar this embedder says unrelated
// texts are. It is zero (uncalibrated) without an embedding model, in which
// case only keyword evidence counts.
func (db *DB) noiseFloor(ctx context.Context) relevance.Noise {
	db.noiseOnce.Do(func() {
		if !db.semantic {
			return
		}
		// Calibration is for the whole DB's lifetime, so it must not be tied to
		// whichever search happened to run first: a cancelled or short-lived
		// context there would leave relevance uncalibrated for good.
		ctx = context.WithoutCancel(ctx)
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
	})
	return db.noise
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
	terms, hits, err := db.engine.ExplainIDs(ctx, query, ids, f)
	if err != nil {
		return nil, fmt.Errorf("zenith: %w", err)
	}
	noise := db.noiseFloor(ctx)
	out := make(map[string]float64, len(hits))
	for _, h := range hits {
		lex := relevance.Lexical{BM25: h.Lexical, QueryTerms: len(terms)}
		for _, tm := range h.Terms {
			lex.Matches = append(lex.Matches, relevance.Match{Dist: tm.Dist, Synonym: tm.Synonym})
		}
		out[h.ID] = relevance.Confidence(noise, h.Semantic, lex)
	}
	return out, nil
}
