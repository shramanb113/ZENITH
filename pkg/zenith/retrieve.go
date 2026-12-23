package zenith

import (
	"context"
	"errors"
	"fmt"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// PromptContext is retrieved material ready to put in an LLM prompt: numbered
// passages in Text, and Citations whose N match the bracketed numbers.
type PromptContext = retrieval.Context

// Citation ties a passage number in a PromptContext back to what was stored.
// ID is the stored passage id (a chunk id for chunked documents), Source the
// parent document id, Attrs that passage's metadata.
type Citation = retrieval.Citation

// What the zero values of the RetrieveOptions fields of the same names mean.
const (
	defaultMaxPerSource  = 1
	defaultMinRelevance  = 0.3 // the absolute bar, used when the relative floor is off
	defaultRelativeFloor = 0.3
	defaultEmptyBelow    = 0.05
)

// RetrieveOptions tunes Retrieve. The zero value is usable.
type RetrieveOptions struct {
	// MaxTokens bounds the returned text. Default 2000.
	MaxTokens int
	// CountTokens measures text in your model's tokens. Default: characters/4.
	CountTokens func(string) int
	// Candidates is how many search hits are considered before diversification
	// and packing. Default 30.
	Candidates int
	// Diversity is the MMR lambda in [0,1]: 1 keeps pure relevance order, lower
	// values penalise passages that repeat ones already chosen. 0 means the
	// default, 0.5. Use a tiny positive value (not 0) for maximum variety.
	Diversity float64
	// DuplicateThreshold is the word-overlap similarity (0-1) at which a
	// passage counts as a repeat of a better-ranked one and is dropped. 0 means
	// the default, 0.8; a negative value keeps every passage.
	DuplicateThreshold float64
	// PassageWords caps how long a passage taken from one document may be. A
	// long document contributes the stretch that best matches the query, not its
	// opening. 0 means the default (150 words, or less for a small MaxTokens); a
	// negative value keeps whole documents.
	PassageWords int
	// MinRelevance is an absolute bar: candidate passages whose Relevance (0 to
	// 1, as on Result) is below it are dropped. Setting it to anything but 0
	// replaces the default relative floor (see RelativeFloor); a negative value
	// keeps every candidate. When the relative floor is off, 0 means 0.3, which
	// is deliberately looser than the 0.5 suggested for Search: a model can
	// ignore a weak passage but cannot use one that was dropped.
	MinRelevance float64
	// RelativeFloor keeps a candidate when its Relevance is at least
	// RelativeFloor times the best Relevance among the candidates, in place of
	// MinRelevance. 0 means the default: 0.3, unless MinRelevance is set, which
	// then applies instead. A negative value switches the relative floor off,
	// leaving the MinRelevance bar.
	RelativeFloor float64
	// EmptyBelow is read only with the relative floor: when even the best
	// candidate's Relevance is below it, Retrieve returns nothing. 0 means the
	// default, 0.05; a negative value never empties the result.
	EmptyBelow float64
	// MaxPerSource caps how many passages of one source (Citation.Source: a
	// chunked document or file) are kept, the best ranked first. 0 means the
	// default, 1; a negative value is unlimited. It applies to the Candidates
	// hits, so it does not by itself bring in other sources.
	MaxPerSource int
}

// Retrieve searches like Search, then turns the hits into prompt material:
// it drops near-duplicate passages (maximal marginal relevance) and packs the
// rest, best first, into MaxTokens with numbered citations. It works at
// passage level: for a chunked document each chunk is its own passage, with the
// parent document as the citation's Source. SearchOptions (filters, weights)
// apply as for Search; Limit does not (Candidates and the budget bound the
// output). Finding nothing is an empty context, not an error.
func (db *DB) Retrieve(ctx context.Context, query string, ro RetrieveOptions, opts ...SearchOption) (pc PromptContext, err error) {
	if db == nil {
		return PromptContext{}, errors.New("zenith: Retrieve called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			db.closed.Store(true)
			pc = PromptContext{}
			err = fmt.Errorf("zenith: internal error: %v", r)
		}
	}()

	if ro.MaxTokens <= 0 {
		ro.MaxTokens = 2000
	}
	if ro.Candidates <= 0 {
		ro.Candidates = 30
	}
	if ro.Diversity != ro.Diversity || ro.Diversity < 0 || ro.Diversity > 1 {
		return PromptContext{}, fmt.Errorf("%w: Diversity must be between 0 and 1, got %v", ErrInvalidOption, ro.Diversity)
	}
	// Written as "not inside" so that NaN is refused too.
	if !(ro.RelativeFloor <= 1) {
		return PromptContext{}, fmt.Errorf("%w: RelativeFloor must be at most 1, got %v", ErrInvalidOption, ro.RelativeFloor)
	}
	if !(ro.EmptyBelow <= 1) {
		return PromptContext{}, fmt.Errorf("%w: EmptyBelow must be at most 1, got %v", ErrInvalidOption, ro.EmptyBelow)
	}
	if ro.Diversity == 0 {
		ro.Diversity = 0.5
	}
	if ro.PassageWords == 0 {
		ro.PassageWords = 150
		// Stay well inside a small budget: roughly two tokens per word of
		// room, so one passage never needs truncating on its own.
		if w := ro.MaxTokens / 2; w < ro.PassageWords {
			ro.PassageWords = max(w, 20)
		}
	}
	// A caller who set MinRelevance asked for that bar, so it is not replaced.
	if ro.RelativeFloor == 0 && ro.MinRelevance == 0 {
		ro.RelativeFloor = defaultRelativeFloor
	}
	if ro.MinRelevance == 0 {
		ro.MinRelevance = defaultMinRelevance
	}
	if ro.EmptyBelow == 0 {
		ro.EmptyBelow = defaultEmptyBelow
	}
	if ro.DuplicateThreshold == 0 {
		ro.DuplicateThreshold = 0.8
	}
	if ro.MaxPerSource == 0 {
		ro.MaxPerSource = defaultMaxPerSource
	}

	so := &searchOptions{limit: db.opts.limit}
	for _, fn := range opts {
		fn(so)
	}
	if so.err != nil {
		return PromptContext{}, so.err
	}

	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return PromptContext{}, ErrClosed
	}

	raw, err := db.engine.SearchFilteredWeighted(ctx, query, so.indexFilter(), weightsFor(query, so.weights))
	if err != nil {
		return PromptContext{}, fmt.Errorf("zenith: %w", err)
	}
	if db.reranker != nil {
		raw = db.reranker.Rerank(ctx, query, raw, db.engine.GetText)
	}
	if len(raw) > ro.Candidates {
		raw = raw[:ro.Candidates]
	}

	var rel map[string]float64
	if (ro.MinRelevance > 0 || ro.RelativeFloor > 0) && len(raw) > 0 {
		ids := make([]string, len(raw))
		for i, r := range raw {
			ids[i] = r.ID
		}
		if rel, err = db.passageRelevance(ctx, query, so.indexFilter(), ids); err != nil {
			return PromptContext{}, err
		}
	}

	floor := ro.MinRelevance
	if ro.RelativeFloor > 0 {
		best := 0.0
		for _, r := range raw {
			best = max(best, rel[r.ID])
		}
		if best < ro.EmptyBelow {
			raw = nil
		}
		floor = ro.RelativeFloor * best
	}

	hits := make([]retrieval.Hit, 0, len(raw))
	for _, r := range raw {
		if rel != nil && rel[r.ID] < floor {
			continue
		}
		text, ok := db.engine.GetText(r.ID)
		if !ok {
			continue
		}
		parent, _ := parseChunkID(r.ID)
		text = retrieval.BestPassage(text, query, ro.PassageWords)
		attrs := db.engine.GetAttrs(r.ID)
		if ref, ok := fileChunk(r.ID, attrs); ok {
			parent = ref.Doc
		}
		hits = append(hits, retrieval.Hit{
			ID:     r.ID,
			Text:   text,
			Source: parent,
			Score:  r.Score,
			Attrs:  index.AttrsToAny(attrs),
		})
	}

	hits = retrieval.CapPerSource(hits, ro.MaxPerSource)
	hits = retrieval.DropNearDuplicates(hits, ro.DuplicateThreshold, nil)
	hits = retrieval.Diversify(hits, len(hits), ro.Diversity, nil)
	return retrieval.Assemble(hits, retrieval.Budget{MaxTokens: ro.MaxTokens, Count: ro.CountTokens}), nil
}

// Count returns how many documents are currently indexed.
func (db *DB) Count() (n int) {
	if db == nil || db.closed.Load() {
		return 0
	}
	defer func() {
		if r := recover(); r != nil {
			db.closed.Store(true)
			n = 0
		}
	}()
	db.mu.RLock()
	defer db.mu.RUnlock()
	return db.documentCount()
}
