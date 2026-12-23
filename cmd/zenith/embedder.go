package main

// embedder.go — the --embedder ollama|api choices.

import (
	"context"
	"fmt"
	"os"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
)

// apiKeyEnv is the only place the API key is read from: a flag would leave it
// in shell history and the process list.
const apiKeyEnv = "ZENITH_EMBED_API_KEY"

// optionalString is a flag that remembers whether it was given, so that an
// empty value can mean "no prefix".
type optionalString struct{ v *string }

func (o *optionalString) Set(s string) error { o.v = &s; return nil }
func (o *optionalString) Type() string       { return "string" }
func (o *optionalString) String() string {
	if o.v == nil {
		return ""
	}
	return *o.v
}

func isRemoteKind(kind string) bool {
	return kind == embedding.ProviderOllama || kind == embedding.ProviderAPI
}

// checkRemoteFlags refuses a remote model's flags when kind is a local
// embedder, which would ignore them.
func checkRemoteFlags(kind string) error {
	switch kind {
	case "", "auto", "local", "deterministic":
	default:
		return nil
	}
	for _, f := range []struct {
		name  string
		given bool
	}{
		{"--embed-url", cliFlags.embedURL != ""},
		{"--embed-model", cliFlags.embedModel != ""},
		{"--embed-query-prefix", cliFlags.embedQueryPrefix.v != nil},
		{"--embed-doc-prefix", cliFlags.embedDocPrefix.v != nil},
		{"--embed-allow-insecure-http", cliFlags.embedInsecureHTTP},
	} {
		if f.given {
			return fmt.Errorf("%s has no effect without a remote embedder: add --embedder api (or --embedder ollama, which takes --ollama-url and --ollama-model)", f.name)
		}
	}
	return nil
}

// remoteEmbedder builds the model named by the flags. Nothing is sent.
func remoteEmbedder(kind, model string) (*embedding.Remote, error) {
	if model != "" {
		return nil, fmt.Errorf("--model names a local model; with --embedder %s use --ollama-model or --embed-model", kind)
	}
	cfg := embedding.RemoteConfig{
		QueryPrefix:       cliFlags.embedQueryPrefix.v,
		DocumentPrefix:    cliFlags.embedDocPrefix.v,
		AllowInsecureHTTP: cliFlags.embedInsecureHTTP,
	}
	if kind == embedding.ProviderOllama {
		if cliFlags.embedURL != "" || cliFlags.embedModel != "" {
			return nil, fmt.Errorf("--embed-url and --embed-model belong to --embedder api; use --ollama-url and --ollama-model")
		}
		cfg.URL, cfg.Model = cliFlags.ollamaURL, cliFlags.ollamaModel
		return embedding.NewOllama(cfg)
	}
	if cliFlags.embedModel == "" {
		return nil, fmt.Errorf("--embedder api needs --embed-model")
	}
	cfg.URL, cfg.Model, cfg.APIKey = cliFlags.embedURL, cliFlags.embedModel, os.Getenv(apiKeyEnv)
	return embedding.NewOpenAI(cfg)
}

// preflightEmbedder asks a remote model for one vector, so that a wrong key,
// name or address stops a command before it starts work. It does nothing for
// local models.
func preflightEmbedder(ctx context.Context) error {
	if !isRemoteKind(cliFlags.embedder) {
		return nil
	}
	r, err := remoteEmbedder(cliFlags.embedder, cliFlags.model)
	if err != nil {
		return err
	}
	_, err = r.Embed(ctx, "zenith")
	return err
}
