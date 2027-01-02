// Command zenith-mcp is an MCP (Model Context Protocol) server that exposes
// ZENITH's persistent collections as retrieval/memory tools to any MCP
// client — Claude Code, Claude Desktop, Cursor, or anything else that
// speaks MCP over stdio.
//
// It embeds internal/serve/collections.Manager directly: there is no separate
// `zenith serve` process to run first and no network hop. Point an MCP
// client at this binary and it gets list_collections, search_collection,
// retrieve, read_document, upsert_document, delete_document, get_document and,
// with --allow-dir, index_folder —
// backed by durable, on-disk collections under --collections-dir (default
// ~/.zenith/mcp-collections). This is the "zero infra" version of the
// collections API from CLAUDE.md's internal/serve/sidecar section: the same
// Manager internal/serve/sidecar's HTTP routes wrap, used in-process instead.
//
// Usage (manual):
//
//	go run ./cmd/zenith-mcp --collections-dir /path/to/data
//
// Typical MCP client config (e.g. Claude Desktop's claude_desktop_config.json):
//
//	{
//	  "mcpServers": {
//	    "zenith": {
//	      "command": "zenith-mcp",
//	      "args": ["--collections-dir", "/path/to/data"]
//	    }
//	  }
//	}
//
// The server speaks newline-delimited JSON-RPC 2.0 on stdin/stdout (see
// protocol.go) and logs diagnostics to stderr only — stdout is reserved
// for protocol messages. See tools.go for the exact tool schemas and
// main_test.go for example initialize/tools/list/tools/call exchanges.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/ai/gpu"
	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/serve/collections"
	"github.com/shramanb113/ZENITH/internal/store/storage"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

const serverName = "zenith-mcp"

// serverVersion is set by release builds with -ldflags "-X main.serverVersion=<v>".
var serverVersion = "0.3.2"

func versionLine() string { return serverName + " " + serverVersion }

func main() {
	if len(os.Args) == 2 && (os.Args[1] == "--version" || os.Args[1] == "version") {
		fmt.Println(versionLine())
		return
	}
	if len(os.Args) == 2 && os.Args[1] == "gpu-setup" {
		r, err := gpu.Setup(context.Background(), func(line string) { fmt.Println(line) })
		if err != nil {
			fmt.Fprintln(os.Stderr, "zenith-mcp: "+err.Error())
			os.Exit(1)
		}
		fmt.Printf("GPU indexing is on: %s (files in %s)\n", r.Adapter, r.Dir)
		return
	}
	if len(os.Args) > 1 && os.Args[1] == "install" {
		os.Exit(runInstall(os.Args[2:]))
	}
	var (
		collectionsDir string
		embedderKind   string
		model          string
		modelsDirFlag  string
		maxCollections int
		defaultMaxDocs int
		allowDirs      dirList
		allowRemote    bool
	)
	flag.Var(&allowDirs, "allow-dir", "Folder the index_folder tool may read (repeatable; without it the tool is not offered)")
	flag.BoolVar(&allowRemote, "allow-remote", false, "Offer the index_address tool: index git repositories and buckets, fetched with your saved logins")
	flag.StringVar(&collectionsDir, "collections-dir", defaultCollectionsDir(), "Root directory for persistent collections")
	flag.StringVar(&embedderKind, "embedder", "auto", "auto|local (ONNX, falls back to deterministic if unavailable), ollama, api (OpenAI-compatible; key in ZENITH_EMBED_API_KEY), deterministic (hash-based, non-semantic), or bm25 (lexical only, no vectors)")
	var remote embedding.RemoteConfig
	flag.StringVar(&remote.URL, "embed-url", "", "Base URL for --embedder ollama|api (default http://localhost:11434 or https://api.openai.com)")
	flag.StringVar(&remote.Model, "embed-model", "", "Model for --embedder ollama|api (required for api; ollama default nomic-embed-text)")
	flag.BoolVar(&remote.AllowInsecureHTTP, "embed-allow-insecure-http", false, "Send the API key over plain http to a host that is not loopback")
	flag.Func("embed-query-prefix", "Text put before each query (default: what the model asks for)", func(s string) error { remote.QueryPrefix = &s; return nil })
	flag.Func("embed-doc-prefix", "Text put before each document; changing it requires re-indexing", func(s string) error { remote.DocumentPrefix = &s; return nil })
	flag.StringVar(&model, "model", "", "Model id for --embedder auto|local (default: the bundled model)")
	flag.StringVar(&modelsDirFlag, "models-dir", "", "Override the directory `zenith models pull` installs non-bundled models into")
	flag.IntVar(&maxCollections, "max-collections", 1000, "Maximum number of persistent collections")
	flag.IntVar(&defaultMaxDocs, "collection-max-docs", 1_000_000, "Default per-collection document quota")
	flag.Parse()
	if flag.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "zenith-mcp: unknown command %q (commands: install, gpu-setup, version; without one it serves MCP on stdin)\n", flag.Arg(0))
		os.Exit(2)
	}

	logger := slog.New(slog.NewTextHandler(os.Stderr, nil))

	modelsDir := modelsDirFlag
	if modelsDir == "" {
		modelsDir = defaultModelsDir()
	}
	emb, embName := buildEmbedder(embedderKind, model, modelsDir, logger, remote)
	// The same on-disk vector cache as the CLI's, so that only changed text is
	// embedded again. Other processes use it too, one at a time.
	cache := storage.NewSharedEmbeddingCache(storage.DefaultEmbeddingCacheDir())
	if pc, ok := emb.(embedding.PersistentCacheSetter); ok {
		pc.SetPersistentCache(cache)
	}

	mgr, err := collections.New(collections.Config{
		Root:           collectionsDir,
		Embedder:       emb,
		MaxCollections: maxCollections,
		DefaultMaxDocs: defaultMaxDocs,
		Log:            logger,
		// Every agent that registers zenith uses the same directory.
		Shared:    true,
		IdleClose: time.Second,
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, "zenith-mcp: "+err.Error())
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go mgr.Run(ctx, 250*time.Millisecond)

	logger.Info("zenith-mcp ready", "collections_dir", collectionsDir, "embedder", embName)

	tools, handlers := buildToolsWith(mgr, toolOptions{AllowDirs: allowDirs, AllowRemote: allowRemote})
	srv := &server{name: serverName, version: serverVersion, tools: tools, handlers: handlers}

	runErr := srv.run(ctx, os.Stdin, os.Stdout)
	if cerr := mgr.CloseAll(); cerr != nil {
		logger.Error("closing collections", "error", cerr)
	}
	if cerr := cache.Close(); cerr != nil {
		logger.Error("closing the embedding cache", "error", cerr)
	}
	if runErr != nil {
		fmt.Fprintln(os.Stderr, "zenith-mcp: "+runErr.Error())
		os.Exit(1)
	}
}

// buildEmbedder mirrors the fallback story documented in CLAUDE.md's
// Embedding section: a missing/failed ONNX runtime is never fatal, it
// just degrades --embedder auto|local to lexical-only semantics via the
// deterministic embedder (with a stderr warning), so search still works.
// A remote model that was asked for is never replaced by another.
func buildEmbedder(kind, model, modelsDir string, logger *slog.Logger, remote embedding.RemoteConfig) (zenith.Embedder, string) {
	if err := checkRemoteFlags(kind, remote); err != nil {
		fmt.Fprintln(os.Stderr, "zenith-mcp: "+err.Error())
		os.Exit(1)
	}
	switch kind {
	case embedding.ProviderOllama, embedding.ProviderAPI:
		if model != "" {
			fmt.Fprintln(os.Stderr, "zenith-mcp: --model names a local model; use --embed-model")
			os.Exit(1)
		}
		if kind == embedding.ProviderAPI {
			remote.APIKey = os.Getenv("ZENITH_EMBED_API_KEY")
		}
		r, err := embedding.NewRemote(kind, remote)
		if err == nil {
			var cached *embedding.CachingEmbedder
			if cached, err = embedding.NewCachingEmbedder(r, 10_000); err == nil {
				return cached, r.Name()
			}
		}
		fmt.Fprintln(os.Stderr, "zenith-mcp: "+err.Error())
		os.Exit(1)
		return nil, ""
	case "deterministic":
		return embedding.NewDeterministicEmbedder(384), "deterministic"
	case "bm25":
		return nil, "none" // nil Embedder = BM25-only, per collections.Config's doc comment
	case "", "auto", "local":
		le, err := localembedder.NewByID(model, modelsDir)
		if err != nil {
			if model != "" || kind == "local" {
				// An explicitly requested model must fail loudly, not
				// silently swap to a different one.
				fmt.Fprintf(os.Stderr, "zenith-mcp: model %q unavailable: %v\n", model, err)
				os.Exit(1)
			}
			logger.Warn("ONNX embedder unavailable; falling back to deterministic lexical-only embedding", "error", err)
			return embedding.NewDeterministicEmbedder(384), "deterministic"
		}
		if cached, err := embedding.NewCachingEmbedder(le, 10_000); err == nil {
			return cached, le.Spec().ID
		}
		return le, le.Spec().ID
	default:
		fmt.Fprintf(os.Stderr, "zenith-mcp: unknown --embedder %q (want auto|local|ollama|api|deterministic|bm25)\n", kind)
		os.Exit(1)
		return nil, ""
	}
}

// checkRemoteFlags refuses a remote model's flags when kind is a local
// embedder, which would ignore them.
func checkRemoteFlags(kind string, remote embedding.RemoteConfig) error {
	switch kind {
	case "", "auto", "local", "deterministic", "bm25":
	default:
		return nil
	}
	for _, f := range []struct {
		name  string
		given bool
	}{
		{"--embed-url", remote.URL != ""},
		{"--embed-model", remote.Model != ""},
		{"--embed-query-prefix", remote.QueryPrefix != nil},
		{"--embed-doc-prefix", remote.DocumentPrefix != nil},
		{"--embed-allow-insecure-http", remote.AllowInsecureHTTP},
	} {
		if f.given {
			return fmt.Errorf("%s has no effect without a remote embedder: add --embedder api or --embedder ollama", f.name)
		}
	}
	return nil
}

func defaultCollectionsDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".zenith", "mcp-collections")
	}
	return "./zenith-mcp-collections"
}

func defaultModelsDir() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".zenith", "models")
	}
	return "./zenith-models"
}
