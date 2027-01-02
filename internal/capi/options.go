package capi

import (
	"fmt"

	"github.com/shramanb113/ZENITH/pkg/zenith"
)

func errNotFoundf(id string) error { return fmt.Errorf("zenith: document %q: %w", id, errNotFound) }

// tuningOpts are the open options that tune an index; zero leaves a default.
type tuningOpts struct {
	Rerank                 bool     `json:"rerank"`
	RerankModel            string   `json:"rerank_model"`
	RerankDepth            int      `json:"rerank_depth"`
	RerankBlend            float64  `json:"rerank_blend"`
	ModelsDir              string   `json:"models_dir"`
	ReadOnly               bool     `json:"read_only"`
	RecoverFromLog         bool     `json:"recover_from_log"`
	WithoutWordVectors     bool     `json:"without_word_vectors"`
	WithoutSentenceVectors bool     `json:"without_sentence_vectors"`
	FuzzyDistance          *int     `json:"fuzzy_distance"`
	CacheSize              *int     `json:"cache_size"`
	MemoryLimit            int64    `json:"memory_limit"`
	CheckpointInterval     float64  `json:"checkpoint_interval"` // seconds
	ANNThreshold           *int     `json:"ann_threshold"`
	ANNThresholdBand       *float64 `json:"ann_threshold_band"`
	Chunking               *struct {
		MaxTokens int  `json:"max_tokens"`
		Window    int  `json:"window"`
		Disabled  bool `json:"disabled"`
	} `json:"chunking"`
	QueryCache *struct {
		Size              *int    `json:"size"` // 0 turns the cache off
		TTL               float64 `json:"ttl"`  // seconds
		RedisAddr         string  `json:"redis_addr"`
		Namespace         string  `json:"namespace"`
		SemanticThreshold float64 `json:"semantic_threshold"`
	} `json:"query_cache"`
}

func (o tuningOpts) options() []zenith.Option {
	var opts []zenith.Option
	add := func(set bool, opt func() zenith.Option) {
		if set {
			opts = append(opts, opt())
		}
	}
	add(o.Rerank, func() zenith.Option { return zenith.WithReranker(true) })
	add(o.RerankModel != "", func() zenith.Option { return zenith.WithRerankerModel(o.RerankModel) })
	add(o.RerankDepth != 0 || o.RerankBlend != 0, func() zenith.Option { return zenith.WithRerankOptions(o.RerankDepth, o.RerankBlend) })
	add(o.ModelsDir != "", func() zenith.Option { return zenith.WithModelsDir(o.ModelsDir) })
	add(o.ReadOnly, zenith.WithReadOnly)
	add(o.RecoverFromLog, zenith.WithRecoverFromLog)
	add(o.WithoutWordVectors, zenith.WithoutWordVectors)
	add(o.WithoutSentenceVectors, zenith.WithoutSentenceVectors)
	add(o.FuzzyDistance != nil, func() zenith.Option { return zenith.WithFuzzyDistance(*o.FuzzyDistance) })
	add(o.CacheSize != nil, func() zenith.Option { return zenith.WithCacheSize(*o.CacheSize) })
	add(o.MemoryLimit != 0, func() zenith.Option { return zenith.WithMemoryLimit(o.MemoryLimit) })
	add(o.CheckpointInterval != 0, func() zenith.Option { return zenith.WithCheckpointInterval(seconds(o.CheckpointInterval)) })
	add(o.ANNThreshold != nil, func() zenith.Option { return zenith.WithANNThreshold(*o.ANNThreshold) })
	add(o.ANNThresholdBand != nil, func() zenith.Option { return zenith.WithANNThresholdBand(*o.ANNThresholdBand) })
	if c := o.Chunking; c != nil {
		opts = append(opts, zenith.WithChunking(zenith.ChunkOptions{MaxTokens: c.MaxTokens, Window: c.Window, Disabled: c.Disabled}))
	}
	if q := o.QueryCache; q != nil {
		add(q.Size != nil, func() zenith.Option { return zenith.WithQueryCacheSize(*q.Size) })
		add(q.TTL != 0, func() zenith.Option { return zenith.WithQueryCacheTTL(seconds(q.TTL)) })
		add(q.RedisAddr != "", func() zenith.Option { return zenith.WithQueryCacheRedisAddr(q.RedisAddr) })
		add(q.Namespace != "", func() zenith.Option { return zenith.WithQueryCacheNamespace(q.Namespace) })
		add(q.SemanticThreshold != 0, func() zenith.Option { return zenith.WithQueryCacheSemanticThreshold(q.SemanticThreshold) })
	}
	return opts
}

// page is the results after Offset, no more than the limit asked for.
func (s searchOpts) page(res []zenith.Result) []zenith.Result {
	if s.Offset == 0 {
		return res
	}
	res = res[min(s.Offset, len(res)):]
	limit := s.Limit
	if limit <= 0 {
		limit = 10
	}
	return res[:min(limit, len(res))]
}

// resultsOf is what search replies with.
func resultsOf(db *zenith.DB, res []zenith.Result) []map[string]any {
	out := make([]map[string]any, len(res))
	for i, r := range res {
		text, _, _ := db.Get(r.ID)
		out[i] = map[string]any{"id": r.ID, "score": r.Score, "relevance": r.Relevance, "text": text, "attrs": r.Attrs}
		if r.Chunks != nil {
			chunks := make([]map[string]any, len(r.Chunks))
			for j, c := range r.Chunks {
				chunks[j] = map[string]any{"page": c.Page, "index": c.Index, "start": c.Start, "end": c.End,
					"line": c.Line, "line_end": c.LineEnd, "heading": c.Heading,
					"bbox": []float32{c.BboxX, c.BboxY, c.BboxW, c.BboxH}}
			}
			out[i]["chunks"] = chunks
		}
		if s := r.Signals; s != nil {
			terms := make([]map[string]any, len(s.Terms))
			for j, t := range s.Terms {
				terms[j] = map[string]any{"term": t.Term, "matched": t.Matched, "dist": t.Dist, "synonym": t.Synonym}
			}
			out[i]["signals"] = map[string]any{"query_terms": s.QueryTerms, "lexical": s.Lexical, "semantic": s.Semantic,
				"terms": terms, "rerank_skipped": s.RerankSkipped}
		}
	}
	return out
}
