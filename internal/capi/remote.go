package capi

import (
	"os"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// apiKeyEnv is the only place the API key comes from. It is not an argument of
// any call, so it cannot end up in a caller's config or in a logged request.
const apiKeyEnv = "ZENITH_EMBED_API_KEY"

// Getenv reads the host program's environment. cmd/libzenith replaces it where
// os.Getenv would not see variables the host set after loading the library.
var Getenv = os.Getenv

// remoteOpts are the fields both providers take. A prefix that is not given is
// the one the model asks for; "" means none.
type remoteOpts struct {
	URL            string  `json:"url"`
	Model          string  `json:"model"`
	QueryPrefix    *string `json:"query_prefix"`
	DocumentPrefix *string `json:"document_prefix"`
}

func (r remoteOpts) prefixes(c *embedding.RemoteConfig) {
	if r.QueryPrefix != nil {
		c.QueryPrefix = r.QueryPrefix
	}
	if r.DocumentPrefix != nil {
		c.DocumentPrefix = r.DocumentPrefix
	}
}

type apiOpts struct {
	remoteOpts
	AllowInsecureHTTP bool `json:"allow_insecure_http"`
}

// remoteOptions turns the "ollama" and "api_embedder" open options into library
// options. Both at once is an error.
func remoteOptions(ollama *remoteOpts, api *apiOpts) ([]zenith.Option, error) {
	switch {
	case ollama != nil && api != nil:
		return nil, badArg("give either ollama or api_embedder, not both")
	case ollama != nil:
		return []zenith.Option{zenith.WithOllama(ollama.URL, ollama.Model, ollama.prefixes)}, nil
	case api != nil:
		opts := []zenith.RemoteOption{api.prefixes}
		if api.AllowInsecureHTTP {
			opts = append(opts, zenith.AllowInsecureHTTP())
		}
		return []zenith.Option{zenith.WithAPIEmbedder(api.URL, api.Model, Getenv(apiKeyEnv), opts...)}, nil
	}
	return nil, nil
}
