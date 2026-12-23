// Package reranker reorders a hybrid search engine's top candidates with a
// cross-encoder. It sits above internal/core/index (for SearchResponse) and
// internal/ai/localembedder (for the ONNX cross-encoder), so both pkg/zenith
// and cmd/zenith — which uses *index.Engine directly and never goes through
// pkg/zenith — can share the same merge logic.
package reranker

import (
	"context"
	"sort"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/core/config"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/core/retrieval"
)

// DefaultDepth and DefaultBlend are what a zero Options.Depth and Options.Blend
// mean. Both are provisional: the depth x blend arms have not been measured yet,
// so neither is a tuned value. Cross-encoder inference jointly encodes each
// (query, passage) pair, which is too expensive to run over a whole candidate
// list.
const (
	DefaultDepth = 20
	DefaultBlend = 1.0
)

// plainWindow is how many words of a candidate are fed to a Scorer that cannot
// count its own tokens.
const plainWindow = 150

// Options tunes RerankWith. The zero value is usable.
type Options struct {
	Depth  int     // candidates rescored; 0 = DefaultDepth
	Blend  float64 // weight of the reranker's rank against the fused rank; 0 = DefaultBlend
	Window int     // words of best passage fed per candidate; 0 = fit the model window
	K      float64 // the RRF k of the rank blend; 0 = the engine's default
}

// tokenFitter is a Scorer that can say how many of its model's tokens a passage
// takes, and how many a passage may take beside query.
// *localembedder.Reranker implements it.
type tokenFitter interface {
	PassageTokens(query, passage string) (used, budget int)
}

// Scorer scores a batch of (query, doc) pairs, returning one raw relevance
// logit per doc in the same order. *localembedder.Reranker implements this;
// the interface lets tests substitute a fake without an ONNX runtime.
type Scorer interface {
	ScoreBatch(ctx context.Context, query string, docs []string) ([]float32, error)
}

// TextLookup fetches the original text stored under a candidate's ID, which
// may be a chunk-suffixed ID (e.g. (*index.Engine).GetText).
type TextLookup func(id string) (string, bool)

// Reranker wraps a loaded cross-encoder for repeated use across searches.
type Reranker struct {
	scorer Scorer
}

// New loads a registered cross-encoder from modelsDir/<id>/model.onnx ("" for
// the default). Requires a CGO build; the model must already be installed
// (see localembedder.NewReranker / `zenith models pull`).
func New(id, modelsDir string) (*Reranker, error) {
	r, err := localembedder.NewReranker(id, modelsDir)
	if err != nil {
		return nil, err
	}
	return &Reranker{scorer: r}, nil
}

// Close releases the underlying ONNX session.
func (rr *Reranker) Close() {
	if c, ok := rr.scorer.(interface{ Close() }); ok {
		c.Close()
	}
}

// NewWithScorer wraps a Scorer that is already loaded.
func NewWithScorer(s Scorer) *Reranker { return &Reranker{scorer: s} }

// Rerank reorders raw's leading candidates against query using rr's
// cross-encoder. See RerankWith for the merge semantics.
func (rr *Reranker) Rerank(ctx context.Context, query string, raw []index.SearchResponse, textOf TextLookup) []index.SearchResponse {
	return Rerank(ctx, rr.scorer, query, raw, textOf)
}

// RerankWith is Rerank with options.
func (rr *Reranker) RerankWith(ctx context.Context, query string, raw []index.SearchResponse, textOf TextLookup, o Options) []index.SearchResponse {
	return RerankWith(ctx, rr.scorer, query, raw, textOf, o)
}

// Rerank is RerankWith with the default options.
func Rerank(ctx context.Context, s Scorer, query string, raw []index.SearchResponse, textOf TextLookup) []index.SearchResponse {
	return RerankWith(ctx, s, query, raw, textOf, Options{})
}

// RerankWith rescores the first o.Depth candidates of raw, which must be in
// fused order, and reorders them by a blend of the two ranks:
//
//	1/(k+r_fused) + Blend/(k+r_rerank)
//
// The cross-encoder reads the stretch of each candidate's text that best matches
// query, not its opening. The candidates after o.Depth keep their order, below
// all of the rescored ones; their Score is (1+Blend)/(k+r_fused), so that
// sorting by Score reproduces the returned order. A document absent from raw is
// never added: this reorders, it never changes recall. raw is not modified.
//
// On any failure (a nil scorer, an empty raw, a text lookup miss, or a scoring
// error) raw is returned unchanged. Reranking degrades to a no-op, never a
// search failure.
func RerankWith(ctx context.Context, s Scorer, query string, raw []index.SearchResponse, textOf TextLookup, o Options) []index.SearchResponse {
	if s == nil || len(raw) == 0 {
		return raw
	}
	if o.Depth <= 0 {
		o.Depth = DefaultDepth
	}
	if o.Blend <= 0 {
		o.Blend = DefaultBlend
	}
	if o.K <= 0 {
		o.K = config.DefaultConfig().RRFConstant
	}
	n := min(o.Depth, len(raw))

	docs := make([]string, n)
	for i, r := range raw[:n] {
		text, ok := textOf(r.ID)
		if !ok {
			return raw
		}
		docs[i] = passageFor(s, query, text, o.Window)
	}

	logits, err := s.ScoreBatch(ctx, query, docs)
	if err != nil || len(logits) != n {
		return raw
	}

	// order[r] is the fused position of the candidate the reranker ranks r-th.
	order := make([]int, n)
	for i := range order {
		order[i] = i
	}
	sort.SliceStable(order, func(i, j int) bool { return logits[order[i]] > logits[order[j]] })

	out := make([]index.SearchResponse, len(raw))
	copy(out, raw)
	for rank, i := range order {
		out[i].Score = 1/(o.K+float64(i+1)) + o.Blend/(o.K+float64(rank+1))
	}
	// Stable, so equal blends stay in fused order.
	head := out[:n]
	sort.SliceStable(head, func(i, j int) bool { return head[i].Score > head[j].Score })
	for i := n; i < len(out); i++ {
		out[i].Score = (1 + o.Blend) / (o.K + float64(i+1))
	}
	return out
}

// passageFor is the part of text the cross-encoder is given: window words, or
// with window 0 as many as fit the model beside the query.
func passageFor(s Scorer, query, text string, window int) string {
	if window > 0 {
		return retrieval.BestPassage(text, query, window)
	}
	f, ok := s.(tokenFitter)
	if !ok {
		return retrieval.BestPassage(text, query, plainWindow)
	}
	// A word is at least one token, so no more words than the budget can fit.
	_, words := f.PassageTokens(query, "")
	words = max(words, 1)
	for {
		p := retrieval.BestPassage(text, query, words)
		used, budget := f.PassageTokens(query, p)
		if used <= budget || words == 1 {
			return p
		}
		n := min(words, len(strings.Fields(p)))
		words = max(1, min(n-1, n*budget/used))
	}
}
