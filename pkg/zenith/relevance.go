package zenith

import (
	"context"
	"errors"
	"fmt"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/relevance"
)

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

// noiseFloor measures, once per DB, how similar this embedder says unrelated
// texts are. It is zero (uncalibrated) without an embedding model, in which
// case only keyword evidence counts.
func (db *DB) noiseFloor(ctx context.Context) relevance.Noise {
	db.noiseOnce.Do(func() {
		if !db.semantic {
			return
		}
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
			if len(ids) >= 400 {
				break
			}
		}
	}
	terms, hits, err := db.engine.ExplainIDs(ctx, query, ids, f)
	if err != nil {
		return fmt.Errorf("zenith: %w", err)
	}
	noise := db.noiseFloor(ctx)
	best := make(map[string]float64, n)
	for _, h := range hits {
		parent, _ := parseChunkID(h.ID)
		lex := relevance.Lexical{BM25: h.Lexical, QueryTerms: len(terms)}
		for _, tm := range h.Terms {
			lex.Matches = append(lex.Matches, relevance.Match{Dist: tm.Dist, Synonym: tm.Synonym})
		}
		c := relevance.Confidence(noise, h.Semantic, lex)
		if c > best[parent] {
			best[parent] = c
		}
	}
	for i := 0; i < n; i++ {
		results[i].Relevance = best[results[i].ID]
	}
	return nil
}
