package zenith

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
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
	// commonShare is the share of passages from which a word is too widespread
	// to say what a question is about: the product's name in its own manual.
	// Ordinary subject words stay well under it (design/EVAL.md).
	commonShare = 0.7
)

// judgedQuery is the query as relevance judges it. In an index of minCorpusDocs
// or more, words found in most passages are left out: a question naming the
// product would otherwise find every passage relevant, whatever else it asks.
// Ranking still sees the whole query.
func (db *DB) judgedQuery(query string) string {
	if db.engine.Count() < minCorpusDocs {
		return query
	}
	return db.engine.WithoutCommonWords(query, commonShare)
}

// noiseFloor says how similar this index's embedder finds unrelated text. It is
// first measured on generic probe sentences. Once the index holds enough
// documents it is measured again as the best cosine unrelated probes reach
// against the indexed passages themselves, because a corpus on one subject is
// closer to everything than generic sentences are to each other (a database
// book gives "capital city of Australia" a cosine far above the generic floor).
// The corpus figure is redone when the index grows or shrinks by half. It is
// zero (uncalibrated) without an embedding model, in which case only keyword
// evidence counts.
// With a remote model nothing here calls the model: calibrateRemote did that
// before db.mu was taken, and ctx carries the probe vectors.
func (db *DB) noiseFloor(ctx context.Context) (relevance.Noise, error) {
	if !db.semantic {
		return relevance.Noise{}, nil
	}
	db.noiseMu.Lock()
	defer db.noiseMu.Unlock()
	// Calibration is for the whole DB's lifetime, so it must not be tied to
	// whichever search happened to run first: a cancelled or short-lived
	// context there would leave relevance uncalibrated for good. A remote
	// model is calibrated elsewhere, under the caller's own ctx.
	if !db.remote {
		ctx = context.WithoutCancel(ctx)
	}
	if !db.noiseDone && !db.remote {
		n, err := relevance.Calibrate(func(texts []string) ([][]float32, error) {
			vecs := db.engine.EmbedTexts(ctx, texts)
			for _, v := range vecs {
				if len(v) == 0 {
					return nil, errors.New("embedding failed")
				}
			}
			return vecs, nil
		}, func(texts []string) ([][]float32, error) {
			return db.engine.EmbedQueriesStrict(ctx, texts)
		})
		if err == nil {
			db.noise = n
		}
		db.noiseDone = true
	}
	docs := db.engine.Count()
	if docs < minCorpusDocs {
		db.corpus, db.corpusDocs = relevance.Noise{}, 0
		return db.noise, nil
	}
	stale := db.corpusDocs == 0 || docs*2 > db.corpusDocs*3 || docs*3 < db.corpusDocs*2
	// Without the probe vectors (the index crossed minCorpusDocs after this
	// search fetched them) the next search measures instead.
	if stale && (!db.ahead || embedding.HasQueryVectors(ctx, relevance.Probes)) {
		corpus, err := db.measureCorpusNoise(ctx)
		if db.ahead && err != nil && ctx.Err() != nil {
			return relevance.Noise{}, fmt.Errorf("zenith: relevance: %w", err)
		}
		db.corpus, db.corpusDocs = corpus, docs
	}
	if db.corpus.Valid() {
		return db.corpus, nil
	}
	return db.noise, nil
}

// remoteVectors makes every call a search needs from a remote model, or from
// the caller's own, before db.mu is taken, so a slow or hung one neither blocks
// writers and Close nor outlives ctx. The vectors travel to the engine in the
// returned context. The bundled model is left to the engine. A remote model's
// failure is returned; the caller's own only loses the semantic signal.
func (db *DB) remoteVectors(ctx context.Context, query string, wantRelevance bool) (_ context.Context, err error) {
	if !db.ahead {
		return ctx, nil
	}
	call, done := db.useRemote(ctx)
	defer done()
	if db.closed.Load() {
		return ctx, db.errClosed()
	}
	defer func() { err = db.closedDuring(ctx, err) }()

	// A blank query gets no vector, so that the engine does not ask for one.
	vecs := map[string][]float32{query: nil}
	if strings.TrimSpace(query) != "" {
		v, err := db.engine.EmbedQueryStrict(call, query)
		switch {
		case err == nil:
		case db.strict || ctx.Err() != nil || db.closing.Err() != nil:
			return ctx, db.embedFailure("", err)
		default:
			slog.Warn("zenith: search without the semantic signal: embedder failed", "error", err)
		}
		vecs[query] = v
	}
	if wantRelevance && db.semantic {
		probes, err := db.calibrateRemote(call)
		if err != nil && (db.strict || ctx.Err() != nil || db.closing.Err() != nil) {
			return ctx, db.embedFailure("relevance: ", err)
		}
		maps.Copy(vecs, probes)
		if judged := db.judgedQuery(query); judged != query {
			v, err := db.engine.EmbedQueryStrict(call, judged)
			if err != nil && (db.strict || ctx.Err() != nil || db.closing.Err() != nil) {
				return ctx, db.embedFailure("relevance: ", err)
			}
			vecs[judged] = v
		}
	}
	return embedding.WithQueryVectors(ctx, vecs), nil
}

// useRemote brackets calls to a remote model: Close does not take the model
// (or return) until done is called, and the returned ctx ends as Close begins,
// so a hung server does not hold Close up.
func (db *DB) useRemote(ctx context.Context) (_ context.Context, done func()) {
	db.embedding.RLock()
	ctx, cancel := context.WithCancel(ctx)
	stop := context.AfterFunc(db.closing, cancel)
	return ctx, func() {
		stop()
		cancel()
		db.embedding.RUnlock()
	}
}

// closedDuring reports a failure caused by Close cancelling a call as ErrClosed.
func (db *DB) closedDuring(caller context.Context, err error) error {
	if err != nil && db.closing.Err() != nil && caller.Err() == nil {
		return ErrClosed
	}
	return err
}

// calibrateRemote measures the model's noise floor once and, when the index is
// large enough to be measured against, returns the probe sentences' vectors. A
// failure is returned and the next search tries again.
func (db *DB) calibrateRemote(ctx context.Context) (map[string][]float32, error) {
	select {
	case db.calib <- struct{}{}:
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	defer func() { <-db.calib }()

	db.noiseMu.Lock()
	done := db.noiseDone
	db.noiseMu.Unlock()
	if !done {
		n, err := relevance.Calibrate(func(texts []string) ([][]float32, error) {
			return db.engine.EmbedTextsStrict(ctx, texts)
		}, func(texts []string) ([][]float32, error) {
			vecs, err := db.engine.EmbedQueriesStrict(ctx, texts)
			if err == nil {
				db.probeVecs = probeMap(vecs) // also what the corpus is measured with
			}
			return vecs, err
		})
		if errors.Is(err, embedding.ErrRemote) || (err != nil && ctx.Err() != nil) {
			return nil, err
		}
		db.noiseMu.Lock()
		if err == nil {
			db.noise = n
		}
		db.noiseDone = true
		db.noiseMu.Unlock()
	}

	db.mu.RLock()
	large := !db.closed.Load() && db.engine.Count() >= minCorpusDocs
	db.mu.RUnlock()
	if !large {
		return nil, nil
	}
	if db.probeVecs == nil {
		vecs, err := db.engine.EmbedQueriesStrict(ctx, relevance.Probes)
		if err != nil {
			return nil, err
		}
		db.probeVecs = probeMap(vecs)
	}
	return db.probeVecs, nil
}

// probeMap keys the probes' query vectors by their text.
func probeMap(vecs [][]float32) map[string][]float32 {
	m := make(map[string][]float32, len(vecs))
	for i, p := range relevance.Probes {
		m[p] = vecs[i]
	}
	return m
}

// measureCorpusNoise finds the best cosine each probe sentence reaches against
// a sample of the indexed passages.
func (db *DB) measureCorpusNoise(ctx context.Context) (relevance.Noise, error) {
	ids := db.engine.IDsWithPrefix("")
	if len(ids) > maxCorpusSample {
		// A fresh index lists them in no fixed order; the sample must not follow it.
		slices.Sort(ids)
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
			return relevance.Noise{}, err
		}
		top := math.Inf(-1)
		for _, h := range hits {
			top = math.Max(top, h.Semantic)
		}
		if !math.IsInf(top, -1) {
			best = append(best, top)
		}
	}
	return relevance.CorpusNoise(best)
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
	terms, hits, err := db.engine.ExplainIDs(ctx, db.judgedQuery(query), ids, f)
	if err != nil {
		return nil, prefixed(err)
	}
	noise, err := db.noiseFloor(ctx)
	if err != nil {
		return nil, err
	}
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

// embedFailure reports err so that it matches ErrEmbedding, whichever embedder
// it came from.
func (db *DB) embedFailure(what string, err error) error {
	if errors.Is(err, ErrEmbedding) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("zenith: %s%w", what, err)
	}
	return fmt.Errorf("zenith: %s%w: %w", what, ErrEmbedding, err)
}
