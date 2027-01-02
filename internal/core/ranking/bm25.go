package ranking

import (
	"math"
	"sort"
	"sync"
)

// BM25Backing supplies corpus statistics and postings for documents that live
// in immutable, memory-mapped segments instead of the scorer's own maps. The
// scorer combines it with the documents it holds itself (recent additions), so
// scores are identical to a single in-memory index over all of them. Every
// method must reflect only *live* backing documents (deleted ones excluded).
type BM25Backing interface {
	// Totals returns the number of live backing documents and the sum of their lengths.
	Totals() (docs, totalLen int)
	// DocFreq returns how many live backing documents contain term.
	DocFreq(term string) int
	// EachPosting calls fn once per live backing document containing term.
	EachPosting(term string, fn func(docID uint64, tf, docLen int))
	// TermFreq returns a live backing document's frequency of term and its length.
	TermFreq(docID uint64, term string) (tf, docLen int, ok bool)
}

// BM25Scorer implements the BM25 (Okapi BM25) ranking function.
//
// BM25 improves on TF-IDF with two key parameters:
//   - k1 (term saturation): controls how much repeated terms matter.
//     After a point, more occurrences stop helping. Typical: 1.2–2.0.
//   - b (length normalisation): penalises long documents. 0 = no normalisation,
//     1 = full normalisation. Typical: 0.75.
//
// Formula per term t in document d:
//
//	IDF(t) = log( (N - df(t) + 0.5) / (df(t) + 0.5) + 1 )
//	TF_norm(t,d) = freq(t,d) * (k1+1) / (freq(t,d) + k1*(1 - b + b*(|d|/avgdl)))
//	BM25(d,Q) = Σ IDF(t) * TF_norm(t,d)  for t in Q
//
// It implements the Scorer interface so it can be used interchangeably with
// RRFRanker inside the Engine.
//
// Thread safety: Index() and Remove() mutate state — serialise these.
// Query() and Score() only read — safe for concurrent use after indexing.
type BM25Scorer struct {
	mu sync.RWMutex

	k1 float64 // term saturation parameter (default 1.2)
	b  float64 // length normalisation parameter (default 0.75)

	// Per-document state
	docLengths map[uint64]int            // internalID → term count
	termFreqs  map[uint64]map[string]int // internalID → term → frequency

	// Inverted posting lists: term → IDs of documents containing it.
	// Lets Query touch only documents containing at least one query term —
	// O(hits) instead of the O(N) full-corpus scan that made every query
	// evaluate BM25 against all 100k documents (~280ms p50 at 100k docs).
	// Rebuilt from termFreqs on LoadState, so the serialized format is
	// unchanged.
	postings map[string][]uint64

	// Corpus-level state
	docFreq   map[string]int // term → number of documents containing it
	totalDocs int
	totalLen  int // sum of all document lengths (for avgdl)

	back BM25Backing // optional; nil = everything is in the maps above
}

// SetBacking attaches (or, with nil, detaches) immutable-segment statistics.
func (s *BM25Scorer) SetBacking(b BM25Backing) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.back = b
}

// The Local* methods read only the documents the scorer holds itself (never the
// backing). They let an engine keep a retired scorer as a read-only layer of
// its own while a new scorer takes over writes; the retired one is no longer
// mutated, so no locking beyond the scorer's own is needed.

// LocalTotals is the number of documents the scorer holds and their total length.
func (s *BM25Scorer) LocalTotals() (docs, totalLen int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.totalDocs, s.totalLen
}

// LocalDocFreq is how many of the scorer's own documents contain term.
func (s *BM25Scorer) LocalDocFreq(term string) int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.docFreq[term]
}

// EachLocalPosting calls fn once per document the scorer holds that contains term.
func (s *BM25Scorer) EachLocalPosting(term string, fn func(docID uint64, tf, docLen int)) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, id := range s.postings[term] {
		fn(id, s.termFreqs[id][term], s.docLengths[id])
	}
}

// LocalTermFreqs returns a held document's term frequencies (read-only: the map
// is the scorer's own) and its length.
func (s *BM25Scorer) LocalTermFreqs(docID uint64) (tf map[string]int, docLen int, ok bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	tf, ok = s.termFreqs[docID]
	return tf, s.docLengths[docID], ok
}

// Reset drops every document the scorer holds itself (not the backing).
func (s *BM25Scorer) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.docLengths = make(map[uint64]int)
	s.termFreqs = make(map[uint64]map[string]int)
	s.postings = make(map[string][]uint64)
	s.docFreq = make(map[string]int)
	s.totalDocs, s.totalLen = 0, 0
}

// corpus returns the combined live document count and total length.
// Caller holds s.mu.
func (s *BM25Scorer) corpus() (docs, totalLen int) {
	docs, totalLen = s.totalDocs, s.totalLen
	if s.back != nil {
		d, l := s.back.Totals()
		docs += d
		totalLen += l
	}
	return docs, totalLen
}

// dfOf returns the combined document frequency of term. Caller holds s.mu.
func (s *BM25Scorer) dfOf(term string) int {
	df := s.docFreq[term]
	if s.back != nil {
		df += s.back.DocFreq(term)
	}
	return df
}

// BM25Params allows tuning k1 and b. Zero value uses defaults.
type BM25Params struct {
	K1 float64 // default 1.2
	B  float64 // default 0.75
}

// NewBM25Scorer creates a BM25Scorer with the given parameters.
// Pass zero BM25Params{} to use defaults (k1=1.2, b=0.75).
func NewBM25Scorer(p BM25Params) *BM25Scorer {
	k1 := p.K1
	if k1 == 0 {
		k1 = 1.2
	}
	b := p.B
	if b == 0 {
		b = 0.75
	}
	return &BM25Scorer{
		k1:         k1,
		b:          b,
		docLengths: make(map[uint64]int),
		termFreqs:  make(map[uint64]map[string]int),
		postings:   make(map[string][]uint64),
		docFreq:    make(map[string]int),
	}
}

// Index records term frequencies for a document.
// tokens must already be stemmed/normalised — use analysis.TokenizeString.
// If the document was previously indexed it is cleanly re-indexed.
func (s *BM25Scorer) Index(docID uint64, tokens []string) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Remove old stats if re-indexing
	if old, exists := s.termFreqs[docID]; exists {
		for term := range old {
			s.docFreq[term]--
			if s.docFreq[term] <= 0 {
				delete(s.docFreq, term)
			}
			s.removePosting(term, docID)
		}
		s.totalLen -= s.docLengths[docID]
		s.totalDocs--
	}

	tf := make(map[string]int, len(tokens))
	for _, tok := range tokens {
		tf[tok]++
	}

	s.termFreqs[docID] = tf
	s.docLengths[docID] = len(tokens)
	s.totalLen += len(tokens)
	s.totalDocs++

	for term := range tf {
		s.docFreq[term]++
		s.postings[term] = append(s.postings[term], docID)
	}
}

// removePosting deletes docID from term's posting list.
// Caller must hold s.mu.
func (s *BM25Scorer) removePosting(term string, docID uint64) {
	list := s.postings[term]
	for i, id := range list {
		if id == docID {
			list[i] = list[len(list)-1]
			list = list[:len(list)-1]
			break
		}
	}
	if len(list) == 0 {
		delete(s.postings, term)
	} else {
		s.postings[term] = list
	}
}

// Remove deletes a document from the BM25 index.
func (s *BM25Scorer) Remove(docID uint64) {
	s.mu.Lock()
	defer s.mu.Unlock()

	old, exists := s.termFreqs[docID]
	if !exists {
		return
	}
	for term := range old {
		s.docFreq[term]--
		if s.docFreq[term] <= 0 {
			delete(s.docFreq, term)
		}
		s.removePosting(term, docID)
	}
	s.totalLen -= s.docLengths[docID]
	s.totalDocs--
	delete(s.termFreqs, docID)
	delete(s.docLengths, docID)
}

// State returns a snapshot of BM25 corpus state for serialisation.
func (s *BM25Scorer) State() (map[uint64]int, map[uint64]map[string]int, map[string]int, int, int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.docLengths, s.termFreqs, s.docFreq, s.totalDocs, s.totalLen
}

// LoadState restores BM25 corpus state after deserialisation.
// Posting lists are not part of the serialized format — they are derived
// state, rebuilt here from termFreqs in one pass.
func (s *BM25Scorer) LoadState(docLengths map[uint64]int, termFreqs map[uint64]map[string]int, docFreq map[string]int, totalDocs, totalLen int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.docLengths = docLengths
	s.termFreqs = termFreqs
	s.docFreq = docFreq
	s.totalDocs = totalDocs
	s.totalLen = totalLen

	s.postings = make(map[string][]uint64, len(docFreq))
	for docID, tf := range termFreqs {
		for term := range tf {
			s.postings[term] = append(s.postings[term], docID)
		}
	}
}

// avgdl returns the average document length across the corpus.
func (s *BM25Scorer) avgdl() float64 {
	docs, total := s.corpus()
	if docs == 0 {
		return 0
	}
	return float64(total) / float64(docs)
}

// idf computes the IDF component for a term.
// Uses the Robertson-Walker IDF variant with +1 smoothing to avoid
// negative values for terms appearing in more than half the corpus.
func (s *BM25Scorer) idf(term string) float64 {
	n, _ := s.corpus()
	df := float64(s.dfOf(term))
	return math.Log((float64(n)-df+0.5)/(df+0.5) + 1)
}

// bm25Term is the one place a term's contribution is computed, so that every
// path that scores a document reports the same bits. The float64 conversions
// stop the compiler fusing a multiply with an add (it does on arm64), which it
// would otherwise do differently from one call site to the next.
func bm25Term(idf, freq, dl, avgdl, k1, b float64) float64 {
	norm := float64(1-b) + float64(b*(dl/avgdl))
	tfNorm := float64(freq*(k1+1)) / (freq + float64(k1*norm))
	return float64(idf * tfNorm)
}

// scoreDocParams computes the BM25 score for a single document with explicit
// k1/b, so parameter variants can be
// evaluated against a built index without mutating the scorer.
func (s *BM25Scorer) scoreDocParams(docID uint64, queryTerms []string, k1, b float64) float64 {
	avgdl := s.avgdl()
	var score float64
	for _, term := range queryTerms {
		freq, dl := s.freqLen(docID, term)
		if freq == 0 {
			continue
		}
		score += bm25Term(s.idf(term), freq, dl, avgdl, k1, b)
	}
	return score
}

// freqLen returns how often term occurs in the document, and its length.
// Caller must hold s.mu.
func (s *BM25Scorer) freqLen(docID uint64, term string) (freq, dl float64) {
	if tf, held := s.termFreqs[docID]; held {
		return float64(tf[term]), float64(s.docLengths[docID])
	}
	if s.back != nil {
		if f, l, ok := s.back.TermFreq(docID, term); ok {
			return float64(f), float64(l)
		}
	}
	return 0, 0
}

// ScoreDocs computes BM25 scores for the listed documents only, with explicit
// k1/b parameters. O(len(docIDs) × len(queryTerms)) — used for offline
// parameter evaluation where scoring the whole corpus per variant would be
// prohibitive. Documents scoring 0 are omitted from the result.
func (s *BM25Scorer) ScoreDocs(docIDs []uint64, queryTerms []string, k1, b float64) map[uint64]float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uint64]float64, len(docIDs))
	for _, id := range docIDs {
		if sc := s.scoreDocParams(id, queryTerms, k1, b); sc > 0 {
			out[id] = sc
		}
	}
	return out
}

// ScoreDocsWeighted is ScoreDocsDefault with a weight on each term: the scores
// QueryWeighted reports, for the listed documents only. Terms must be distinct.
func (s *BM25Scorer) ScoreDocsWeighted(docIDs []uint64, queryTerms []WeightedTerm) map[uint64]float64 {
	terms := append([]WeightedTerm(nil), queryTerms...)
	sort.Slice(terms, func(i, j int) bool { return terms[i].Term < terms[j].Term })

	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make(map[uint64]float64, len(docIDs))
	avgdl := s.avgdl()
	idfs := make([]float64, len(terms))
	for i, t := range terms {
		idfs[i] = float64(s.idf(t.Term) * t.Weight)
	}
	for _, id := range docIDs {
		var sc float64
		for i, t := range terms {
			if freq, dl := s.freqLen(id, t.Term); freq != 0 {
				sc += bm25Term(idfs[i], freq, dl, avgdl, s.k1, s.b)
			}
		}
		if sc > 0 {
			out[id] = sc
		}
	}
	return out
}

// ScoreDocsDefault is ScoreDocs with the scorer's own k1/b. For deduplicated,
// sorted queryTerms each returned score is bit-identical to the one Query
// reports for the same document (same per-term arithmetic, same summation
// order), at O(len(docIDs) × len(queryTerms)) instead of the query terms'
// posting-list lengths.
func (s *BM25Scorer) ScoreDocsDefault(docIDs []uint64, queryTerms []string) map[uint64]float64 {
	terms := append([]string(nil), queryTerms...)
	sort.Strings(terms)
	return s.ScoreDocs(docIDs, terms, s.k1, s.b)
}

// BM25Result is a scored document from a BM25 query.
type BM25Result struct {
	DocID uint64
	Score float64
}

// Query scores documents containing at least one query term and returns
// results sorted descending by score. Documents with score 0 are excluded.
// queryTerms must be stemmed/normalised the same way as at index time.
//
// Cost is O(Σ posting-list lengths of the query's terms) — only documents
// containing a query term are evaluated. The previous implementation scanned
// every indexed document per query (O(N)); at 100k docs that was ~700M BM25
// evaluations across the MS MARCO query set and dominated query latency.
// Scores are identical: documents without any query term always scored 0
// and were discarded anyway. Repeated query terms contribute once per
// occurrence, matching the original term-loop semantics.
func (s *BM25Scorer) Query(queryTerms []string) []BM25Result {
	terms := make([]WeightedTerm, len(queryTerms))
	for i, t := range queryTerms {
		terms[i] = WeightedTerm{Term: t, Weight: 1}
	}
	return s.QueryWeighted(terms)
}

// WeightedTerm is a query term and how much it counts; 1 is a word the user typed.
type WeightedTerm struct {
	Term   string
	Weight float64
}

// QueryWeighted is Query with a weight on each term. A repeated term adds up.
func (s *BM25Scorer) QueryWeighted(queryTerms []WeightedTerm) []BM25Result {
	scores := s.ScoresWeighted(queryTerms)
	if scores == nil {
		return nil
	}
	results := make([]BM25Result, 0, len(scores))
	for docID, sc := range scores {
		results = append(results, BM25Result{DocID: docID, Score: sc})
	}
	sort.Slice(results, func(i, j int) bool {
		return results[i].Score > results[j].Score
	})
	return results
}

// BM25RowBacking is a BM25Backing whose documents sit in blocks of numbered
// rows, which ScoresWeighted adds up in arrays. The blocks' rows and the loose
// documents together are exactly the documents of EachPosting, each once, and
// none of them is held by the scorer itself.
type BM25RowBacking interface {
	BM25Backing
	Blocks() int
	BlockRows(block int) int
	RowDocID(block, row int) uint64
	// EachRowPosting calls fn once per live row of block containing term.
	EachRowPosting(block int, term string, fn func(row, tf, docLen int))
	// EachLoosePosting is EachPosting for the live documents in no block.
	EachLoosePosting(term string, fn func(docID uint64, tf, docLen int))
}

// ScoresWeighted is the score of every document QueryWeighted returns, keyed by
// document, without the ordering that a caller fusing the scores does not need.
// nil when there is nothing to score.
func (s *BM25Scorer) ScoresWeighted(queryTerms []WeightedTerm) map[uint64]float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()

	nDocs, _ := s.corpus()
	if len(queryTerms) == 0 || nDocs == 0 {
		return nil
	}

	// Collapse duplicate terms but preserve their multiplicity so repeated
	// terms score exactly as the original per-occurrence loop did.
	weights := make(map[string]float64, len(queryTerms))
	terms := make([]string, 0, len(queryTerms))
	for _, t := range queryTerms {
		if _, ok := weights[t.Term]; !ok {
			terms = append(terms, t.Term)
		}
		weights[t.Term] += t.Weight
	}
	// Accumulate per-term contributions in one canonical order (sorted terms),
	// never map-iteration order. Float addition is not associative — and on
	// arm64 the compiler fuses `scores[docID] += idf * tfNorm` into an FMA,
	// which makes even a two-term sum order-dependent — so a random order gave
	// the same document a different last bit on every call. The fused ranking
	// compares keyword scores exactly (cmpFloat in rrf.go), so that noise could
	// swap two near-tied documents and shift both by a whole RRF rank step.
	sort.Strings(terms)

	rowBack, _ := s.back.(BM25RowBacking)
	var blocks []*RowScores
	if rowBack != nil {
		blocks = make([]*RowScores, rowBack.Blocks())
		for b := range blocks {
			blocks[b] = NewRowScores(rowBack.BlockRows(b))
			defer blocks[b].Release()
		}
	}

	avgdl := s.avgdl()
	scores := make(map[uint64]float64) // documents that are in no block
	for _, term := range terms {
		idf := float64(s.idf(term) * weights[term])
		for _, docID := range s.postings[term] {
			freq := float64(s.termFreqs[docID][term])
			dl := float64(s.docLengths[docID])
			scores[docID] += bm25Term(idf, freq, dl, avgdl, s.k1, s.b)
		}
		add := func(docID uint64, tf, docLen int) {
			scores[docID] += bm25Term(idf, float64(tf), float64(docLen), avgdl, s.k1, s.b)
		}
		switch {
		case rowBack != nil:
			rowBack.EachLoosePosting(term, add)
			for b, acc := range blocks {
				rowBack.EachRowPosting(b, term, func(row, tf, docLen int) {
					acc.Add(row, bm25Term(idf, float64(tf), float64(docLen), avgdl, s.k1, s.b))
				})
			}
		case s.back != nil:
			s.back.EachPosting(term, add)
		}
	}

	n := len(scores)
	for _, acc := range blocks {
		n += acc.Len()
	}
	if n > len(scores) { // size the result once
		all := make(map[uint64]float64, n)
		for id, sc := range scores {
			all[id] = sc
		}
		scores = all
		for b, acc := range blocks {
			acc.Each(func(row int, sc float64) { scores[rowBack.RowDocID(b, row)] = sc })
		}
	}
	for id, sc := range scores {
		if !(sc > 0) {
			delete(scores, id)
		}
	}
	return scores
}

// Score implements the ranking.Scorer interface so BM25Scorer can be used
// as a drop-in replacement for RRFRanker inside the Engine.
//
// When used as a Scorer, it blends its own BM25 keyword scores with the
// provided vectorScores using a simple weighted sum:
//
//	final = 0.6 * bm25_normalised + 0.4 * vector_normalised
//
// This preserves the hybrid nature of the Engine while using BM25 for the
// lexical component instead of the raw n-gram scoring.
func (s *BM25Scorer) Score(
	keywordIDs []uint64,
	keywordScores map[uint64]float64,
	vectorIDs []uint64,
	vectorScores map[uint64]float64,
	idMapping IDLookup,
) []ScoredResult {
	s.mu.RLock()
	defer s.mu.RUnlock()

	// Collect all candidate document IDs
	seen := make(map[uint64]struct{})
	for _, id := range keywordIDs {
		seen[id] = struct{}{}
	}
	for _, id := range vectorIDs {
		seen[id] = struct{}{}
	}

	// Normalise BM25 keyword scores to [0,1]
	var maxKW float64
	for _, id := range keywordIDs {
		if keywordScores[id] > maxKW {
			maxKW = keywordScores[id]
		}
	}

	// Normalise vector scores to [0,1]
	var maxVec float64
	for _, id := range vectorIDs {
		if vectorScores[id] > maxVec {
			maxVec = vectorScores[id]
		}
	}

	results := make([]ScoredResult, 0, len(seen))
	for id := range seen {
		var normKW, normVec float64
		if maxKW > 0 {
			normKW = keywordScores[id] / maxKW
		}
		if maxVec > 0 {
			normVec = vectorScores[id] / maxVec
		}
		combined := 0.6*normKW + 0.4*normVec
		if combined > 0 {
			results = append(results, ScoredResult{
				ID:    idMapping(id),
				Score: combined,
			})
		}
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].ID < results[j].ID
	})

	if len(results) > 10 {
		results = results[:10]
	}
	return results
}

// DocCount returns the number of indexed documents.
func (s *BM25Scorer) DocCount() int {
	s.mu.RLock()
	defer s.mu.RUnlock()
	n, _ := s.corpus()
	return n
}

// Share is the fraction of the corpus's documents that contain term.
func (s *BM25Scorer) Share(term string) float64 {
	s.mu.RLock()
	defer s.mu.RUnlock()
	docs, _ := s.corpus()
	if docs == 0 {
		return 0
	}
	return float64(s.dfOf(term)) / float64(docs)
}
