package zenith

// remote.go — models served by Ollama or by an OpenAI-compatible API, chosen
// by the caller instead of the bundled one.

import (
	"fmt"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

type remoteModel struct {
	provider string
	cfg      embedding.RemoteConfig
}

// RemoteOption adjusts WithOllama and WithAPIEmbedder.
type RemoteOption func(*embedding.RemoteConfig)

// EmbedPrefixes replaces the text put before each query and each document.
// Without it, models known to need prefixes (nomic-embed-text, E5,
// mxbai-embed-large) get the ones their model cards ask for. Pass "" for
// none. Changing the document prefix requires re-indexing.
func EmbedPrefixes(query, document string) RemoteOption {
	return func(c *embedding.RemoteConfig) {
		c.QueryPrefix, c.DocumentPrefix = &query, &document
	}
}

// AllowInsecureHTTP lets the API key be sent over plain http to a host that is
// not loopback. Without it such an address is refused, because anyone on the
// path can read the key.
func AllowInsecureHTTP() RemoteOption {
	return func(c *embedding.RemoteConfig) { c.AllowInsecureHTTP = true }
}

// WithOllama embeds with a model served by Ollama. "" means
// http://localhost:11434 and nomic-embed-text.
//
// As with any remote model: a failed request fails the call (ErrEmbedding)
// with nothing stored; there is no fall back to another model or to
// keywords. The index records the provider and model, and refuses to open
// with another (ErrEmbedderMismatch).
func WithOllama(baseURL, model string, opts ...RemoteOption) Option {
	return withRemote(embedding.ProviderOllama, embedding.RemoteConfig{URL: baseURL, Model: model}, opts)
}

// WithAPIEmbedder embeds with an OpenAI-compatible /v1/embeddings API.
// baseURL "" means https://api.openai.com; model is required; apiKey is sent
// as a bearer token ("" sends none) and is never stored. The text of every
// document and query is sent to the provider. See WithOllama for failures and
// index identity, which here includes the API's host.
func WithAPIEmbedder(baseURL, model, apiKey string, opts ...RemoteOption) Option {
	return withRemote(embedding.ProviderAPI, embedding.RemoteConfig{URL: baseURL, Model: model, APIKey: apiKey}, opts)
}

func withRemote(provider string, cfg embedding.RemoteConfig, opts []RemoteOption) Option {
	return func(o *options) error {
		for _, fn := range opts {
			fn(&cfg)
		}
		o.remote = &remoteModel{provider: provider, cfg: cfg}
		return nil
	}
}

func buildRemoteEmbedder(o *options) (embedding.Embedder, error) {
	if o.embedder != nil || o.model != "" || o.bm25Only {
		return nil, fmt.Errorf("%w: a remote model cannot be combined with WithEmbedder, WithModel or WithBM25Only", ErrInvalidOption)
	}
	r, err := embedding.NewRemote(o.remote.provider, o.remote.cfg)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidOption, err)
	}
	if o.cacheSize > 0 {
		if cached, err := embedding.NewCachingEmbedder(r, o.cacheSize); err == nil {
			return cached, nil
		}
	}
	return r, nil
}
