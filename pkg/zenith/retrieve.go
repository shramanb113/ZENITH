package zenith

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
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

// What the zero values of the RetrieveOptions fields of the same names mean.
const (
	defaultMaxPerSource  = 1
	defaultMinRelevance  = 0.3 // the absolute bar, used when the relative floor is off
	defaultRelativeFloor = 0.3
	defaultEmptyBelow    = 0.05
)

// defaultSentenceRelevance and defaultSentenceTrim are what a zero
// RetrieveOptions.SentenceRelevance and SentenceTrim mean; negative is off.
const (
	defaultSentenceRelevance = -1
	defaultSentenceTrim      = -1
)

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
	// SentenceRelevance is experimental. One vector for a whole passage dilutes
	// a single fact in it: N > 0 also judges, sentence by sentence, those of the
	// first N candidates that are below the floor, and a passage takes its best
	// sentence's Relevance when that is higher. 0 means the default, off; a
	// negative value is always off.
	SentenceRelevance int
	// SentenceTrim is experimental. N > 0 cuts those of the first N candidates
	// that are longer than PassageWords around the sentence closest in meaning
	// to the query, instead of around the query's words. 0 means the default,
	// off; a negative value is always off.
	//
	// The two share one embedding call of at most 64 sentences, spent on
	// SentenceRelevance first, so in a long list not every candidate is read.
	// Neither has an effect without an embedding model. The sentences are
	// embedded without the database lock; a passage that is written to or
	// deleted meanwhile is left out of the result.
	SentenceTrim int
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

	if ro.SentenceRelevance == 0 {
		ro.SentenceRelevance = defaultSentenceRelevance
	}
	if ro.SentenceTrim == 0 {
		ro.SentenceTrim = defaultSentenceTrim
	}

	so := &searchOptions{limit: db.opts.limit}
	for _, fn := range opts {
		fn(so)
	}
	if so.err != nil {
		return PromptContext{}, so.err
	}

	found, err := db.candidates(ctx, query, so, ro)
	if err != nil {
		return PromptContext{}, err
	}
	// floorFor is the relevance a candidate needs, and the best one any has.
	floorFor := func() (floor, best float64) {
		for _, c := range found.list {
			best = max(best, c.relevance)
		}
		if ro.RelativeFloor > 0 {
			return ro.RelativeFloor * best, best
		}
		return ro.MinRelevance, best
	}
	if (ro.SentenceRelevance > 0 || ro.SentenceTrim > 0) && db.semantic {
		floor, _ := floorFor()
		if err := db.judgeSentences(ctx, query, &found, floor, ro); err != nil {
			return PromptContext{}, err
		}
	}
	floor, best := floorFor()
	if ro.RelativeFloor > 0 && best < ro.EmptyBelow {
		found.list = nil
	}

	hits := make([]retrieval.Hit, 0, len(found.list))
	for _, c := range found.list {
		if found.judged && c.relevance < floor {
			continue
		}
		parent, _ := parseChunkID(c.id)
		if ref, ok := fileChunk(c.id, c.attrs); ok {
			parent = ref.Doc
		}
		hits = append(hits, retrieval.Hit{
			ID:     c.id,
			Text:   cutPassage(c.text, query, c.sentence, ro.PassageWords),
			Source: parent,
			Score:  c.score,
			Attrs:  index.AttrsToAny(c.attrs),
		})
	}

	hits = retrieval.CapPerSource(hits, ro.MaxPerSource)
	hits = retrieval.DropNearDuplicates(hits, ro.DuplicateThreshold, nil)
	hits = retrieval.Diversify(hits, len(hits), ro.Diversity, nil)
	return retrieval.Assemble(hits, retrieval.Budget{MaxTokens: ro.MaxTokens, Count: ro.CountTokens}), nil
}

// candidate is one search hit of Retrieve, copied out of the index.
type candidate struct {
	id, text  string
	attrs     index.Attrs
	score     float64
	relevance float64
	lex       relevance.Lexical
	explained bool   // lex holds the engine's evidence
	sentence  string // the sentence to cut the passage around; "" for none
}

type candidateList struct {
	list   []candidate
	judged bool // there is a floor, and relevance is set
	noise  relevance.Noise
}

// candidates searches and copies out what Retrieve needs of each hit, so that
// nothing later has to hold the database lock while it works.
func (db *DB) candidates(ctx context.Context, query string, so *searchOptions, ro RetrieveOptions) (out candidateList, err error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return out, ErrClosed
	}

	raw, err := db.engine.SearchFilteredWeighted(ctx, query, so.indexFilter(), so.rankingWeights(query))
	if err != nil {
		return out, fmt.Errorf("zenith: %w", err)
	}
	if db.reranker != nil {
		raw = db.reranker.Rerank(ctx, query, raw, db.engine.GetText)
	}
	if so.byDocument {
		raw = expandGroups(raw, ro.MaxPerSource, ro.Candidates)
	}
	if len(raw) > ro.Candidates {
		raw = raw[:ro.Candidates]
	}

	var lex map[string]relevance.Lexical
	var cos map[string]float64
	out.judged = (ro.MinRelevance > 0 || ro.RelativeFloor > 0) && len(raw) > 0
	if out.judged {
		ids := make([]string, len(raw))
		for i, r := range raw {
			ids[i] = r.ID
		}
		if lex, cos, err = db.passageEvidence(ctx, query, so.indexFilter(), ids); err != nil {
			return out, err
		}
		out.noise = db.noiseFloor(ctx)
	}

	out.list = make([]candidate, 0, len(raw))
	for _, r := range raw {
		text, ok := db.engine.GetText(r.ID)
		if !ok {
			continue
		}
		c := candidate{id: r.ID, text: text, attrs: db.engine.GetAttrs(r.ID), score: r.Score}
		if c.lex, c.explained = lex[r.ID]; c.explained {
			c.relevance = relevance.Confidence(out.noise, cos[r.ID], c.lex)
		}
		out.list = append(out.list, c)
	}
	return out, ctx.Err()
}

// judgeSentences looks inside the leading candidates, embedding their sentences
// in one call. First come those that SentenceRelevance can lift over floor,
// each judged with its passage's own keyword evidence; what is left of
// maxSentences goes to those that SentenceTrim has to cut. It holds db.mu only
// after the embedding, to drop candidates that changed during it.
func (db *DB) judgeSentences(ctx context.Context, query string, found *candidateList, floor float64, ro RetrieveOptions) error {
	type span struct {
		at       int // index in found.list
		from, to int // its sentences in all
		whole    bool
		lift     bool
	}
	var all []string
	var spans []span
	below := func(c candidate) bool { return found.judged && c.relevance < floor }
	long := func(c candidate) bool { return ro.PassageWords > 0 && len(strings.Fields(c.text)) > ro.PassageWords }

	for i, c := range found.list[:max(0, min(ro.SentenceRelevance, len(found.list)))] {
		if !below(c) || len(all) == maxSentences {
			continue
		}
		ss := retrieval.Sentences(c.text, maxSentenceWords)
		n := min(len(ss), maxSentences-len(all))
		spans = append(spans, span{at: i, from: len(all), to: len(all) + n, whole: n == len(ss), lift: true})
		all = append(all, ss[:n]...)
	}
	for i, c := range found.list[:max(0, min(ro.SentenceTrim, len(found.list)))] {
		// A passage below the floor is not returned, unless it was lifted and
		// so has been read already.
		if below(c) || !long(c) {
			continue
		}
		// A partly read passage cannot be cut by its best sentence.
		if ss := retrieval.Sentences(c.text, maxSentenceWords); len(ss) <= maxSentences-len(all) {
			spans = append(spans, span{at: i, from: len(all), to: len(all) + len(ss), whole: true})
			all = append(all, ss...)
		}
	}
	if len(all) == 0 {
		return ctx.Err()
	}

	// Lock order, as in Close: embedding before mu.
	db.embedding.RLock()
	defer db.embedding.RUnlock()
	if db.closed.Load() {
		return ErrClosed
	}
	cos := db.engine.Similarities(ctx, query, all)
	if err := ctx.Err(); err != nil {
		return err
	}

	for _, s := range spans {
		c := &found.list[s.at]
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
		if s.whole && s.at < ro.SentenceTrim && long(*c) {
			c.sentence = all[best]
		}
		if s.lift && c.explained {
			c.relevance = max(c.relevance, relevance.Confidence(found.noise, cos[best], c.lex))
		}
	}

	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return ErrClosed
	}
	found.list = slices.DeleteFunc(found.list, func(c candidate) bool {
		text, ok := db.engine.GetText(c.id)
		// Compared as printed, so that a NaN attribute equals itself.
		return !ok || text != c.text || fmt.Sprint(db.engine.GetAttrs(c.id)) != fmt.Sprint(c.attrs)
	})
	return nil
}

// cutPassage cuts text to at most words words: around sentence when it is given
// and text holds it, otherwise around the query's words.
func cutPassage(text, query, sentence string, words int) string {
	if sentence != "" {
		if p := retrieval.PassageAround(text, sentence, words); p != "" {
			return p
		}
	}
	return retrieval.BestPassage(text, query, words)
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
