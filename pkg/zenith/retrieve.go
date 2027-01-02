package zenith

import (
	"context"
	"errors"
	"fmt"
	"math"
	"path"
	"slices"
	"sort"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/retrieval"
	"github.com/shramanb113/ZENITH/internal/ingest/chunk"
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
	defaultFloorFrom     = 0.3 // the old absolute bar: below it relevance is not evidence
	defaultSentenceTrim  = 10
	defaultMaxSentences  = 256 // the smallest of 64, 128, 256 that kept 7 of 9 on both long-fact sets
	tailHead             = 3   // passages TailWords leaves whole
	defaultTailWords     = 60  // better than off on restic, SciFact and NFCorpus; 40 to 80 measured alike
	siblingsRead         = 3   // passages of one source the sentence step chooses among
)

// RetrieveOptions tunes Retrieve. The zero value is usable.
type RetrieveOptions struct {
	// MaxTokens bounds the returned text. Default 2000.
	MaxTokens int
	// MaxPassages caps how many passages are returned. 0 means as many as fit
	// in MaxTokens.
	MaxPassages int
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
	// FloorFrom: with an embedding model, the relative floor drops
	// candidates only when the best candidate's Relevance is at least
	// FloorFrom. Below that no candidate's Relevance is evidence enough to drop
	// another (for a paraphrased question about one sentence in a long passage
	// it measures a few shared common words), so all are kept in ranked order.
	// EmptyBelow still applies. It also overrides a RelativeFloor the caller
	// set. Without a model Relevance is keyword coverage, which is evidence,
	// and FloorFrom is not applied. 0 means the default, 0.3; a negative value
	// applies the floor always.
	FloorFrom float64
	// SentenceTrim reads the candidate passages of the first N sources (after
	// the floor) sentence by sentence, when a source is longer than
	// PassageWords or has several passages: each long passage is cut around
	// its sentence closest in meaning to the query instead of around the
	// query's words (which a paraphrased question does not share), and the
	// passage holding the source's best sentence is the one MaxPerSource
	// keeps. 0 means the default, 10; a negative value is off.
	// A passage with stored sentence vectors (see WithoutSentenceVectors) is
	// read only inside its best sentence group, or not at all when it is one
	// group, so that a call embeds few sentences. The only candidate of its
	// source is cut around that group without reading it, when the group fits
	// in PassageWords and SentenceRank is off.
	// With MaxPerSource 1 the first N sources are read through up to three of
	// their matched passages, so that the one with the best sentence is kept.
	// A code file keeps the passage the search ranked: on code the choice by
	// sentence found no more, and on one question set less.
	SentenceTrim int
	// SentenceRank reorders the first N candidates (after the floor) by their
	// best sentence's similarity to the query instead of by the search's rank,
	// so that one sentence about the question inside a long passage on other
	// things counts as much as a short passage about it. Only candidates read
	// whole within MaxSentences are reordered, the rest keep their place after
	// them. It is skipped when the database has a reranker, whose order it
	// would otherwise replace. The default, 0, is off, as is a negative value:
	// the group vectors stored with each passage (WithoutSentenceVectors) do
	// this work without reading passages at search time. An index built without
	// them can set it, at the cost of embedding sentences in every call.
	SentenceRank int
	// MaxSentences bounds how many pieces SentenceRank and SentenceTrim embed
	// for one Retrieve. When the passages they read hold more sentences,
	// neighbouring sentences are joined into longer pieces so that all of them
	// are still read. The pieces are embedded in one batch, after the database lock is released, and
	// cached, so asking again does not embed them again. If that embedding fails nothing is
	// reordered or cut by sentence. 0 means the default, 256. Without an
	// embedding model SentenceTrim and SentenceRank have no effect.
	MaxSentences int
	// FileTerms, when positive, is the weight of a third ranked list over the
	// files AddFile stored: each file is scored by the rare query words found
	// anywhere in it or in its path, and that list is fused with the keyword and
	// vector ones (the keyword list weighs 1). It needs MaxPerSource 1, the
	// default, and does nothing otherwise, or with WithMinMaxFusion, or when
	// WithIdentBoost matched something. 0, the default, is off. Experimental.
	FileTerms float64
	// TailWords fits more sources into the same context: after
	// the third passage each is cut to this many words, around the same words
	// or sentence as PassageWords cuts around, and the budget is what the
	// context without TailWords used, so it never grows. Which passages are
	// ranked where does not change, and a context that already holds every
	// passage is returned as it is. It embeds nothing more: a passage is cut
	// around the sentence SentenceTrim or SentenceRank found in it, else around
	// its best stored sentence group, else around the query's words. 0 means
	// 60; a negative value cuts nothing further.
	TailWords int
}

// Retrieve searches like Search, then turns the hits into prompt material:
// it drops near-duplicate passages (maximal marginal relevance) and packs the
// rest, best first, into MaxTokens with numbered citations. It works at
// passage level: for a chunked document each chunk is its own passage, with the
// parent document as the citation's Source. SearchOptions (filters, weights)
// apply as for Search; Limit does not (Candidates and the budget bound the
// output). Finding nothing is an empty context, not an error.
//
// Unlike Search, Retrieve also ranks a passage by the best of its sentence
// groups, when their vectors are stored (see WithoutSentenceVectors): the
// leading 300 passages by vector similarity are rescored. Relevance, and so
// MinRelevance, RelativeFloor, EmptyBelow and FloorFrom, still judge the whole
// passage.
func (db *DB) Retrieve(ctx context.Context, query string, ro RetrieveOptions, opts ...SearchOption) (pc PromptContext, err error) {
	if db == nil {
		return PromptContext{}, errors.New("zenith: Retrieve called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			pc = PromptContext{}
			err = db.poisoned(r)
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
	if !(ro.FloorFrom <= 1) {
		return PromptContext{}, fmt.Errorf("%w: FloorFrom must be at most 1, got %v", ErrInvalidOption, ro.FloorFrom)
	}
	if !(ro.EmptyBelow <= 1) {
		return PromptContext{}, fmt.Errorf("%w: EmptyBelow must be at most 1, got %v", ErrInvalidOption, ro.EmptyBelow)
	}
	if ro.MinRelevance != ro.MinRelevance {
		return PromptContext{}, fmt.Errorf("%w: MinRelevance must be a number", ErrInvalidOption)
	}
	if !(ro.FileTerms >= 0 && ro.FileTerms <= math.MaxFloat64) {
		return PromptContext{}, fmt.Errorf("%w: FileTerms must be 0 or more, got %v", ErrInvalidOption, ro.FileTerms)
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
	if ro.FloorFrom == 0 {
		ro.FloorFrom = defaultFloorFrom
	}
	if ro.TailWords == 0 {
		ro.TailWords = defaultTailWords
	}
	if ro.SentenceTrim == 0 {
		ro.SentenceTrim = defaultSentenceTrim
	}
	if ro.MaxSentences <= 0 {
		ro.MaxSentences = defaultMaxSentences
	}

	so := &searchOptions{limit: db.opts.limit}
	for _, fn := range opts {
		fn(so)
	}
	if so.err != nil {
		return PromptContext{}, so.err
	}
	// With one passage per source wanted, a file or document is ranked once,
	// so a long one does not use up the candidates (measured: design/EVAL.md).
	if ro.MaxPerSource == 1 {
		so.byDocument, so.groupFiles = true, true
		if ro.FileTerms > 0 {
			so.weights.FileList, so.weights.FilePath = ro.FileTerms, filePath
		}
	}

	ctx, err = db.remoteVectors(ctx, query, true)
	if err != nil {
		return PromptContext{}, err
	}
	// The built-in model is asked from several steps below; one run serves all.
	ctx = embedding.WithQueryMemo(ctx)

	hits, stored, ranked, err := db.candidateHits(ctx, query, so, ro)
	if err != nil {
		return PromptContext{}, err
	}
	whole := make(map[string]string, len(hits))
	uncut := make(map[string]retrieval.Hit, len(hits))
	for _, h := range hits {
		whole[h.ID], uncut[h.ID] = h.Text, h
	}
	// SentenceRank orders what the search ranked, not the passages added after.
	ro.SentenceRank = min(ro.SentenceRank, ranked)
	hits, focus, err := db.sentenceStep(ctx, query, hits, stored, ro)
	if err != nil {
		return PromptContext{}, err
	}
	quote := func(hits []retrieval.Hit) {
		quoteExactly(hits, whole)
		for i := range hits {
			hits[i].Text = plainNewlines(hits[i].Text)
		}
	}
	quote(hits)
	hits = retrieval.CapPerSource(hits, ro.MaxPerSource)
	hits = retrieval.DropNearDuplicates(hits, ro.DuplicateThreshold, nil)
	hits = retrieval.Diversify(hits, len(hits), ro.Diversity, nil)
	budget := retrieval.Budget{MaxTokens: ro.MaxTokens, Count: ro.CountTokens, MaxPassages: ro.MaxPassages}
	pc = retrieval.Assemble(hits, budget)
	tail := ro.TailWords > 0 && (ro.PassageWords < 0 || ro.TailWords < ro.PassageWords)
	if !tail || !pc.Truncated || len(pc.Citations) == 0 || len(hits) <= tailHead {
		return pc, nil
	}
	short := slices.Clone(hits)
	for i := tailHead; i < len(short); i++ {
		// From the stored passage, whose position attributes quote narrows.
		short[i] = cutAround(uncut[short[i].ID], focus, query, ro.TailWords)
	}
	quote(short[tailHead:])
	budget.MaxTokens = pc.Tokens
	return retrieval.Assemble(short, budget), nil
}

// cutAround cuts the stored passage h to words words around its words
// focus[h.ID], or around the query's words when it has none. Of a focus longer
// than the cut, the part with the query's words is kept.
func cutAround(h retrieval.Hit, focus map[string][2]int, query string, words int) retrieval.Hit {
	fields := strings.Fields(h.Text)
	at, ok := focus[h.ID]
	switch {
	case !ok || len(fields) <= words:
		h.Text = retrieval.BestPassage(h.Text, query, words)
	case at[1]-at[0] > words:
		h.Text = retrieval.BestPassage(strings.Join(fields[at[0]:at[1]], " "), query, words)
	default:
		h.Text = retrieval.WindowAround(fields, at, words)
	}
	return h
}

// tailFocus is the range of words that answers the query best in each passage
// of the first trim sources, by id, as far as it is known without the model:
// the sentence read found, else the best stored group. hits hold whole texts.
func tailFocus(hits []retrieval.Hit, stored []storedRead, read map[string][2]int, trim int) map[string][2]int {
	out := map[string][2]int{}
	sources := map[string]bool{}
	for i, h := range hits {
		// A sentence that was read is used whichever source it is in.
		if at, ok := read[h.ID]; ok {
			out[h.ID] = at
		}
		if !sources[h.Source] {
			if len(sources) >= trim {
				continue
			}
			sources[h.Source] = true
		}
		if _, ok := read[h.ID]; ok {
			continue
		} else if i < len(stored) && stored[i].ok && !stored[i].whole {
			out[h.ID] = stored[i].span
		}
	}
	return out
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

// candidateHits searches and returns Retrieve's candidates after the floor,
// with their whole texts copied out, so that nothing after it holds db.mu. The
// second result, parallel to them, is what their stored vectors say about the
// query; it is nil when the sentence step has no use for it.
//
// The first ranked hits are the search's candidates. With one passage per
// source wanted the search ranks a source once, as one passage, so others of
// it that matched are added after them for the sentence step to choose from
// (see siblings); CapPerSource keeps one of them.
func (db *DB) candidateHits(ctx context.Context, query string, so *searchOptions, ro RetrieveOptions) (_ []retrieval.Hit, _ []storedRead, ranked int, _ error) {
	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return nil, nil, 0, db.errClosed()
	}

	weights := so.rankingWeights(query)
	weights.SentenceGroups = !db.opts.noSentenceVectors
	raw, err := db.engine.SearchFilteredWeighted(ctx, query, so.indexFilter(), weights)
	if err != nil {
		return nil, nil, 0, prefixed(err)
	}
	raw = db.rerank(ctx, query, so.weights, raw)
	if so.byDocument {
		raw = expandGroups(raw, ro.MaxPerSource, ro.Candidates)
	}
	if len(raw) > ro.Candidates {
		raw = raw[:ro.Candidates]
	}

	var rel map[string]float64
	// Always scored: citations report Relevance even when nothing is dropped.
	if len(raw) > 0 {
		ids := make([]string, len(raw))
		for i, r := range raw {
			ids[i] = r.ID
		}
		if rel, err = db.passageRelevance(ctx, query, so.indexFilter(), ids); err != nil {
			return nil, nil, 0, err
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
		if db.semantic && best < ro.FloorFrom {
			floor = 0
		}
	}

	hits := make([]retrieval.Hit, 0, len(raw))
	var kept []index.SearchResponse
	for _, r := range raw {
		if rel != nil && rel[r.ID] < floor {
			continue
		}
		if h, ok := db.hit(r.ID, r.Score, rel[r.ID]); ok {
			hits = append(hits, h)
			kept = append(kept, r)
		}
	}
	ranked = len(hits)

	// Only stored sentence vectors keep the extra reading small, so without
	// them nothing is added.
	if ro.MaxPerSource == 1 && ro.SentenceTrim > 0 && ro.PassageWords > 0 && db.wantsGroups() {
		if extra := siblings(kept, ro.SentenceTrim, siblingsRead); len(extra) > 0 {
			ids := make([]string, len(extra))
			for i, r := range extra {
				ids[i] = r.ID
			}
			if rel, err = db.passageRelevance(ctx, query, so.indexFilter(), ids); err != nil {
				return nil, nil, 0, err
			}
			for _, r := range extra {
				if rel[r.ID] < floor {
					continue
				}
				if h, ok := db.hit(r.ID, r.Score, rel[r.ID]); ok && !codeSource(h) {
					hits = append(hits, h)
				}
			}
		}
	}

	stored := db.storedReads(ctx, query, hits, ro)
	// An added passage with nothing stored would have its whole source read
	// sentence by sentence.
	n := ranked
	for i := ranked; i < len(hits); i++ {
		if i < len(stored) && stored[i].ok {
			hits[n], stored[n] = hits[i], stored[i]
			n++
		}
	}
	if stored != nil {
		stored = stored[:n]
	}
	return hits[:n], stored, ranked, nil
}

// siblings lists, for each of the first sources candidates, the passages of its
// source that the search ranked after it, up to perSource with the candidate.
func siblings(raw []index.SearchResponse, sources, perSource int) []index.SearchResponse {
	var out []index.SearchResponse
	for _, r := range raw[:min(len(raw), sources)] {
		for _, id := range r.Rest[:min(len(r.Rest), perSource-1)] {
			out = append(out, index.SearchResponse{ID: id, Score: r.Score})
		}
	}
	return out
}

// codeSource reports whether h is a passage of a code file, named by its source
// or, when that name has no extension, by its "source" attribute.
func codeSource(h retrieval.Hit) bool {
	name := h.Source
	if path.Ext(strings.ReplaceAll(name, `\`, "/")) == "" {
		name, _ = h.Attrs["source"].(string)
	}
	return chunk.LangOf(name) == chunk.Code
}

// hit is the stored passage id as a candidate. Caller holds db.mu.
func (db *DB) hit(id string, score, relevance float64) (retrieval.Hit, bool) {
	text, ok := db.engine.GetText(id)
	if !ok {
		return retrieval.Hit{}, false
	}
	parent, _ := parseChunkID(id)
	attrs := db.engine.GetAttrs(id)
	if ref, ok := fileChunk(id, attrs); ok {
		parent = ref.Doc
	}
	return retrieval.Hit{
		ID:     id,
		Text:   text,
		Source: parent,
		Score:  score,
		Attrs:  index.AttrsToAny(attrs),

		Relevance: relevance,
	}, true
}

// storedRead is what the stored vectors of a candidate say about the query, in
// place of reading it sentence by sentence.
type storedRead struct {
	ok    bool
	whole bool    // one sentence group: cos is the passage's own
	cos   float64 // of the best sentence group, or of the passage
	span  [2]int  // that group's words
}

// storedReads looks up the stored vectors of hits. A passage that should have
// group vectors and has none is left to be read by sentence. Caller holds db.mu.
func (db *DB) storedReads(ctx context.Context, query string, hits []retrieval.Hit, ro RetrieveOptions) []storedRead {
	rank := ro.SentenceRank > 0 && db.reranker == nil
	if len(hits) == 0 || !db.wantsGroups() || (!rank && ro.SentenceTrim <= 0) {
		return nil
	}
	q := db.engine.EmbedQueryText(ctx, query)
	if len(q) == 0 {
		return nil
	}
	out := make([]storedRead, len(hits))
	for i, h := range hits {
		passage, groups, ok := db.engine.StoredCosines(q, h.ID)
		if !ok {
			continue
		}
		spans := retrieval.SentenceGroupSpans(h.Text)
		switch {
		case spans == nil:
			out[i] = storedRead{ok: true, whole: true, cos: passage}
		case len(groups) == len(spans):
			best := 0
			for k := range groups {
				if groups[k] > groups[best] {
					best = k
				}
			}
			out[i] = storedRead{ok: true, cos: groups[best], span: spans[best]}
		}
	}
	return out
}

// sentenceStep cuts every hit to ro.PassageWords and, with a model, applies
// SentenceTrim and SentenceRank, from the stored vectors where they suffice.
// With ro.TailWords it also returns the words a shorter cut of each passage
// goes around (see tailFocus). It runs without db.mu, holding only db.embedding
// so that Close cannot take the model away meanwhile; Close cancels its calls
// to a remote model (see useRemote).
func (db *DB) sentenceStep(ctx context.Context, query string, hits []retrieval.Hit, stored []storedRead, ro RetrieveOptions) (_ []retrieval.Hit, focus map[string][2]int, err error) {
	rank := ro.SentenceRank
	if db.reranker != nil {
		rank = -1 // the reranker's order stands
	}
	if !db.semantic || (rank <= 0 && ro.SentenceTrim <= 0) {
		return cutByWords(hits, query, ro.PassageWords), nil, nil
	}
	if db.remote {
		caller := ctx
		var done func()
		ctx, done = db.useRemote(ctx)
		defer done()
		defer func() { err = db.closedDuring(caller, err) }()
	} else {
		db.embedding.RLock()
		defer db.embedding.RUnlock()
	}
	if db.closed.Load() {
		return nil, nil, db.errClosed()
	}
	embed := func(ctx context.Context, texts []string) ([]float32, [][]float32, error) {
		q := db.engine.EmbedQueryText(ctx, query)
		if len(q) == 0 {
			return nil, nil, errors.New("zenith: query embedding failed")
		}
		vecs, err := db.engine.EmbedScratch(ctx, texts)
		return q, vecs, err
	}
	uncut := slices.Clone(hits)
	hits, read, err := applySentences(ctx, query, hits, ro.PassageWords, ro.SentenceTrim, rank, ro.MaxSentences, db.window, stored, embed)
	if err != nil || ro.TailWords <= 0 {
		return hits, nil, err
	}
	return hits, tailFocus(uncut, stored, read, ro.SentenceTrim), nil
}

// cutByWords cuts every hit around the query's words.
func cutByWords(hits []retrieval.Hit, query string, words int) []retrieval.Hit {
	for i := range hits {
		hits[i].Text = retrieval.BestPassage(hits[i].Text, query, words)
	}
	return hits
}

// sentenceEmbedder returns the query's vector and one vector per text, all
// in one call, or an error.
type sentenceEmbedder func(ctx context.Context, texts []string) ([]float32, [][]float32, error)

// applySentences reads hits sentence by sentence: the leading rank hits, and
// every passage of the first trim sources that are long or have several
// passages. It embeds at most maxSentences pieces: when the passages hold more
// sentences than that, neighbouring sentences are joined into pieces of up to
// a few dozen words, as few as needed, so every wanted passage is still read.
// Joined sentences stay within what window says the model reads (nil: no
// bound); a passage that then does not fit under the cap is left unread.
//
//   - trim > 0: a long passage of those sources is cut around its sentence
//     closest to the query, and the passage holding a source's best sentence
//     takes the place of the source's best-ranked passage.
//   - rank > 0: the leading hits that were read are reordered by their best
//     sentence; the rest keep their places after them.
//
// Of a hit with stored vectors (stored, parallel to hits) only the sentences of
// its best sentence group are embedded; a passage of one group is judged by its
// own vector. The passages of one source are all read one way, so that they
// compare. With rank off, a source's only hit whose best group fits in words is
// cut around that group and no sentence is embedded: there is nothing to
// compare it with.
//
// Every hit not cut by sentence is cut around the query's words. If the
// embedding fails or returns a bad vector, nothing is reordered or cut by
// sentence; if ctx is done, its error is returned.
//
// The second result is the best sentence, as a range of words, of each hit whose
// sentences were embedded, by id.
func applySentences(ctx context.Context, query string, hits []retrieval.Hit, words, trim, rank, maxSentences int, window embedding.TokenCounter, stored []storedRead, embed sentenceEmbedder) ([]retrieval.Hit, map[string][2]int, error) {
	type read struct {
		fields  []string
		spans   [][2]int
		from    int // its first sentence in texts
		best    int // its best sentence in spans
		bestCos float64
	}
	reads := make([]*read, len(hits)) // by position in hits; nil = not read
	var texts []string
	// Which hits to read: the leading rank hits, then every passage of the
	// first trim sources that are long or have several passages.
	want := make([]bool, len(hits))
	ranked := min(len(hits), max(rank, 0)) // hits[:ranked] are reordered
	for i := 0; i < ranked; i++ {
		want[i] = true
	}
	trimmed := map[string]bool{} // sources SentenceTrim reads
	if trim > 0 && words > 0 {
		bySource := map[string][]int{}
		var order []string
		for i, h := range hits {
			if _, ok := bySource[h.Source]; !ok {
				order = append(order, h.Source)
			}
			bySource[h.Source] = append(bySource[h.Source], i)
		}
		for _, src := range order[:min(len(order), trim)] {
			at := bySource[src]
			if len(at) == 1 && len(strings.Fields(hits[at[0]].Text)) <= words {
				continue
			}
			trimmed[src] = true
			for _, i := range at {
				want[i] = true
			}
		}
	}
	// What the stored vectors already tell is not embedded.
	usable := func(i int) bool {
		if i >= len(stored) || !stored[i].ok {
			return false
		}
		// Only a group says where to cut a passage longer than words.
		return !stored[i].whole || words <= 0 || len(strings.Fields(hits[i].Text)) <= words
	}
	bySentence := map[string]bool{} // sources with a passage to embed
	for i, h := range hits {
		if want[i] && !usable(i) {
			bySentence[h.Source] = true
		}
	}
	perSource := map[string]int{}
	for _, h := range hits {
		perSource[h.Source]++
	}
	for i, h := range hits {
		if want[i] && !bySentence[h.Source] {
			span := stored[i].span
			fields := strings.Fields(h.Text)
			want[i] = false
			// A group's vector dilutes the one sentence that answers, which
			// then loses to a passage that is vaguely on the subject. So the
			// sentences of the best group, and no others, are embedded.
			lone := rank <= 0 && perSource[h.Source] == 1 && span[1]-span[0] <= words
			if !stored[i].whole && !lone {
				var in [][2]int
				for _, sp := range retrieval.SentenceSpans(h.Text) {
					if sp[0] >= span[0] && sp[1] <= span[1] {
						in = append(in, sp)
					}
				}
				if len(in) > 0 && len(texts)+len(in) <= maxSentences {
					reads[i] = &read{fields: fields, spans: in, from: len(texts), best: -1, bestCos: math.Inf(-1)}
					for _, sp := range in {
						texts = append(texts, strings.Join(fields[sp[0]:sp[1]], " "))
					}
					continue
				}
			}
			reads[i] = &read{fields: fields, spans: [][2]int{span}, from: -1, best: 0, bestCos: stored[i].cos}
		}
	}
	// Sentences are joined into pieces of up to limit words so that all the
	// wanted passages fit in maxSentences pieces: one sentence each when they
	// fit, a few sentences each when they do not.
	spans := make([][][2]int, len(hits))
	total := 0
	for i := range hits {
		if want[i] {
			spans[i] = retrieval.SentenceSpans(hits[i].Text)
			total += len(spans[i])
		}
	}
	// tokens[i][k] is the size of sentence k of hit i, as the model counts it.
	tokens := make([][]int, len(hits))
	group := func(i, limit int) [][2]int {
		var out [][2]int
		size := 0 // of the last piece
		for k, sp := range spans[i] {
			t := 0
			if window != nil {
				t = tokens[i][k]
			}
			if n := len(out); n > 0 && sp[1]-out[n-1][0] <= limit && (window == nil || size+t <= window.TokenBudget()) {
				out[n-1][1] = sp[1]
				size += t
			} else {
				out = append(out, sp)
				size = t
			}
		}
		return out
	}
	if total > maxSentences-len(texts) {
		if window != nil {
			for i := range hits {
				if !want[i] {
					continue
				}
				fields := strings.Fields(hits[i].Text)
				for _, sp := range spans[i] {
					tokens[i] = append(tokens[i], window.CountTokens(strings.Join(fields[sp[0]:sp[1]], " ")))
				}
			}
		}
		for limit := 40; ; limit += limit / 4 {
			n := 0
			grouped := make([][][2]int, len(hits))
			for i := range hits {
				if want[i] {
					grouped[i] = group(i, limit)
					n += len(grouped[i])
				}
			}
			if n <= maxSentences-len(texts) || limit > 1<<20 {
				spans = grouped
				break
			}
		}
	}
	for i := range hits {
		if !want[i] || len(spans[i]) == 0 {
			continue
		}
		fields := strings.Fields(hits[i].Text)
		if len(texts)+len(spans[i]) > maxSentences {
			continue // it does not fit, joined as far as the window allows
		}
		reads[i] = &read{fields: fields, spans: spans[i], from: len(texts), best: -1, bestCos: math.Inf(-1)}
		for _, sp := range spans[i] {
			texts = append(texts, strings.Join(fields[sp[0]:sp[1]], " "))
		}
	}
	// A rank hit that could not be read ends the reordered prefix; a trim
	// source with an unread passage is not trimmed.
	for i := 0; i < ranked; i++ {
		if reads[i] == nil {
			ranked = i
			break
		}
	}
	for i, h := range hits {
		if trimmed[h.Source] && reads[i] == nil {
			delete(trimmed, h.Source)
		}
	}
	var q []float32
	var vecs [][]float32
	var err error
	if len(texts) > 0 {
		q, vecs, err = embed(ctx, texts)
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, nil, cerr
	}
	if err != nil || len(vecs) != len(texts) {
		return cutByWords(hits, query, words), nil, nil
	}
	best := map[string][2]int{}
	for i, r := range reads {
		if r == nil || r.from < 0 {
			continue
		}
		for k := range r.spans {
			c := cosine(q, vecs[r.from+k])
			if math.IsInf(c, -1) || math.IsNaN(c) {
				return cutByWords(hits, query, words), nil, nil
			}
			if c > r.bestCos {
				r.best, r.bestCos = k, c
			}
		}
		best[hits[i].ID] = r.spans[r.best]
	}

	for i, r := range reads {
		if r != nil && trimmed[hits[i].Source] && words > 0 && len(r.fields) > words {
			hits[i].Text = retrieval.WindowAround(r.fields, r.spans[r.best], words)
		} else {
			hits[i].Text = retrieval.BestPassage(hits[i].Text, query, words)
		}
	}
	// SentenceTrim: a source's best sentence moves to its first place.
	if len(trimmed) > 0 {
		first, bestAt := map[string]int{}, map[string]int{}
		for i, r := range reads {
			src := hits[i].Source
			if r == nil || !trimmed[src] {
				continue
			}
			if _, ok := first[src]; !ok {
				first[src], bestAt[src] = i, i
			} else if r.bestCos > reads[bestAt[src]].bestCos {
				bestAt[src] = i
			}
		}
		for src, f := range first {
			if b := bestAt[src]; b != f {
				hits[f], hits[b] = hits[b], hits[f]
				reads[f], reads[b] = reads[b], reads[f]
			}
		}
	}
	// SentenceRank: the leading hits by their best sentence. A swap above can
	// only move a read hit into the prefix, so every prefix hit is read.
	if ranked > 1 {
		idx := make([]int, ranked)
		for i := range idx {
			idx[i] = i
		}
		key := func(i int) float64 {
			if reads[i] == nil {
				return math.Inf(-1)
			}
			return reads[i].bestCos
		}
		sort.SliceStable(idx, func(a, b int) bool { return key(idx[a]) > key(idx[b]) })
		lead := make([]retrieval.Hit, ranked)
		for k, i := range idx {
			lead[k] = hits[i]
		}
		copy(hits, lead)
	}
	return hits, best, nil
}

// cosine is the cosine of a and b; NaN-free: an empty or zero vector gives -Inf.
func cosine(a, b []float32) float64 {
	if len(a) == 0 || len(a) != len(b) {
		return math.Inf(-1)
	}
	var d, na, nb float64
	for i := range a {
		d += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return math.Inf(-1)
	}
	return d / math.Sqrt(na*nb)
}
