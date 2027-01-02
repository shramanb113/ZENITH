# ZENITH reference

The full reference: every command, option and endpoint. For the short version, see the [README](../README.md).

[![CI](https://github.com/shramanb113/ZENITH/actions/workflows/ci.yml/badge.svg)](https://github.com/shramanb113/ZENITH/actions/workflows/ci.yml)

> Local-first hybrid search — as a CLI tool and as a Go library.

ZENITH is a search engine built from scratch in Go. It understands meaning, not just keywords — combining lexical matching, typo-tolerant fuzzy search, and neural vector embeddings into a single hybrid pipeline, ranked with Reciprocal Rank Fusion.

You can use it two ways:

- **As a CLI tool** — install once, point at directories, search from your terminal
- **As a Go library** — `go get` it, call three methods, ship search inside your app

Writes go through one crash-safe write-ahead log, and a small persistent cache means the same text is never embedded twice across restarts; see [Storage](#storage). The embedding model (`gte-small`, int8 ONNX; swappable, see [Choosing an embedding model](#choosing-an-embedding-model)) is baked into the binary — no Python, no server, no setup step.

---

## Table of Contents

- [Why ZENITH](#why-zenith)
- [Requirements](#requirements)
- [Use as a CLI tool](#use-as-a-cli-tool)
- [Use as a Go library](#use-as-a-go-library)
- [How Embedding Works](#how-embedding-works)
- [CLI Reference](#cli-reference)
- [Architecture](#architecture)
- [Feature Status](#feature-status)
- [Storage](#storage)
- [Search Pipeline](#search-pipeline)
- [File Support](#file-support)
- [gRPC API](#grpc-api)
- [Metadata filtering](#metadata-filtering)
- [Per-query ranking controls](#per-query-ranking-controls)
- [Query result caching](#query-result-caching)
- [Observability](#observability)
- [Project Structure](#project-structure)
- [Configuration](#configuration)
- [Build Roadmap](#build-roadmap)
- [Contributing](#contributing)
- [License](#license)
- [HTTP server (`zenith serve --http`)](#http-server-zenith-serve---http)
- [Docker demo (CLI + gRPC, persistent)](#docker-demo-cli--grpc-persistent)

---

## Why ZENITH

Most search tools are server processes — you run Elasticsearch or Meilisearch separately and talk to them over HTTP. That is ops overhead, a network hop, and an external dependency your app cannot ship without.

ZENITH is a library. It compiles into your binary and runs in your process. Same relationship to search that SQLite has to databases: import it, call a few methods, done.

> **ZENITH is to search roughly what SQLite is to databases: it runs inside your program.** Keyword search needs nothing extra. The built-in model needs a C compiler and, in a `go get` build, a one-time download with `zenith-assets`.

See [design/DECISIONS.md](../design/DECISIONS.md) for the full architectural and strategic reasoning.

---

## Requirements

| Requirement | Version | Notes |
|---|---|---|
| Go | 1.25+ | Required |
| C compiler | gcc / MinGW-w64 | Only to build semantic search from source (CGo). Not needed for the prebuilt release binaries, nor for the lexical-only build. See note below. |
| Ollama | any | Recommended — primary embedder (`nomic-embed-text`); the bundled model is the fallback |

**C compiler note:** ZENITH uses CGo to run its embedding model (`gte-small` by default) in-process via ONNX Runtime. On Windows, install MinGW-w64:

```powershell
winget install -e --id MSYS2.MSYS2
# In the MSYS2 UCRT64 terminal:
pacman -S --noconfirm mingw-w64-ucrt-x86_64-gcc
# Add C:\msys64\ucrt64\bin to PATH
```

On Linux/macOS: `sudo apt install gcc` / `xcode-select --install`. If no C compiler is available, ZENITH still builds and runs — it falls back to deterministic (hash-based) embeddings automatically. Lexical and fuzzy search work at full quality; only neural semantic search requires CGo.

---

## Use as a CLI tool

### Install

Take a prebuilt binary (below), or build from a clone:

```bash
git clone https://github.com/shramanb113/ZENITH && cd ZENITH
go run scripts/download_assets.go        # the built-in model; needs a C compiler to build
go install ./cmd/zenith
# or, without a C compiler and without the model:
CGO_ENABLED=0 go install ./cmd/zenith    # keyword search, or meaning search through Ollama or an API
```

From 0.2.1, `go install github.com/shramanb113/ZENITH/cmd/zenith@latest` works too. A build from the Go module does not carry the model: fetch it once with `go run github.com/shramanb113/ZENITH/cmd/zenith-assets@latest` (it goes into `~/.zenith`).

**Prebuilt binaries.** Each version tag publishes archives with checksums (built by `.github/workflows/release.yml`) so you need no Go toolchain and no C compiler:

| Archive | What it is |
|---|---|
| `zenith_<version>_<os>_<arch>` | Full build: embedded ONNX model, semantic + lexical search (linux/amd64, darwin/arm64, darwin/amd64, windows/amd64) |
| `zenith-lexical_<version>_<os>_<arch>` | Built without CGo, ~20 MB: BM25 / n-gram / phonetic / fuzzy search only. A supported mode, not a fallback — `zenith doctor` reports which one you are running |

`zenith doctor` checks your install, and verifies the index's checksums.

`go install` puts the binary in `$(go env GOPATH)/bin`, which is often *not* on your PATH. If `zenith` is "not found", or you are running an older copy than the one you just installed, let ZENITH fix it itself:

```bash
zenith install        # copy this binary to a per-user dir and put it on PATH (safe to re-run)
zenith doctor         # diagnose PATH / data dir / auto-start / embedder problems, with the fix for each
```

`zenith install` uses `%LOCALAPPDATA%\Programs\zenith` on Windows and `~/.local/bin` on Linux/macOS (a marked, removable block is added to your shell rc). Add `--autostart` to also register the login watcher, `--dir` to pick another location, `--no-path` to leave PATH alone. Open a new terminal afterwards.

### Uninstall

```bash
zenith uninstall            # removes binary, PATH entry, auto-start; KEEPS your index in ~/.zenith
zenith uninstall --purge    # also deletes the index and settings (irreversible)
zenith uninstall --yes      # skip the confirmation prompt (scripts)
```

Your search index is never deleted unless you pass `--purge`. On Windows the running `.exe` is removed automatically a moment after the command exits. `zenith doctor --json` prints a shareable, contents-free report (versions, OS, paths, check results) for support requests; ZENITH sends nothing anywhere on its own.

```bash
# Index a directory
zenith index ~/Documents

# Search — hybrid lexical + fuzzy + semantic
zenith search "kubernetes memory debugging"

# More results
zenith search -n 20 "kubernetes memory debugging"

# Machine-readable JSON output (results with id, relevance, text, and total count; cannot be combined with --facets or --explain)
zenith search --json "kubernetes memory debugging"

# Watch a directory and auto-index changes in real time
zenith watch add ~/Documents
zenith watch install      # register OS boot auto-start
zenith watch start        # start watching now

# Start gRPC server for remote access
zenith serve
```

No `zenith setup` required. That command existed in v1 to install the Python embedding packages. It is now a no-op — everything ships in the binary.

### Indexing speed

With Ollama or an API key, folders are indexed several files at once and texts from different files share requests; a rate limit pauses all of them for as long as the provider asks.

On Windows (x64) with a graphics card, the built-in model can index on the card:

```bash
zenith gpu setup     # downloads about 280 MB once, into ~/.zenith/gpu, checked against fixed checksums
```

Searches stay on the CPU. Delete that folder, or set `ZENITH_GPU_DIR=off`, to turn it off. If the card cannot be used, ZENITH says so and indexes on the CPU. On one laptop (RTX 3050), 902 files took 212 s on the card and 316 s on the CPU.

### Upgrading an existing index (on-disk format change)

The index is now a small manifest (`zenith.db`) plus memory-mapped, immutable segment files next to it (`zenith.db.seg-000001`, …): opening is fast regardless of size, most of the index lives in the OS page cache rather than the Go heap, and saving writes only what changed. See [design/FORMAT.md](../design/FORMAT.md) for the layout and the compatibility policy.

An index written by an older release is **refused with a clear error, never overwritten or misread**, until you convert it:

```bash
zenith migrate            # in place; keeps the original as zenith.db.v5.bak
zenith doctor             # confirms the format and re-verifies every checksum
zenith compact            # optional: merge segments and reclaim space
```

Migration needs no embedding model (vectors are copied, not recomputed), swaps the new index in atomically, and re-opens and checksums it before reporting success. From Go: `zenith.Migrate(path, "")`.

### Upgrading from v1 (Python sidecar)

If you installed ZENITH before this release, you have a `~/.zenith/nerve/` directory containing a Python virtualenv (~600 MB to 2 GB). The new binary handles cleanup automatically — on first run you will see:

```
  ✓  Migrated to native Go (780 MB freed)
```

To clean up manually at any time:

```bash
zenith setup --clean
```

This kills any running nerve process, removes `~/.zenith/nerve/`, and recovers the disk space. Your index data (`zenith.db`) is untouched.

---

## Use as a Go library

### Install

```bash
go get github.com/shramanb113/ZENITH/pkg/zenith
```

For search by meaning, pass your API key (`zenith.WithAPIEmbedder`) or Ollama (`zenith.WithOllama`): neither needs a C compiler or a download. The offline alternative is the built-in model, which is not part of the Go module: build with a C compiler and run `go run github.com/shramanb113/ZENITH/cmd/zenith-assets@latest` once on each machine your program runs on. With neither, search is keyword-only and says so.

### Usage

```go
import "github.com/shramanb113/ZENITH/pkg/zenith"

// Open a persistent index (created if it does not exist)
db, err := zenith.Open("search.db")
if err != nil {
    log.Fatal(err)
}
defer db.Close()

// Index a document
err = db.Add(ctx, "post-1", "How to debug memory leaks in Go applications")

// Search — hybrid lexical + fuzzy + semantic
results, err := db.Search(ctx, "golang memory debugging")
for _, r := range results {
    fmt.Println(r.ID, r.Score)
}

// Remove a document
err = db.Delete(ctx, "post-1")
```

### In-memory mode (for tests)

```go
// No files written, survives only for the process lifetime
db, err := zenith.Open(":memory:")
```

Use `:memory:` in tests for zero-cleanup, parallel-safe isolation. Same API as persistent mode — no code changes needed between test and production.

### Functional options (power users)

```go
// Bring your own embedder
db, err := zenith.Open("search.db",
    zenith.WithEmbedder(myEmbedder),
)

// Lexical + fuzzy only — disable vector search
db, err := zenith.Open("search.db",
    zenith.WithBM25Only(),
)

// Tune result count
results, err := db.Search(ctx, "query", zenith.WithLimit(20))
```

The zero-argument happy path uses the embedded ONNX model automatically. Functional options exist for the cases where you need control — they never change the default behaviour.

---

### Long documents and files

gte-small reads up to 512 tokens. A longer document is cut into passages of up to 400 tokens (200 for a model with a shorter window), so that search covers all of it.

- `Add`, `AddBatch` and the other add calls keep your id. `Get` returns the whole text, `Search` returns one result per document, and `Count` counts documents. `Result.Chunks` says where the matching passage sits (byte offsets, lines, heading).
- `AddFile` adds a PDF, text file or image as passages with ids such as `notes.md#c2` or `manual.pdf#p3#c1`. Adding the same file again replaces it in one step.
- `FileID(id)` names the file; an id ending in `#p<number>` or `#ocr<number>` is refused. `FileSource(name)` sets the `source` attribute, for a temporary copy of an upload.
- `WithChunking(ChunkOptions{MaxTokens: n})` changes the passage size; `Disabled: true` stores `Add` documents whole, and the model then reads only their beginning.

Passages carry these attributes: `source`; `_start`, `_end`, `_line`, `_line_end`, `_heading` (position); `_chunk`, `_page`, `_bbox`, `_image`, `_source` (files). The add calls that take attributes refuse `_start`, `_end`, `_line`, `_line_end`, `_heading` and `_part` with `ErrInvalidOption`. Leave other names beginning with `_` to ZENITH; they are not refused, but it reads them.

**Re-indexing an older index.** Documents added before passages existed were embedded from their beginning only. `zenith index` re-indexes files once by itself, and `zenith doctor` reports what is left. Library, MCP and HTTP users add those documents again; `DB.StaleLayout(sample)` counts them. An image without OCR text is indexed by its file name, no longer by its full path; an image indexed before keeps the old text until it is added again.

### Retrieve: passages for a prompt

`db.Retrieve(ctx, query, zenith.RetrieveOptions{})` returns numbered, cited passages within a token budget. The zero value is usable.

| Field | Default | Meaning |
|---|---|---|
| `MaxTokens` | 2000 | budget for the returned text |
| `CountTokens` | characters / 4 | your model's token counter |
| `Candidates` | 30 | search hits considered |
| `MaxPerSource` | 1 | passages kept from one document or file; negative: no limit |
| `RelativeFloor` | 0.3 | keep passages whose relevance is at least this share of the best one; negative: off |
| `EmptyBelow` | 0.05 | return nothing when the best relevance is below this; negative: never. Read only with the relative floor |
| `MinRelevance` | unset | an absolute bar that replaces the relative floor; negative keeps every candidate. 0.3 when the relative floor is off |
| `PassageWords` | 150 | words taken from a long passage, around its closest sentence (`SentenceTrim`) or the query's words; negative: whole |
| `SentenceTrim` | 10 | leading sources whose long or repeated passages are read sentence by sentence, to pick the passage and cut it; negative: off. Needs a model |
| `SentenceRank` | off | reorders the first N candidates by their best sentence, for indexes without sentence-group vectors |
| `MaxSentences` | 256 | most pieces `SentenceTrim` and `SentenceRank` embed in one call |
| `FloorFrom` | 0.3 | with a model, the relative floor drops nothing when the best relevance is below this; negative: always apply it |
| `DuplicateThreshold` | 0.8 | word overlap at which a passage counts as a repeat; negative: off |
| `Diversity` | 0.5 | 1 keeps relevance order; lower values penalise repeats |

**Sentence-group vectors.** With an embedding model, a passage of two or more groups of sentences (about 40 words each) also gets a vector per group when it is added, and `Retrieve` ranks it by the best one. `Search` does not. This is on by default; `WithoutSentenceVectors()` turns it off for a smaller index that is faster to build. A `Retrieve` call takes hundreds of milliseconds to seconds. Indexes built earlier need re-indexing to get the vectors. Results: [design/EVAL.md](../design/EVAL.md#long-facts-sentence-group-vectors-shipped-configuration).

`DB.StaleLayout` also counts documents that should have them and have none (added by an earlier release, with `WithoutSentenceVectors()`, or while the model was failing), `DB.LacksSentenceVectors(id)` answers it for one document or file, and `zenith index` indexes such files again even when they are unchanged. Neither reports anything when the database is opened with `WithoutSentenceVectors()`.

With the default `MaxPerSource`, each file or document is ranked once, so a long one does not use up the `Candidates` places ([measured](../design/EVAL.md)), and a collection that holds one document returns at most one passage. If the answer may be spread over one large file, raise `MaxPerSource` or set it negative: the candidates are then the best passages, whichever files they come from.

**Searchable sooner.** Sentence-group vectors take much of the indexing time. Under `zenith.ContextWithoutSentenceVectors(ctx)` the add calls leave them out; running `AddDir` again without it adds them to the files that lack them. The MCP server's `index_folder` does both for you.

**Downgrading.** An earlier release ignores the group vectors, and its compaction drops them. After a crash, open the index once with the new release and close it before going back to an earlier one; otherwise the attributes of unflushed documents are lost.

A non-empty result does not mean the answer is in it: `Retrieve` often returns passages for a question the collection cannot answer ([measured](../design/EVAL.md#questions-the-corpus-cannot-answer-merged-branch-ollama)).

---

### The dashboard from Go

```go
ui, err := zenithui.Start(zenithui.Options{Databases: map[string]*zenith.DB{"notes": db}})
if err != nil {
    return err
}
defer ui.Close()
fmt.Println(ui.URL) // holds a secret made for this run
```

`Start` returns a `*zenithui.Server` with its `URL` and `Close`. `Options.CollectionsDir` (with `Options.Embedder`) shows a folder of collections instead of open databases, and `Options.Port` picks the port (0: a free one). It listens on 127.0.0.1 only. [Runnable example](../examples/dashboard/main.go).

### A remote server from Go

`zenith.Client` calls the [persistent collections](#persistent-collections-v1collections) of a `zenith serve --http 127.0.0.1:7700`:

```go
c := zenith.NewClient("http://127.0.0.1:7700", os.Getenv("ZENITH_KEY"))
_, key, err := c.CreateCollection(ctx, "handbook", zenith.CreateCollectionOptions{})
if err != nil {
    return err
}
fmt.Println("collection key, returned once:", key)
if _, err := c.UpsertDocuments(ctx, "handbook", []zenith.Document{{ID: "a", Text: "Refunds take five days."}}); err != nil {
    return err
}
res, err := c.Search(ctx, "handbook", []zenith.SearchQuery{{ID: "q", Text: "refnds"}}, zenith.WithSearchLimit(5))
if err != nil {
    return err
}
for _, h := range res["q"].Hits {
    fmt.Println(h.ID, h.Relevance, h.Text)
}
```

| Call | Key |
|---|---|
| `CreateCollection`, `ListCollections`, `DeleteCollection`, `RotateKey` | admin |
| `StatCollection`, `UpsertDocuments`, `IngestFile` (PDF or image), `GetDocument`, `DeleteDocument`, `Search`, `Suggest`, `Facets` | admin or the collection's |

`Search` takes `WithSearchLimit`, `WithSearchOffset`, `WithSearchFilter`, `WithMinSemantic`, `WithSearchWeights`, `WithSearchSort` and `WithSearchFacets`. `NewClient` takes `WithHTTPClient`. A refused request is an `*APIError` with `StatusCode`, `Code` and `Message`. The other types are `CollectionInfo`, `CreateCollectionOptions`, `Document`, `UpsertResult`, `SearchQuery`, `SearchResult`, `SearchHit`, `SearchTerm`, and the option types `ClientOption` and `CollectionSearchOption`. [Runnable example](../examples/go-client/main.go).

### Every exported name

Short examples of the common ones are in [example_test.go](../pkg/zenith/example_test.go) and [example_api_test.go](../pkg/zenith/example_api_test.go), and on pkg.go.dev.

| To | `github.com/shramanb113/ZENITH/pkg/zenith` |
|---|---|
| open and close | `Open`, `DB`, `Option`, `DB.Close`, `WithReadOnly`, `WithRecoverFromLog`, `WithMemoryLimit`, `WithCheckpointInterval` |
| store documents | `DB.Add`, `DB.AddWithAttrs`, `DB.AddBatch`, `DB.AddBatchWithAttrs`, `DB.AddTransaction`, `DB.AddTransactionWithAttrs`, `Attrs`, `WithChunking`, `ChunkOptions`, `ContextWithProgress` |
| files, folders, addresses | `DB.AddFile`, `DB.AddDir`, `DB.AddURL`, `IsURL`, `DirReport`, `FileOption`, `FileID`, `FileAttrs`, `FileSource`, `FileRoot`, `FileRef`, `FileCacheDir`, `FileMaxNew`, `FileOnProgress`, `FileOnWarning`, `FileReplacesDocument`, `DB.IndexedRoot`, `DB.IndexWorkers` |
| search | `DB.Search`, `SearchOption`, `Result`, `Chunk`, `Limit`, `WithLimit`, `MinRelevance`, `WithoutRelevance`, `SortBy`, `Explain`, `Signals`, `TermMatch`, `WithWeights`, `WithIdentBoost`, `GroupFiles`, `FuseByDocument`, `KeywordAggregate`, `WithMinMaxFusion`, `WithFuzzyDistance` |
| filter and count | `Filter`, `WithFilter`, `FilterFromJSON`, `Filter.JSON`, `Filter.Matches`, `Eq`, `In`, `Range`, `Prefix`, `Contains`, `Exists`, `And`, `Or`, `Not`, `DB.SearchWithFacets`, `DB.Facets`, `Facets`, `FacetCount`, `DB.Suggest` |
| passages for a prompt | `DB.Retrieve`, `RetrieveOptions`, `PromptContext`, `Citation`, `Location`, `FileOf`, `DB.ReadRange`, `ReadOptions`, `Span`, `WithoutSentenceVectors`, `ContextWithoutSentenceVectors`, `WithoutWordVectors` |
| look and remove | `DB.Get`, `DB.GetAttrs`, `DB.IDs`, `DB.Count`, `DB.Passages`, `DB.Semantic`, `DB.StaleLayout`, `DB.LacksSentenceVectors`, `DB.Delete`, `DB.RemoveFile`, `DB.RemoveBatch`, `DB.RemoveByPrefix` |
| models | `Embedder`, `WithEmbedder`, `WithModel`, `WithModelsDir`, `DownloadModel`, `WithOllama`, `WithAPIEmbedder`, `RemoteOption`, `EmbedPrefixes`, `AllowInsecureHTTP`, `WithRequireSemantic`, `WithBM25Only`, `WithCacheSize`, `WithEmbeddingCache`, `EmbeddingCache` |
| rerank | `WithReranker`, `WithRerankerModel`, `WithRerankOptions` |
| speed and caching | `WithANNThreshold`, `WithANNThresholdBand`, `WithQueryCacheSize`, `WithQueryCacheTTL`, `WithQueryCacheRedisAddr`, `WithQueryCacheNamespace`, `WithQueryCacheSemanticThreshold`, `WithQueryCacheObserver`, `SnapshotOptions` |
| maintain | `Compact`, `Migrate`, `MigrateResult` |

Errors to test with `errors.Is` and `errors.As` are in [errors.go](../pkg/zenith/errors.go); `IsInvalidInput` says whether an error is the caller's.

---

## How Embedding Works

### Bring your own model (Ollama or an API)

Step by step, with `.env` and troubleshooting: [EMBEDDERS.md](EMBEDDERS.md).

The primary setup is `nomic-embed-text` served by [Ollama](https://ollama.com):
install Ollama, run `ollama pull nomic-embed-text`, and pass `--embedder ollama`.
The bundled model is the fallback: it needs no network or key and is used when
you choose nothing. Any OpenAI-compatible `/v1/embeddings` API also works.

**With an API model, the text of every document and query is sent to the
provider**, and you are billed by them. With Ollama it goes to the server at the
URL you give (your own machine by default).

**Changing the model means re-indexing.** The index records the provider, the
model and the document prefix, and refuses to open with any other. Remove the
index (your files are untouched) and index again. This includes an index built
with `--embedder ollama` and `nomic-embed-text` by an earlier version, which
did not apply the prefixes the model requires.

```bash
ollama pull nomic-embed-text
zenith index  --embedder ollama ~/Documents
zenith search --embedder ollama "query"

export ZENITH_EMBED_API_KEY=...        # never a flag; ZENITH does not store it
zenith index  --embedder api --embed-model text-embedding-3-small ~/Documents
zenith search --embedder api --embed-model text-embedding-3-small "query"
```

| Where | How to choose |
|---|---|
| `zenith index / search / watch / txn / serve` (gRPC and `--http`) and `status / ls / prune / rm` | `--embedder ollama` with `--ollama-url`, `--ollama-model`; or `--embedder api` with `--embed-url`, `--embed-model` |
| `zenith-mcp` | `--embedder ollama\|api` with `--embed-url`, `--embed-model` (add them to the `args` in your agent's config; `zenith-mcp install` does not) |
| gRPC server (`cmd/server`) | `ZENITH_EMBEDDER=ollama\|api`, `ZENITH_EMBED_URL`, `ZENITH_EMBED_MODEL` |
| Go | `zenith.WithOllama(url, model)` or `zenith.WithAPIEmbedder(url, model, key)`; `""` takes the default URL |
| C library | `open` options `"ollama": {...}` or `"api_embedder": {...}` with `url`, `model`, `query_prefix`, `document_prefix` (and `allow_insecure_http` for the API) |
| Python | `zenith.open(path, ollama={"model": ...})` or `api_embedder={...}`; same fields as the C library |
| Node | `zenith.open(path, { ollama: {...} })` or `{ apiEmbedder: {...} }`; fields in camelCase |

The key is read from `ZENITH_EMBED_API_KEY` by every binary. `--embed-url`
defaults to `https://api.openai.com`; a URL ending in `/v1` or `/embeddings` is
also accepted.

```go
db, err := zenith.Open("notes.db", zenith.WithOllama("", "nomic-embed-text"))
db, err = zenith.Open("notes.db",
    zenith.WithAPIEmbedder("", "text-embedding-3-small", os.Getenv("ZENITH_EMBED_API_KEY")))
```

**Plain HTTP.** An API key is never sent over `http://` to a host other than
loopback (`localhost`, `127.0.0.1`, `[::1]`), because anyone on the path could
read it: the address is refused. If you accept that, for example on a network
you control, opt in with `--embed-allow-insecure-http` (CLI and `zenith-mcp`),
`ZENITH_EMBED_ALLOW_INSECURE_HTTP=1` (`cmd/server`) or
`zenith.AllowInsecureHTTP()` (Go). Without a key, `http://` is accepted.

**Prefixes.** Some models expect a different instruction before queries and
documents. These are set for you: `nomic-embed-text` (`search_query: ` /
`search_document: `), E5 (`query: ` / `passage: `) and `mxbai-embed-large`
(query only). Override with `--embed-query-prefix` and `--embed-doc-prefix`
(`""` for none), `ZENITH_EMBED_QUERY_PREFIX` / `ZENITH_EMBED_DOC_PREFIX` for
`cmd/server`, or `zenith.EmbedPrefixes(query, document)`.

**Later commands.** The command line reads an Ollama model from the index, so no
`--embedder` flag is needed (give `--ollama-url` if the server is not on
`localhost`). An API index is never followed, because that would send text to a
provider: give the same flags to each command, or it stops with the flags to use.
`zenith-mcp` and `serve --http` always take their model from their own flags.
`zenith watch install` takes the same flags and writes them into the auto-start
entry, for example `zenith watch install --embedder ollama`. The API key is never
written: with `--embedder api` the watcher reads `ZENITH_EMBED_API_KEY` from the
environment the entry starts in, and a key set in a terminal or shell profile may
not reach it. On Windows the whole command is limited to 261 characters.

**Failures.** 429 and 5xx answers are retried four times, honouring
`Retry-After`. After that the command or call fails (`zenith.ErrEmbedding`; HTTP
502) and the document being added is not stored. `zenith index` keeps the files
already indexed and exits with an error; run it again to finish.

**Differences from the bundled model.** Long documents are cut into passages of
about 400 estimated tokens. Word vectors (used only for query expansion) are not
computed. Ollama truncates a text longer than the model's window. The first
search of a process sends a few dozen short fixed sentences to measure the
model's noise floor for `Relevance`. The default thresholds were chosen on the
bundled model, so check them on your data.

### The bundled model (fallback)

ZENITH ships the `gte-small` embedding model (int8 ONNX, ~34 MB) **baked into the binary** via `go:embed`. Inference runs in-process via `yalue/onnxruntime_go` — no Python, no network hop, no separate process.

### Choosing an embedding model

```bash
zenith models list                          # what is available, and what is installed
zenith models pull all-MiniLM-L6-v2         # download one into ~/.zenith/models
zenith index ~/notes --model all-MiniLM-L6-v2
```

From Go: `zenith.Open(path, zenith.WithModel("all-MiniLM-L6-v2"))`. A model that cannot be loaded is an error, never a silent fall back to another one.

**An index remembers its model** and refuses to open with a different one (mixing vector spaces gives plausible-looking but wrong results). The CLI follows the model recorded in the index automatically, so upgrading never strands an existing index: one built with `all-MiniLM-L6-v2` (the bundled model in earlier releases) keeps working after a one-time `zenith models pull all-MiniLM-L6-v2`. To switch an index to another model, re-index — your documents are untouched.

**Why `gte-small` is the default** (measured here, `ZENITH_MODEL_EVAL` / `ZENITH_SCIFACT_HYBRID` / `ZENITH_MSMARCO_HYBRID` tests; a 14-thread desktop):

| Model | Size | Embed 20k docs | Dense-only nDCG@10: MS MARCO / SciFact | **Hybrid** nDCG@10 on SciFact |
|---|---|---|---|---|
| lexical only (no model) | — | — | — | 0.689 |
| all-MiniLM-L6-v2 | 23 MB | 2m19s | 0.946 / 0.652 | 0.691 |
| bge-small-en-v1.5 | 34 MB | 4m30s | 0.961 / 0.699 | 0.727 |
| **gte-small** | 34 MB | 3m52s | 0.965 / 0.714 | **0.738** |

On out-of-domain text (SciFact, scientific claims) the previous default added almost nothing to BM25 in the full hybrid pipeline (+0.2 nDCG points), while `gte-small` adds +5.0, and it beats the previous default by +4.7 nDCG points and +4.3 points of Recall@10. On MS MARCO (which these models were trained near) the two are **tied** in hybrid (Recall@10 0.962 = 0.962 over 107,399 passages). The price is about 1.7× the embedding time (107k passages: 21m41s vs 12m45s) and an 11 MB larger binary; if indexing speed matters more than out-of-domain quality, `--model all-MiniLM-L6-v2` is the faster choice. SciFact is one out-of-domain task, not a guarantee for your documents.

Which model embeds documents and queries:

- Recommended: `nomic-embed-text` served by Ollama (the primary setup; you choose it, see below).
- When you choose nothing, the bundled ONNX model, the fallback. Without CGo (or if it cannot load) search
  is keyword-only (lexical, fuzzy and phonetic).
- If you choose Ollama or an API (below), only that model. It is never replaced
  by another one or by keyword-only search: a failure is an error.

Cold start with the embedded model: **under 1 second.** The ONNX session is initialised once at startup and held for the process lifetime.

### Multilingual search (opt-in, `labse` or `distiluse-multilingual`)

```bash
zenith models pull labse
zenith index ~/multilingual-notes --model labse
zenith search "capital of France" --model labse   # matches a French-language passage
```

`labse` is cross-lingual: an English query can match a passage written in French, German, Spanish, Hindi, Japanese, Chinese, or Arabic. It reconstructs the real sentence-transformers pipeline (CLS pool -> trained `2_Dense` projection -> normalize), not a raw-CLS approximation. `distiluse-multilingual` (`zenith models pull distiluse-multilingual`) is a smaller alternative — DistilBERT-based, knowledge-distilled for cross-lingual similarity, 50+ languages — with comparable measured quality on the benchmark below. Both are evaluated by `internal/core/index/multilingual_beir_test.go` (`ZENITH_MODEL_EVAL=1 go test ./internal/core/index -run TestMultilingualBEIR -v`): real nDCG@10/Recall@10 against a small hand-curated 7-language fixture set, not a dot-product similarity check. Honest result: fr/de/es/hi/ar score a clean nDCG@10 of 1.0 for both models; ja and zh score lower (nDCG@10 roughly 0.70–0.84) even after fixing CJK word-segmentation (below) — this is smoke-scale evidence, not BEIR/MIRACL-rigor benchmarking. Each multilingual model needs its own index — `labse` is 768-dim, `distiluse-multilingual` is 512-dim, and neither can share a database with the 384-dim default models.

**CJK word segmentation.** Chinese, Japanese, and Korean text has no whitespace between words, unlike every other script ZENITH's analyzer handles. `internal/core/analysis/segment.go` now splits Han/Hiragana/Katakana/Hangul characters one span per character instead of treating a whole sentence as one oversized token — the same fallback general-purpose search engines without a dictionary segmenter use (no segmentation library is in `go.mod`; adding one wasn't in scope). This measurably improved the Chinese benchmark score above (Recall@10 0.83 -> 1.0). Thai (and any other script needing real dictionary segmentation) remains a known, documented gap.

### Deterministic only (fully offline, no C compiler)

```bash
zenith index --embedder deterministic ~/Documents
zenith search --embedder deterministic "query"
```

---

## CLI Reference

| Command | What it does |
|---|---|
| [`index`](#zenith-index) | index a folder, a git repository or a bucket |
| [`search`](#zenith-search) | ask the index |
| [`suggest`](#zenith-suggest) | complete a word from the vocabulary |
| [`watch`](#zenith-watch) | keep folders in sync: `add`, `remove`, `list`, `start`, `run`, `install`, `uninstall` |
| [`status`, `ls`, `prune`, `rm`](#zenith-status-ls-prune-rm) | what is indexed, and removing it |
| [`serve`](#zenith-serve) | gRPC server, or HTTP with `--http` |
| [`ui`](#zenith-ui) | the dashboard |
| [`log`](#zenith-log) | activity log |
| [`txn`](#zenith-txn--atomic-multi-document-commits) | `add` and `remove` many documents atomically |
| [`models`, `gpu setup`](#zenith-models-and-zenith-gpu-setup) | other embedding models and rerankers; indexing on a graphics card |
| [`compact`, `migrate`, `recover`, `storage`](#maintaining-an-index) | maintaining an index |
| [`install`, `uninstall`, `update`, `doctor`, `version`, `setup`, `completion`](#installing-and-diagnosing) | the binary itself |

`zenith <command> --help` prints every flag. The commands that search or change an index take `--db` (default `~/.zenith/zenith.db`), `--fst`, `--storage-dir`, the embedder flags and the cache flags listed under `index`. `compact`, `migrate` and `doctor` take only their own flags.

### `zenith index`

```bash
zenith index ~/Documents
zenith index --embedder ollama ~/Documents
zenith index --db my-index.db ~/Projects
zenith index https://github.com/owner/repo --ref v1.2.0     # a git repository: branch or tag
zenith index s3://your-bucket/docs                          # a bucket: also gs:// and Azure blob storage
```

An address is copied into `~/.zenith/sources` by your own `git`, `aws`, `gsutil` or `azcopy`, with your own login, and the copy is indexed. Run the command again to bring it up to date. Web pages are not supported. [Example](../examples/addresses).

`index` and `watch` leave out hidden files and folders (those starting with a dot, which often hold credentials) and `node_modules`, `vendor`, `venv` and `__pycache__`. The folder you name is read even if it is hidden. `.gitignore` is not read, and `dist` or `target` are indexed.

**Flags:**
```
--ref          string   With a git address: the branch or tag to index (default: the default branch)
--model        string   Embedding model id, from `zenith models list`
--db           string   Index database file             (default: ~/.zenith/zenith.db)
--fst          string   On-disk FST path                (default: <db>.fst, next to the index)
--storage-dir  string   Old Pebble journal from an earlier version; imported once, then set aside as <dir>.imported
--embedder     string   auto | local | ollama | api | deterministic  (default: auto)
--ollama-url   string   Ollama server URL               (default: http://localhost:11434)
--ollama-model string   Ollama embedding model          (default: nomic-embed-text)
--embed-url    string   API base URL for --embedder api (default: https://api.openai.com)
--embed-model  string   Model for --embedder api; the key comes from ZENITH_EMBED_API_KEY
--embed-query-prefix, --embed-doc-prefix  string  see "Bring your own model"
--embed-allow-insecure-http       Send the API key over plain http to a non-loopback host
--attr         key=value  Attach metadata to every indexed document (repeatable), e.g.
                           --attr tenant=acme --attr year=2024 --attr public=true.
                           Search it back with --where / --filter (see "Metadata filtering").
--query-cache-size int              Query-result cache entry count, L1 in-process (default: 1000; 0 disables it)
--query-cache-ttl duration          L2 (Redis) entry TTL; no effect without --query-cache-redis-addr (default: 5m)
--query-cache-redis-addr string     Optional shared L2 Redis address (default: "", in-process only)
--query-cache-semantic-threshold float  Near-duplicate cache matching above this cosine similarity (default: 0, disabled)
--ann-threshold-band-pct float      Let measured latency pick ANN vs. exact scan within this band (default: 0, disabled)
```

---

### `zenith search`

```bash
zenith search "kubernetes memory debugging"
zenith search -n 20 "kubernetes memory debugging"
zenith search --embedder deterministic "offline query"
zenith search --db my-index.db "query"
```

**Flags:**
```
-n, --max int    Maximum results to display             (default: 10)
--offset  int    Skip this many results from the top (applied after --sort)
--sort    string Order by this attribute instead of score; documents without it sort last
--desc           With --sort: descending
--min-relevance float  Hide results less relevant than this, 0 to 1   (default: 0.5)
--all            Show weak matches too (--max 0 also lifts the 10-result page)
--explain        Show BM25, cosine similarity and matched terms per result
--json           One JSON object (not with --facets or --explain)
--facets  strings  Count attribute values over the best 1000 matches, e.g. --facets lang,tags
--facet-top int  Values shown per field, 0 = all         (default: 10)
--vector-weight, --phonetic-weight, --rrf-k float  Ranking weights for this query
--db      string Index database file                   (default: ~/.zenith/zenith.db)
--embedder string auto | local | ollama | api | deterministic (default: auto)
--model   string Embedding model id, from `zenith models list` (default: the model
                  recorded in the index; mismatches with it are an error)
--where   string Attribute condition, repeatable, all must hold: key=value, key!=value,
                  key>=n, key<=n. See "Metadata filtering".
--filter  string Full JSON filter expression (and/or/not of eq/in/range/exists), combined
                  with any --where conditions. See "Metadata filtering".
--rerank         Rerank the hybrid shortlist with a cross-encoder
                  (needs: zenith models pull ms-marco-MiniLM-L-6-v2)
--rerank-model   Reranker id from `zenith models list --rerankers` (default:
                  ms-marco-MiniLM-L-6-v2)
--query-cache-size int              Query-result cache entry count, L1 in-process (default: 1000; 0 disables it)
--query-cache-ttl duration          L2 (Redis) entry TTL; no effect without --query-cache-redis-addr (default: 5m)
--query-cache-redis-addr string     Optional shared L2 Redis address (default: "", in-process only)
--query-cache-semantic-threshold float  Near-duplicate cache matching above this cosine similarity (default: 0, disabled)
--ann-threshold-band-pct float      Let measured latency pick ANN vs. exact scan within this band (default: 0, disabled)
```

See "Query result caching" above for what each of these does. `search` opens the index read-only (no lock, no writes), so it runs while a `zenith watch` or `zenith serve` holds the same `--db`. It sees what that process last saved, at most 10 seconds ago.

---

### `zenith suggest`

```bash
zenith suggest kube            # terms of the index that start with "kube"
zenith suggest kube -n 50      # at most 50 (default 10, cap 1000)
```

The terms are the analysed vocabulary (lowercased and stemmed, so "running" is listed as "run"), in alphabetical order.

---

### `zenith watch`

```bash
zenith watch add ~/Documents       # add to persistent watchlist
zenith watch list                  # view watchlist
zenith watch remove ~/Documents    # remove from watchlist
zenith watch start                 # watch all listed directories (blocks)
zenith watch install               # register OS boot auto-start
zenith watch uninstall             # remove OS boot auto-start
zenith watch run ~/Downloads       # one-shot watch, not saved to list
zenith watch run --index-first ~/Documents
```

`--index-first` skips files that are unchanged, still in the index and not missing sentence vectors. The watcher indexes folders that are renamed or moved in, and `watch start` and `watch run` first drop the documents of files deleted while nothing was watching.

**Auto-start locations:**
| Platform | Location |
|---|---|
| Windows | Task Scheduler — `ZenithWatch`, triggers at login |
| Linux | `~/.config/systemd/user/zenith-watch.service` |
| macOS | `~/Library/LaunchAgents/com.zenith.watch.plist` |

---

### `zenith status`, `ls`, `prune`, `rm`

```bash
zenith status                    # what is indexed, what is stale, size on disk
zenith ls [path-prefix]          # indexed files; --missing: only those no longer on disk
zenith prune --dry-run           # what would be removed
zenith prune                     # remove documents whose files no longer exist
zenith rm notes.md my-doc-id     # remove files (all their passages) or documents
```

All take `--db` and the embedder flags.

- `prune` and `index` remove a file's documents only when it is certainly gone. An unplugged Windows drive or a share that cannot be reached does not count. On Linux and macOS an unmounted drive looks deleted, so run `--dry-run` first.
- `zenith search` hides results whose file is gone and removes nothing. The TUI, gRPC, HTTP and MCP searches still show them.
- `rm` reads an argument as a path only if that file exists; otherwise it is taken as the stored id. To remove a file that is already gone, give its full path as `ls` shows it.

---

### `zenith serve`

```bash
zenith serve                                        # gRPC on 127.0.0.1:8080
zenith serve --http 127.0.0.1:7700                  # HTTP/JSON instead of gRPC
zenith serve --http :7700 --bind 0.0.0.0 --key "$ZENITH_KEY"
```

| Flag | Meaning (default) |
|---|---|
| `--port`, `-p` | gRPC port (8080) |
| `--bind` | interface for gRPC and for `--http` values without a host (127.0.0.1) |
| `--http` | serve [HTTP](#http-server-zenith-serve---http) on this address instead of gRPC |
| `--key` | shared secret (`$ZENITH_KEY`) |
| `--allow-unauthenticated` | listen beyond loopback without a key |
| `--cors-origin` | web origin that may call the HTTP server, repeatable; needs `--key` |
| `--collections-dir` | where persistent collections live (`~/.zenith/collections`) |
| `--no-collections` | ephemeral namespaces only |
| `--max-collections`, `--collection-max-docs`, `--collection-max-open`, `--collection-idle-close` | limits (1000, 1000000, 64, 10m) |
| `--collection-query-cache-redis-addr` | Redis cache shared by the collections |
| `--metrics-addr` | Prometheus `/metrics`, off when empty |
| `--synonyms` | synonyms file (HTTP mode) |

See [Authentication & binding](#authentication--binding).

---

### `zenith ui`

```bash
zenith ui                        # serve the dashboard on 127.0.0.1:7710 and open it
zenith ui --port 0 --no-open     # a free port, printed; no browser
```

One screen: pick a collection, ask a question, read the numbered passages with their file and lines (or page) and relevance. Beside them are the size of the answer and the size of the cited files read in full, both estimated at four characters a token, and the search time. "Add folder" takes the path of a folder on this computer.

It searches the collections under `--collections-dir` (default `~/.zenith/collections`, the ones `zenith serve --http` uses), not the `--db` index of `zenith index`. `zenith-mcp` keeps its collections elsewhere: to see what an agent stored, run `zenith ui --collections-dir "$HOME/.zenith/mcp-collections"`. It takes the same embedder flags as `zenith serve`.

It listens on 127.0.0.1 only. The printed link ends in `?token=` and a secret made for this run; opening it sets a cookie, and every request without the cookie (or `Authorization: Bearer <secret>`) is refused with 401. The browser that `zenith ui` starts itself gets a link that works once, because other users of a computer may be able to read a program's arguments. It also refuses requests addressed to another name and calls from other web pages.

Keep the printed link to yourself: it works until the dashboard stops. The secret does not protect against an administrator or programs running as you, which can read what you can. Browsers send a cookie for 127.0.0.1 to every port of it, so another local web server you open in the same browser receives the session cookie.

---

### `zenith log`

```bash
zenith log              # last 50 events
zenith log -n 100       # last 100 events
zenith log -f           # stream live (like tail -f)
zenith log --type SEARCH
zenith log --type INDEXED -f
```

---

### `zenith txn` — atomic multi-document commits

```bash
# JSONL: one {"id":...,"text":...,"attrs":{...}} per line ("attrs" optional)
zenith txn add --file docs.jsonl --db my.db

# Comma-separated IDs — all removed together, or none are
zenith txn remove --ids doc1,doc2,doc3 --db my.db
```

Every document in a `txn` is written to the index's write-ahead log as one record and applied together, so a crash partway through leaves all of it or none of it. `zenith index` uses the same log, but commits per file.

---

### `zenith storage`: old journals only

Development builds before 0.2 kept recent documents in a Pebble journal (no release did). Opening an index with `--storage-dir` pointing at one, `search` included, imports it once into the current format and renames the directory to `<dir>.imported`. `zenith storage inspect` and `zenith storage prune` only make sense for that old journal; for the current index use `zenith status`, `zenith ls` and `zenith prune`.

---

### `zenith models` and `zenith gpu setup`

```bash
zenith models list                   # embedding models, and which are installed
zenith models list --rerankers       # cross-encoders for --rerank
zenith models pull bge-small-en-v1.5 # download into ~/.zenith/models
zenith gpu setup                     # Windows x64 with a graphics card: about 280 MB, once
```

---

### Maintaining an index

```bash
zenith compact                       # merge segments and drop deleted documents (also happens by itself)
zenith migrate                       # convert an index of an old release; keeps <db>.v<N>.bak
zenith recover                       # damaged index files: set them aside and rebuild from the log
```

`compact`, `migrate` and `recover` take the index file as an argument or `--db`. Stop `zenith watch` and `zenith serve` first. `recover` cannot bring back documents that are only in the damaged files, so restore a backup if you have one. `migrate --embedder-name` names the model of a format-4 index.

---

### Installing and diagnosing

```bash
zenith install                       # copy to a per-user folder and put it on PATH (--dir, --no-path, --autostart)
zenith doctor                        # diagnose an installation (--json for a report you can share)
zenith update                        # check for a newer release and say where to get it
zenith uninstall                     # binary, PATH and auto-start; the index is kept unless --purge (--yes: no prompt)
zenith version
zenith setup --clean                 # remove Python files left by version 1
zenith completion powershell         # shell completion: bash, fish, powershell, zsh
```

---

## Architecture

```mermaid
flowchart TD
    A["zenith index &lt;path&gt;<br/>(crawler — fsnotify, recursive walk + live watching)"] --> B["Analyzer<br/>regex tokenise, camelCase-aware, lowercase,<br/>stop-word filter, Porter2 stem, FST prefix-resolve, synonym expand"]
    B --> C["Embedder<br/>ONNX gte-small (embedded, default), or the<br/>Ollama / API model you chose (no fallback)<br/>→ []float32"]
    C --> D

    subgraph D["Storage (write-ahead log + segments)"]
        D1["Write-ahead log<br/>atomic multi-doc records<br/>fsync before the in-memory index ever sees a write"]
        D2["Persistent embedding cache<br/>content-addressed: hash(model, text) → vector<br/>survives restarts"]
    end

    D --> E["Index Engine<br/>immutable memory-mapped segments + a small mutable delta"]
    E --> F["zenith txn add/remove<br/>(atomic multi-document commits)"]

    G["zenith search &lt;query&gt;"] --> H["Query Engine"]
    H --> H1["lexical: BM25 + TF-IDF + edge n-grams + phonetic"]
    H --> H2["fuzzy: Levenshtein automaton over the FST"]
    H --> H3["semantic: vector cosine (exact below the ANN threshold, HNSW above it)"]
    H1 --> I["RRF fusion — merges all signals"]
    H2 --> I
    H3 --> I
    E -.->|reads| H

    I --> J["zenith serve → gRPC server (:8080)"]
```

Every document mutation (`index`, `watch`, `serve`, `txn add/remove`) is written to the write-ahead log before it touches the in-memory index — a crash loses nothing acknowledged. The embedding cache sits beside that log: the same text embedded twice, in any process, on any day, costs one ONNX call, not two.

---

## Feature Status

| Feature | Status | Notes |
|---|---|---|
| CLI (`index`, `search`, `watch`, `serve`, `version`) | Active | |
| Go library (`pkg/zenith`) | Active | `go get` — embed search in your app |
| Write-ahead log | Active | Single durability path for the CLI, both servers and the library |
| Atomic multi-document transactions | Active | `AddTransaction`/`RemoveBatch`, one fsync, all-or-nothing; exposed via `zenith txn add/remove` |
| Persistent embedding cache | Active | Content-addressed (hash of model + text), survives restarts — see "Storage Engine" |
| `zenith storage inspect`/`prune` | Active | Look at, or import, a journal left by an old development build |
| Fuzzy matching | Active | Levenshtein automaton over the FST; BK-tree as a fallback |
| BM25 + TF-IDF scoring | Active | |
| Edge n-gram prefix search | Active | |
| Phonetic matching (Soundex) | Active | |
| Synonym expansion | Active for `--synonyms` files | the built-in English table is off by default |
| FST term dictionary | Active | Rebuilt after every flush |
| RRF hybrid ranking | Active | |
| ONNX embedder (embedded, in-process) | Active | gte-small (default) / all-MiniLM-L6-v2 / bge-small-en-v1.5, int8, CGo |
| Deterministic embedder | Active | Fallback — zero dependencies |
| Ollama embedder | Active | Primary setup (`nomic-embed-text`); needs Ollama running |
| OpenAI-compatible API embedder | Active | Your own key, from `ZENITH_EMBED_API_KEY` |
| Sentence-group vectors | Active | On by default with a model; used by `Retrieve` |
| gRPC server (`zenith serve`) | Active | Port 8080 default |
| fsnotify incremental watching | Active | |
| Persistent watchlist | Active | `~/.zenith/watchlist.json` |
| Boot auto-start (Windows/Linux/macOS) | Active | |
| Text, Markdown, Go, HTML extractors | Active | |
| PDF extraction | Active | Pure Go via a fork of `ledongthuc/pdf` (`internal/thirdparty/pdf`) |
| Image indexing (filename + OCR) | Active | OCR opt-in: build with `-tags ocr` + `CGO_ENABLED=1` against libtesseract; falls back to filename-only otherwise |
| In-memory mode (`:memory:`) | Active | Library — zero-cleanup testing |
| Persistent multi-tenant collections (HTTP) | Active | per-collection keys + quotas; see "HTTP server" |
| Prometheus metrics | Active | `--metrics-addr`; see "Observability" |
| Query-result caching | Active | On by default (L1); optional Redis L2, semantic matching, adaptive ANN banding — see "Query result caching" |
| OpenTelemetry traces | Planned | |

---

## Storage

Every write goes to one write-ahead log (`<db>.wal`, CRC-framed, fsynced) before it touches the index. Open replays the log after a crash, so an acknowledged write is never lost. Periodically (and on close) the in-memory delta is flushed to an immutable, memory-mapped segment beside the index file and the log is cut; see [design/FORMAT.md](../design/FORMAT.md). Multi-document operations (`txn`, gRPC `IndexBatch`) are one log record, so they apply completely or not at all. Power-loss behaviour is tested by replaying every possible cut point (`internal/store/fsx`).

Pebble survives in exactly one place: the embedding cache (`<db>.embcache`), which stores the vector for each text you have already embedded. It is written without fsync because losing an entry only costs one re-embed.

| Piece | Where | Notes |
|---|---|---|
| Write-ahead log | `<db>.wal` | The only durability path |
| Segments | `<db>.seg-NNNNNN` | Immutable, memory-mapped; compacted with `zenith compact` |
| Fuzzy dictionary (FST) | `<db>.fst` | Rebuilt lazily before the first search after writes |
| Approximate-neighbour graph | `<db>.ann` | A hint only; ignored if stale |
| Embedding cache | `<db>.embcache` | Safe to delete |

## Search Pipeline

**Lexical:** inverted index with BM25 and TF-IDF scoring, Porter2 stemming, edge n-grams, phonetic matching (Soundex), synonym expansion (your own `--synonyms` file; the built-in table is off by default).

**Fuzzy:** a Levenshtein automaton walking the FST (cost proportional to the matches, not the vocabulary). The allowed edit distance scales with word length — 2–3 letter words match exactly, 4–5 letters tolerate one edit, longer words two (`FuzzyMaxDist`, `FuzzyByLength` in `internal/core/config/config.go`). A fixed distance of 2 on every word made short words match hundreds of unrelated terms; on MS MARCO the length rule (with a cap on very common prefixes) cut median lexical latency from 201 ms to 43 ms with Recall@10 unchanged (0.830) and typo-query recall no worse (0.550 → 0.553).

**Semantic:** the model you chose (Ollama or an API), or the bundled `gte-small` in-process via ONNX Runtime. Vectors are stored as float16 to halve memory. If the bundled model cannot load, search is lexical only; a failing Ollama or API model is an error.

**Ranking:** Reciprocal Rank Fusion (RRF, k=20, tuned on MS MARCO dev) merges all result lists. BM25 tiebreaker when RRF scores are within epsilon. All weights tunable in `internal/core/config/config.go`.

---

## File Support

| Format | Extraction |
|---|---|
| `.txt` `.md` `.log` `.csv` `.json` `.yaml` | Raw UTF-8 text |
| `.go` | AST — identifiers, comments, package name |
| `.py` `.ts` `.js` `.jsx` `.tsx` `.rs` `.java` `.c` `.cpp` | Raw source |
| `.html` `.htm` | Tag-stripped visible text |
| `.pdf` | Pure-Go text extraction via `ledongthuc/pdf` |
| `.jpg` `.jpeg` `.png` `.gif` `.bmp` `.webp` `.tiff` | Filename + directory path tokens, plus OCR'd pixel text when built with `-tags ocr` (Tesseract) |

---

## gRPC API

```protobuf
service SearchService {
  rpc IndexDocuments(IndexRequest)         returns (IndexResponse);
  rpc Search(SearchRequest)                returns (SearchResponse);
  rpc IndexPDF(IndexPDFRequest)             returns (IndexPDFResponse);
  rpc GetDocument(GetDocumentRequest)       returns (GetDocumentResponse);
  rpc DeleteDocument(DeleteDocumentRequest) returns (DeleteDocumentResponse);
}
```

`Search` fuses lexical (BM25 + n-gram + phonetic + fuzzy) and vector scoring via RRF — there's no separate `FuzzySearch`/`HybridSearch` RPC, it's all one `Search` call. `SearchRequest` takes an optional `limit`/`offset` for pagination (default limit: 10), and an optional `filter` (`FilterNode`) — see "Metadata filtering" below. See `internal/proto/document.proto` for the source of truth.

### Authentication & binding

`zenith serve` binds `127.0.0.1` by default. `--bind 0.0.0.0` (or any other non-loopback
address) refuses to start unless a shared key is set (`--key` / `ZENITH_KEY`) or you pass
`--allow-unauthenticated` — a server is never silently exposed unauthenticated on a network
interface. When a key is set, every RPC must carry it as gRPC metadata under `x-zenith-key`
(the same secret the HTTP sidecar checks via the `X-Zenith-Key` header); `zenith-client` sends
it automatically when `ZENITH_KEY` is set in its own environment. **Breaking change:** `--http
:7700` now also binds `127.0.0.1` by default — pass `--bind 0.0.0.0` to reach it from outside
the host, same as the gRPC port.

Without `--key` on a loopback address, the HTTP server also answers only requests whose `Host` (and `Origin`, when a browser sends one) is this machine, so that a web page you visit cannot reach it. To put it behind a proxy or call it by another name, set a key. With `--allow-unauthenticated` on another address it still refuses every web page from elsewhere, and any `Host` that is a public-looking name; an IP address, a one-word name such as a compose service, and `*.local` / `*.internal` are answered.

---

## Metadata filtering

Every document can carry string/number/bool attributes, or an array of them, attached at
index time and matched at search time — before rank fusion, on both the lexical and vector
candidate sets, not as a post-filter on the final page of results.

**Attach attrs when indexing:**
```bash
zenith index --attr tenant=acme --attr year=2024 --attr public=true ~/Documents
```
A value that reads as `true`/`false` is a bool, one that parses as a number is a number,
anything else is a string; quote a value (`"2024"`) to force a string. The Go library also
accepts a flat slice (`zenith.Attrs{"tags": []string{"go", "infra"}}`) as an array attribute —
`eq`/`in`/`range`/`prefix`/`contains` against it match if *any* element matches; a slice of
slices is rejected (nested arrays aren't supported).

**Filter when searching**, three equivalent surfaces:

1. **CLI `--where`** — quick key/value conditions (repeatable; all must hold):
   ```bash
   zenith search --where tenant=acme --where "year>=2020" --where "lang!=fr" "kubernetes oom"
   ```
   Supported operators: `=`, `!=`, `>=`, `<=`.

2. **CLI `--filter` / gRPC `FilterNode` / HTTP `"filter"`** — the full JSON expression, for
   `and`/`or`/`not` combinations `--where` can't express:
   ```json
   {"op":"or","args":[
     {"op":"eq",     "field":"lang",   "value":"en"},
     {"op":"exists", "field":"pinned"}
   ]}
   ```
   Operators: `eq` (equals), `in` (equals any of `values`), `range` (numeric, `min`/`max`
   either optional), `prefix` (string starts with), `contains` (string contains substring),
   `exists` (field present), `and`/`or`/`not` (nest other conditions).
   A key the operator does not read (say `lte` in place of `max`) is an error, not ignored.
   A document missing the field never matches a condition on it (`not` is the one operator
   that matches documents *without* the field). Against an array-valued attribute, every
   operator above matches if *any* element matches. Expressions are capped at depth 16 / 512
   nodes so a filter arriving over the network can't be used as a denial-of-service vector.
   The same grammar is accepted by:
   - CLI: `zenith search --filter '{"op":"or","args":[...]}'` (combined with any `--where`
     conditions — everything must hold)
   - gRPC: `SearchRequest.filter` (`FilterNode` in `document.proto` — a typed oneof of the
     same operators, not JSON on the wire; `AttrValue` has an `array_value` variant)
   - HTTP sidecar: `"filter"` in the `POST /v1/ns/{ns}/search` body (raw JSON, same shape)
   - Go library: `zenith.FilterFromJSON([]byte)`, or build one directly with `zenith.Eq`,
     `zenith.In`, `zenith.Range`, `zenith.Prefix`, `zenith.Contains`, `zenith.Exists`,
     `zenith.And`, `zenith.Or`, `zenith.Not`, passed via `zenith.WithFilter(f)`

A filter that only touches a handful of documents (estimated ≤ `max(2000, docs/50)`) is
resolved through a per-field attribute index instead of scanning every document; `prefix` is
answered the same way (bounded by the same distinct-value cap as `range`), but `contains` and
`not` always fall back to a scan — a substring can start anywhere, so there's nothing in the
sorted postings to narrow by. Either path returns identical results — this is a property
test, not just documentation.

**Not in scope (deferred):** the attribute index currently stores sorted ordinal postings per
value, not roaring-bitmap-compressed postings. That's a pure efficiency project with no
correctness or feature gap at today's scale, so it stays on the backlog (see ROADMAP.md).

## Per-query ranking controls

Two more `Search` options, both scoped to a single call — they never change the DB's
configured defaults or affect any other concurrent search:

- **`zenith.WithWeights(vector, phonetic, rrfConstant float64)`** overrides the RRF
  vector-list weight, the phonetic match weight, and the RRF `k` constant for one call.
  Pass `0` for any argument to keep that weight's engine default
  (`VectorWeight` 2.0, `PhoneticWeight` 0.3, `RRFConstant` 20.0 by default — see
  `internal/core/config.DefaultConfig`). Not exposed over gRPC.
  ```go
  // Lean harder on semantic similarity for this one query, without changing
  // every other search's behavior.
  results, _ := db.Search(ctx, "oom killer", zenith.WithWeights(4.0, 0, 0))
  ```
- **`zenith.SortBy(field string, desc bool)`** replaces score ordering *entirely* with a
  stable sort by that attribute's value — it is not a secondary tiebreak layered on top of
  relevance. A document missing the field, holding an array value for it, or holding a
  differently-typed value than another document being compared, is treated as incomparable
  and always sorts after every document with a comparable scalar value; ties (including two
  incomparable documents) keep their relative order from the normal relevance ranking. Also
  available over gRPC as `SearchRequest.sort_field` / `sort_desc`.
  ```go
  results, _ := db.Search(ctx, "release notes", zenith.SortBy("year", true)) // newest first
  ```

## Query result caching

Every `Search` is cached by default: the engine keys a result list on the query text,
the structured filter, the ranking weights, and an internal write-generation counter — so
a write to the index makes every previously-cached result for that engine unreachable on
the very next query, with no active invalidation step. An in-process LRU (`QueryCacheSize`,
default 1,000 entries) is the only tier unless you opt into more. Each entry can hold up to
`MaxResults` (1,000 by default) candidate results plus the query's embedding vector, not a
handful of bytes — size the default down with `WithQueryCacheSize`/`--query-cache-size` for
a process holding many engines at once (e.g. a collection server with dozens of tenants
open) rather than assuming "1,000 entries" is small on its own. Concurrent identical
queries that miss the cache share one computation (`golang.org/x/sync/singleflight`), so a
burst of requests for the same uncached query never pays for it N times.

```bash
# --db persists across runs, so a repeated zenith search --db against it can
# actually hit the cache within one process's lifetime; a one-shot CLI
# invocation with no --db never will, since the cache dies with the process.
zenith index --db my.db ~/docs && zenith search --db my.db --query-cache-size 5000 "kubernetes oom"
zenith search --query-cache-size 0 "kubernetes oom"      # disable the cache for this process
```

From Go: `zenith.WithQueryCacheSize(n)` at `Open` time (0 disables it). `internal/serve/collections.Manager`
gives every collection its own cache automatically — nothing to configure for the HTTP server's
persistent-collections path.

**Optional Redis L2** (`--query-cache-redis-addr` / `zenith.WithQueryCacheRedisAddr`, HTTP
collections: `--collection-query-cache-redis-addr`) adds a shared tier across processes. It is
off by default — ZENITH stays a library with zero required infrastructure — and any Redis
error (unreachable, timeout, decode failure) degrades to a cache miss, never a `Search` error.
Each collection is namespaced by its own id automatically, so one shared Redis instance never
lets one tenant's cached results leak into another's.

**Opt-in, off by default, each a deliberate trade-off:**
- **Semantic/near-duplicate matching** (`--query-cache-semantic-threshold` /
  `zenith.WithQueryCacheSemanticThreshold(0.97)`): on an exact-key miss, returns the closest
  recently-cached query above this cosine similarity, instead of recomputing. Below a
  conservative threshold this can return a genuinely different query's answer — a
  wrong-answer risk, not just a slowness one, which is why it defaults to `0` (disabled)
  rather than guessing a threshold for you.
- **Adaptive ANN-vs-exact threshold banding** (`--ann-threshold-band-pct` /
  `zenith.WithANNThresholdBand(0.2)`): within this fraction of the configured ANN threshold,
  lets measured rolling-average latency pick the faster of the ANN graph or the exact scan,
  instead of the static threshold alone. This means the same corpus size can take a different
  code path on different runs — predictable-behavior trade-off, so it's off unless you ask
  for it.

See [design/DECISIONS.md](../design/DECISIONS.md) for why generation-in-key invalidation was chosen over
active invalidation, and why each opt-in feature trades a guarantee the base cache keeps.

---

## Observability

`zenith serve --metrics-addr 127.0.0.1:9464` runs a separate `GET /metrics` listener in
[Prometheus exposition format](https://github.com/prometheus/client_golang), alongside either
`--http` or the default gRPC mode. It is disabled (no flag, no listener) by default. The
listener has no auth of its own — collection ids appear in its labels — so a non-loopback
address needs the same `--key` / `--allow-unauthenticated` rule as the main server. Any
Prometheus-compatible scraper works; **[VictoriaMetrics](https://victoriametrics.com/)** (Apache-2.0,
free to self-host; only its separate Enterprise edition is paid) is the recommended backend —
bring it up with `docker compose --profile http --profile metrics up -d` (see
`deploy/victoriametrics/scrape.yml`), then query `zenith_collection_queries_total` at
`http://127.0.0.1:8428/vmui`. OpenTelemetry tracing is a separate, heavier concern, still
planned (ROADMAP P2-8), not required for metrics.

| Name | Type | Labels | Where |
|---|---|---|---|
| `zenith_build_info` | gauge (=1) | `version`, `model` | startup |
| `zenith_http_requests_total` / `..._request_duration_seconds` | counter / histogram | `route`, `code` | every registered HTTP route |
| `zenith_grpc_requests_total` / `..._request_duration_seconds` | counter / histogram | `method`, `code` | gRPC unary + stream interceptor |
| `zenith_collection_queries_total` / `..._query_duration_seconds` | counter / histogram | `collection`[, `outcome`] | `Manager.Search`, per query |
| `zenith_collection_documents` | gauge | `collection` | after create/upsert/delete and on load |
| `zenith_collection_docs_upserted_total` / `..._deleted_total` | counter | `collection` | Upsert / DeleteDoc |
| `zenith_collection_disk_bytes` / `..._wal_bytes` | gauge | `collection` | every `Sweep` (≈1/min), a live directory walk |
| `zenith_collections` | gauge | `state` (`open`/`closed`) | after any open, close, create or delete |
| `zenith_collection_lifecycle_total` | counter | `event` (`created`,`deleted`,`opened`,`closed_idle`,`closed_lru`,`closed_shutdown`) | Manager |
| `zenith_namespace_queries_total` / `..._query_duration_seconds` | counter / histogram | none | ephemeral search, per query |
| `zenith_namespaces_active` / `..._evictions_total` | gauge / counter | none / `reason` | ephemeral namespace lifecycle |
| `zenith_embedding_duration_seconds` / `..._texts_total` | histogram / counter | `op` (`document`,`batch`,`query`) | `InstrumentEmbedder`, HTTP/collections mode only |
| `zenith_query_cache_hits_total` / `..._misses_total` | counter | `tier` (`l1`,`l2`,`semantic`) / none | query-result cache, per search — see "Query result caching" |
| `zenith_errors_total` | counter | `surface` (`http`/`grpc`/`embedder`), `code` | error paths on every surface |
| `zenith_index_documents` | gauge | none | **gRPC `--db` mode only** |

Plus the standard Go runtime and process collectors (`go_goroutines`, `process_resident_memory_bytes`, ...).
Latency histograms use the same exponential buckets everywhere (1 ms to ~8.2 s).

**Known gaps, stated plainly:**
- **WAL/checkpoint activity is not directly observable** — `pkg/zenith` exposes no checkpoint
  counter. `zenith_collection_wal_bytes`'s sawtooth (drops at each checkpoint or close) is the
  proxy.
- **Embedding latency in gRPC `--db` mode is not exported** — that embedder is built inside the
  raw-engine startup path, which has no metrics hook. HTTP/collections mode (`InstrumentEmbedder`,
  wrapped inside the response cache so a cache hit is never counted as inference) is covered.
- **Cardinality**: the `collection` label is bounded by `--max-collections` (default 1000); a
  deleted collection's series are removed immediately (`Manager.Delete` calls
  `metrics.ForgetCollection`), not left to linger.

---

## Project Structure

```
ZENITH/
├── cmd/            zenith (CLI + HTTP), server (gRPC), zenith-mcp, client, libzenith (C library)
├── pkg/zenith/     public Go library
├── internal/
│   ├── core/       index, segment, ann, analysis, ranking, querycache, retrieval, config
│   ├── store/      storage (embedding cache, wal), fsx (fault injection)
│   ├── ai/         embedding (Ollama, API, cache), localembedder (ONNX), modelspec, reranker
│   ├── ingest/     chunk, crawler, fileindex, pdf, image, reconcile, watchlist
│   ├── serve/      server (gRPC), sidecar (HTTP), collections, metrics, activitylog, autostart
│   └── capi/       the C library's calls
├── bindings/       Python and Node
├── design/         decisions, format, evaluation
└── scripts/        asset downloader
```

---

## Configuration

All tunable parameters live in `internal/core/config/config.go`.

| Parameter | Default | Description |
|---|---|---|
| `FuzzyMaxDist` | `2` | Max fuzzy edit distance (FST Levenshtein automaton); with `FuzzyByLength` it applies to words of 6+ letters |
| `FuzzyByLength` | `true` | ≤3 letters exact, 4–5 letters one edit, longer words `FuzzyMaxDist` |
| `RRFConstant` | `20.0` | RRF k value (tuned on MS MARCO dev; plateau k 10–30) |
| `VectorWeight` | `2.0` | RRF weight of the semantic list (lexical list weight is 1.0) |
| `PhoneticWeight` | `0.3` | Phonetic signal blend weight |
| `MaxResults` | `1000` | Internal RRF candidate cap, not a page size |

---

## Build Roadmap

### Phase 1 — Core Foundation ✓
Inverted index, tokenisation, gRPC service, thread-safety, concurrent indexing, binary persistence.

### Phase 2 — Neural Intelligence ✓
Vector store, dot product, cosine similarity, deterministic embeddings, hybrid RRF ranking.

### Phase 3 — Linguistic Mastery ✓
Porter2 stemming, edge n-grams, phonetic matching, fuzzy matching, synonym expansion, FSTs.

### Phase 4 — Storage Engine ✓
Atomic multi-document transactions on the write-ahead log, a persistent content-addressed embedding cache shared by the CLI and servers, and `zenith txn add/remove` on the command line. (An earlier Pebble document journal was retired; old ones are imported once.)

### Phase 5 — Native Embeddings + Library API (current)
- [x] ONNX in-process embeddings — Python sidecar eliminated
- [x] `go:embed` model distribution — no setup step, no network call
- [x] Pure-Go PDF extraction
- [x] `pkg/zenith` library API — `go get` embeddable search
- [x] In-memory mode (`:memory:`)
- [x] v1 → v2 auto-migration on upgrade
- [ ] Benchmark suite (p50/p95/p99 vs Meilisearch/Typesense)

### Phase 6 — Production Observability
Prometheus metrics (done, `--metrics-addr`); OpenTelemetry traces (planned, ROADMAP P2-8); `make dev-stack`.

---

## Contributing

ZENITH is built in public. Issues and PRs are open.

Every component has a clear boundary and a reason to exist. See [design/DECISIONS.md](../design/DECISIONS.md) for the full architectural and strategic reasoning behind every major choice.

---

## For AI agents (Claude Code, Cursor, Codex)

```bash
go install ./cmd/zenith-mcp    # in the clone, see Install above; releases also ship zenith-mcp
zenith-mcp install            # registers ZENITH with Claude Code, Cursor and Codex
```

Several agents may run at once on the same `--collections-dir`: each lets a collection go about a second after using it, and a call that finds it held waits up to 30 seconds.

`zenith-mcp install --client cursor --global` targets one client or the user-wide config. Install also adds a short marked note on when to use ZENITH to `CLAUDE.md` (Claude Code) or `AGENTS.md` (Cursor, Codex); `--no-instructions` skips it, and deleting the block removes it. Your agent then has `upsert_document`, `delete_document`, `search_collection`, `retrieve` (numbered, cited, token-budgeted passages), `read_document`, `get_document`, `list_collections` `list_documents`, with `--allow-dir`, `index_folder`, and with `--allow-remote`, `index_address`.

| Flag (`zenith-mcp` and `zenith-mcp install`) | Meaning |
|---|---|
| `--allow-dir DIR` (repeatable) | Folders `index_folder` may read. Without it the tool is not offered. Links below a folder are refused |
| `--allow-remote` | Offers `index_address`: git repositories and buckets, copied with your own saved logins. Off by default, because whatever the model reads can then ask it to fetch an address |
| `--embedder ollama\|local\|bm25` | Which model reads the text. Left out: the built-in model |

- `index_folder(collection, path)` indexes the text files and PDFs under `path`; run again, it updates changed files and drops deleted ones. Hidden files, dependency folders and links are skipped.
- `retrieve` and `search_collection` name each file passage as `path:first-last` or `path, page N`.
- `read_document(collection, id, start_line?, end_line?, page?, max_tokens?)` reads from the index, so it matches what was cited.

`delete_document` takes `collection` and `id`, deletes that one document, and reports an error if it does not exist. See [AGENTS.md](../AGENTS.md), the [Claude Code skill](../integrations/claude-code/skills/zenith/SKILL.md), the [Cursor rule](../integrations/cursor/zenith.mdc) and [llms.txt](../llms.txt).

## From any language

TypeScript and Python have their own guide, with `index`, `search`, `read` and `remove`: [SDK.md](SDK.md).

```python
import zenith            # pip install zenith-search (Node: npm install zenith-search)
with zenith.open("notes.zdb") as db:
    db.add("a", "Kubernetes operators guide", lang="en")
    print(db.retrieve("how do operators work?")["context"])
```

Other languages load `libzenith` (`go build -buildmode=c-shared ./cmd/libzenith`), a two-function C ABI: `zenith_call(method, json)` and `zenith_free(reply)`.

## License

MIT

## HTTP server (zenith serve --http)

`zenith serve --http :7700` serves ZENITH over HTTP/JSON, so services that are not written in Go
can use its hybrid matching without gRPC code generation.

It also answers the collection calls of the Chroma REST API, v1 and v2: see "Chroma clients".

### Chroma clients

Collections are also reachable through Chroma's API, checked with the `chromadb` 3.5.0 JavaScript client and
the `chromadb-client` 1.5.9 Python client: create, get, list and delete a collection, then `add`, `upsert`,
`update`, `get`, `query`, `delete` and `count`.
There is one tenant (`default_tenant`) and one database (`default_database`), names are lowercase
(a collection's id is its name over v1 and a UUID made from the name over v2), and with `--key` the client sends it as the `x-chroma-token` header.

Your existing embedding function works. Chroma's JavaScript client embeds a query itself and sends only the
vector, so ZENITH keeps the vectors sent with `add` and `upsert` (in `chroma.vectors` in the collection's
folder) and ranks a vector query against them by cosine, as Chroma does. That is meaning search only, with
your model: ZENITH's keyword, typo and sound-alike matching needs the words.

To get ZENITH's own ranking, send the words instead. A client that can send `query_texts` does that already.
With the JavaScript client, give the collection this embedding function, which puts the text into the vector
for ZENITH to read back (documents are then found by ZENITH's embedder):

```js
import { ChromaClient } from "chromadb";

const enc = new TextEncoder();
const zenith = { generate: async (texts) => texts.map((t) => [...enc.encode("zenith:" + t)]) };

const client = new ChromaClient({ host: "127.0.0.1", port: 7700 });
const docs = await client.getOrCreateCollection({ name: "docs", embeddingFunction: zenith });
await docs.add({ ids: ["a"], documents: ["The refund window is thirty days."] });
await docs.query({ queryTexts: ["how long do refunds take"], nResults: 3 });
```

`add` needs `documents`: vectors without text are refused. A vector query skips documents stored without a
vector, or changed since through another route, and is refused if nothing stored has a vector of its size.
Not supported: `where_document` (`whereDocument`), `ids` on `query`, renaming a collection, stored collection metadata or configuration, and returning
embeddings. `distances` are cosine distances for a vector query, and `1 - score` (a ranking aid) for a text one.
`add` of an existing id replaces it.

### Ephemeral namespaces (/v1/ns/*)

The `/v1/ns/*` routes are a per-request namespace mode for classify-and-discard workloads: each
`PUT` builds a short-lived, in-memory index, you run a batch of explained queries against it, and
it is dropped on `DELETE`, after 10 idle minutes, or by LRU. Nothing is written to disk.

Analysis is Unicode-aware (Devanagari matras, nukta and ZWJ folding), and `--synonyms` can bridge
romanised and native-script forms (e.g. `paani <-> water`). Retrieval quality on human-written
Hinglish/Devanagari text has not been benchmarked yet (ROADMAP Deferred backlog item J).

| Route | Purpose |
|---|---|
| `GET /healthz` | version, embedding model id (e.g. `gte-small`, `deterministic` or `none`), synonyms hash |
| `PUT /v1/ns/{ns}/docs` | build (or replace) a namespace from `{"docs":[{"id","text"}]}` |
| `POST /v1/ns/{ns}/search` | many queries at once with `explain`: raw BM25, cosine, and per-term exact / synonym / fuzzy hits with character spans; optional `"filter"` restricts to matching attrs — see "Metadata filtering" |
| `GET /v1/ns/{ns}/suggest`, `GET /v1/ns/{ns}/facets` | completions and attribute counts for a namespace |
| `DELETE /v1/ns/{ns}` | drop a namespace (idle namespaces also expire after 10 min; max 200, LRU) |

Flags:
- `--key` (or `ZENITH_KEY`) requires `X-Zenith-Key` on `/v1/*`.
- `--synonyms file` adds query-time bridges such as `paani <-> water`.

Request bodies are capped at 1 MB, and the sidecar never logs document or query text. Explain signals are
absolute. The fused `Score` is relative to the result set, so never threshold on it.

The native routes are described in [openapi.json](openapi.json), for generating a client.

### Browsers (CORS)

No web page may call the server unless you name its origin, and then only a server with a key:

```bash
zenith serve --http :7700 --key "$ZENITH_KEY" --cors-origin https://app.example.com
```

The flag repeats; there is no wildcard. A page still has to send the key, so anyone who can open that
page can read it: give a browser a collection's own key, never the admin key.

### Queries and filters over HTTP

Both search routes take `{"queries":[{"id","text"}]}`, answering `{"results":{id: ...}}`, or one
`{"query":"..."}`, answering that query's `{"query_terms","hits"}` itself.

A `"filter"` on search and retrieve is either the simple form the SDKs use, where every field must
match, `{"tenant":"acme","lang":["en","hi"],"year":{"gte":2020},"status":{"not":"draft"},"owner":{"exists":true}}`,
or the operator form under "Metadata filtering", told apart by its `"op"` key.

### Persistent collections (/v1/collections/*)

Unlike ephemeral namespaces, a collection is a durable, named, multi-tenant index: each one is its
own `pkg/zenith` DB under `--collections-dir` (default `~/.zenith/collections`), written through
the library's WAL, so an acknowledged write survives a kill. A collection is lazily opened on first
use, idle-closed after `--collection-idle-close` (default 10m) or LRU-evicted past
`--collection-max-open` (default 64) to bound memory and file descriptors, and reopens
transparently on the next request — it is **never deleted automatically**; only
`DELETE /v1/collections/{id}` removes one.

Auth is two-layered: `--key` (`ZENITH_KEY`) is the **admin key**, used to create, list, delete and
rotate collections. Each collection also gets its own **collection key**, generated at `POST
/v1/collections` and shown only then (and again on rotate) — it is stored only as a SHA-256 hash.
Either the admin key or a collection's own key authorizes that collection's document and search
routes (`X-Zenith-Key`, same header as the ephemeral routes); a wrong or missing key gets 401 even
for a collection that doesn't exist, so a non-admin caller can never probe which ids are taken.

| Route | Auth | Purpose |
|---|---|---|
| `POST /v1/collections` | admin | create `{"id","max_docs","max_body_bytes"}` (only `id` required) → `{"id","key","embedder",...}`, the key shown once |
| `GET /v1/collections` | admin | list every collection's `Info`, sorted by id |
| `DELETE /v1/collections/{id}` | admin | delete permanently |
| `POST /v1/collections/{id}/rotate-key` | admin | replace the collection's key; the old one stops working immediately |
| `PUT /v1/collections/{id}/docs` | admin or collection | upsert `{"docs":[{"id","text","attrs"}]}` (1..1000 by default); never replaces the collection, unlike ephemeral `PUT` |
| `GET /v1/collections/{id}/docs/{doc}` | admin or collection | fetch one document's original text |
| `DELETE /v1/collections/{id}/docs/{doc}` | admin or collection | delete one document |
| `POST /v1/collections/{id}/search` | admin or collection | same request/response shape as ephemeral search, with `"filter"` support; each hit also has `"text"`, the passage that matched |
| `POST /v1/collections/{id}/retrieve` | admin or collection | `{"query","max_tokens","diversity","min_relevance","max_per_source","filter"}` → `{"context","citations","tokens","truncated"}`: passages for a prompt. Each citation is `{"n","id","source","text","relevance","start_line","end_line","page","attrs"}`; lines and page are null where the passage has none. Use `text` rather than cutting up `context`, which a document containing `[2]` can mislead. `min_relevance` omitted keeps passages whose relevance is at least 0.3 of the best one, and returns nothing when the best is below 0.05; a positive value replaces that with an absolute bar, `-1` keeps every candidate. `max_per_source` caps the passages cited from one document; omitted means 1, negative is no limit |
| `POST /v1/collections/{id}/ingest` | admin or collection | add an uploaded PDF or image (multipart field `file`) |
| `GET /v1/collections/{id}/suggest`, `GET /v1/collections/{id}/facets` | admin or collection | completions and attribute counts |
| `GET /v1/collections/{id}/stats` | admin or collection | `Info` plus a live `disk_bytes`/`wal_bytes` walk |

Defaults: 1000 collections, 1,000,000 documents and 8 MiB request body per collection, 1000 docs
per upsert batch, 100 results per search. Each is overridable per collection at creation
(`max_docs`, `max_body_bytes`) or server-wide (`--max-collections`, `--collection-max-docs`,
`--collection-max-open`, `--collection-idle-close`).

Each collection gets its own query-result cache automatically (in-process L1, on by default —
see "Query result caching"). `--collection-query-cache-redis-addr` points every collection at a
shared Redis L2 instead; each collection is namespaced by its own id on that shared Redis, so
they never see each other's cached results.

**Capacity planning, measured (2026-10-08), not guessed:** a freshly started server with the
bundled model loaded and zero collections open costs about **130-160 MB** (working set / private)
— essentially the fixed cost of the one ONNX embedder shared by every collection and namespace in
the process. Opening and seeding 200 small collections (20 tiny documents each) raised that by
roughly **75-80 MB total, about 0.4 MB per open collection** — small relative to the fixed
embedder cost. That means `--collection-max-open`'s default (64) is cheap on its own; the number
of *distinct tenants open at once* matters far less than the fixed embedder footprint, for small
collections. A tenant with thousands of documents costs proportionally more (segments, WAL, and
the ANN graph once a collection is large enough to use it) — this number does not extend to that
case. Also still unmeasured: the 1M-document scale question.

Concurrent query throughput was also measured for the first time (ROADMAP item K/L):
with the real ONNX embedder, many clients repeatedly searching the same popular query scale to
roughly **900-1400 QPS** depending on client/tenant count (query-result caching turns repeats
into cache hits); every query being genuinely unique instead caps out around **100 QPS**
regardless of concurrency — a single shared inference lock, not per-tenant contention. Plan
capacity around the shared embedder, not around collection count.

**Crash semantics:** a SIGKILL skips the graceful-shutdown checkpoint, but every write that
returned 200 was already fsynced to that collection's WAL and replays on the next lazy open — no
acknowledged write is lost. The collection's own `doc_count` may be a conservative overcount after
a crash (reported as `"doc_count_exact": false` until the next successful write), never an
undercount.

```bash
docker build -t zenith .
docker run --rm -p 127.0.0.1:7700:7700 -e ZENITH_KEY=change-me -v zenith-data:/home/zenith zenith serve --http :7700 --bind 0.0.0.0
```

## Docker demo (CLI + gRPC, persistent)

The single-container snippet above runs the HTTP server (ephemeral namespaces are in-memory by
design; persistent collections live under `~/.zenith/collections` in the volume).
`docker-compose.yml` instead builds an image with OCR support
(`-tags ocr`, Tesseract) and a `zenith-client` test-suite binary, backed by a named volume so the
index survives container restarts:

```bash
./demo/run.sh
```

walks through, against the real persistent engine: mixed-format ingestion (`.txt`/`.md`/`.csv`/
`.json`/`.log`/images) with per-file metadata attrs, typo tolerance, out-of-domain semantic
search, metadata-filtered search, an OCR'd image hit, cross-encoder reranking (before/after),
the `labse` multilingual model against a separate index, and a SIGKILL of the running server
followed by a check that the index files it had open still return byte-identical results and pass
every segment checksum. Demo documents live in `demo/corpus/`.

**What section 8 does and does not show.** It shows that segments already committed to disk
survive a SIGKILL of a process holding them open: segments are immutable and fsynced before the
manifest points at them. It does *not* show that writes sent to `zenith serve` over gRPC survive a
SIGKILL — that server keeps new writes in memory and saves them only on graceful shutdown.
Write-ahead-logged durability, where every acknowledged write survives a kill, is a property of
the Go library (`pkg/zenith`), exercised by hard-kill loops and simulated power-loss sweeps
(ROADMAP risk 6).

**Validated end-to-end, 2026-10-03** (`docker compose build` + all 8 scripted sections, Docker
Desktop on Windows): typo tolerance and the out-of-domain "heart attack symptoms" → cardiac-notes
query both land correctly; the OCR'd PNG surfaces for a query whose text exists only inside the
scanned image; `--rerank` sharply separates the one relevant document (score 0.998) from the rest
(0.000); the `labse` index's "capital of France" query ranks `french.txt` first ahead of the other
four languages; and the original section 8 (the `zenith-client` diagnostic before and after a
SIGKILL) showed identical results — **but that was not evidence of crash recovery**: the
diagnostic re-indexes its own five documents on every run, so the post-kill run rebuilt exactly
what was being compared. Section 8 was rewritten to compare the saved index directly (above).
On Windows, running it from Git Bash/MSYS requires `MSYS_NO_PATHCONV=1` (already set inside
`demo/run.sh`) so paths like `/home/zenith/corpus/...` reach the container unmangled.

**Real-world Hindi accuracy check, 2026-10-03** (not part of `demo/run.sh`, run ad hoc in the
same container): three live Hindi Wikipedia articles (Taj Mahal, Cricket, Himalaya) were fetched
and indexed alongside the existing one-sentence `hindi.txt`, then queried with English prompts
that share no vocabulary with the Devanagari text — so only the `labse` vector pass can match,
not the lexical/BM25 pass that quietly helps the "capital of France" query above (it shares the
literal word "France"). Initial result: **1 of 4 queries ranked the right document first (25%),
3 of 4 landed it in the top 3 (75%)**; the cricket query never surfaced `cricket.txt` in the top
3 at all.

Root-caused and partially fixed the same day: `labse`'s ONNX export only exposes raw
`last_hidden_state` with no pooling head, so this was initially CLS-pooled directly — a raw
`[CLS]` vector without its trained projection is known to be anisotropic (near-identical cosine
similarity regardless of topic, which matched the 0.08–0.14 scores observed here). Rather than
guess at a pooling strategy, `sentence-transformers/LaBSE`'s own module config was checked
directly: `1_Pooling/config.json` confirms CLS pooling is correct, and the actual missing piece
is `2_Dense` — a small (2.4 MB) trained `Linear(768,768)+Tanh` projection saved separately from
the base model. `Spec.DenseURL` (`internal/ai/modelspec`) now fetches it via `zenith models pull
labse` and `internal/ai/localembedder` applies it after CLS pooling, reconstructing the real
sentence-transformers pipeline instead of approximating it. This closed the anisotropy problem
for same-language retrieval: `TestMultilingualSmoke`'s correct-passage similarity scores went
from compressed near-threshold values to a properly spread 0.32–0.72 across all five languages.

It did **not**, however, change the 4-query English→Hindi zero-shared-vocabulary benchmark
above — mean pooling and the correct trained-projection reconstruction both reproduced the exact
same 1/4 top-1, 3/4 top-3 result as the original raw-CLS baseline, with cricket.txt still never
reaching the top 3. Three different, individually well-justified pooling/projection strategies
converging on identical aggregate accuracy is itself informative: it indicates the ceiling here
is the frozen, int8-quantized embedding model's cross-lingual alignment quality on a small
(8-document), deliberately adversarial corpus with several unrelated-language distractors — not
an implementation bug. Honest
takeaway: `labse` is solid for same-language/curated retrieval (now backed by the real trained
projection, not a workaround) and for single-document demo queries, but arbitrary zero-shared-
vocabulary cross-lingual retrieval at this corpus scale should not be oversold.

