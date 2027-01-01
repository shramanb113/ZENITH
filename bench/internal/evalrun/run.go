// Package evalrun scores ZENITH on a labelled collection through pkg/zenith
// only, so the numbers are what a user of the library gets.
package evalrun

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/bench/internal/dataset"
	"github.com/shramanb113/ZENITH/bench/internal/metrics"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// Metric names, as they appear in the report.
const (
	NDCG10     = "ndcg@10"
	Recall10   = "recall@10"
	Precision3 = "p@3"
	MRR10      = "mrr@10"
	Hit10      = "hit@10"
	Hit6       = "hit@6"
)

// Reported for retrieve configs only. Retrieve's ranking is as long as its token
// budget allows, so it is also set against Search cut to the same length.
const (
	Sources       = "sources" // distinct sources (files over code) returned per query
	MatchedNDCG10 = "search-matched-ndcg@10"
	MatchedRecall = "search-matched-recall@10"
)

var metricNames = []string{NDCG10, Recall10, Precision3, MRR10, Hit10, Hit6, Found}

// Options describes one run.
type Options struct {
	Set        *dataset.Set
	WorkDir    string              // indexes are built here, replacing any left by an earlier run
	ModelsDir  string              // where the reranker (and a non-bundled Model) live
	Model      string              // embedding model id; "" = the bundled default
	Configs    []string            // bm25, dense, hybrid, hybrid-w<N>, q-w<N>, rerank, retrieve
	MaxQueries int                 // 0 = all; otherwise the first N in id order
	Chunking   zenith.ChunkOptions // how long documents and files are cut; zero = as shipped
	Log        func(format string, args ...any)
	Knobs      Knobs    // Phase 3 settings; zero = as shipped
	Queries    []string // score only these query ids; empty = all
	Reuse      bool     // keep an index whose stamp matches
	Commit     string   // of the index-affecting code; "" = unknown, so nothing is reused
}

// ConfigResult is what one configuration scored and cost.
type ConfigResult struct {
	Name         string               `json:"name"`
	Label        string               `json:"label"`
	QueryIDs     []string             `json:"query_ids"`
	Mean         map[string]float64   `json:"mean"`
	PerQuery     map[string][]float64 `json:"per_query"`
	P50          float64              `json:"p50_ms"`
	P95          float64              `json:"p95_ms"`
	P99          float64              `json:"p99_ms"`
	IndexSeconds float64              `json:"index_seconds"`    // of the index this config reads; configs share it
	Bytes        int64                `json:"bytes"`            // its size on disk after Close
	Tokens       float64              `json:"tokens,omitempty"` // retrieve only: mean context size
	// CandidateDocs is the mean number of distinct documents in Search's whole
	// candidate list (-candidate-docs).
	CandidateDocs float64 `json:"candidate_docs,omitempty"`
}

// Report is one dataset's results.
type Report struct {
	Dataset string         `json:"dataset"`
	Split   string         `json:"split"`
	Docs    int            `json:"docs"`
	Model   string         `json:"model"`
	Commit  string         `json:"commit,omitempty"`
	Machine string         `json:"machine,omitempty"`
	Results []ConfigResult `json:"results"`

	Config  map[string]string `json:"config,omitempty"`  // every setting that differs from what ships
	Queries []string          `json:"queries,omitempty"` // the ids scored, when a list narrowed them
}

type config struct {
	name, label string
	bm25        bool
	rerank      bool
	retrieve    bool
	longfact    bool
	vector      float64 // 0 = shipped default
	questions   bool    // vector applies to questions only, as the library's own weight does
}

// weightFor is the vector weight to set for one query; 0 keeps the shipped one.
func (c config) weightFor(query string) float64 {
	if c.questions && len(strings.Fields(query)) < 3 {
		return 0
	}
	return c.vector
}

func parseConfig(name string) (config, error) {
	c := config{name: name, label: name}
	switch {
	case name == "bm25":
		c.bm25, c.label = true, "keyword only"
	case name == "dense":
		c.vector, c.label = 1e6, "dense-dominant"
	case name == "hybrid":
		c.label = "shipped Search"
	case name == "rerank":
		c.rerank, c.label = true, "shipped Search + reranker"
	case name == "retrieve":
		c.retrieve, c.label = true, "shipped Retrieve (2000 tokens)"
	case name == "longfact":
		c.retrieve, c.longfact, c.label = true, true, "planted facts, Retrieve (2000 tokens)"
	case strings.HasPrefix(name, "hybrid-w"):
		w, err := strconv.ParseFloat(strings.TrimPrefix(name, "hybrid-w"), 64)
		if err != nil || w <= 0 {
			return c, fmt.Errorf("config %q: want hybrid-w<positive number>", name)
		}
		c.vector, c.label = w, "Search, vector weight "+strconv.FormatFloat(w, 'g', -1, 64)
	case strings.HasPrefix(name, "q-w"):
		w, err := strconv.ParseFloat(strings.TrimPrefix(name, "q-w"), 64)
		if err != nil || w <= 0 {
			return c, fmt.Errorf("config %q: want q-w<positive number>", name)
		}
		c.vector, c.questions, c.label = w, true, "Search, question weight "+strconv.FormatFloat(w, 'g', -1, 64)
	default:
		return c, fmt.Errorf("unknown config %q", name)
	}
	return c, nil
}

type index struct {
	seconds float64
	bytes   int64
}

// parseConfigs parses the configs of a BEIR or code run and refuses the knobs
// that run would not read.
func parseConfigs(names []string, k Knobs) ([]config, error) {
	var configs []config
	for _, name := range names {
		c, err := parseConfig(strings.TrimSpace(name))
		if err != nil {
			return nil, err
		}
		if c.longfact {
			return nil, fmt.Errorf("config longfact runs on its own set, not on a collection")
		}
		configs = append(configs, c)
	}
	if len(configs) == 0 {
		return nil, fmt.Errorf("no configs given")
	}
	return configs, k.check(configs)
}

// Run builds the indexes the configs need and scores each config.
func Run(ctx context.Context, o Options) (*Report, error) {
	logf := o.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	configs, err := parseConfigs(o.Configs, o.Knobs)
	if err != nil {
		return nil, err
	}
	ids, recorded, err := selectQueries(o.Set.QueryIDs(), o.Queries, o.MaxQueries)
	if err != nil {
		return nil, err
	}
	model := o.Model
	if model == "" {
		model = "bundled default"
	}
	rep := &Report{Dataset: o.Set.Name, Split: o.Set.Split, Docs: len(o.Set.Docs), Model: model,
		Config: o.Knobs.record(o.Chunking), Queries: recorded}
	input := hashDocs(o.Set.Docs)

	built := map[string]index{}
	for _, c := range configs {
		path := filepath.Join(o.WorkDir, o.Set.Name+"-semantic.db")
		if c.bm25 {
			path = filepath.Join(o.WorkDir, o.Set.Name+"-bm25.db")
		}
		ix, ok := built[path]
		if !ok {
			key, known := keyFor(o, c, input)
			if s, same := cached(path, key); o.Reuse && known && same {
				logf("reusing %s", path)
				ix = index{seconds: s.Seconds, bytes: total(s.Files)}
			} else {
				if o.Reuse && !known {
					logf("the code or model behind an index cannot be told (uncommitted changes?), so it is rebuilt")
				}
				logf("indexing %d documents into %s", len(o.Set.Docs), path)
				var files map[string]int64
				var err error
				if ix, files, err = build(ctx, o, c, path); err != nil {
					return nil, fmt.Errorf("index for %s: %w", c.name, err)
				}
				if known {
					if err := writeStamp(path, stamp{Key: key, Seconds: ix.seconds, Docs: len(o.Set.Docs), Files: files}); err != nil {
						return nil, err
					}
				}
			}
			built[path] = ix
		}
		res, err := score(ctx, o, c, path, ids)
		if err != nil {
			return nil, fmt.Errorf("config %s: %w", c.name, err)
		}
		res.IndexSeconds, res.Bytes = ix.seconds, ix.bytes
		logf("%-12s nDCG@10 %.4f  Recall@10 %.4f  p50 %.1fms", c.name, res.Mean[NDCG10], res.Mean[Recall10], res.P50)
		rep.Results = append(rep.Results, res)
	}
	return rep, nil
}

// ollamaModel returns the model named by an id of the form "ollama:<name>",
// which is served by the local Ollama instead of loaded from a model file.
func ollamaModel(id string) (string, bool) {
	return strings.CutPrefix(id, "ollama:")
}

// open applies the options every config shares. The embedding cache is off so
// that a query's latency includes embedding it, and the query cache is off so
// that no result is replayed.
func open(o Options, c config, path string) (*zenith.DB, error) {
	opts := []zenith.Option{zenith.WithQueryCacheSize(0), zenith.WithCacheSize(0), zenith.WithoutWordVectors(), zenith.WithChunking(o.Chunking)}
	if c.bm25 {
		opts = append(opts, zenith.WithBM25Only())
	} else {
		// A silent keyword-only fallback would fake the semantic results.
		opts = append(opts, zenith.WithRequireSemantic())
		if name, ok := ollamaModel(o.Model); ok {
			opts = append(opts, zenith.WithOllama("", name))
		} else if o.Model != "" {
			opts = append(opts, zenith.WithModel(o.Model))
		}
	}
	if o.ModelsDir != "" {
		opts = append(opts, zenith.WithModelsDir(o.ModelsDir))
	}
	if c.rerank {
		opts = append(opts, zenith.WithReranker(true), zenith.WithRerankOptions(o.Knobs.RerankDepth, o.Knobs.RerankBlend))
		if o.Knobs.Reranker != "" {
			opts = append(opts, zenith.WithRerankerModel(o.Knobs.Reranker))
		}
	}
	return zenith.Open(path, opts...)
}

func build(ctx context.Context, o Options, c config, path string) (index, map[string]int64, error) {
	if err := removeIndex(path); err != nil {
		return index{}, nil, err
	}
	c.rerank = false
	db, err := open(o, c, path)
	if err != nil {
		return index{}, nil, err
	}
	start := time.Now()
	if err := db.AddBatch(ctx, o.Set.Docs); err != nil {
		db.Close()
		return index{}, nil, err
	}
	seconds := time.Since(start).Seconds()
	if err := db.Close(); err != nil {
		return index{}, nil, err
	}
	files, err := indexFiles(path)
	if err != nil {
		return index{}, nil, err
	}
	return index{seconds: seconds, bytes: total(files)}, files, nil
}

func score(ctx context.Context, o Options, c config, path string, ids []string) (res ConfigResult, err error) {
	db, err := open(o, c, path)
	if err != nil {
		return res, err
	}
	defer func() {
		if cerr := db.Close(); err == nil {
			err = cerr
		}
	}()

	search := func(c config, query string) (ranked []string, tokens int, err error) {
		opts := o.Knobs.searchOptions()
		if w := c.weightFor(query); w > 0 {
			opts = append(opts, zenith.WithWeights(w, 0, 0))
		}
		if c.retrieve {
			pc, err := db.Retrieve(ctx, query, o.Knobs.retrieveOptions(), opts...)
			if err != nil {
				return nil, 0, err
			}
			for _, cit := range pc.Citations {
				ranked = appendNew(ranked, cit.Source)
			}
			return ranked, pc.Tokens, nil
		}
		rs, err := db.Search(ctx, query, append(opts, zenith.Limit(10), zenith.WithoutRelevance())...)
		if err != nil {
			return nil, 0, err
		}
		for _, r := range rs {
			ranked = append(ranked, r.ID)
		}
		return ranked, 0, nil
	}

	var reference func(id, query string) ([]string, error)
	if c.retrieve {
		plain := c
		plain.retrieve = false
		reference = func(_, query string) ([]string, error) {
			ranked, _, err := search(plain, query)
			return ranked, err
		}
	}
	res, err = measure(c, ids, o.Set.Queries, o.Set.Qrels, func(_, query string) ([]string, int, error) { return search(c, query) }, reference)
	if err != nil || !o.Knobs.CandidateDocs || c.retrieve {
		return res, err
	}
	// Search returns each document once, so its results count them.
	res.CandidateDocs, err = meanDocs(ids, func(id string) (int, error) {
		rs, err := db.Search(ctx, o.Set.Queries[id], candidateOptions(c, o.Knobs, o.Set.Queries[id])...)
		return len(rs), err
	})
	return res, err
}

// maxCandidates is more than the engine's candidate cap, so a Search with this
// limit returns the whole list.
const maxCandidates = 1 << 20

func candidateOptions(c config, k Knobs, query string) []zenith.SearchOption {
	opts := append(k.searchOptions(), zenith.Limit(maxCandidates), zenith.WithoutRelevance())
	if w := c.weightFor(query); w > 0 {
		opts = append(opts, zenith.WithWeights(w, 0, 0))
	}
	return opts
}

func meanDocs(ids []string, count func(id string) (int, error)) (float64, error) {
	total := 0
	for _, id := range ids {
		n, err := count(id)
		if err != nil {
			return 0, err
		}
		total += n
	}
	return float64(total) / float64(len(ids)), nil
}

// Compare prints, for every config both reports have, the change from a to b in
// each metric with its 95% paired-bootstrap interval.
func Compare(a, b *Report) (string, error) {
	var sb strings.Builder
	matched := 0
	for _, rb := range b.Results {
		i := slices.IndexFunc(a.Results, func(r ConfigResult) bool { return r.Name == rb.Name })
		if i < 0 {
			continue
		}
		ra := a.Results[i]
		if !slices.Equal(ra.QueryIDs, rb.QueryIDs) {
			return "", fmt.Errorf("config %s: the two runs scored different queries", rb.Name)
		}
		matched++
		for _, m := range metricNames {
			if len(ra.PerQuery[m]) == 0 || len(rb.PerQuery[m]) == 0 {
				continue
			}
			mean, lo, hi := metrics.PairedBootstrap(ra.PerQuery[m], rb.PerQuery[m], 10000, 1)
			fmt.Fprintf(&sb, "%-10s %-12s %-10s %+.4f [%+.4f, %+.4f]\n", b.Dataset, rb.Name, m, mean, lo, hi)
		}
	}
	if matched == 0 {
		return "", fmt.Errorf("the two reports share no config")
	}
	return sb.String(), nil
}

// measure runs every query twice, the first time to page the index in, and
// scores and times the second.
func measure(c config, ids []string, queries map[string]string, qrels map[string]metrics.Rel,
	search func(id, query string) (ranked []string, tokens int, err error),
	reference func(id, query string) ([]string, error)) (res ConfigResult, err error) {
	// Warm-up: the first pass pages the index in and is thrown away.
	for _, id := range ids {
		if _, _, err := search(id, queries[id]); err != nil {
			return res, err
		}
	}

	res = ConfigResult{Name: c.name, Label: c.label, QueryIDs: ids, Mean: map[string]float64{}, PerQuery: map[string][]float64{}}
	lat := make([]time.Duration, 0, len(ids))
	found := 0
	for _, id := range ids {
		start := time.Now()
		ranked, tokens, err := search(id, queries[id])
		lat = append(lat, time.Since(start))
		if err != nil {
			return res, err
		}
		found += len(ranked)
		res.Tokens += float64(tokens)
		rel := qrels[id]
		scores := map[string]float64{
			NDCG10:     metrics.NDCG(ranked, rel, 10),
			Recall10:   metrics.Recall(ranked, rel, 10),
			Precision3: metrics.Precision(ranked, rel, 3),
			MRR10:      metrics.MRR(ranked, rel, 10),
			Hit10:      metrics.Hit(ranked, rel, 10),
			Hit6:       metrics.Hit(ranked, rel, 6),
		}
		if reference != nil {
			full, err := reference(id, queries[id])
			if err != nil {
				return res, err
			}
			cut := full[:min(len(full), len(ranked))]
			scores[Sources] = float64(len(ranked))
			scores[MatchedNDCG10] = metrics.NDCG(cut, rel, 10)
			scores[MatchedRecall] = metrics.Recall(cut, rel, 10)
		}
		for name, v := range scores {
			res.PerQuery[name] = append(res.PerQuery[name], v)
			res.Mean[name] += v / float64(len(ids))
		}
	}
	if found == 0 {
		return res, fmt.Errorf("no query returned any result")
	}
	res.Tokens /= float64(len(ids))
	p50, p95, p99 := metrics.Percentiles(lat)
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	res.P50, res.P95, res.P99 = ms(p50), ms(p95), ms(p99)
	return res, nil
}

// appendNew appends id unless it is already listed.
func appendNew(ids []string, id string) []string {
	if slices.Contains(ids, id) {
		return ids
	}
	return append(ids, id)
}
