package main

// engine.go — shared engine construction used by index, search, watch, serve.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/core/index"
	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
	"github.com/shramanb113/ZENITH/internal/serve/boot"
	"github.com/shramanb113/ZENITH/internal/serve/metrics"
	"github.com/shramanb113/ZENITH/internal/store/legacyimport"
	"github.com/shramanb113/ZENITH/internal/store/storage"
	"github.com/shramanb113/ZENITH/pkg/zenith"
)

// cliFlags holds the flag values shared across all commands.
var cliFlags struct {
	dbPath      string
	fstPath     string
	storageDir  string // legacy journal from an older version, imported once
	embedder    string // "auto" | "local" | "ollama" | "api" | "deterministic"
	model       string // registered local model id; "" = the bundled one
	ollamaURL   string
	ollamaModel string

	embedURL          string // --embedder api
	embedModel        string // --embedder api
	embedQueryPrefix  optionalString
	embedDocPrefix    optionalString
	embedInsecureHTTP bool

	queryCacheSize              int
	queryCacheTTL               time.Duration
	queryCacheRedisAddr         string
	queryCacheSemanticThreshold float64
	annThresholdBandPct         float64
}

// buildDB opens the index through the library, so every command shares the
// library's write-ahead log, crash recovery and atomic transactions. A
// journal left by an older version (--storage-dir) is imported once, on the
// first open, and set aside.
//
// Pebble's remaining job is the embedding cache, opened beside the index. The
// returned teardown closes the index (which checkpoints it), the cache and the
// activity log; callers defer it exactly once.
func buildDB(opts ...zenith.Option) (*zenith.DB, *activitylog.Logger, func(), error) {
	return build(boot.OpenDB, opts...)
}

// buildReadDB is buildDB for a command that only reads: the index is open
// read-only, so it works while `zenith watch` or `serve` holds it.
func buildReadDB(opts ...zenith.Option) (*zenith.DB, *activitylog.Logger, func(), error) {
	return build(boot.OpenReadOnly, opts...)
}

type opener func(context.Context, boot.Paths, ...zenith.Option) (*zenith.DB, legacyimport.Result, error)

func build(open opener, opts ...zenith.Option) (*zenith.DB, *activitylog.Logger, func(), error) {
	// The index decides which embedding model to use: an existing index records
	// the model that built its vectors, and opening it with any other would mix
	// vector spaces. So unless --model says otherwise, follow the index.
	followOllamaIndex(cliFlags.dbPath)
	if cliFlags.model == "" && !isRemoteKind(cliFlags.embedder) {
		cliFlags.model = modelFromIndex(cliFlags.dbPath)
	}

	alog := activitylog.Open()
	emb, _, err := resolveEmbedder(alog)
	if err != nil {
		alog.Close()
		return nil, nil, nil, err
	}

	cache, cerr := storage.OpenEmbeddingCache(embedCacheDir())
	if cerr != nil {
		// Pebble allows one opener per directory, so a command run while
		// `zenith serve` or `watch` is up simply goes without the cache.
		slog.Debug("embedding cache unavailable; continuing without it", "error", cerr)
	} else if pc, ok := emb.(embedding.PersistentCacheSetter); ok {
		pc.SetPersistentCache(cache)
	}

	all := []zenith.Option{
		zenith.WithEmbedder(emb),
		zenith.WithQueryCacheObserver(metrics.NewQueryCacheObserver()),
		zenith.WithANNThresholdBand(cliFlags.annThresholdBandPct),
	}
	if cliFlags.queryCacheSize >= 0 {
		all = append(all, zenith.WithQueryCacheSize(cliFlags.queryCacheSize))
	}
	if cliFlags.queryCacheTTL > 0 {
		all = append(all, zenith.WithQueryCacheTTL(cliFlags.queryCacheTTL))
	}
	if cliFlags.queryCacheRedisAddr != "" {
		all = append(all, zenith.WithQueryCacheRedisAddr(cliFlags.queryCacheRedisAddr))
	}
	if cliFlags.queryCacheSemanticThreshold > 0 {
		all = append(all, zenith.WithQueryCacheSemanticThreshold(cliFlags.queryCacheSemanticThreshold))
	}
	all = append(all, opts...)

	closeAux := func() {
		if cache != nil {
			_ = cache.Close()
		}
		alog.Close()
	}
	db, res, err := open(context.Background(), boot.Paths{DB: cliFlags.dbPath, LegacyJournal: effectiveStorageDir()}, all...)
	if err != nil {
		closeAux()
		return nil, nil, nil, openError(cliFlags.dbPath, err)
	}
	if res.Imported > 0 {
		alog.Log("IMPORTED", fmt.Sprintf("%d documents from the legacy journal", res.Imported))
	}
	alog.Log("LOADED", cliFlags.dbPath)

	teardown := func() {
		if err := db.Close(); err != nil {
			slog.Error("Failed to close the index", "error", err)
		} else {
			alog.Log("SAVED", cliFlags.dbPath)
		}
		closeAux()
	}
	return db, alog, teardown, nil
}

// embedCacheDir is the persistent embedding cache. Its keys include the
// embedding model's identity, so one per-user directory safely serves every
// index.
func embedCacheDir() string {
	if d, err := os.UserCacheDir(); err == nil {
		return filepath.Join(d, "zenith", "embcache")
	}
	return filepath.Join(os.TempDir(), "zenith-embcache")
}

// effectiveStorageDir returns cliFlags.storageDir, or, when it was left
// unset, a directory derived from --db. Tying the default to --db (rather
// than one fixed global path regardless of --db) matters because the
// storage directory carries document content, not just a cache: two
// `zenith` invocations against different --db paths sharing one journal by
// default would let documents from one database replay into the other's
// index, and a prune from one invocation would delete journal entries a
// different --db invocation still needed. An explicit --storage-dir always
// wins, for a caller that wants to intentionally share one journal.
func effectiveStorageDir() string {
	if cliFlags.storageDir != "" {
		return cliFlags.storageDir
	}
	return cliFlags.dbPath + ".pebble"
}

// effectiveFSTPath returns cliFlags.fstPath, or, when it was left unset, a
// path derived from --db (same directory/stem as the db path, <db>.fst).
// Tying the default to --db matters because the only guard against loading
// the wrong FST (tryLoadFSTFromDiskLocked's term-count check) is a heuristic:
// two different DBs with coincidentally equal vocabulary sizes could
// otherwise silently load each other's FST under one fixed global default
// path regardless of --db. An explicit --fst always wins.
func effectiveFSTPath() string {
	if cliFlags.fstPath != "" {
		return cliFlags.fstPath
	}
	return cliFlags.dbPath + ".fst"
}

// effectiveFileHashPath returns the content-hash cache path for `zenith
// index`'s/`zenith watch run --index-first`'s skip-unchanged-files
// optimization, derived from --db (<db>.filehashes.json). Previously this
// was one fixed path under ~/.zenith regardless of --db: two different
// --db instances indexing the same directory would share one cache, so the
// second instance could see a file marked up-to-date by the first and skip
// indexing it into its own (different) index entirely.
func effectiveFileHashPath() string {
	return cliFlags.dbPath + ".filehashes.json"
}

// resolveEmbedder selects the embedder based on cliFlags.embedder.
func resolveEmbedder(alog *activitylog.Logger) (embedding.Embedder, string, error) {
	if err := checkRemoteFlags(cliFlags.embedder); err != nil {
		return nil, "", err
	}
	switch cliFlags.embedder {
	case "local":
		// Asked for by name: fail rather than search by keywords only.
		if _, err := localembedder.NewByID(cliFlags.model, modelsDir()); err != nil {
			return nil, "", fmt.Errorf("--embedder local: %w", err)
		}
		fallthrough
	case "", "auto":
		emb, name := localEmbedderOrFallback(alog)
		return emb, name, nil

	case embedding.ProviderOllama, embedding.ProviderAPI:
		raw, err := remoteEmbedder(cliFlags.embedder, cliFlags.model)
		if err != nil {
			return nil, "", err
		}
		cached, err := embedding.NewCachingEmbedder(raw, 10_000)
		if err != nil {
			return nil, "", err
		}
		return cached, cliFlags.embedder, nil

	case "deterministic":
		return embedding.NewDeterministicEmbedder(384), "deterministic", nil

	default:
		return nil, "", fmt.Errorf("unknown --embedder %q (want auto, local, ollama, api or deterministic)", cliFlags.embedder)
	}
}

// localEmbedderOrFallback loads the embedded ONNX model.
// Falls back to deterministic embeddings if CGo is unavailable or initialisation fails.
func localEmbedderOrFallback(alog *activitylog.Logger) (embedding.Embedder, string) {
	emb, err := localembedder.NewByID(cliFlags.model, modelsDir())
	if err != nil && cliFlags.model != "" {
		// An explicitly requested model must not silently degrade to another one.
		alog.Log("EMBEDDER", fmt.Sprintf("model %q unavailable: %v", cliFlags.model, err))
		fmt.Fprintln(os.Stderr, "error:", err)
		os.Exit(1)
	}
	if err != nil {
		alog.Log("EMBEDDER", fmt.Sprintf("local embedder unavailable: %v — using deterministic", err))
		fmt.Fprintf(os.Stderr, "warning: keyword search only, the embedding model did not load: %v\n         (or use your own model with --embedder ollama)\n", err)
		return embedding.NewDeterministicEmbedder(384), "deterministic"
	}
	cached, err := embedding.NewCachingEmbedder(emb, 10_000)
	if err != nil {
		return emb, "local"
	}
	return cached, "local"
}

func setupLogger() {
	slog.SetDefault(slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{
		Level: slog.LevelWarn,
	})))
}

// mismatchHint turns an embedder-mismatch error into the two ways forward.
// The model that built the index is read from its header (nothing is loaded).
func mismatchHint(err error) string {
	if !errors.Is(err, index.ErrEmbedderMismatch) && !errors.Is(err, zenith.ErrEmbedderMismatch) {
		return ""
	}
	info, ierr := index.Inspect(cliFlags.dbPath)
	if ierr == nil && (strings.HasPrefix(info.Embedder, "ollama:") || strings.HasPrefix(info.Embedder, "api:")) {
		return remoteMismatchHint(info.Embedder)
	}
	if ierr == nil && isRemoteKind(cliFlags.embedder) {
		return fmt.Sprintf("\n  This index was built with %s. To switch models, re-index your folders into a new file (--db new.db).", info.Embedder)
	}
	if ierr != nil || !strings.HasPrefix(info.Embedder, "onnx:") {
		return "\n  This index was built with a different embedding model. Re-index into a new file (--db new.db), or open it with the model that built it (--model <id>; see 'zenith models list')."
	}
	id := strings.TrimPrefix(info.Embedder, "onnx:")
	return fmt.Sprintf("\n  This index was built with the %s model. Either:\n"+
		"    - keep using it:  zenith models pull %s   (skip if it is the bundled model), then add  --model %s\n"+
		"    - switch models:  re-index your folders into a new file (--db new.db)", id, id, id)
}

// modelFromIndex returns the registry model recorded in the index at path, or ""
// when there is no index, it records no registry model, or that model is the one
// bundled in this binary (which needs no special handling).
func modelFromIndex(path string) string {
	info, err := index.Inspect(path)
	if err != nil || !strings.HasPrefix(info.Embedder, "onnx:") {
		return ""
	}
	id := strings.TrimPrefix(info.Embedder, "onnx:")
	if _, err := localembedder.Lookup(id); err != nil || strings.EqualFold(id, localembedder.BundledID()) {
		return ""
	}
	return id
}

// openError words a failure to open the index at path for the person at the
// terminal.
func openError(path string, err error) error {
	if errors.Is(err, zenith.ErrLocked) {
		return lockedError(path)
	}
	return fmt.Errorf("cannot open index %s: %w%s", path, err, mismatchHint(err))
}

// lockedError is zenith.ErrLocked said once, with what to do about it.
type lockedError string

func (e lockedError) Error() string {
	return fmt.Sprintf("the index %s is in use by another zenith command or server: "+
		"wait for it to finish, or pass --db to use another index", string(e))
}

func (e lockedError) Unwrap() error { return zenith.ErrLocked }
