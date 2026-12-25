package embedding

import (
	"context"
	"slices"
)

type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	EmbedBatch(ctx context.Context, texts []string) ([][]float32, error)
	Dimensions() int
}

// Named is implemented by embedders that can identify their model. The index
// engine uses it to record which model produced a saved index's vectors, and
// to refuse to load a file back with a different, incompatible model.
// Embedders that don't implement it (e.g. a caller's custom WithEmbedder type)
// are recorded as "unknown" and are not checked for mismatch.
type Named interface {
	Name() string
}

// QueryEmbedder is implemented by embedders whose model distinguishes a
// search query from a document (e.g. BGE's query instruction prefix). The
// engine embeds queries through it when available; embedders that don't
// implement it are used symmetrically via Embed.
type QueryEmbedder interface {
	EmbedQuery(ctx context.Context, text string) ([]float32, error)
}

// QueryBatcher is a QueryEmbedder that can embed several queries at once.
type QueryBatcher interface {
	EmbedQueries(ctx context.Context, texts []string) ([][]float32, error)
}

// EmbedQueries is EmbedQuery for each of texts, in one call when e can.
func EmbedQueries(ctx context.Context, e Embedder, texts []string) ([][]float32, error) {
	if b, ok := e.(QueryBatcher); ok {
		return b.EmbedQueries(ctx, texts)
	}
	out := make([][]float32, len(texts))
	for i, t := range texts {
		v, err := EmbedQuery(ctx, e, t)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// EmbedQuery embeds text as a search query using e's query mode if it has one.
func EmbedQuery(ctx context.Context, e Embedder, text string) ([]float32, error) {
	if v, ok := queryVectors(ctx)[text]; ok {
		return slices.Clone(v), nil
	}
	if q, ok := e.(QueryEmbedder); ok {
		return q.EmbedQuery(ctx, text)
	}
	return e.Embed(ctx, text)
}

type queryVectorsKey struct{}

// WithQueryVectors returns a context under which EmbedQuery answers the queries
// in vecs from there instead of calling the model. A caller that must not reach
// a slow model while it holds a lock embeds first and hands the vectors down.
func WithQueryVectors(ctx context.Context, vecs map[string][]float32) context.Context {
	return context.WithValue(ctx, queryVectorsKey{}, vecs)
}

// HasQueryVectors reports whether WithQueryVectors supplied every query.
func HasQueryVectors(ctx context.Context, queries []string) bool {
	vecs := queryVectors(ctx)
	for _, q := range queries {
		if _, ok := vecs[q]; !ok {
			return false
		}
	}
	return true
}

func queryVectors(ctx context.Context) map[string][]float32 {
	vecs, _ := ctx.Value(queryVectorsKey{}).(map[string][]float32)
	return vecs
}

// PersistentEmbedCache is a crash-surviving second tier beneath
// CachingEmbedder's in-memory LRU. Satisfied by *storage.Engine
// (internal/store/storage) — its GetEmbedding/PutEmbedding signatures match
// exactly; no import of internal/store/storage is needed here, mirroring how
// DocumentJournal/Txn already decouple internal/core/index from internal/store/storage.
type PersistentEmbedCache interface {
	GetEmbedding(key []byte) ([]float32, bool)
	PutEmbedding(key []byte, vec []float32) error
}

// PersistentCacheSetter is implemented by embedders that can be given a
// PersistentEmbedCache after construction (CachingEmbedder). Callers that
// build an embedder generically (cmd/zenith, cmd/server) type-assert against
// this instead of depending on the concrete type.
type PersistentCacheSetter interface {
	SetPersistentCache(PersistentEmbedCache)
}

// IsRemote reports whether e is a model reached over HTTP. The user asked for
// that model by name, so its failures are returned rather than worked around.
func IsRemote(e Embedder) bool {
	r, ok := e.(interface{ IsRemote() bool })
	return ok && r.IsRemote()
}

// DimensionAdopter is implemented by embedders that learn their vector size at
// run time and can also be told it.
type DimensionAdopter interface {
	AdoptDimensions(n int)
}
