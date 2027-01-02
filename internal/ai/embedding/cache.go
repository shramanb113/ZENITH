package embedding

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"

	lru "github.com/hashicorp/golang-lru/v2"
	"golang.org/x/sync/singleflight"

	"github.com/shramanb113/ZENITH/internal/panics"
)

type CachingEmbedder struct {
	base  Embedder
	cache *lru.Cache[string, []float32]

	// queryCache is a second, separate LRU, not a second lookup into cache:
	// an asymmetric model (e.g. BGE's query instruction prefix) feeds
	// Embed(text) and EmbedQuery(text) different model input for the same
	// raw text, so the two must never share a cache keyed on that text.
	queryCache *lru.Cache[string, []float32]

	// scratchCache holds the vectors of EmbedScratch, apart from cache so that
	// a query's sentences never evict a document's vector.
	scratchCache *lru.Cache[string, []float32]

	// embedSF/querySF de-duplicate concurrent misses for the same text: N
	// goroutines racing on the same uncached text would otherwise each pay
	// the full embedder cost independently — the dominant cost in practice
	// being the process-wide ONNX inference mutex shared by every caller
	// (internal/ai/localembedder/model.go), not this cache. Two separate
	// singleflight.Group values rather than one keyed by a prefixed string,
	// so a cache hit (the common case) never pays a string-concatenation
	// allocation just to form a dedup key it won't use.
	embedSF, querySF singleflight.Group

	// persist is the optional second cache tier, checked on an LRU miss
	// before the base embedder, and populated on a real embed. nil (the
	// default for every existing construction site) disables it entirely —
	// zero behavior change for any caller that doesn't opt in.
	persist PersistentEmbedCache
}

// persistUsable reports whether the persistent cache tier can ever produce
// a usable hit. Dimensions() <= 0 (e.g. an Ollama model this binary doesn't
// recognize — OllamaEmbedder.Dimensions() returns 0 for an unknown model
// name) makes every lookup's `len(val) == c.Dimensions()` check impossible
// to satisfy for any real, non-empty vector, so without this guard every
// embed would still be written to the persistent store while no lookup
// could ever hit — a cache that only ever grows, for zero benefit.
func (c *CachingEmbedder) persistUsable() bool {
	return c.persist != nil && c.Dimensions() > 0
}

// SetPersistentCache wires a crash-surviving second cache tier beneath this
// embedder's in-memory LRUs. Call once after construction; nil (the default)
// disables the tier.
func (c *CachingEmbedder) SetPersistentCache(p PersistentEmbedCache) {
	c.persist = p
}

// persistentKey builds the cache key for text under domain ('D' for
// documents via Embed/EmbedBatch, 'Q' for queries via EmbedQuery). The
// embedder identity is a literal prefix (not hashed into the digest) so a
// future per-model prune can prefix-scan without decoding every value.
func (c *CachingEmbedder) persistentKey(domain byte, text string) []byte {
	sum := sha256.Sum256([]byte(text))
	name := c.Name()
	if i, ok := c.base.(interface{ CacheIdentity() string }); ok {
		name = i.CacheIdentity()
	}
	// A model whose vector for some texts depends on how it is set up says so.
	if i, ok := c.base.(interface{ CacheIdentityFor(string) string }); ok {
		name = i.CacheIdentityFor(text)
	}
	key := make([]byte, 0, len(name)+1+1+16)
	key = append(key, []byte(name)...)
	key = append(key, 0)
	key = append(key, domain)
	key = append(key, sum[:16]...)
	return key
}

func NewCachingEmbedder(base Embedder, maxSize int) (*CachingEmbedder, error) {
	c, err := lru.New[string, []float32](maxSize)
	if err != nil {
		return nil, err
	}
	qc, err := lru.New[string, []float32](maxSize)
	if err != nil {
		return nil, err
	}
	sc, err := lru.New[string, []float32](maxSize)
	if err != nil {
		return nil, err
	}
	return &CachingEmbedder{
		base:         base,
		cache:        c,
		queryCache:   qc,
		scratchCache: sc,
	}, nil
}

// cloneVec returns an independent copy of v. Both the cache's stored value
// and every value handed to a caller are copies, so neither the cache nor
// concurrent callers can corrupt each other's slice by mutating in place.
func cloneVec(v []float32) []float32 {
	if v == nil {
		return nil
	}
	out := make([]float32, len(v))
	copy(out, v)
	return out
}

func (c *CachingEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	if val, ok := c.cache.Get(text); ok {
		return cloneVec(val), nil
	}
	if c.persistUsable() {
		if val, ok := c.persist.GetEmbedding(c.persistentKey('D', text)); ok && len(val) == c.Dimensions() {
			c.cache.Add(text, cloneVec(val))
			return cloneVec(val), nil
		}
	}

	vec, err := c.flight(ctx, &c.embedSF, text, func() ([]float32, error) {
		return c.base.Embed(ctx, text)
	}, func(vec []float32) {
		c.cache.Add(text, cloneVec(vec))
		if c.persistUsable() {
			if perr := c.persist.PutEmbedding(c.persistentKey('D', text), vec); perr != nil {
				slog.Warn("embedding: persistent cache write failed", "error", perr)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	// Every caller sharing one call gets the same slice back: clone, so that one
	// changing its copy cannot change another's.
	return cloneVec(vec), nil
}

// EmbedBatch has no singleflight dedup, unlike Embed/EmbedQuery above — a
// deliberate scope decision, not an oversight. Deduping per missing text
// here would force each one through its own single-text call, destroying
// the N-texts-in-one-model-call amortization that is EmbedBatch's whole
// purpose; a correct version would need to merge missing texts *across*
// concurrent EmbedBatch calls before batching, a materially bigger feature.
// It also targets a workload (many literally-identical texts landing in
// concurrent document-ingestion batches) that TestConcurrentQPS's measured
// bottleneck — concurrent identical *queries*, via EmbedQuery above — does
// not exercise; revisit only if ingestion-side measurement shows it matters.
func (c *CachingEmbedder) EmbedBatch(ctx context.Context, texts []string) ([][]float32, error) {
	return c.embedBatch(ctx, c.cache, texts)
}

// EmbedScratch is EmbedBatch for pieces of documents, such as the sentence
// groups of a passage: they have an in-memory cache of their own and share the
// persistent one, since the base embedder makes the same vector for them.
func (c *CachingEmbedder) EmbedScratch(ctx context.Context, texts []string) ([][]float32, error) {
	return c.embedBatch(ctx, c.scratchCache, texts)
}

func (c *CachingEmbedder) embedBatch(ctx context.Context, memory *lru.Cache[string, []float32], texts []string) ([][]float32, error) {
	results := make([][]float32, len(texts))
	var missingIdx []int
	var missingTexts []string

	for i, txt := range texts {
		if val, ok := memory.Get(txt); ok {
			results[i] = cloneVec(val)
			continue
		}
		if c.persistUsable() {
			if val, ok := c.persist.GetEmbedding(c.persistentKey('D', txt)); ok && len(val) == c.Dimensions() {
				results[i] = cloneVec(val)
				memory.Add(txt, cloneVec(val))
				continue
			}
		}
		missingIdx = append(missingIdx, i)
		missingTexts = append(missingTexts, txt)
	}

	if len(missingTexts) > 0 {
		missingVecs, err := c.base.EmbedBatch(ctx, missingTexts)
		if err != nil {
			return nil, err
		}
		if len(missingVecs) != len(missingTexts) {
			return nil, fmt.Errorf("embedding: base EmbedBatch returned %d vectors for %d requested texts", len(missingVecs), len(missingTexts))
		}
		for i, vec := range missingVecs {
			if len(vec) == 0 {
				// Per-item failure inside an otherwise-successful batch: leave
				// this slot nil and don't cache it, so the next call retries
				// the real embedder instead of being stuck with a fake hit.
				continue
			}
			ogIdx := missingIdx[i]
			results[ogIdx] = vec
			memory.Add(missingTexts[i], cloneVec(vec))
			if c.persistUsable() {
				if perr := c.persist.PutEmbedding(c.persistentKey('D', missingTexts[i]), vec); perr != nil {
					slog.Warn("embedding: persistent cache write failed", "error", perr)
				}
			}
		}
	}

	return results, nil
}

// Base returns the embedder c wraps.
func (c *CachingEmbedder) Base() Embedder { return c.base }

func (c *CachingEmbedder) Dimensions() int {
	return c.base.Dimensions()
}

// Name forwards to the wrapped embedder if it implements Named, so callers
// see the underlying model's identity rather than the cache wrapper's.
func (c *CachingEmbedder) Name() string {
	if n, ok := c.base.(Named); ok {
		return n.Name()
	}
	return "unknown"
}

// EmbedQueries embeds several queries: in one call for a symmetric model or a
// QueryBatcher, else one at a time.
func (c *CachingEmbedder) EmbedQueries(ctx context.Context, texts []string) ([][]float32, error) {
	if _, asymmetric := c.base.(QueryEmbedder); !asymmetric {
		return c.EmbedBatch(ctx, texts)
	}
	b, ok := c.base.(QueryBatcher)
	if !ok {
		out := make([][]float32, len(texts))
		for i, t := range texts {
			v, err := c.EmbedQuery(ctx, t)
			if err != nil {
				return nil, err
			}
			out[i] = v
		}
		return out, nil
	}
	vecs, err := b.EmbedQueries(ctx, texts)
	if err != nil {
		return nil, err
	}
	for i, v := range vecs {
		if len(v) > 0 && i < len(texts) {
			c.queryCache.Add(texts[i], cloneVec(v))
		}
	}
	return vecs, nil
}

// EmbedQuery forwards to the wrapped embedder's query mode when it has one,
// through queryCache — a separate cache/dedup path from Embed's (see
// queryCache's doc comment). Caching queries pays off specifically under
// concurrent load: many callers searching the same popular or retried query
// at once previously each paid the full embedder cost independently (the
// scenario internal/serve/sidecar's TestConcurrentQPS measures), instead of one
// real call plus cheap cache hits. Symmetric models (no QueryEmbedder) fall
// through to the now-deduplicated Embed above, so they gain the same benefit.
func (c *CachingEmbedder) EmbedQuery(ctx context.Context, text string) ([]float32, error) {
	q, ok := c.base.(QueryEmbedder)
	if !ok {
		return c.Embed(ctx, text)
	}
	if val, ok := c.queryCache.Get(text); ok {
		return cloneVec(val), nil
	}
	if c.persistUsable() {
		if val, ok := c.persist.GetEmbedding(c.persistentKey('Q', text)); ok && len(val) == c.Dimensions() {
			c.queryCache.Add(text, cloneVec(val))
			return cloneVec(val), nil
		}
	}
	vec, err := c.flight(ctx, &c.querySF, text, func() ([]float32, error) {
		return q.EmbedQuery(ctx, text)
	}, func(vec []float32) {
		c.queryCache.Add(text, cloneVec(vec))
		if c.persistUsable() {
			if perr := c.persist.PutEmbedding(c.persistentKey('Q', text), vec); perr != nil {
				slog.Warn("embedding: persistent cache write failed", "error", perr)
			}
		}
	})
	if err != nil {
		return nil, err
	}
	// Every caller sharing one call gets the same slice back: clone, so that one
	// changing its copy cannot change another's.
	return cloneVec(vec), nil
}

// cancelledCaller marks a shared call that failed because the caller running it
// gave up, which says nothing about the callers waiting on it.
type cancelledCaller struct{ error }

func (e cancelledCaller) Unwrap() error { return e.error }

// flight runs call once for all concurrent callers of key and hands a vector it
// produced to store. A nil or empty vector is a failed embedding even without an
// error (some embedders report one item's failure that way) and is not stored.
//
// With a remote model, which can take as long as its server likes, every caller
// returns when its own ctx ends and one caller's cancellation does not fail the
// others. store then runs only in a caller that is still waiting: one that gave
// up may already have closed the persistent cache.
func (c *CachingEmbedder) flight(ctx context.Context, g *singleflight.Group, key string, call func() ([]float32, error), store func([]float32)) ([]float32, error) {
	if !IsRemote(c.base) {
		v, err, _ := g.Do(key, func() (any, error) {
			vec, err := call()
			if err == nil && len(vec) > 0 {
				store(vec)
			}
			return vec, err
		})
		if err != nil {
			return nil, err
		}
		return v.([]float32), nil
	}
	for {
		ch := g.DoChan(key, func() (res any, err error) {
			// DoChan runs this on its own goroutine and panics again there.
			defer panics.Recover("embedding: request", func(perr error) { res, err = []float32(nil), fmt.Errorf("%w: %w", ErrRemote, perr) })
			vec, err := call()
			if err != nil && ctx.Err() != nil {
				err = cancelledCaller{err}
			}
			return vec, err
		})
		select {
		case r := <-ch:
			var gone cancelledCaller
			if errors.As(r.Err, &gone) && ctx.Err() == nil {
				continue
			}
			if r.Err != nil {
				return nil, r.Err
			}
			vec := r.Val.([]float32)
			if len(vec) > 0 {
				store(vec)
			}
			return vec, nil
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
}

// IsRemote forwards to the wrapped embedder (see IsRemote).
func (c *CachingEmbedder) IsRemote() bool { return IsRemote(c.base) }

// AdoptDimensions forwards to the wrapped embedder, if it can be told.
func (c *CachingEmbedder) AdoptDimensions(n int) {
	if a, ok := c.base.(DimensionAdopter); ok {
		a.AdoptDimensions(n)
	}
}
