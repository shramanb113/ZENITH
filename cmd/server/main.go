package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"github.com/shramanb113/ZENITH/gen/go/zenithproto"
	"github.com/shramanb113/ZENITH/internal/ai/embedding"
	"github.com/shramanb113/ZENITH/internal/ai/localembedder"
	"github.com/shramanb113/ZENITH/internal/serve/activitylog"
	"github.com/shramanb113/ZENITH/internal/serve/boot"
	"github.com/shramanb113/ZENITH/internal/serve/metrics"
	"github.com/shramanb113/ZENITH/internal/serve/server"
	"github.com/shramanb113/ZENITH/internal/store/storage"
	"github.com/shramanb113/ZENITH/pkg/zenith"
	"google.golang.org/grpc"
)

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	slog.SetDefault(logger)

	bind := os.Getenv("ZENITH_BIND")
	if bind == "" {
		bind = "127.0.0.1"
	}
	key := os.Getenv("ZENITH_KEY")
	allowUnauthed := os.Getenv("ZENITH_ALLOW_UNAUTHENTICATED") == "1"
	addr := net.JoinHostPort(bind, "8080")
	if err := server.CheckExposure(addr, key, allowUnauthed); err != nil {
		slog.Error(err.Error())
		os.Exit(1)
	}
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		slog.Error("Failed to listen on tcp socket", "error", err)
		os.Exit(1)
	}

	p := boot.DefaultPaths()
	alog := activitylog.Open()
	defer alog.Close()

	// Pebble's one job here is the embedding cache: losing it costs a re-embed,
	// never data, which is exactly what a cache may be allowed to do.
	var cache *storage.EmbeddingCache
	if c, err := storage.OpenEmbeddingCache(p.EmbedCache); err != nil {
		slog.Warn("Embedding cache unavailable; continuing without it", "error", err)
	} else {
		cache = c
		defer cache.Close()
	}

	opts := []zenith.Option{zenith.WithQueryCacheObserver(metrics.NewQueryCacheObserver()), zenith.WithCheckpointInterval(boot.LiveCheckpoint)}
	emb, ok, err := buildEmbedder(cache)
	if err == nil && ok && embedding.IsRemote(emb) {
		// A wrong key, model or address stops the server here, not at the
		// first request.
		_, err = emb.Embed(context.Background(), "zenith")
	}
	if err != nil {
		slog.Error("Failed to set up the embedding model", "error", err)
		os.Exit(1)
	}
	if ok {
		opts = append(opts, zenith.WithEmbedder(emb))
	}
	if os.Getenv("ZENITH_REQUIRE_SEMANTIC") == "1" {
		opts = append(opts, zenith.WithRequireSemantic())
	}

	ctx := context.Background()
	db, _, err := boot.OpenDB(ctx, p, opts...)
	if err != nil {
		slog.Error("Failed to start", "error", err)
		os.Exit(1)
	}
	if !db.Semantic() {
		slog.Warn("Semantic search is OFF: no embedding model is available, results are keyword-only. Set ZENITH_REQUIRE_SEMANTIC=1 to refuse to start in this state.")
	}
	alog.Log("LOADED", p.DB)

	pdfIndexer, err := server.NewFileIndexer(db, p.PDFRoot)
	if err != nil {
		slog.Error("Failed to set up PDF indexing root", "error", err)
		os.Exit(1)
	}

	grpcServer := grpc.NewServer(
		grpc.ChainUnaryInterceptor(server.RecoverUnary(), server.KeyAuthUnary(key)),
		grpc.ChainStreamInterceptor(server.RecoverStream(), server.KeyAuthStream(key)),
	)
	zenithproto.RegisterSearchServiceServer(grpcServer, &server.ZenithServer{DB: db, PDFIndexer: pdfIndexer, Logger: alog})

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	go func() {
		slog.Info("ZENITH engine is live", "address", lis.Addr().String(), "semantic", db.Semantic())
		if err := grpcServer.Serve(lis); err != nil {
			slog.Error("gRPC serve failed", "error", err)
		}
	}()

	<-stop
	slog.Info("Graceful shutdown initiated")
	grpcServer.GracefulStop()
	// Close checkpoints the index and releases its files.
	if err := db.Close(); err != nil {
		slog.Error("Failed to close the index", "error", err)
	} else {
		alog.Log("SAVED", p.DB)
		slog.Info("Index saved. Goodbye.")
	}
}

// buildEmbedder returns the model named by ZENITH_EMBEDDER (local by default,
// ollama or api) wrapped in the caching tiers. ok=false means the local model
// cannot be built and the library decides what to do. A remote model that was
// asked for is never replaced by another.
func buildEmbedder(cache *storage.EmbeddingCache) (embedding.Embedder, bool, error) {
	var base embedding.Embedder
	switch kind := os.Getenv("ZENITH_EMBEDDER"); kind {
	case "", "local":
		for _, name := range []string{"ZENITH_EMBED_URL", "ZENITH_EMBED_MODEL", "ZENITH_EMBED_QUERY_PREFIX", "ZENITH_EMBED_DOC_PREFIX", "ZENITH_EMBED_ALLOW_INSECURE_HTTP"} {
			// A set but empty prefix means "no prefix", so it counts.
			if v, set := os.LookupEnv(name); v != "" || (set && strings.HasSuffix(name, "_PREFIX")) {
				return nil, false, fmt.Errorf("%s has no effect without a remote embedder: add ZENITH_EMBEDDER=api (or ZENITH_EMBEDDER=ollama)", name)
			}
		}
		local, err := localembedder.New()
		if err != nil {
			slog.Warn("Local embedder unavailable", "error", err)
			return nil, false, nil
		}
		base = local
	case embedding.ProviderOllama, embedding.ProviderAPI:
		cfg := embedding.RemoteConfig{URL: os.Getenv("ZENITH_EMBED_URL"), Model: os.Getenv("ZENITH_EMBED_MODEL")}
		if kind == embedding.ProviderAPI {
			cfg.APIKey = os.Getenv("ZENITH_EMBED_API_KEY")
		}
		if s := os.Getenv("ZENITH_EMBED_ALLOW_INSECURE_HTTP"); s != "" {
			allow, err := strconv.ParseBool(s)
			if err != nil {
				return nil, false, fmt.Errorf("ZENITH_EMBED_ALLOW_INSECURE_HTTP must be 1 or 0, not %q", s)
			}
			cfg.AllowInsecureHTTP = allow
		}
		if p, set := os.LookupEnv("ZENITH_EMBED_QUERY_PREFIX"); set {
			cfg.QueryPrefix = &p
		}
		if p, set := os.LookupEnv("ZENITH_EMBED_DOC_PREFIX"); set {
			cfg.DocumentPrefix = &p
		}
		r, err := embedding.NewRemote(kind, cfg)
		if err != nil {
			return nil, false, err
		}
		base = r
	default:
		return nil, false, fmt.Errorf("unknown ZENITH_EMBEDDER %q (want local, ollama or api)", kind)
	}
	cached, err := embedding.NewCachingEmbedder(base, 10_000)
	if err != nil {
		return nil, false, err
	}
	if cache != nil {
		cached.SetPersistentCache(cache)
	}
	slog.Info("Embedder ready", "model", cached.Name())
	return cached, true, nil
}
