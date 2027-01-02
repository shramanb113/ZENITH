// Package zenith is an AI-native search library you drop into your code, for
// agents and apps. It searches code and documents by words, typos, sound and
// meaning, runs inside your Go program and keeps its index in local files, with
// no search server to operate.
//
// [DB.AddDir] indexes a folder, [DB.Search] ranks documents and [DB.Retrieve]
// returns numbered passages within a token budget, each with its source.
//
// Keyword, typo-tolerant and phonetic search work in any build. Search by
// meaning also needs an embedding model. The usual way is your own, with an API
// key for an OpenAI-compatible service or with Ollama; neither needs a C
// compiler or a download:
//
//	db, err := zenith.Open("search.db", zenith.WithAPIEmbedder("", "text-embedding-3-small", key))
//	db, err := zenith.Open("search.db", zenith.WithOllama("", "nomic-embed-text"))
//
// With an API, the text of every document and query is sent to the provider.
//
// The offline alternative is the smaller built-in model. It needs
// CGO_ENABLED=1, a C compiler and one call to [DownloadModel] on each machine
// that runs your program. Without any model, Open still works, search is
// keyword-only and [DB.Semantic] reports false.
//
// Usage:
//
//	db, err := zenith.Open("search.db")   // or ":memory:" for ephemeral
//	defer db.Close()
//	db.Add(ctx, "doc1", "full text content here")
//	results, _ := db.Search(ctx, "content")
//
//	db.AddDir(ctx, "./project")
//	prompt, _ := db.Retrieve(ctx, "how are refunds handled", zenith.RetrieveOptions{})
//	fmt.Println(prompt.Text) // passages numbered [1], [2]...
//
// Use grep instead when you know the exact string you want.
//
// All methods are safe for concurrent use by multiple goroutines.
package zenith

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/ai/modelspec"
	"github.com/shramanb113/ZENITH/internal/ai/reranker"
	"github.com/shramanb113/ZENITH/internal/core/analysis"
	"github.com/shramanb113/ZENITH/internal/core/chunkid"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/ranking"
	"github.com/shramanb113/ZENITH/internal/core/relevance"
	"github.com/shramanb113/ZENITH/internal/store/storage/wal"

	"github.com/shramanb113/ZENITH/internal/panics"
)

const maxIDBytes = 512

// estimatedBytesPerDoc approximates per-document heap cost (postings,
// BK-tree, BM25 state, vectors) for WithMemoryLimit. Derived from TestScale's
// 1M-doc run (internal/core/index/scale_test.go, see bench/BENCHMARK.md): Go heap
// in use 1,575MB after ingesting 1,000,000 docs ≈ 1.6KB/doc. Superseded the
// older ~11KB/doc figure (1,127MB / 100,000 docs from the MS MARCO hybrid
// benchmark), which measured a HeapAlloc delta at 10x smaller scale, so fixed
// overhead (ONNX runtime, cached vocabulary vectors) dominated its per-doc
// average far more than it does at 1M docs. This is an approximation, not
// exact accounting.
const estimatedBytesPerDoc int64 = 1664 // ≈1.6 KiB, rounded up from 1,651.5 B/doc

// DB is a handle to an open ZENITH search index.
// All methods are safe for concurrent use by multiple goroutines.
// Use Open to obtain a *DB; never construct one directly.
type DB struct {
	mu        sync.RWMutex
	closed    atomic.Bool
	closeOnce sync.Once

	engine   *index.Engine
	semantic bool // a working embedding model is active (see Semantic)
	remote   bool // that model is reached over HTTP: its failures are errors
	workers  int  // files the model wants added at once; 0 for no preference
	// ahead: queries are embedded before mu is taken, because the model may be
	// slow (a remote one, or the caller's own).
	ahead bool
	// strict: a failed embedding is the caller's error, never a document or a
	// search quietly left without its vector.
	strict bool
	// poison is the panic that closed the DB, if one did.
	poison atomic.Pointer[error]
	// counter measures texts against the model's window; nil stores all whole.
	counter embedding.TokenCounter
	// window is the same, kept also when documents are stored whole; nil when
	// what the model reads is unknown.
	window embedding.TokenCounter
	parts  partStats
	owned  ownedIndex

	// embedding is held for reading while texts are embedded outside mu, and
	// for writing by Close, which takes the model away.
	embedding sync.RWMutex
	// closing is cancelled as Close begins, to end calls to a remote model
	// that Close would otherwise wait for (see useRemote).
	closing     context.Context
	stopRemotes context.CancelFunc

	// noise is the embedder's background similarity, measured on first use so
	// Relevance can tell a real match from the model's usual floor. corpus is
	// the same measured against this index's own documents, redone when the
	// index has grown or shrunk by half (see noiseFloor).
	// calib and probeVecs serve a remote model only (see calibrateRemote).
	calib      chan struct{}
	probeVecs  map[string][]float32 // guarded by calib
	noiseMu    sync.Mutex
	noiseDone  bool
	noise      relevance.Noise
	corpus     relevance.Noise
	corpusDocs int
	reranker   *reranker.Reranker // nil unless WithReranker(true)
	path       string             // absolute path; empty for :memory:
	lock       *fileLock          // nil for :memory:
	opts       *options
	docWAL     *wal.WAL      // nil for :memory:
	ckptStop   chan struct{} // closed to stop background checkpoint goroutine; nil if not running

	// Checkpointing (checkpoint.go).
	walPath     string
	walSeq      int            // highest WAL archive number used; guarded by mu
	walMu       sync.Mutex     // guards walArchives
	walArchives []string       // journal archives not yet deleted, oldest first
	ckptBusy    atomic.Bool    // a checkpoint is in flight
	ckptWG      sync.WaitGroup // background checkpoint goroutines
}

// Open opens or creates a ZENITH index at path.
// Pass ":memory:" for an in-process index that does not persist to disk.
// Each call to Open(":memory:") creates a new independent database.
// To share an index between goroutines, pass the same *DB instance.
func Open(path string, opt ...Option) (*DB, error) {
	if path == "" {
		return nil, fmt.Errorf("zenith: path must not be empty")
	}

	o := defaultOptions()
	for _, fn := range opt {
		if err := fn(o); err != nil {
			return nil, err
		}
	}

	emb, err := buildEmbedder(o)
	if err != nil {
		return nil, err
	}
	if s, ok := emb.(embedding.PersistentCacheSetter); ok && o.embedder == nil && o.vectorCache != nil {
		s.SetPersistentCache(o.vectorCache)
	}

	semantic := embedderIsSemantic(emb)
	// An index written without a model has no vectors. Opening it with one
	// would search some documents by meaning and not others, so it stays
	// keyword-only instead of failing.
	keywordIndex := semantic && path != ":memory:" && keywordOnlyIndex(path)
	if keywordIndex {
		if o.requireSemantic {
			return nil, fmt.Errorf("%w: %s was built without an embedding model, so its documents have no vectors; add them to a new index to search by meaning", ErrSemanticUnavailable, path)
		}
		slog.Warn("zenith: this index was built without an embedding model, so it opens keyword-only; add the documents to a new index to search by meaning", "path", path)
		emb, semantic = &nullEmbedder{}, false
	}
	if o.requireSemantic && !semantic {
		if o.embedErr != nil {
			return nil, fmt.Errorf("%w: %v", ErrSemanticUnavailable, o.embedErr)
		}
		return nil, ErrSemanticUnavailable
	}
	if !semantic && !o.bm25Only && !keywordIndex && o.embedder == nil {
		// One clear line at Open instead of a warning per document later:
		// search still works, but only on keywords, typos and phonetics.
		var why []any
		if o.embedErr != nil {
			why = []any{"error", o.embedErr}
		}
		slog.Warn("zenith: no embedding model; running keyword-only. Pass WithAPIEmbedder or WithOllama, or for the built-in model build with CGO_ENABLED=1 and call DownloadModel once. WithRequireSemantic() makes this an error.", why...)
	}

	cfg := config.DefaultConfig()
	cfg.FuzzyMaxDist = o.fuzzyDistance
	// The vocabulary is never sent through the model word by word. It cost most
	// of the model calls of a first index (and, for a remote model, a bill) for
	// a neural expansion that needs the query word itself to have a vector, so
	// it could only fire once every document holding that word had gone.
	cfg.WordVectors = false
	remote := embedding.IsRemote(emb)
	workers := 0
	if w, ok := emb.(interface{ FileWorkers() int }); ok {
		workers = w.FileWorkers()
	}
	if o.queryCacheSize >= 0 {
		cfg.QueryCacheSize = o.queryCacheSize
	}
	if o.queryCacheTTL > 0 {
		cfg.QueryCacheTTL = o.queryCacheTTL
	}
	if o.queryCacheRedisAddr != "" {
		cfg.QueryCacheRedisAddr = o.queryCacheRedisAddr
	}
	if o.queryCacheNamespace != "" {
		cfg.QueryCacheNamespace = o.queryCacheNamespace
	}
	cfg.QueryCacheSemanticThreshold = o.queryCacheSemanticThreshold
	cfg.ANNThresholdBandPct = o.annThresholdBandPct

	tkz := analysis.NewStandardAnalyzer()
	scorer := ranking.NewWeightedRRFRanker(cfg.RRFConstant, cfg.MaxResults, 1.0, cfg.VectorWeight)
	eng := index.NewEngine(cfg, emb, scorer, tkz)
	if o.annMinDocs >= 0 {
		eng.SetANNThreshold(o.annMinDocs)
	}
	if o.queryCacheObserver != nil {
		eng.SetCacheObserver(o.queryCacheObserver)
	}

	db := &DB{
		engine:   eng,
		opts:     o,
		semantic: semantic,
		remote:   remote,
		workers:  workers,
		ahead:    remote || o.embedder != nil,
		strict:   remote || (o.requireSemantic && o.embedder != nil),
		calib:    make(chan struct{}, 1),
	}
	db.closing, db.stopRemotes = context.WithCancel(context.Background())
	eng.OnPanic(func(err error) { _ = db.poisoned(err) })
	if tc, ok := any(emb).(embedding.TokenCounter); ok && tc.TokenBudget() > 0 {
		db.window = tc
		if !o.chunking.Disabled {
			db.counter = tc
		}
	}

	if o.rerank {
		dir := o.modelsDir
		if dir == "" {
			dir = defaultModelsDir()
		}
		rr, err := reranker.New(o.rerankModel, dir)
		if err != nil {
			return nil, prefixed(err)
		}
		db.reranker = rr
	}

	if path == ":memory:" {
		return db, nil
	}

	absPath, err := filepath.Abs(path)
	if err != nil {
		return nil, prefixed(err)
	}
	if st, err := os.Stat(absPath); err == nil && st.IsDir() {
		return nil, fmt.Errorf("%w: %s is a directory, not an index file", ErrInvalidOption, path)
	}
	db.path = absPath

	if o.readOnly {
		// No lock, no log, no writes: load the last checkpoint and stop.
		eng.SetReadOnly()
		if err := eng.Load(absPath); err != nil && !os.IsNotExist(err) {
			switch {
			case errors.Is(err, index.ErrIncompatibleVersion):
				return nil, ErrIncompatibleVersion
			case errors.Is(err, index.ErrEmbedderMismatch):
				return nil, mismatchError(err, semantic, o.embedErr)
			}
			return nil, prefixed(err)
		}
		var logged []wal.Record
		logs, _ := walArchives(absPath + ".wal")
		for _, f := range append(logs, absPath+".wal") {
			// Not ReadFile, which repairs: this open writes nothing. An
			// unreadable log covers nothing, which is the cautious answer.
			if r, err := os.Open(f); err == nil {
				recs, _, _ := wal.Recover(r)
				r.Close()
				logged = append(logged, recs...)
			}
		}
		if err := checkOrphanSegments(absPath, logged); err != nil {
			return nil, fmt.Errorf("%w: %v", ErrCorrupt, err)
		}
		return db, nil
	}

	fl, err := acquireLock(absPath)
	if err != nil {
		return nil, err
	}
	db.lock = fl

	// Open (or create) the WAL journal alongside the gob file.
	walPath := absPath + ".wal"
	db.walPath = walPath
	walCfg := wal.WALConfig{SyncMode: wal.SyncAlways, Dir: filepath.Dir(absPath)}
	docWAL, liveRecords, err := wal.OpenWAL(walPath, walCfg)
	if err != nil {
		fl.release()
		return nil, fmt.Errorf("zenith: open wal: %w", err)
	}
	db.docWAL = docWAL

	// Load the last checkpoint. A file that cannot be read is an error, never an
	// empty index: the WAL holds only what was added since that checkpoint, and
	// the next checkpoint would delete the rest.
	if loadErr := eng.Load(absPath); loadErr != nil && !os.IsNotExist(loadErr) {
		fail := func(err error) (*DB, error) {
			_ = docWAL.Close()
			fl.release()
			return nil, err
		}
		switch {
		case errors.Is(loadErr, index.ErrIncompatibleVersion):
			return fail(ErrIncompatibleVersion)
		case errors.Is(loadErr, index.ErrEmbedderMismatch):
			return fail(mismatchError(loadErr, semantic, o.embedErr))
		case !o.recoverFromLog:
			return fail(fmt.Errorf("%w: %v", ErrCorrupt, loadErr))
		}
		aside, err := moveIndexAside(absPath)
		if err != nil {
			return fail(fmt.Errorf("zenith: move the damaged index aside: %w", err))
		}
		slog.Warn("zenith: damaged index moved aside; rebuilding from the log only", "error", loadErr, "moved_to", aside)
	}

	// A crash mid-checkpoint leaves archived journals beside the live one; they
	// hold the oldest records, so they replay first.
	archives, archivedRecords, archiveSeq, err := walOpenArchives(walPath, int(eng.WALCovered()))
	if err != nil {
		_ = docWAL.Close()
		fl.release()
		return nil, err
	}
	db.walArchives, db.walSeq = archives, archiveSeq
	walRecords := append(archivedRecords, liveRecords...)

	if err := checkOrphanSegments(absPath, walRecords); err != nil {
		var aside string
		if !o.recoverFromLog {
			err = fmt.Errorf("%w: %v", ErrCorrupt, err)
		} else if aside, err = moveIndexAside(absPath); err != nil {
			err = fmt.Errorf("zenith: move the damaged index aside: %w", err)
		} else {
			slog.Warn("zenith: index without a manifest moved aside; rebuilding from the log only", "moved_to", aside)
		}
		if err != nil {
			_ = docWAL.Close()
			fl.release()
			return nil, err
		}
	}

	// Replay the WAL on top of the checkpoint. Put records written by this binary carry their embedding
	// alongside the text (see encodeWALValue), so replay re-indexes without
	// re-embedding every document — the previous behaviour made crash
	// recovery cost scale with ONNX inference time, not just WAL size.
	for _, entry := range walRecords {
		// An atomic batch (AddTransaction/RemoveBatch) is one log entry that
		// stands for several records; plain entries expand to themselves.
		members, err := entry.Expand()
		if err != nil {
			slog.Warn("zenith: skipping unreadable wal entry", "error", err)
			continue
		}
		for _, r := range members {
			switch r.Op {
			case wal.OpTypePut:
				body, groups := splitWALGroups(r.Value)
				text, vec, attrs := decodeWALValue(body)
				if err := eng.AddDoc(context.Background(), index.BatchDoc{
					ID: string(r.Key), Text: text, Vector: vec, Attrs: attrs, Groups: groups,
				}); err != nil {
					slog.Warn("zenith: could not replay a write from the log", "id", string(r.Key), "error", err)
				}
			case wal.OpTypeDelete:
				if err := eng.Remove(context.Background(), string(r.Key)); err != nil {
					slog.Warn("zenith: could not replay a delete from the log", "id", string(r.Key), "error", err)
				}
			}
		}
	}

	// Start background checkpointing if the caller requested it.
	if o.checkpointInterval > 0 {
		db.ckptStop = make(chan struct{})
		go db.checkpointLoop(o.checkpointInterval, db.ckptStop)
	}

	return db, nil
}

// Add indexes a document. Safe to call with the same id to re-index
// (idempotent — old entries are replaced cleanly).
func (db *DB) Add(ctx context.Context, id, text string) error {
	return db.add(ctx, id, text, nil)
}

// AddWithAttrs is Add plus metadata attributes that Search can restrict on
// via the Filter search option. Re-adding an id replaces its attributes; an
// Add without attributes clears any previously stored ones. The names ZENITH
// records a passage's position under ("_start", "_end", "_line", "_line_end",
// "_heading", "_part") are refused with ErrInvalidOption.
func (db *DB) AddWithAttrs(ctx context.Context, id, text string, attrs Attrs) error {
	ia, err := callerAttrs(attrs)
	if err != nil {
		return prefixed(err)
	}
	return db.add(ctx, id, text, ia)
}

func (db *DB) add(ctx context.Context, id, text string, attrs index.Attrs) (err error) {
	if db == nil {
		return errors.New("zenith: Add called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			err = db.poisoned(r)
		}
	}()

	if err = validateID(id); err != nil {
		return err
	}
	if err = validateText(text); err != nil {
		return err
	}
	text = sanitiseText(text)

	return db.commit(ctx, []index.BatchDoc{{ID: id, Text: text, Attrs: attrs}}, commitOptions{})
}

// AddBatch indexes all documents in docs.
// More efficient than calling Add in a loop for large inputs.
// NOT atomic — if AddBatch returns an error, some documents may already
// be indexed. Documents are processed in sorted ID order for deterministic results.
func (db *DB) AddBatch(ctx context.Context, docs map[string]string) error {
	return db.addBatch(ctx, docs, nil)
}

// AddBatchWithAttrs is AddBatch plus per-document attributes keyed by id.
// Documents without an entry in attrs are indexed with no attributes.
func (db *DB) AddBatchWithAttrs(ctx context.Context, docs map[string]string, attrs map[string]Attrs) error {
	converted := make(map[string]index.Attrs, len(attrs))
	for id, a := range attrs {
		ia, err := callerAttrs(a)
		if err != nil {
			return fmt.Errorf("zenith: attrs for %q: %w", id, err)
		}
		converted[id] = ia
	}
	return db.addBatch(ctx, docs, converted)
}

func (db *DB) addBatch(ctx context.Context, docs map[string]string, attrs map[string]index.Attrs) (err error) {
	return db.addDocs(ctx, docs, attrs, false)
}

// addDocs is addBatch with an atomic switch: atomic=true journals the whole
// batch as one WAL entry so a crash leaves all of it or none of it.
func (db *DB) addDocs(ctx context.Context, docs map[string]string, attrs map[string]index.Attrs, atomic bool) (err error) {
	if db == nil {
		return errors.New("zenith: AddBatch called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			err = db.poisoned(r)
		}
	}()

	if len(docs) == 0 {
		return nil
	}

	batch := make([]index.BatchDoc, 0, len(docs))
	for _, id := range slices.Sorted(maps.Keys(docs)) {
		text := docs[id]
		if err = validateID(id); err != nil {
			return fmt.Errorf("%w (document %q)", err, id)
		}
		if err = validateText(text); err != nil {
			return fmt.Errorf("%w (document %q)", err, id)
		}
		batch = append(batch, index.BatchDoc{ID: id, Text: sanitiseText(text), Attrs: attrs[id]})
	}
	// Map order is random, and a quantized model's output for one text depends
	// on the others in its batch: sort so that the same documents always embed,
	// and therefore rank, the same way.
	slices.SortFunc(batch, func(a, b index.BatchDoc) int { return strings.Compare(a.ID, b.ID) })
	return db.commit(ctx, batch, commitOptions{atomic: atomic})
}

// Search executes a hybrid lexical + fuzzy + semantic query.
// Returns results sorted by score descending. Returns []Result{} (never nil)
// when no documents match.
func (db *DB) Search(ctx context.Context, query string, opts ...SearchOption) (results []Result, err error) {
	results, _, err = db.search(ctx, query, nil, 0, opts)
	return results, err
}

// SearchWithFacets is Search plus per-value document counts for each of
// facetFields. Facets are counted over the full fused candidate list — every
// document the query (and filter) matched, up to the engine's internal
// candidate cap (1000 by default) — not just the page Limit returns, so they
// describe the whole result set. An array attribute counts once per distinct
// element. topK <= 0 keeps every value of a field; otherwise only the topK
// highest counts. Use DB.Facets for counts with no query.
func (db *DB) SearchWithFacets(ctx context.Context, query string, facetFields []string, topK int, opts ...SearchOption) (results []Result, facets Facets, err error) {
	return db.search(ctx, query, facetFields, topK, opts)
}

func (db *DB) search(ctx context.Context, query string, facetFields []string, topK int, opts []SearchOption) (results []Result, facets Facets, err error) {
	if db == nil {
		return nil, nil, errors.New("zenith: Search called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			results = []Result{}
			facets = nil
			err = db.poisoned(r)
		}
	}()

	so := &searchOptions{limit: db.opts.limit}
	for _, fn := range opts {
		fn(so)
	}
	if so.err == nil && so.noRelevance && so.minRelevance > 0 {
		so.setErr(fmt.Errorf("%w: MinRelevance cannot be combined with WithoutRelevance", ErrInvalidOption))
	}
	if so.err != nil {
		return nil, nil, so.err
	}

	ctx, err = db.remoteVectors(ctx, query, !so.noRelevance)
	if err != nil {
		return nil, nil, err
	}

	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return nil, nil, db.errClosed()
	}

	raw, err := db.engine.SearchFilteredWeighted(ctx, query, so.indexFilter(), so.rankingWeights(query))
	if err != nil {
		return nil, nil, prefixed(err)
	}
	var ids []string
	if len(facetFields) > 0 || so.explain {
		ids = make([]string, len(raw))
		for i, r := range raw {
			ids[i] = r.ID
		}
	}
	if len(facetFields) > 0 {
		// One id per document, so a document in parts is counted once.
		seen := make(map[string]bool, len(ids))
		var one []string
		for _, id := range ids {
			if doc, _ := parseChunkID(id); !seen[doc] {
				seen[doc] = true
				one = append(one, id)
			}
		}
		f, err := db.engine.FacetCounts(one, facetFields, topK)
		if err != nil {
			return nil, nil, prefixed(err)
		}
		facets = facetsFromIndex(f)
	}

	var out []Result
	if so.explain {
		// Explain only the documents the ranked search already returned (at
		// most Config.MaxResults), rather than ExplainFiltered's scan of
		// every document: the signals per document are identical, but the
		// cost is bounded by the candidate list instead of the index size.
		terms, hits, err := db.engine.ExplainIDs(ctx, query, ids, so.indexFilter())
		if err != nil {
			return nil, nil, prefixed(err)
		}
		out = buildExplained(terms, hits, raw, 0)
		for i := range out {
			out[i].Signals.RerankSkipped = db.reranker != nil
		}
	} else {
		raw = db.rerank(ctx, query, so.weights, raw)
		out = buildResults(raw, 0)
		if db.reranker != nil {
			keepTieOrder(out, raw)
		}
	}
	db.sortResultsByAttribute(out, so.sortField, so.sortDesc)
	// Relevance is judged for the page that will be returned; with a floor it
	// is judged for enough candidates that dropping weak ones can still fill
	// the page.
	n := so.limit
	if so.minRelevance > 0 {
		n = max(so.limit*4, 50)
	}
	if so.limit <= 0 {
		n = len(out)
	}
	if !so.noRelevance {
		if err := db.annotateRelevance(ctx, query, so.indexFilter(), raw, out, n); err != nil {
			return nil, nil, err
		}
	}
	if so.minRelevance > 0 {
		kept := out[:0]
		for i, r := range out {
			if i < n && r.Relevance >= so.minRelevance {
				kept = append(kept, r)
			}
		}
		out = kept
	}
	out = truncate(out, so.limit)
	// Attributes are looked up for the returned page only, not for every
	// candidate buildResults/buildExplained saw.
	for i := range out {
		attrs := db.engine.GetAttrs(out[i].passage())
		out[i].Attrs = Attrs(index.AttrsToAny(attrs))
		if ref, ok := fileChunk(out[i].ID, attrs); ok && out[i].Chunks == nil {
			out[i].Chunks = []Chunk{{Page: ref.Page, Index: ref.Index}}
			placeChunk(&out[i].Chunks[0], attrs)
			continue
		}
		for j, c := range out[i].Chunks {
			placeChunk(&out[i].Chunks[j], db.engine.GetAttrs(chunkid.Part(out[i].ID, c.Index)))
		}
	}
	return out, facets, nil
}

// Facets counts, for each field, how many live documents carry each value of
// that attribute — the no-query counterpart of SearchWithFacets, answered
// from the attribute index's postings rather than by visiting documents.
// topK <= 0 keeps every value; otherwise only the topK highest counts.
func (db *DB) Facets(fields []string, topK int) (facets Facets, err error) {
	if db == nil {
		return nil, errors.New("zenith: Facets called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			err = db.poisoned(r)
		}
	}()
	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return nil, db.errClosed()
	}
	// Parts after a document's first are left out, so it counts once.
	f, err := db.engine.CorpusFacetCountsExcept(fields, topK, "_part")
	if err != nil {
		return nil, prefixed(err)
	}
	return facetsFromIndex(f), nil
}

func facetsFromIndex(f index.Facets) Facets {
	out := make(Facets, len(f))
	for field, list := range f {
		vals := make([]FacetCount, len(list))
		for i, c := range list {
			vals[i] = FacetCount{Value: c.Value.Any(), Count: c.Count}
		}
		out[field] = vals
	}
	return out
}

// Suggest returns up to n indexed terms starting with prefix, for
// autocomplete (n <= 0 means 10; capped at 1000). The terms are the analysed
// vocabulary — lowercased and Porter2-stemmed, so "running" comes back as
// "run" — in lexicographic order, not ranked by frequency.
func (db *DB) Suggest(prefix string, n int) (terms []string, err error) {
	if db == nil {
		return nil, errors.New("zenith: Suggest called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			err = db.poisoned(r)
		}
	}()
	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return nil, db.errClosed()
	}
	terms, err = db.engine.Suggest(prefix, n)
	if err != nil {
		return nil, prefixed(err)
	}
	return terms, nil
}

// GetAttrs returns the metadata stored with document id (nil if it has none
// or does not exist). Values come back as in Result.Attrs.
func (db *DB) GetAttrs(id string) (attrs Attrs, err error) {
	if db == nil {
		return nil, errors.New("zenith: GetAttrs called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			err = db.poisoned(r)
		}
	}()
	if id == "" {
		return nil, ErrInvalidID
	}
	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return nil, db.errClosed()
	}
	if _, whole := db.engine.GetText(id); whole {
		return Attrs(index.AttrsToAny(db.engine.GetAttrs(id))), nil
	}
	// A document in parts has the attributes its parts share.
	out := Attrs(index.AttrsToAny(db.engine.GetAttrs(chunkid.Part(id, 0))))
	for _, name := range positionAttrs {
		delete(out, name)
	}
	if len(out) == 0 {
		out = nil
	}
	return out, nil
}

// estimatedBytesLocked returns the projected heap usage after adding
// extraDocs new documents. Caller must hold db.mu.
func (db *DB) estimatedBytesLocked(extraDocs int) int64 {
	return int64(db.engine.Count()+extraDocs) * estimatedBytesPerDoc
}

// Get returns the original text last indexed under id, and whether a
// document with that id currently exists.
func (db *DB) Get(id string) (text string, found bool, err error) {
	if db == nil {
		return "", false, errors.New("zenith: Get called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			err = db.poisoned(r)
		}
	}()

	if id == "" {
		return "", false, ErrInvalidID
	}

	db.mu.RLock()
	defer db.mu.RUnlock()
	if db.closed.Load() {
		return "", false, db.errClosed()
	}

	if text, found = db.engine.GetText(id); found {
		return text, true, nil
	}
	return db.joinParts(id)
}

// Delete removes a document from the index, including the passages AddFile cut
// from the file of that id. Idempotent — deleting a
// non-existent id returns nil.
func (db *DB) Delete(ctx context.Context, id string) (err error) {
	if db == nil {
		return errors.New("zenith: Delete called on nil DB")
	}
	defer func() {
		if r := recover(); r != nil {
			err = db.poisoned(r)
		}
	}()

	if id == "" {
		return ErrInvalidID
	}
	if _, part := isPart(id); part {
		return fmt.Errorf("%w: %q names part of a document; delete the document", ErrInvalidID, id)
	}

	db.mu.Lock()
	defer db.mu.Unlock()
	if db.closed.Load() {
		return db.errClosed()
	}
	if db.opts.readOnly {
		return ErrReadOnly
	}

	return db.removeLocked(ctx, db.deletionIDs(id))
}

// WAL Put-record Value tags. walValueHasVector (1) is the P0-4 layout
// [tag][4B textLen][text][4B vecLen][vec]; walValueHasAttrs (2) appends
// [4B attrsLen][attrs JSON] for P1 metadata. Both remain decodable; anything
// else is treated as legacy raw text (a pre-P0-4 WAL).
const (
	walValueHasVector byte = 1
	walValueHasAttrs  byte = 2
)

// encodeWALValue packs text, its (possibly nil) embedding and its (possibly
// nil) attributes into a WAL record Value, so a crash-recovery replay can
// re-index without calling the embedder again and without losing metadata.
func encodeWALValue(text string, vec []float32, attrs index.Attrs) []byte {
	textBytes := []byte(text)
	var attrJSON []byte
	if len(attrs) > 0 {
		attrJSON, _ = json.Marshal(attrs) // Attrs is plain data; Marshal cannot fail
	}
	buf := make([]byte, 1+4+len(textBytes)+4+len(vec)*4+4+len(attrJSON))
	buf[0] = walValueHasAttrs
	binary.BigEndian.PutUint32(buf[1:5], uint32(len(textBytes)))
	off := 5
	off += copy(buf[off:], textBytes)
	binary.BigEndian.PutUint32(buf[off:off+4], uint32(len(vec)))
	off += 4
	for _, f := range vec {
		binary.BigEndian.PutUint32(buf[off:off+4], math.Float32bits(f))
		off += 4
	}
	binary.BigEndian.PutUint32(buf[off:off+4], uint32(len(attrJSON)))
	off += 4
	copy(buf[off:], attrJSON)
	return buf
}

// decodeWALValue is the inverse of encodeWALValue. A value that is not
// well-formed (a pre-P0-4 raw-text WAL, or truncated/corrupt) is treated as
// legacy plain text with no stored vector or attributes, so replay falls
// back to re-embedding instead of failing outright.
func decodeWALValue(raw []byte) (text string, vec []float32, attrs index.Attrs) {
	if len(raw) < 5 || (raw[0] != walValueHasVector && raw[0] != walValueHasAttrs) {
		return string(raw), nil, nil
	}
	textLen := binary.BigEndian.Uint32(raw[1:5])
	off := 5
	if uint64(off)+uint64(textLen)+4 > uint64(len(raw)) {
		return string(raw), nil, nil
	}
	text = string(raw[off : off+int(textLen)])
	off += int(textLen)
	vecLen := binary.BigEndian.Uint32(raw[off : off+4])
	off += 4
	vecEnd := uint64(off) + uint64(vecLen)*4
	if vecEnd > uint64(len(raw)) {
		return text, nil, nil
	}
	if raw[0] == walValueHasVector && vecEnd != uint64(len(raw)) {
		return text, nil, nil
	}
	vec = make([]float32, vecLen)
	for i := range vec {
		vec[i] = math.Float32frombits(binary.BigEndian.Uint32(raw[off : off+4]))
		off += 4
	}
	if raw[0] == walValueHasAttrs {
		if off+4 > len(raw) {
			return text, vec, nil
		}
		attrLen := int(binary.BigEndian.Uint32(raw[off : off+4]))
		off += 4
		if attrLen > 0 && off+attrLen == len(raw) {
			var a index.Attrs
			if json.Unmarshal(raw[off:], &a) == nil {
				attrs = a
			}
		}
	}
	return text, vec, attrs
}

// defaultWALCheckpointThreshold bounds crash-recovery cost by default, even
// when the caller never sets WithCheckpointInterval: once the WAL grows past
// this many bytes, the next Add/AddBatch/Delete triggers a synchronous
// checkpoint. 64MB matches the MemTableMaxSize convention used elsewhere in
// this codebase (see CLAUDE.md) rather than measured WAL-replay cost.
var defaultWALCheckpointThreshold uint64 = 64 * 1024 * 1024 // a var so tests can shrink it

// checkpointIfWALTooLarge starts a checkpoint once the WAL exceeds
// defaultWALCheckpointThreshold. Must be called with db.mu held (write lock).
// The checkpoint runs in the background (checkpoint.go): only its O(1) freeze
// happens here, so the Add that crossed the threshold — and every search — is
// not held up while the segment is written. A failure is logged, not returned:
// the document that triggered the check is already safely durable in the
// (still-growing) WAL, so a bookkeeping checkpoint failing must not fail the
// caller's Add/AddBatch/Delete.
func (db *DB) checkpointIfWALTooLarge() {
	if db.docWAL == nil || db.docWAL.Size() < defaultWALCheckpointThreshold {
		return
	}
	db.startCheckpointAsyncLocked()
}

// checkpointLoop runs as a background goroutine when WithCheckpointInterval is set.
// It periodically checkpoints, bounding WAL growth.
// stop is passed in because Close clears db.ckptStop while the loop is still
// shutting down.
func (db *DB) checkpointTick() {
	db.mu.Lock()
	defer db.mu.Unlock()
	defer panics.Recover("zenith: checkpoint", func(err error) { _ = db.poisoned(err) })
	if !db.closed.Load() {
		db.startCheckpointAsyncLocked()
	}
}

func (db *DB) checkpointLoop(interval time.Duration, stop <-chan struct{}) {
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-stop:
			return
		case <-ticker.C:
			db.checkpointTick()
		}
	}
}

// Close flushes and closes the database. Idempotent — safe to call twice.
// Returns the save error if persistence fails (disk full, permissions, etc.).
func (db *DB) Close() (err error) {
	if db == nil {
		return nil
	}

	db.closeOnce.Do(func() {
		defer func() {
			if r := recover(); r != nil {
				db.closed.Store(true)
				err = fmt.Errorf("zenith: internal error during close: %v", r)
			}
		}()

		// Stop the background checkpoint goroutine before acquiring the lock.
		if db.ckptStop != nil {
			close(db.ckptStop)
			db.ckptStop = nil
		}

		db.stopRemotes()
		db.embedding.Lock()
		defer db.embedding.Unlock()
		db.mu.Lock()
		defer db.mu.Unlock()

		db.closed.Store(true)

		// A background checkpoint needs neither db.mu nor the WAL handle, so it
		// can be waited for here.
		db.ckptWG.Wait()

		// After a panic memory may be half changed: the log holds the writes, so
		// the next open replays them instead.
		sound := db.poison.Load() == nil

		if db.path != "" && !db.opts.readOnly && sound {
			if saveErr := db.checkpointSyncLocked(); saveErr != nil {
				err = saveErr
			}
		}

		if db.docWAL != nil {
			_ = db.docWAL.Close()
			db.docWAL = nil
		}

		// Persist the ANN graph so the next open does not rebuild it (best
		// effort: without it the open just rebuilds), then unmap the segment
		// files (required on Windows before they can be deleted or replaced, and
		// releases address space everywhere).
		if db.engine != nil && db.path != "" && !db.opts.readOnly {
			db.engine.WaitANN() // a graph still being built is worth saving
			if sound {
				if saveErr := db.engine.SaveANN(); saveErr != nil {
					slog.Warn("zenith: could not save the ANN graph", "error", saveErr)
				}
			}
		}
		if db.engine != nil {
			if closeErr := db.engine.Close(); closeErr != nil && err == nil {
				err = closeErr
			}
		}

		if db.reranker != nil {
			db.reranker.Close()
			db.reranker = nil
		}

		if db.lock != nil {
			db.lock.release()
			db.lock = nil
		}
	})
	return err
}

// --- Input validation ---

// mismatchError says an embedder mismatch once: the engine's own sentence says
// the same as ErrEmbedderMismatch, so only its detail (which models) is kept.
func mismatchError(err error, semantic bool, why error) error {
	detail := err.Error()
	if _, after, ok := strings.Cut(detail, index.ErrEmbedderMismatch.Error()+": "); ok {
		detail = after
	}
	if !semantic && why != nil {
		return fmt.Errorf("%w (%s): the model is not available here: %v", ErrEmbedderMismatch, detail, why)
	}
	return fmt.Errorf("%w (%s)", ErrEmbedderMismatch, detail)
}

// keywordOnlyIndex reports whether the index at path holds documents that were
// added without an embedding model.
func keywordOnlyIndex(path string) bool {
	info, err := index.Inspect(path)
	return err == nil && info.Docs > 0 && index.KeywordOnly(info.Embedder)
}

func validateID(id string) error {
	if id == "" {
		return ErrInvalidID
	}
	if len(id) > maxIDBytes {
		return ErrIDTooLong
	}
	for _, r := range id {
		if r < 0x20 || r == unicode.ReplacementChar {
			return ErrInvalidID
		}
	}
	if strings.Contains(id, "||") {
		return ErrInvalidID
	}
	return nil
}

func validateText(text string) error {
	if strings.TrimSpace(text) == "" {
		return ErrEmptyDocument
	}
	return nil
}

func sanitiseText(text string) string {
	text = strings.ToValidUTF8(text, "")
	text = strings.Map(func(r rune) rune {
		if r == 0 {
			return -1
		}
		return r
	}, text)
	return text
}

// --- Result construction ---

// truncate slices results down to limit, or returns it unchanged when limit
// is 0 (unlimited) or already satisfied.
func truncate(results []Result, limit int) []Result {
	if limit > 0 && len(results) > limit {
		return results[:limit]
	}
	return results
}

// sortResultsByAttribute replaces results' order in place with the order
// Engine.SortByAttribute gives for field/desc (a no-op when field is empty).
// It round-trips through index.SearchResponse rather than duplicating
// SortByAttribute's comparator here, since results (already deduplicated by
// buildResults/buildExplained) and the round-tripped slice share the same
// unique document IDs.
func (db *DB) sortResultsByAttribute(results []Result, field string, desc bool) {
	if field == "" || len(results) < 2 {
		return
	}
	tmp := make([]index.SearchResponse, len(results))
	byID := make(map[string]Result, len(results))
	for i, r := range results {
		tmp[i] = index.SearchResponse{ID: r.passage(), Score: r.Score}
		byID[r.passage()] = r
	}
	db.engine.SortByAttribute(tmp, field, desc)
	for i, t := range tmp {
		results[i] = byID[t.ID]
	}
}

// passage is the stored id whose attributes describe the result.
func (r Result) passage() string {
	if r.best != "" {
		return r.best
	}
	return r.ID
}

// placeChunk fills a chunk's position from its passage's attributes.
func placeChunk(c *Chunk, a index.Attrs) {
	c.Start, c.End = int(a["_start"].N), int(a["_end"].N)
	c.Line, c.LineEnd = int(a["_line"].N), int(a["_line_end"].N)
	c.Heading = a["_heading"].S
}

func buildResults(raw []index.SearchResponse, limit int) []Result {
	if len(raw) == 0 {
		return []Result{}
	}

	maxScore := raw[0].Score
	for _, r := range raw[1:] {
		if r.Score > maxScore {
			maxScore = r.Score
		}
	}

	type entry struct {
		score  float64
		chunks []Chunk
		best   string
	}
	seen := make(map[string]*entry, len(raw))

	for _, r := range raw {
		norm := normaliseScore(r.Score, maxScore)
		origID, chunk := parseChunkID(r.ID)

		if e, exists := seen[origID]; exists {
			if norm > e.score {
				e.score, e.best = norm, r.ID
			}
			if chunk != nil {
				e.chunks = append(e.chunks, *chunk)
			}
		} else {
			e := &entry{score: norm, best: r.ID}
			if chunk != nil {
				e.chunks = []Chunk{*chunk}
			}
			seen[origID] = e
		}
	}

	results := make([]Result, 0, len(seen))
	for id, e := range seen {
		results = append(results, Result{
			ID:     id,
			Score:  e.score,
			Chunks: e.chunks,
			best:   e.best,
		})
	}

	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return results[i].ID < results[j].ID
	})

	if limit > 0 && len(results) > limit {
		results = results[:limit]
	}
	return results
}

// keepTieOrder puts results with equal scores in the order of raw, where
// buildResults puts them by id. A rank blend ties often (at blend 1, ranks
// (1, 2) and (2, 1) are equal) and the reranker's order settles it.
func keepTieOrder(results []Result, raw []index.SearchResponse) {
	at := make(map[string]int, len(raw))
	for i, r := range raw {
		at[r.ID] = i
	}
	sort.Slice(results, func(i, j int) bool {
		if results[i].Score != results[j].Score {
			return results[i].Score > results[j].Score
		}
		return at[results[i].best] < at[results[j].best]
	})
}

func buildExplained(terms []string, hits []index.ExplainHit, raw []index.SearchResponse, limit int) []Result {
	docs := make(map[string]Result, len(raw))
	for _, r := range buildResults(raw, 0) {
		docs[r.ID] = r
	}
	// A document in parts is explained by its best passage, in the position of
	// the first of its passages.
	signals := make(map[string]index.ExplainHit, len(hits))
	var order []string
	for _, h := range hits {
		id, _ := parseChunkID(h.ID)
		if _, seen := signals[id]; !seen {
			order = append(order, id)
			signals[id] = h
		} else if h.ID == docs[id].best {
			signals[id] = h
		}
	}
	// A hit matched only by a word's beginning or sound has no whole word to
	// report, and without meaning search nothing else either. It is a result all
	// the same: it follows those with evidence, in ranked order.
	for _, r := range buildResults(raw, 0) {
		if _, seen := signals[r.ID]; !seen {
			order = append(order, r.ID)
			signals[r.ID] = index.ExplainHit{ID: r.best}
		}
	}
	out := make([]Result, 0, len(order))
	for _, id := range order {
		h := signals[id]
		tm := make([]TermMatch, len(h.Terms))
		for i, t := range h.Terms {
			tm[i] = TermMatch{Term: t.Term, Matched: t.Matched, Dist: t.Dist, Synonym: t.Synonym}
		}
		r := docs[id]
		r.ID = id
		if r.best == "" {
			r.best = h.ID
		}
		r.Signals = &Signals{
			QueryTerms: append([]string(nil), terms...), Lexical: h.Lexical, Semantic: h.Semantic, Terms: tm,
		}
		out = append(out, r)
	}
	if limit > 0 && len(out) > limit {
		out = out[:limit]
	}
	return out
}

// rerank reorders raw with the cross-encoder, when the DB has one. It runs after
// the engine's query cache, so its options are no part of the cache key.
func (db *DB) rerank(ctx context.Context, query string, w index.Weights, raw []index.SearchResponse) []index.SearchResponse {
	if db.reranker == nil {
		return raw
	}
	k := w.RRF
	if k == 0 {
		k = db.engine.Config().RRFConstant
	}
	return db.reranker.RerankWith(ctx, query, raw, db.engine.GetText,
		reranker.Options{Depth: db.opts.rerankDepth, Blend: db.opts.rerankBlend, K: k})
}

func normaliseScore(score, maxScore float64) float64 {
	if maxScore <= 0 {
		return 0
	}
	n := score / maxScore
	if math.IsNaN(n) || math.IsInf(n, 0) || n < 0 {
		return 0
	}
	if n > 1 {
		return 1
	}
	return n
}

// parseChunkID splits an internal chunk ID into the original document ID
// and optional Chunk metadata. Chunk IDs use "||" as separator:
//
//	"docID||p3||c1||text||10.00,20.00,400.00,15.00"
//
// Documents without chunks return the ID unchanged and a nil Chunk.
func parseChunkID(rawID string) (string, *Chunk) {
	if ref, ok := chunkid.Parse(rawID); ok && ref.Kind == "part" {
		return ref.Doc, &Chunk{Index: ref.Index}
	}
	idx := strings.Index(rawID, "||")
	if idx < 0 {
		return rawID, nil
	}
	origID := rawID[:idx]
	rest := strings.Split(rawID[idx+2:], "||")

	c := &Chunk{}
	if len(rest) >= 1 && strings.HasPrefix(rest[0], "p") {
		c.Page, _ = strconv.Atoi(rest[0][1:])
	}
	if len(rest) >= 2 && strings.HasPrefix(rest[1], "c") {
		c.Index, _ = strconv.Atoi(rest[1][1:])
	}
	if len(rest) >= 4 {
		coords := strings.Split(rest[3], ",")
		if len(coords) == 4 {
			v0, _ := strconv.ParseFloat(coords[0], 32)
			v1, _ := strconv.ParseFloat(coords[1], 32)
			v2, _ := strconv.ParseFloat(coords[2], 32)
			v3, _ := strconv.ParseFloat(coords[3], 32)
			c.BboxX, c.BboxY = float32(v0), float32(v1)
			c.BboxW, c.BboxH = float32(v2), float32(v3)
		}
	}
	return origID, c
}

// buildEmbedder constructs the embedder based on options.
// Falls back to deterministic (hash-based) embeddings if ONNX is unavailable.
func buildEmbedder(o *options) (embedding.Embedder, error) {
	if o.remote != nil {
		return buildRemoteEmbedder(o)
	}
	if o.embedder != nil {
		return o.embedder, nil
	}
	if o.model != "" && !o.bm25Only {
		dir := o.modelsDir
		if dir == "" {
			dir = defaultModelsDir()
		}
		shared, err := sharedLocalEmbedder(o.model, dir)
		if err != nil {
			return nil, prefixed(err)
		}
		m, err := withWindow(shared, o.chunking.Window)
		if err != nil {
			return nil, prefixed(err)
		}
		if o.cacheSize > 0 {
			if cached, err := embedding.NewCachingEmbedder(m, o.cacheSize); err == nil {
				return cached, nil
			}
		}
		return m, nil
	}
	if o.bm25Only {
		// Return nil vectors so the engine skips vector storage and vectorPass
		// entirely — pure lexical (BM25 + n-gram + fuzzy) search only.
		return &nullEmbedder{}, nil
	}
	shared, err := sharedLocalEmbedder("", "")
	if err == nil {
		localEmb, err := withWindow(shared, o.chunking.Window)
		if err != nil {
			return nil, prefixed(err)
		}
		if o.cacheSize > 0 {
			if cached, err := embedding.NewCachingEmbedder(localEmb, o.cacheSize); err == nil {
				return cached, nil
			}
		}
		return localEmb, nil
	}
	o.embedErr = err // why, for Open to report
	return embedding.NewDeterministicEmbedder(384), nil
}

// withWindow applies ChunkOptions.Window; 0 is defaultWindow for the default
// model, the only one it was measured on, and the model's own otherwise.
func withWindow(e *localembedder.Embedder, window int) (*localembedder.Embedder, error) {
	if window == 0 && e.Spec().ID == modelspec.DefaultID {
		window = defaultWindow
	}
	if window == 0 {
		return e, nil
	}
	return e.WithWindow(window)
}

// defaultModelsDir is where `zenith models pull` installs non-bundled models.
func defaultModelsDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".zenith", "models")
	}
	return "models"
}

// nullEmbedder returns nil vectors, causing the engine to skip vector indexing
// and vector search. Used by WithBM25Only() to guarantee pure lexical mode.
type nullEmbedder struct{}

func (n *nullEmbedder) Embed(_ context.Context, _ string) ([]float32, error) {
	return nil, nil
}

func (n *nullEmbedder) EmbedBatch(_ context.Context, texts []string) ([][]float32, error) {
	return make([][]float32, len(texts)), nil
}

func (n *nullEmbedder) Dimensions() int { return 0 }

// Name identifies this embedder for index-file compatibility checks (see
// embedding.Named). BM25-only mode never touches vectors, so it's recorded
// distinctly rather than as an absent/unknown identity.
func (n *nullEmbedder) Name() string { return "none:bm25-only" }

func (db *DB) poisoned(r any) error {
	err := fmt.Errorf("zenith: internal error: %v", r)
	db.poison.CompareAndSwap(nil, &err)
	db.closed.Store(true)
	return err
}

// errClosed is ErrClosed, saying why when the DB closed itself.
func (db *DB) errClosed() error {
	if cause := db.poison.Load(); cause != nil {
		return fmt.Errorf("%w after an %s", ErrClosed, strings.TrimPrefix((*cause).Error(), "zenith: "))
	}
	return ErrClosed
}

// Semantic reports whether meaning-based (vector) search is active. It is false
// when the DB was opened WithBM25Only, or when no embedding model could be
// loaded and Open fell back to keyword-only search.
func (db *DB) Semantic() bool { return db != nil && db.semantic }

// embedderIsSemantic reports whether e can actually produce vectors.
func embedderIsSemantic(e embedding.Embedder) bool {
	switch e.(type) {
	case *embedding.DeterministicEmbedder, *nullEmbedder:
		return false
	}
	// A remote model's size is unknown until it first answers.
	return e != nil && (e.Dimensions() > 0 || embedding.IsRemote(e))
}

// sharedEmbedders holds one model session per (model, directory) for the whole
// process. A session costs tens of megabytes of native memory that is never
// handed back, so databases share it instead of each loading their own.
var sharedEmbedders = struct {
	sync.Mutex
	m map[string]*localembedder.Embedder
}{m: map[string]*localembedder.Embedder{}}

// sharedLocalEmbedder returns the process-wide embedder for model (empty means
// the bundled one), loading it on first use. A failed load is not cached, so a
// later call can succeed once the model has been installed.
func sharedLocalEmbedder(model, dir string) (*localembedder.Embedder, error) {
	key := model + "|" + dir
	sharedEmbedders.Lock()
	defer sharedEmbedders.Unlock()
	if e, ok := sharedEmbedders.m[key]; ok {
		return e, nil
	}
	var (
		e   *localembedder.Embedder
		err error
	)
	if model == "" {
		e, err = localembedder.New()
	} else {
		e, err = localembedder.NewByID(model, dir)
	}
	if err != nil {
		return nil, err
	}
	sharedEmbedders.m[key] = e
	return e, nil
}

func sharedEmbedderCount() int {
	sharedEmbedders.Lock()
	defer sharedEmbedders.Unlock()
	return len(sharedEmbedders.m)
}

// IndexWorkers is how many files to add at once for the best indexing speed:
// many for a model reached over the network, whose requests are shared between
// the files being added, few for the built-in one.
func (db *DB) IndexWorkers() int {
	if db.workers > 0 {
		return db.workers
	}
	if db.remote {
		return 128
	}
	return 4
}
