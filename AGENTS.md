# AGENTS.md

Guidance for AI coding agents (Codex, Cursor, Claude Code and others). First: changing this repository. Last: [using ZENITH as a tool](#using-zenith-as-your-memory-and-search-tool).

ZENITH is a Go library for hybrid search (keyword, typo, phonetic, semantic) in one local index, served by a CLI, an MCP server, HTTP, gRPC and a C library that the Python and Node packages load. Module: `github.com/shramanb113/ZENITH`.

Also read: [CLAUDE.md](CLAUDE.md) (architecture), [GLOSSARY.md](GLOSSARY.md) (vocabulary), [CONTRIBUTING.md](CONTRIBUTING.md) (setup, pull requests).

## Layout

| Path | What is there |
|------|---------------|
| `pkg/zenith` | public Go library; every surface opens the index through it |
| `internal/core/index` | engine: lexical and vector passes, fusion, segments layering, flush, compaction |
| `internal/core/segment`, `ann` | on-disk segment format; HNSW graph |
| `internal/core/analysis`, `ranking`, `relevance`, `config` | tokenising and fuzzy match; BM25 and RRF; relevance score; tuning knobs |
| `internal/core/chunkid`, `querycache`, `retrieval` | chunk id format; query cache; multi-index fan-out |
| `internal/ai` | `embedding` (remote models, cache), `localembedder` (ONNX), `modelspec`, `reranker`, `gpu`, `assetfetch` |
| `internal/ingest` | `files`, `chunk`, `pdf`, `image`, `crawler`, `reconcile`, `fileindex`, `watchlist` |
| `internal/store` | `storage/wal` (write-ahead log), `storage` (embedding cache), `legacyimport`, `fsx` (fault injection) |
| `internal/serve` | `server` (gRPC), `sidecar` (HTTP), `collections`, `webui` (dashboard), `boot`, `filterform`, `metrics`, `activitylog`, `autostart` |
| `internal/capi` | the JSON API behind the C library |
| `internal/thirdparty/pdf` | vendored PDF reader |
| `cmd/zenith`, `zenith-mcp`, `server`, `client` | CLI (includes `serve`: HTTP and gRPC), MCP server, gRPC server, example client |
| `cmd/libzenith` | C library exports `zenith_call` and `zenith_free` |
| `cmd/zenith-assets` | downloads the built-in model and ONNX Runtime to `~/.zenith` |
| `bindings` | `python`, `node`, `mcp-npm` (npm launcher), `langchain`, `ai-sdk`, `mastra` |
| `integrations`, `skills` | setup files for Claude Code, Codex, Cursor |
| `internal/proto`, `gen/go` | gRPC schema and its generated Go |
| `reference` | user docs: `REFERENCE.md`, `SDK.md`, `EMBEDDERS.md`, `openapi.json` |
| `design` | `DECISIONS.md`, `FORMAT.md`, `EVAL.md`, `QUERYCACHE.md`, `HARD_PROBLEMS.md` |
| `bench` | benchmarks, **a separate Go module** |
| `scripts`, `examples`, `demo`, `deploy`, `site` | asset download and notices; examples; demos; monitoring; website |

## Build and test

CGo off needs only Go (version in `go.mod`) and gives keyword-only search. CGo on needs gcc or clang and the model files. Both are supported and run in CI.

Linux and macOS:

```bash
CGO_ENABLED=0 go test ./...
go run scripts/download_assets.go        # once, before CGo builds
CGO_ENABLED=1 go test ./...
CGO_ENABLED=1 go test -race ./internal/core/index/ ./pkg/zenith/
```

Windows (PowerShell; gcc from MSYS2 UCRT64 at the usual path):

```powershell
$env:CGO_ENABLED = "0"
go test ./...
$env:PATH = "C:\msys64\ucrt64\bin;$env:PATH"
go run scripts/download_assets.go
$env:CGO_ENABLED = "1"
go test ./...
```

Before you finish: `gofmt -l .` prints nothing for files you touched, and `go vet ./...` is clean.

Bindings load a library built from this checkout (`libzenith.so`, `.dylib` or `.dll`):

```bash
CGO_ENABLED=1 go build -buildmode=c-shared -o libzenith.so ./cmd/libzenith
export ZENITH_LIB="$PWD/libzenith.so"
(cd bindings/python && python -m unittest discover -s tests -t .)
(cd bindings/node && npm install && npm test)
(cd bindings/langchain && npm install && npm test)   # same for ai-sdk and mastra
```

Other suites:

- `bench`: `cd bench` then `go test ./...` (`go test ./...` at the root skips it).
- Ranking changes: `ZENITH_RELEVANCE_GATE=1 go test ./pkg/zenith/ -run TestRelevanceGate -v` (CGo), and `go test ./internal/core/index/ -run TestLexicalLatencyGate -v`. Report Recall@10 and latency before and after.
- gRPC schema: after editing `internal/proto/document.proto`, regenerate (needs `protoc`, `protoc-gen-go`, `protoc-gen-go-grpc`):

```bash
protoc -I internal/proto --go_out=gen/go/zenithproto --go_opt=paths=source_relative --go-grpc_out=gen/go/zenithproto --go-grpc_opt=paths=source_relative internal/proto/document.proto
```

## To change X, edit here

| Change | Edit | Test with |
|--------|------|-----------|
| A search or retrieve option | `pkg/zenith` (`options.go`, `zenith.go`, `retrieve.go`), then the surfaces below that should offer it | `pkg/zenith` tests |
| ...CLI flag | `cmd/zenith/search.go`, `flags.go` | `go test ./cmd/zenith` |
| ...MCP argument or tool | `cmd/zenith-mcp/tools.go`, `folder.go`; agent wording in `instructions.go` | `go test ./cmd/zenith-mcp` |
| ...HTTP field or route | `internal/serve/sidecar` (`search_opts.go`, `sidecar.go`, `collections_http.go`) and `reference/openapi.json` | `go test ./internal/serve/sidecar` |
| The `zenith ui` dashboard | `internal/serve/webui` (server), `webui/app` (model and view; after editing run `go generate ./internal/serve/webui/app` and commit the `*_gothic.*` files) | `go test ./internal/serve/webui/... ./cmd/zenith` |
| ...gRPC field | `internal/proto/document.proto`, regenerate, `internal/serve/server/server.go` | `go test ./internal/serve/server` |
| ...C library and SDKs | `internal/capi`, then `bindings/python/zenith/__init__.py`, `bindings/node/index.js` and `index.d.ts` | `go test ./internal/capi`, binding tests |
| Ranking | `internal/core/ranking`, `internal/core/index/search.go`, `pkg/zenith/relevance.go` | gates above, `design/EVAL.md` |
| Tokenising, typos, phonetics | `internal/core/analysis` | its tests, latency gate |
| How files are read or split | `internal/ingest` (`files`, `chunk`, `pdf`) | `go test ./internal/ingest/... ./pkg/zenith` |
| A local model | `internal/ai/modelspec`, `localembedder` | `go test ./internal/ai/...` (CGo) |
| Ollama or API embedding | `internal/ai/embedding/remote.go` | `go test ./internal/ai/embedding` |
| On-disk format, WAL | `internal/core/segment`, `internal/core/index`, `internal/store/storage/wal`; read `design/FORMAT.md` first | golden, crash and power-loss tests in `index` and `pkg/zenith` |

## Invariants

- A change is written to the write-ahead log before it is applied. The embedding cache is never the source of truth.
- A format change needs a migration from the previous version and a golden-file test. Never edit files under `testdata/golden-*`.
- An index records its embedding model and refuses another. Whatever changes a model's vector for a text (prefix, server, window) must change its cache identity.
- Caller ids cannot contain `||`; it is reserved for passage ids.
- API keys are read from `ZENITH_EMBED_API_KEY` or passed in Go code; never a CLI flag, a C API option, a file or a log line.
- `zenith-mcp` stdout carries only protocol messages; log to stderr.
- A panic must not cross the C boundary or end the host process. A `recover` in a caller does not cover a goroutine it starts: each goroutine that runs caller code needs its own.
- No telemetry. Auth, quotas and metrics belong in `cmd/` and `internal/serve`, not `pkg/zenith`.

## Gotchas

- Without the downloaded assets a CGo build still compiles, but reads the model from `~/.zenith`; if tests behave as keyword-only, check `DB.Semantic()`.
- Go files are LF even on Windows (`.gitattributes`).
- Tests that start servers must not use the user's embedding cache: redirect `LocalAppData`, `XDG_CACHE_HOME` and `HOME` to a temp directory.
- Package versions under `bindings/` and in `server.json` move together; the release tag must match `bindings/node`.
- Pull requests must fill in `.github/PULL_REQUEST_TEMPLATE.md`; CI checks it.

## Using ZENITH as your memory and search tool

Run `zenith-mcp install` once. It registers an MCP server named `zenith` with Claude Code, Cursor and Codex. Then:

- Index a folder of code or documents: `index_folder` (collection, path). Offered only when the server was installed with `--allow-dir`. It answers once the files are searchable; writes to that collection wait until the background pass ends. On Windows with a graphics card, `zenith-mcp gpu-setup` makes indexing faster.
- Read more around a cited passage: `read_document` (collection, id, start_line, end_line).
- Store a fact or note: `upsert_document` (collection, id, text, optional attrs). The collection is created on first use.
- Remove one that is wrong or out of date: `delete_document` (collection, id).
- Find something: `search_collection` returns ids and scores.
- Answer a question from stored text: `retrieve` returns numbered passages within a token budget, duplicates removed, with a Sources list naming file and lines. Cite the `[n]` numbers.
- Narrow by metadata with `filter`, e.g. `{"op":"eq","field":"tenant","value":"acme"}`.

Search tolerates typos and matches by sound, so do not "clean" a query before sending it.

Libraries: Go `pkg/zenith`, TypeScript and Python ([reference/SDK.md](reference/SDK.md)), any language through `libzenith` (`cmd/libzenith`).
