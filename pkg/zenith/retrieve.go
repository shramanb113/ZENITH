package zenith

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/relevance"
	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// PromptContext is retrieved material ready to put in an LLM prompt: numbered
// passages in Text, and Citations whose N match the bracketed numbers.
type PromptContext = retrieval.Context

// Citation ties a passage number in a PromptContext back to what was stored.
// ID is the stored passage id (a chunk id for chunked documents), Source the
// parent document id, Attrs that passage's metadata.
type Citation = retrieval.Citation

// defaultMaxPerSource is what a zero RetrieveOptions.MaxPerSource means;
// negative is unlimited.
const defaultMaxPerSource = -1

// defaultSentenceRelevance is what a zero RetrieveOptions.SentenceRelevance
// means; negative is off.
const defaultSentenceRelevance = -1

const (
	// maxSentenceWords is the longest piece judged as one sentence.
	maxSentenceWords = 40
	// maxSentences bounds the sentences one Retrieve embeds.
	maxSentences = 64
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
	// MinRelevance drops candidate passages whose Relevance (0 to 1, as on
	// Result) is below it, so text that does not answer the query never reaches
	// the prompt. 0 means the default, 0.3, which is deliberately looser than
	// the 0.5 suggested for Search: a model can ignore a weak passage but cannot
	// use one that was dropped. A negative value keeps every candidate.
	MinRelevance float64
	// RelativeFloor is experimental. In (0,1], it replaces MinRelevance: a
	// candidate is kept when its Relevance is at least RelativeFloor times the
	// best Relevance among the candidates. 0 means off.
	RelativeFloor float64
	// EmptyBelow is experimental and read only with RelativeFloor: when even the
	// best candidate's Relevance is below it, Retrieve returns nothing. It is in
	// [0,1].
	EmptyBelow float64
	// MaxPerSource caps how many passages of one source (Citation.Source: a
	// chunked document or file) are kept, the best ranked first. 0 means the
	// default, unlimited; a negative value is always unlimited. It applies to
	// the Candidates hits, so it does not by itself bring in other sources.
	MaxPerSource int
	// SentenceRelevance is experimental. N > 0 also judges the first N
	// candidates sentence by sentence, since one vector for a whole passage
	// dilutes a single fact in it: a passage below the floor takes its best
	// sentence's Relevance when that is higher, and a passage longer than
	// PassageWords is cut around the sentence closest in meaning to the query
	// instead of around the query's words. At most 64 sentences are embedded, in
	// one call. 0 means the default, off; a negative value is always off. It has
	// no effect without an embedding model.
	SentenceRelevance int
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
	if !(ro.RelativeFloor >= 0 && ro.RelativeFloor <= 1) {
		return PromptContext{}, fmt.Errorf("%w: RelativeFloor must be between 0 and 1, got %v", ErrInvalidOption, ro.RelativeFloor)
	}
	if !(ro.EmptyBelow >= 0 && ro.EmptyBelow <= 1) {
		return PromptContext{}, fmt.Errorf("%w: EmptyBelow must be between 0 and 1, got %v", ErrInvalidOption, ro.EmptyBelow)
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
	if ro.MinRelevance == 0 {
		ro.MinRelevance = 0.3
	}
	if ro.DuplicateThreshold == 0 {
		ro.DuplicateThreshold = 0.8
	}
	if ro.MaxPerSource == 0 {
		ro.MaxPerSource = defaultMaxPerSource
	}

	if ro.SentenceRelevance == 0 {
		ro.SentenceRelevance = defaultSentenceRelevance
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

	// floorFor is the relevance a candidate needs, and the best one any has.
	floorFor := func() (floor, best float64) {
		for _, r := range raw {
			best = max(best, rel[r.ID])
		}
		if ro.RelativeFloor > 0 {
			return ro.RelativeFloor * best, best
		}
		return ro.MinRelevance, best
	}
	var closest map[string]string // passage id -> its sentence nearest the query
	if n := min(ro.SentenceRelevance, len(raw)); n > 0 && db.semantic {
		floor, _ := floorFor()
		if closest, err = db.judgeSentences(ctx, query, so.indexFilter(), raw[:n], rel, floor, ro.PassageWords); err != nil {
			return PromptContext{}, err
		}
	}
	floor, best := floorFor()
	if ro.RelativeFloor > 0 && best < ro.EmptyBelow {
		raw = nil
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
		if s, ok := closest[r.ID]; ok {
			text = retrieval.PassageAround(text, s, ro.PassageWords)
		} else {
			text = retrieval.BestPassage(text, query, ro.PassageWords)
		}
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

// judgeSentences looks inside the leading candidates, embedding their sentences
// in one call. When rel is not nil, a passage below floor takes its best
// sentence's relevance if that is higher; the sentence is judged with the
// passage's own keyword evidence. It returns, for each passage whose sentences
// were all read, the one closest in meaning to the query. Only passages that
// are below the floor or longer than words are read.
func (db *DB) judgeSentences(ctx context.Context, query string, f *index.Filter, raw []index.SearchResponse, rel map[string]float64, floor float64, words int) (map[string]string, error) {
	type span struct {
		id       string
		from, to int // its sentences in all
		whole    bool
		low      bool
	}
	var all []string
	var spans []span
	for _, r := range raw {
		text, ok := db.engine.GetText(r.ID)
		if !ok {
			continue
		}
		low := rel != nil && rel[r.ID] < floor
		if !low && (words <= 0 || len(strings.Fields(text)) <= words) {
			continue
		}
		ss := retrieval.Sentences(text, maxSentenceWords)
		room := min(len(ss), maxSentences-len(all))
		if room <= 0 {
			break
		}
		spans = append(spans, span{id: r.ID, from: len(all), to: len(all) + room, whole: room == len(ss), low: low})
		all = append(all, ss[:room]...)
	}
	if len(all) == 0 {
		return nil, nil
	}
	cos := db.engine.Similarities(ctx, query, all)

	var lex map[string]relevance.Lexical
	var noise relevance.Noise
	var low []string
	for _, s := range spans {
		if s.low {
			low = append(low, s.id)
		}
	}
	if len(low) > 0 {
		var err error
		if lex, _, err = db.passageEvidence(ctx, query, f, low); err != nil {
			return nil, err
		}
		noise = db.noiseFloor(ctx)
	}

	closest := make(map[string]string, len(spans))
	for _, s := range spans {
		best := -1
		for i := s.from; i < s.to; i++ {
			// NaN, a sentence that could not be embedded, is never chosen.
			if !math.IsNaN(cos[i]) && (best < 0 || cos[i] > cos[best]) {
				best = i
			}
		}
		if best < 0 {
			continue
		}
		if s.whole {
			closest[s.id] = all[best]
		}
		if l, ok := lex[s.id]; ok {
			rel[s.id] = max(rel[s.id], relevance.Confidence(noise, cos[best], l))
		}
	}
	return closest, nil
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
