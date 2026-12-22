// Package evalrun scores ZENITH on a labelled collection through pkg/zenith
// only, so the numbers are what a user of the library gets.
package evalrun

import (
	"context"
	"fmt"
	"os"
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
)

var metricNames = []string{NDCG10, Recall10, Precision3, MRR10, Hit10}

// Options describes one run.
type Options struct {
	Set        *dataset.Set
	WorkDir    string   // indexes are built here, replacing any left by an earlier run
	ModelsDir  string   // where the reranker (and a non-bundled Model) live
	Model      string   // embedding model id; "" = the bundled default
	Configs    []string // bm25, dense, hybrid, hybrid-w<N>, q-w<N>, rerank, retrieve
	MaxQueries int      // 0 = all; otherwise the first N in id order
	Chunking   zenith.ChunkOptions // how long documents and files are cut; zero = as shipped
	Log        func(format string, args ...any)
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
	IndexSeconds float64              `json:"index_seconds"` // of the index this config reads; configs share it
	Bytes        int64                `json:"bytes"`         // its size on disk after Close
	Tokens       float64              `json:"tokens,omitempty"` // retrieve only: mean context size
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
}

type config struct {
	name, label string
	bm25        bool
	rerank      bool
	retrieve    bool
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

// Run builds the indexes the configs need and scores each config.
func Run(ctx context.Context, o Options) (*Report, error) {
	logf := o.Log
	if logf == nil {
		logf = func(string, ...any) {}
	}
	var configs []config
	for _, name := range o.Configs {
		c, err := parseConfig(strings.TrimSpace(name))
		if err != nil {
			return nil, err
		}
		configs = append(configs, c)
	}
	if len(configs) == 0 {
		return nil, fmt.Errorf("no configs given")
	}

	ids := o.Set.QueryIDs()
	if o.MaxQueries > 0 && len(ids) > o.MaxQueries {
		ids = ids[:o.MaxQueries]
	}
	model := o.Model
	if model == "" {
		model = "bundled default"
	}
	rep := &Report{Dataset: o.Set.Name, Split: o.Set.Split, Docs: len(o.Set.Docs), Model: model}

	built := map[string]index{}
	for _, c := range configs {
		path := filepath.Join(o.WorkDir, o.Set.Name+"-semantic.db")
		if c.bm25 {
			path = filepath.Join(o.WorkDir, o.Set.Name+"-bm25.db")
		}
		ix, ok := built[path]
		if !ok {
			logf("indexing %d documents into %s", len(o.Set.Docs), path)
			var err error
			if ix, err = build(ctx, o, c, path); err != nil {
				return nil, fmt.Errorf("index for %s: %w", c.name, err)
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
		if o.Model != "" {
			opts = append(opts, zenith.WithModel(o.Model))
		}
	}
	if o.ModelsDir != "" {
		opts = append(opts, zenith.WithModelsDir(o.ModelsDir))
	}
	if c.rerank {
		opts = append(opts, zenith.WithReranker(true))
	}
	return zenith.Open(path, opts...)
}

func build(ctx context.Context, o Options, c config, path string) (index, error) {
	old, err := filepath.Glob(path + "*")
	if err != nil {
		return index{}, err
	}
	for _, f := range old {
		if err := os.Remove(f); err != nil {
			return index{}, err
		}
	}
	c.rerank = false
	db, err := open(o, c, path)
	if err != nil {
		return index{}, err
	}
	start := time.Now()
	if err := db.AddBatch(ctx, o.Set.Docs); err != nil {
		db.Close()
		return index{}, err
	}
	seconds := time.Since(start).Seconds()
	if err := db.Close(); err != nil {
		return index{}, err
	}
	files, err := filepath.Glob(path + "*")
	if err != nil {
		return index{}, err
	}
	var size int64
	for _, f := range files {
		st, err := os.Stat(f)
		if err != nil {
			return index{}, err
		}
		size += st.Size()
	}
	return index{seconds: seconds, bytes: size}, nil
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

	search := func(query string) (ranked []string, tokens int, err error) {
		var opts []zenith.SearchOption
		if w := c.weightFor(query); w > 0 {
			opts = append(opts, zenith.WithWeights(w, 0, 0))
		}
		if c.retrieve {
			pc, err := db.Retrieve(ctx, query, zenith.RetrieveOptions{MaxTokens: 2000}, opts...)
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

	return measure(c, ids, o.Set.Queries, o.Set.Qrels, func(_ string, query string) ([]string, int, error) { return search(query) })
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
	search func(id, query string) (ranked []string, tokens int, err error)) (res ConfigResult, err error) {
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
		for name, v := range map[string]float64{
			NDCG10:     metrics.NDCG(ranked, rel, 10),
			Recall10:   metrics.Recall(ranked, rel, 10),
			Precision3: metrics.Precision(ranked, rel, 3),
			MRR10:      metrics.MRR(ranked, rel, 10),
			Hit10:      metrics.Hit(ranked, rel, 10),
		} {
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
