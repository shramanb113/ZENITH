package zenith

import (
	"context"
	"errors"
	"fmt"
	"math"
	"sort"
	"strings"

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
	defaultFloorFrom     = 0.3 // the old absolute bar: below it relevance is not evidence
	defaultSentenceTrim  = 10
	defaultSentenceRank  = 30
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
	// FloorFrom: the relative floor drops candidates only when the best
	// candidate's Relevance is at least FloorFrom. Below that no candidate's
	// Relevance is evidence enough to drop another (for a paraphrased question
	// about one sentence in a long passage it measures a few shared common
	// words), so all are kept in ranked order. EmptyBelow still applies. 0
	// means the default, 0.3; a negative value applies the floor always.
	FloorFrom float64
	// SentenceTrim reads the candidate passages of the first N sources (after
	// the floor) sentence by sentence, when a source is longer than
	// PassageWords or has several passages: each passage is cut around its
	// sentence closest in meaning to the query instead of around the query's
	// words (which a paraphrased question does not share), and the passage
	// holding the source's best sentence is the one MaxPerSource keeps. 0 means
	// the default, 10; a negative value is off.
	SentenceTrim int
	// SentenceRank reorders the first N candidates (after the floor) by their
	// best sentence's similarity to the query instead of by the search's rank,
	// so that one sentence about the question inside a long passage on other
	// things counts as much as a short passage about it. 0 means the default,
	// 30; a negative value is off.
	//
	// SentenceTrim and SentenceRank share one embedding call over the
	// sentences they read (about ten per passage), which is most of Retrieve's
	// cost when they are on. Without an embedding model they have no effect.
	SentenceRank int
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
	if !(ro.FloorFrom <= 1) {
		return PromptContext{}, fmt.Errorf("%w: FloorFrom must be at most 1, got %v", ErrInvalidOption, ro.FloorFrom)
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
	if ro.FloorFrom == 0 {
		ro.FloorFrom = defaultFloorFrom
	}
	if ro.SentenceTrim == 0 {
		ro.SentenceTrim = defaultSentenceTrim
	}
	if ro.SentenceRank == 0 {
		ro.SentenceRank = defaultSentenceRank
	}

	so := &searchOptions{limit: db.opts.limit}
	for _, fn := range opts {
		fn(so)
	}
	if so.err != nil {
		return PromptContext{}, so.err
	}

	ctx, err = db.remoteVectors(ctx, query, ro.MinRelevance > 0)
	if err != nil {
		return PromptContext{}, err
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
		if best < ro.FloorFrom {
			floor = 0
		}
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

	hits = db.trimPassages(ctx, query, hits, ro)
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

// trimPassages cuts each hit's text to ro.PassageWords around the query's
// words, and may reorder hits. Two experimental options read passages sentence
// by sentence (one embedding call over all the sentences read; a negative N is
// off):
//
//   - ro.SentenceRank N > 0 reads the first N hits and reorders them by their
//     best sentence's cosine to the query, best first; the rest follow.
//   - ro.SentenceTrim N > 0 reads every hit of the first N sources that are
//     long or have more than one passage; the passage holding a source's best
//     sentence takes the place of the source's best-ranked passage, so that
//     MaxPerSource keeps it.
//
// A long passage that was read is cut around its best sentence instead of
// around the query's words. Without a model, or when embedding fails, every
// hit is cut around the query's words and nothing is reordered.
func (db *DB) trimPassages(ctx context.Context, query string, hits []retrieval.Hit, ro RetrieveOptions) []retrieval.Hit {
	type read struct {
		fields  []string
		spans   [][2]int
		from    int // its first sentence in texts
		best    int // its best sentence in spans, -1 before scoring
		bestCos float64
	}
	reads := make([]*read, len(hits)) // by position in hits; nil = not read
	var texts []string
	readHit := func(i int) {
		if reads[i] != nil {
			return
		}
		fields := strings.Fields(hits[i].Text)
		spans := retrieval.SentenceSpans(hits[i].Text)
		reads[i] = &read{fields: fields, spans: spans, from: len(texts), best: -1, bestCos: math.Inf(-1)}
		for _, sp := range spans {
			texts = append(texts, strings.Join(fields[sp[0]:sp[1]], " "))
		}
	}
	if db.semantic && ro.SentenceRank > 0 {
		for i := range hits[:min(len(hits), ro.SentenceRank)] {
			readHit(i)
		}
	}
	if db.semantic && ro.SentenceTrim > 0 && ro.PassageWords > 0 {
		bySource := map[string][]int{}
		var order []string
		for i, h := range hits {
			if _, ok := bySource[h.Source]; !ok {
				order = append(order, h.Source)
			}
			bySource[h.Source] = append(bySource[h.Source], i)
		}
		for _, src := range order[:min(len(order), ro.SentenceTrim)] {
			at := bySource[src]
			if len(at) == 1 && len(strings.Fields(hits[at[0]].Text)) <= ro.PassageWords {
				continue
			}
			for _, i := range at {
				readHit(i)
			}
		}
	}
	scored := false
	if len(texts) > 0 {
		qv := db.engine.EmbedQueryText(ctx, query)
		vecs := db.engine.EmbedTexts(ctx, texts)
		if len(qv) > 0 && len(vecs) == len(texts) {
			scored = true
			for _, r := range reads {
				if r == nil {
					continue
				}
				for k := range r.spans {
					if c := cosine(qv, vecs[r.from+k]); c > r.bestCos {
						r.best, r.bestCos = k, c
					}
				}
			}
		}
	}
	if !scored {
		reads = make([]*read, len(hits))
	}
	for i, r := range reads {
		if r != nil && r.best >= 0 && len(r.fields) > ro.PassageWords && ro.PassageWords > 0 {
			hits[i].Text = retrieval.WindowAround(r.fields, r.spans[r.best], ro.PassageWords)
		} else {
			hits[i].Text = retrieval.BestPassage(hits[i].Text, query, ro.PassageWords)
		}
	}
	if !scored {
		return hits
	}
	// SentenceTrim: a source's best sentence moves to its first place.
	if ro.SentenceTrim > 0 {
		first, bestAt := map[string]int{}, map[string]int{}
		for i, r := range reads {
			if r == nil || r.best < 0 {
				continue
			}
			src := hits[i].Source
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
	// SentenceRank: the leading hits by their best sentence.
	if n := min(len(hits), ro.SentenceRank); n > 1 {
		idx := make([]int, n)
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
		lead := make([]retrieval.Hit, n)
		for k, i := range idx {
			lead[k] = hits[i]
		}
		copy(hits, lead)
	}
	return hits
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
