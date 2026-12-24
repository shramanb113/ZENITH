package main

// embedder.go — the --embedder ollama|api choices.

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"strings"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/core/index"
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

// followOllamaIndex makes a command given no --embedder use the Ollama model
// the index records, as modelFromIndex does for local models. An API index is
// not followed: that would send text to a provider nobody named on this run.
func followOllamaIndex(path string) {
	if k := cliFlags.embedder; (k != "" && k != "auto") || cliFlags.model != "" {
		return
	}
	info, err := index.Inspect(path)
	if err != nil {
		return
	}
	model, ok := strings.CutPrefix(info.Embedder, embedding.ProviderOllama+":")
	if !ok {
		return
	}
	model, _, _ = strings.Cut(model, "+doc:")
	cliFlags.embedder = embedding.ProviderOllama
	if m := cliFlags.ollamaModel; m == "" || m == "nomic-embed-text" { // the flag's default
		cliFlags.ollamaModel = model
	}
}

// isRemoteIdentity reports whether an index records a remote model.
func isRemoteIdentity(id string) bool {
	provider, _, ok := strings.Cut(id, ":")
	return ok && isRemoteKind(provider)
}

// remoteMismatchHint says what to do about an index built with the remote model
// recorded as id ("ollama:<model>" or "api:<host>/<model>", then "+doc:<hash>"
// when documents had a prefix). Naming the model again is only offered when the
// current flags would reproduce that document prefix; otherwise the way forward
// is to re-index.
func remoteMismatchHint(id string) string {
	provider, rest, _ := strings.Cut(id, ":")
	rest, prefix, _ := strings.Cut(rest, "+doc:")

	model, flags, needs, note := rest, "", "", ""
	if provider == embedding.ProviderAPI {
		var host, urlFlag string
		host, model, _ = strings.Cut(rest, "/")
		// The index opens only against the host it records, so the URL passed
		// now is repeated only if it names that host. The record has no scheme
		// or path to rebuild one from.
		passed := printableURL(cliFlags.embedURL)
		if u, err := url.Parse(passed); err == nil && passed != "" && u.Host == host {
			urlFlag = " --embed-url " + passed
		} else if host != "api.openai.com" {
			urlFlag = " --embed-url <scheme>://" + host
			note = "\n  <scheme> is https, or http (which needs --embed-allow-insecure-http unless the\n" +
				"  host is loopback); add the path your API needs, if any."
		}
		flags = "--embedder api" + urlFlag + " --embed-model " + model
		if cliFlags.embedInsecureHTTP {
			flags += " --embed-allow-insecure-http"
		}
		needs = ", with " + apiKeyEnv + " set"
	} else {
		flags = "--embedder ollama --ollama-model " + model
		server := printableURL(cliFlags.ollamaURL)
		if cliFlags.embedder == embedding.ProviderOllama && server != "" && server != "http://localhost:11434" {
			flags += " --ollama-url " + server
		}
	}
	if p := cliFlags.embedDocPrefix.v; p != nil {
		flags += fmt.Sprintf(" --embed-doc-prefix %q", *p)
	}

	var now string
	if r, err := embedding.NewRemote(provider, embedding.RemoteConfig{Model: model, DocumentPrefix: cliFlags.embedDocPrefix.v}); err == nil {
		_, now, _ = strings.Cut(r.Name(), "+doc:")
	}
	if now == prefix {
		return fmt.Sprintf("\n  This index was built with %s. Either open it with %s%s,\n"+
			"  or re-index into a new --db to switch models.%s", id, flags, needs, note)
	}

	db := cliFlags.dbPath
	files := []string{db, db + ".seg-*", db + ".wal", db + ".wal.old-*", db + ".ann", effectiveFSTPath(), effectiveFileHashPath()}
	return fmt.Sprintf("\n  This index was built with %s, and put a different prefix before each document\n"+
		"  than these settings do, so you have to re-index.\n"+
		"  1. Stop anything that has the index open (zenith serve, zenith watch, zenith-mcp).\n"+
		"  2. Move these files aside, those that exist, and keep them until the new index works:\n"+
		"       %s\n"+
		"     Documents added with zenith txn add, through MCP or over HTTP/gRPC, and --attr\n"+
		"     metadata, exist only in the index and will be lost: re-indexing reads files again.\n"+
		"  3. Run%s:\n"+
		"       zenith index --db \"%s\" %s <directory>%s",
		id, strings.Join(files, "\n       "), needs, db, flags, note)
}

// printableURL is raw without the parts that can carry a secret, or "" if it is
// not a URL with a host.
func printableURL(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	u.User, u.RawQuery, u.ForceQuery, u.Fragment, u.RawFragment = nil, "", false, "", ""
	return u.String()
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
