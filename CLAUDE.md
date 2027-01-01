# CLAUDE.md

This file provides guidance to Claude Code (claude.ai/code) when working with code in this repository.

## Commands

```bash
# Build everything
go build ./...

# Run the gRPC server (port :8080)
go run ./cmd/server

# Run all tests
go test ./...

# Run tests for a single package
go test ./internal/core/ranking/...
```

Vector search uses an in-process ONNX embedder (`internal/ai/localembedder`) — a release build ships the model inside the binary via `go:embed` (a build without the downloaded assets reads it from `~/.zenith`), so no separate sidecar process is needed. It requires `CGO_ENABLED=1` and a C compiler (MinGW-w64 on Windows, gcc on Linux/macOS); without CGo the engine falls back to a deterministic hash-based embedder (`embedding.NewDeterministicEmbedder`), which degrades semantic search to non-semantic but keeps lexical (BM25/n-gram/fuzzy) search fully working.

On Windows x64 indexing can also run on a graphics card (`internal/ai/gpu` fetches the DirectML runtime and an fp16 model, `internal/ai/localembedder/gpu*.go` runs it in batches; a library that will not load falls back to the CPU). Queries always use the CPU. Remote embedders share requests and a 429 pause (`internal/ai/embedding/batch.go`, `remote.go`); `AddDir` adds `DB.IndexWorkers()` files at once. `ContextWithoutSentenceVectors` makes files searchable first; `zenith-mcp` `index_folder` adds the sentence vectors in the background (`internal/serve/collections`). `Retrieve` with `MaxPerSource == 1` ranks each file once.

The gRPC server loads the index from `zenith.db` on startup and saves it on graceful shutdown (SIGINT/SIGTERM).

## Repository layout

```
cmd/        binaries: zenith (CLI+HTTP), server (gRPC), zenith-mcp, client
pkg/zenith  the public Go library — the one supported way to open an index
internal/
  core/     search engine: index, segment, ann, analysis, ranking, querycache, retrieval, config
  store/    persistence: storage (Pebble journal, embedding cache + wal), fsx (fault injection)
  ai/       models: embedding, localembedder (ONNX), modelspec, reranker
  ingest/   file extraction: pdf, image, crawler, fileindex, watchlist
  serve/    network surfaces: server (gRPC), sidecar (HTTP), collections, metrics, activitylog, autostart
design/     long-form design docs: DECISIONS, FORMAT, QUERYCACHE
bench/ demo/ scripts/ deploy/   tooling, kept out of the library import graph
```

 
## Architecture

ZENITH is split into two independent engine layers that are wired together in `cmd/server/main.go`:

### 1. Storage Engine (`internal/store/storage/storage_engine.go`)

> **Update (2026-12):** `cmd/server` and `zenith serve` (gRPC) no longer wire the engine and a Pebble journal by hand. They open `pkg/zenith` (`internal/serve/boot.OpenDB`), whose write-ahead log is the single durability path for those servers, and `internal/serve/server` depends on the narrow `server.Store` interface that `*zenith.DB` satisfies. Pebble's only job there is the embedding cache (`storage.EmbeddingCache`, a cache-only store). On first start `internal/store/legacyimport` drains an old `./data/pebble` journal into the DB once and renames it to `*.imported`. The Pebble document journal described below is still used by the CLI's raw-engine commands (`zenith index/search/txn/watch`, `--storage-dir`) and nowhere else.

A thin wrapper around [`github.com/cockroachdb/pebble`](https://github.com/cockroachdb/pebble) (CockroachDB's embedded LSM key-value store) for `cmd/server`'s and `cmd/zenith`'s raw-engine path:

- **`DocumentJournal`** — `Put`/`Delete` durably record every document mutation (one Pebble `Set`/tombstone-envelope write with `pebble.Sync`, forcing an fsync) before the caller applies it to the in-memory index. A one-byte envelope (`journalOpPut`/`journalOpDelete`) is prefixed onto every value because Pebble's public iterators silently skip real tombstones — relying on "absent from iteration means deleted" would lose delete-since-last-save information across a restart.
- **`Txn`** (`NewTxn`, wrapping a `pebble.Batch`) — atomic multi-document commits: one fsync, every key visible together or none are. `index.Engine.AddTransaction`/`RemoveBatch` use this for real multi-document ACID transactions, the one capability nothing in ZENITH had before this.
- **`Replay`** — an ordered full-keyspace iteration used for startup recovery (replaces the old WAL-record-buffer `Records()`). **`Snapshot`/`Prune`** bound journal growth: snapshot the journal right before a segment `Save()`, prune exactly those keys once `Save()` succeeds (never "everything now," which would race concurrent writes).
- **Persistent embedding cache** — a second, separate Pebble instance (`<Dir>/embcache`) backs `GetEmbedding`/`PutEmbedding`, keyed by `embedderIdentity + domain('D'|'Q') + sha256(text)[:16]`. Deliberately not sharing the document journal's keyspace: journal keys are raw caller-supplied document IDs with no reserved prefix, so sharing one keyspace would risk a caller ID colliding with a reserved cache-key prefix. Writes use `pebble.NoSync`, not `pebble.Sync`: this cache is never the source of truth, so a lost entry after a crash costs one re-embed, not data loss. Wired as an optional second tier beneath `internal/ai/embedding.CachingEmbedder`'s in-memory LRU (`SetPersistentCache`, duck-typed `PersistentEmbedCache`/`PersistentCacheSetter` interfaces — `internal/ai/embedding` never imports `internal/store/storage`) in both `cmd/server` and `cmd/zenith` (2026-10-09).
- **Who shares it** — the CLI, `zenith serve`, `zenith-mcp` and the SDKs' C library all use `storage.DefaultEmbeddingCacheDir()` through `storage.SharedEmbeddingCache`, which opens on first use and closes after 2 s idle; while another process holds it, lookups miss and writes are dropped. Sentence and sentence-group vectors go there too (`CachingEmbedder.EmbedScratch`, its own in-memory LRU). `pkg/zenith` takes a cache with `WithEmbeddingCache`.
- **Journal format v2** — document journal values (`internal/core/index/journal.go`) carry the embedding vector alongside text and attrs, not just text and attrs. A replay (crash recovery, or `cmd/zenith` reopening the same `--storage-dir`) applies the carried vector directly instead of re-embedding; legacy v1/plain-text entries (no vector) still fall back to re-embedding, unchanged (2026-10-09).

Earlier versions of this file described a hand-built WAL→MemTable→SSTable→Bloom-filter→leveled-compaction pipeline with its own FST. That code was never load-bearing — nothing read SSTables back, and its FST duplicated `index.Engine`'s own already-working one — and was replaced with Pebble (2026-10-08). `index.Engine` owns its own FST entirely (`internal/core/analysis/fst.go`, fed by its live vocabulary, persisted via `SetFSTPath`) — the storage engine does not maintain a vocabulary or FST at all. `internal/store/storage/wal` (the standalone package, distinct from the now-deleted `storage_engine.go` WAL usage) is unrelated and untouched: `pkg/zenith` uses it directly and independently for its own checkpointing.

### 2. Index Engine (`internal/core/index/engine.go`)

The search orchestrator — owns all sub-indexes and the scoring pipeline:

- **Layers** — the index is a stack of immutable, memory-mapped **segments** (`internal/core/segment`, wiring in `internal/core/index/layers.go`) plus a small mutable in-memory **delta** (the maps in `InvertedIndex`, `VectorStore`, `PhoneticIndex` and the BM25 stats). A document is live in exactly one place; replacing or removing a segment document marks its row dead in a per-segment bitset and records the deletion for the next flush. Search reads the delta and every segment through `eachFragDoc` / `eachPhonDoc` / `eachVector`, so results are identical to a single in-memory index (enforced by `layers_test.go`).
- **InvertedIndex** — the delta's postings lists keyed by edge n-gram fragments and Soundex phonetic codes (segments hold the same data, delta-varint compressed)
- **VectorStore** — document and word vectors stored as float16 to halve memory; magnitudes cached separately
- **PhoneticIndex** — Soundex buckets for phonetic matching
- **Fuzzy lookup** — a Levenshtein automaton walking the FST (`internal/core/analysis/fst.go`, cost ∝ matches). `analysis.BKTree` is only a lazily-built fallback (edit distance above 3, or FST not built yet). Allowed edit distance scales with word length when `Config.FuzzyByLength` is set — see Configuration

**Add pipeline** (per document): `Analyzer.Analyze` → embed (in-process ONNX call via `internal/ai/localembedder`) → write postings to the delta's InvertedIndex + PhoneticIndex + BM25. (The BK-tree is built lazily.)

**Search pipeline**: lexical pass (capped n-gram prefixes + phonetic + FST fuzzy) → vector pass (exact dot-product scan below `WithANNThreshold` docs, default 20k; HNSW graph in `internal/core/ann` above it — persisted as the `<db>.ann` sidecar, see "Frozen layer, checkpoints, ANN sidecar" below) → `rankAndFuse` (RRF + BM25 tiebreak) → neural expansion if results are absent or weak

### 3. Analysis (`internal/core/analysis/`)

`StandardAnalyzer`: regex tokenise (camelCase-aware) → lowercase → stop-word filter → Snowball Porter2 stem → FST prefix-resolve. `Segment()` (`internal/core/analysis/segment.go`) splits Han/Hiragana/Katakana/Hangul characters one span per character — those scripts carry no whitespace between words, so a whole sentence would otherwise become one oversized token; no dictionary segmenter is used (none is in go.mod). Other non-ASCII scripts (Devanagari, Arabic, ...) are whitespace-delimited already and stay one span per run, matras/marks attached via `isWordRune`. Thai (or any other script needing real dictionary segmentation) is a known, documented gap, not built.

`Analyze()` is for indexing. `AnalyzeQuery()` additionally adds prefix-completed terms (`RESOLVED`) and synonyms (`SYNONYM` built-in, `USER_SYNONYM` from `--synonyms`) — never call it during indexing. Search weighs each: typed and completed words 1, user synonyms 0.4, built-in synonyms `Config.SynonymWeight`, which is **0 (off) by default** (no measured benefit). A term weighted below 1 is not typo-matched, and Explain uses the same weights as search.

### 4. Ranking (`internal/core/ranking/`)

- `RRFRanker` — Reciprocal Rank Fusion (k = `Config.RRFConstant`, default 20); input slices are copied before sorting to avoid caller mutation
- `BM25Scorer` — used as tiebreaker when RRF scores are within epsilon (1e-6)

### 5. Embedding (`internal/ai/embedding/`, `internal/ai/localembedder/`)

**Primary: Ollama.** `nomic-embed-text` served by Ollama (`ollama pull nomic-embed-text`; `--embedder ollama --ollama-url --ollama-model`, `zenith.WithOllama`). The other remote choice is an OpenAI-compatible API (`--embedder api --embed-url --embed-model`, `zenith.WithAPIEmbedder`); the binaries read its key only from `ZENITH_EMBED_API_KEY`, and it is never written to disk. `zenith-mcp` uses `--embed-url`/`--embed-model` for both; `cmd/server` uses `ZENITH_EMBEDDER`, `ZENITH_EMBED_URL`, `ZENITH_EMBED_MODEL`. Both are in `internal/ai/embedding/remote.go`. A failing remote model is an error, never a fall back; the index records it. CLI commands given no `--embedder` follow a recorded Ollama model (`followOllamaIndex`); an API index needs its flags every time. The watcher retries files that failed with `ErrRemote`.

**Fallback (used when nothing is chosen): the bundled model.** `localembedder` is an in-process embedder running a registered ONNX model (`internal/ai/modelspec`: `gte-small` — the bundled default, chosen on measured out-of-domain hybrid quality —, `all-MiniLM-L6-v2`, `bge-small-en-v1.5`, all 384-dim, int8, sharing the bert-base-uncased WordPiece vocab; plus `labse` and `distiluse-multilingual`, opt-in multilingual — see below) via ONNX Runtime. With `CGO_ENABLED=1` the tokenizer vocab is always compiled into the binary (`bundle_cgo.go`); the bundled model (named by `assets/model.id`) and the platform-specific ONNX Runtime library are compiled in **only when they are in `assets/` at build time** (`lib_*.go`), and are then extracted to a temp directory on first use. A build without them, such as any build from the Go module, reads them from `~/.zenith` (`zenith-assets` or `zenith models pull` puts them there; `assets.go`). A no-CGo binary carries none of it and stays ~22 MB. Other registry models load from `~/.zenith/models/<id>/model.onnx` (`zenith models pull`, `--model`, `zenith.WithModel`). The model files are gitignored: `go run scripts/download_assets.go [-model id]` fetches them (and CI does so for its cgo legs). An index records `onnx:<id>` and refuses a different model; the CLI follows the model recorded in the index. Requires `CGO_ENABLED=1` and a C compiler.

`Spec.HiddenDims` lets a model's final output size (`Dims`, what's recorded in the index header) differ from its transformer's native hidden size — needed when `DenseURL` points at a non-square projection (distiluse-multilingual: 768 hidden -> 512 output) rather than a square one (LaBSE: 768 -> 768); zero means "same as Dims," so every model without this need is unaffected. `Spec.NoTokenTypeIDs` is true for DistilBERT-family models, whose ONNX graph has no `token_type_ids` input at all (unlike BERT) — offering one makes onnxruntime refuse the run ("Invalid input name"); `internal/ai/localembedder/model.go`'s session creation and `infer` build that input only when the model actually has it.

The Go side wraps it with a caching layer (`internal/ai/embedding/cache.go`, LRU of 10,000 entries for documents, a second separate LRU for queries — an asymmetric model feeds `Embed`/`EmbedQuery` different input for the same raw text, so the two must never share one cache). Concurrent misses for the same text are de-duplicated with `golang.org/x/sync/singleflight` (two groups, one per cache) rather than each caller separately paying the cost — the cost that matters in practice is inference: single texts and queries take the process-wide mutex (`internal/ai/localembedder/model.go`'s `onnxModel.mu`, one run using every core), and batches share a bounded set of slots on a second, one-thread session shared by every collection/namespace in a process, since `cmd/zenith/serve.go` builds exactly one `Embedder` for all of them. Measured effect on concurrent query throughput (`internal/serve/sidecar/qps_bench_test.go`, `ZENITH_QPS=1`): see ROADMAP.md deferred-backlog item K. Embedding failures — including CGo being unavailable at build time — are non-fatal: `pkg/zenith`'s `buildEmbedder` and `cmd/server/main.go` both fall back to `embedding.NewDeterministicEmbedder(384)` (a hash-based, non-semantic embedder) so lexical search keeps working.

**Multilingual (`labse`, `distiluse-multilingual`, both opt-in):** `Spec.VocabURL` lets a registry entry ship its own vocab (fetched by `zenith models pull <id>` alongside the model, not bundled) and `Spec.Cased` tells the WordPiece tokenizer to skip lowercasing — both default to empty/false so every existing model is unaffected. `labse`'s base ONNX export (`Xenova/LaBSE`) exposes `last_hidden_state` only — not the full sentence-transformers LaBSE pipeline. Rather than approximate that gap with a different pooling choice, `Spec.DenseURL` fetches the real missing piece: `sentence-transformers/LaBSE`'s small separate `2_Dense` module (a trained Linear(768,768)+Tanh projection, ~2.4 MB safetensors, saved alongside the much larger base model) is downloaded by `zenith models pull labse` and applied in `internal/ai/localembedder` after CLS pooling (confirmed via that repo's `1_Pooling/config.json` / `2_Dense/config.json`, not guessed), closing the gap instead of working around it. `Spec.DenseURL` is empty for every model that doesn't need it. Picking a multilingual ONNX export matters: the obvious `bert-base-multilingual-cased` export on Xenova's hub is a `BertForMaskedLM` head (output `logits` over the vocab, not hidden states) and cannot produce embeddings at all — verified by inspecting the ONNX graph's output names/shapes before wiring it in, twice (once for the bundled-repo export, once for the legacy `transformers.js` monorepo export — both carry the same head). `distiluse-multilingual` (`Xenova/distiluse-base-multilingual-cased-v2`, confirmed `DistilBertModel` architecture — a real feature-extraction export) is used instead: a genuine sentence-transformers model (mean pooling, `2_Dense` Linear(768,512)+Tanh, knowledge-distilled for cross-lingual similarity across 50+ languages, not naive mean-pooled vanilla BERT), smaller than LaBSE. Both models are evaluated by `internal/core/index/multilingual_beir_test.go` (`ZENITH_MODEL_EVAL=1`): real nDCG@10/Recall@10 against a small hand-curated fixture set (`testdata/multilingual/<lang>/`, 7 languages) using the same harness as `TestBEIR`, replacing the old dot-product-only similarity check in `multilingual_test.go` — this is smoke-scale (16 passages/6 queries per language, not independently reviewed by native speakers), not BEIR/MIRACL-rigor benchmarking.

There used to be a separate FastAPI/Python sidecar (`nerve/`) serving the same model over HTTP; it was removed in favor of the in-process embedder above. `internal/serve/sidecar/` is unrelated — it's the HTTP/JSON API (see `internal/serve/sidecar/sidecar.go`), not an embedding service, and it never touches `zenith.db`. `/v1/ns/*` namespaces are `:memory:` engines, rebuilt on every `PUT` and gone on restart or LRU eviction. `/v1/collections/*` are persistent: each collection is its own `pkg/zenith` DB under `--collections-dir` (`internal/serve/collections`), lazily opened, idle-closed, never auto-deleted, and durable through the library's WAL. The `--db` gRPC/CLI raw-engine path is backed by the Pebble document journal described in "Storage Engine" above (`cmd/server` since 2026-10-08, `cmd/zenith` since 2026-10-09) — not by `pkg/zenith`'s own independent WAL, which is unrelated and untouched.

## Key Wiring

`cmd/server/main.go` is the assembly point:

```
StandardAnalyzer → localembedder (ONNX) or DeterministicEmbedder → CachingEmbedder
RRFRanker
index.NewEngine(config, embedder, scorer, analyzer) → gRPC server
```

Index persistence is **not** the Pebble-backed storage engine (that is wired in `storage_engine.go` purely as the document journal + transaction log for `cmd/server`'s raw-engine path — see "Storage Engine" above). `engine.Save(path)` / `engine.Load(path)` use the segment format documented in `design/FORMAT.md`: `zenith.db` is a small manifest, segments live beside it as `zenith.db.seg-NNNNNN`. `Save` to the bound path is an _incremental flush_ (the delta becomes one new segment; cost ∝ the delta, not the index), `Save` to another path exports a merged copy, `Compact()` merges segments without holding the engine lock, and `Load` memory-maps the files. Commit = fsync the segment, then atomically rename the manifest; orphans are deleted on open. Old gob files (v4/v5) are refused with `*LegacyFormatError` (matches `ErrIncompatibleVersion`) until `zenith migrate` converts them; `Save` will not overwrite one.

## Configuration

All tuneable parameters live in `internal/core/config/config.go` (`DefaultConfig()`). Notable values:

- `FuzzyMaxDist` — BK-tree edit distance threshold (default 2)
- `RRFConstant` — RRF k value (default 20.0; tuned on MS MARCO dev, see the comment in `DefaultConfig()`)
- `MaxResults` — internal RRF candidate cap (default 1000), not a user-facing page size — see "Result limits" below
- `PhoneticWeight`, `VectorWeight` — scoring blend weights. `pkg/zenith` raises the vector weight to 8 for queries of three or more words, in `Search` and `Retrieve` alike (`weightsFor`, `pkg/zenith/relevance.go`; sweep in `design/EVAL.md`)
- `SynonymWeight` — weight of the built-in synonym table (default 0 = off)

### Chunk ids

`internal/core/chunkid` is the one definition (`doc#c4`, `doc#p3#c1`, `doc#p3#img2`, `doc#ocr#c1`, `doc#ocr3#c1`; it also reads the older `doc||p3||c1||...`). A caller's own id can have the same shape, so `pkg/zenith` treats a `#` id as a chunk only when its attributes confirm it (`source`, `_page` or `_chunk`): `Retrieve` then cites the file as `Source` and `Search` fills `Result.Chunks`. `Search` does not group `#` chunks by file.

### Long documents

`internal/ingest/chunk` cuts text the embedding model cannot read whole (gte-small reads 512 tokens here: budget 510, parts of up to 400; a model with a shorter window gets 200. The raw engine keeps 256 and 200), at structure first (headings, declarations, paragraphs, lines, sentences). Passages are exact slices, so they concatenate back to the source. `Add` documents become parts `doc||c<i>`; callers cannot use `||` in an id, and every method that takes or returns an id deals in the caller's id (`Get` rejoins the parts, `Count` and `IDs` report documents, `Search` returns one result per document with the best part's position). Files go through `AddFile`, whose passage ids are `#...` ids and stay separate results. Position attributes: `_part`, `_start`, `_end`, `_line`, `_line_end`, `_heading`; files also `_chunk`, `_page`, `_image`, `_bbox`, `_source`. The embedded text carries the file path and heading; the stored text does not. Writes embed outside `db.mu`. Without CGo there is no model and no vectors are stored: `Add` keeps text whole and `AddFile` sizes passages by an estimate. `DB.StaleLayout` reports documents stored before passages; `zenith index` re-indexes them once.

### Retrieve

`DB.Retrieve` (`pkg/zenith/retrieve.go`): the first `Candidates` (30) search hits, then the relevance floor, then each passage cut to 150 words (`PassageWords`) around its closest sentence (`SentenceTrim`, 10 sources) or the query's words, then `MaxPerSource`, near-duplicate removal (`DuplicateThreshold` 0.8), MMR (`Diversity` 0.5) and packing into `MaxTokens` (2000). `Search` shares only the ranking, and not the group rescoring below.

- **Sentence groups** (on by default, `WithoutSentenceVectors()` off): a passage of two or more groups of about 40 words stores a vector per group, and `Retrieve` rescores the top 300 vector candidates by the best one. `SentenceRank` is off. `SentenceTrim` still embeds sentences at search time, so a call takes hundreds of ms to seconds. Indexes built earlier need re-indexing (`zenith index` does it; `DB.StaleLayout`, `DB.LacksSentenceVectors`). An older release replaying a new WAL after a crash loses attributes (`design/FORMAT.md`).
- **Primary embedder:** Ollama (`nomic-embed-text`, `zenith.WithOllama`); the bundled gte-small is the fallback and still what runs when nothing is chosen. Judge ranking changes on Ollama first, then gte-small, on both text and code. Results and limits: `design/EVAL.md`, "Long facts: sentence-group vectors".

- **Floor:** relative by default. A passage stays when its `Relevance` is at least `RelativeFloor` (0.3) of the best candidate's, and nothing is returned when the best is below `EmptyBelow` (0.05). Setting `MinRelevance` replaces this with that absolute bar. Negative values switch a limit off: `RelativeFloor` (which leaves the absolute 0.3 bar), `EmptyBelow`, `MinRelevance` (keeps every candidate) and `MaxPerSource`.
- **`MaxPerSource`** defaults to 1. It acts on the candidates, so it does not bring in other sources, and a one-document collection gets one passage.
- **`FloorFrom`** (0.3): with a model, the relative floor drops nothing when the best relevance is below it.
- These three defaults were chosen on dev runs (`design/EVAL.md`, "After Phase 3") and are not yet confirmed on test.
- MCP `retrieve`, HTTP `/retrieve`, the C API and the Python and Node bindings take `min_relevance` and `max_per_source`. `RelativeFloor` and `EmptyBelow` are Go only.

Also in the code and **off** unless asked for: per-document and per-file fusion (`FuseByDocument`, `GroupFiles`), min-max fusion (`WithMinMaxFusion`), the identifier boost (`WithIdentBoost`), the reranker (`WithReranker`, `WithRerankOptions`) and the newer registry rerankers and embedders. The path prefix in embedded passages is unchanged (four components).

### Deleted files and the MCP delete

`prune`, `index` and the watcher sweep remove a file's documents only when it is certainly gone (`filePresent`, `cmd/zenith/sync.go`); `zenith search` only hides such results. The watcher indexes renamed or moved-in folders; `zenith rm` reads an argument as a path only if the file exists. `zenith index` and `watch run --index-first` skip an unchanged file only if it is in the index and has the sentence vectors it should have. `zenith-mcp` serves `list_collections`, `search_collection`, `retrieve`, `read_document`, `upsert_document`, `delete_document`, `get_document` and, with `--allow-dir`, `index_folder` (`cmd/zenith-mcp/folder.go`; links below an allowed folder are refused). The Node and Python `index`/`search`/`read`/`remove` calls are one implementation in `internal/capi/collections.go`; a folder is indexed by `DB.AddDir` (`pkg/zenith/dir.go`) for both. Guide: `reference/SDK.md`.

### Retrieval evaluation

`bench/cmd/retrieval` scores ZENITH through `pkg/zenith` on BEIR sets; commands, baselines and the weight sweep are in `design/EVAL.md`. The bundled embedder runs each text in its own forward pass (`EmbedBatch`, several at once on a one-thread session), so a vector no longer depends on batch mates: the int8 model quantises a pass as a whole.

### Metadata filtering, file format, install

- **Filtering**: `AddWithAttrs` / `AddBatchWithAttrs` attach string/bool/number attributes, or a flat slice of them (`AttrArray` — a slice of slices is rejected); `Search(..., WithFilter(Eq/In/Range/Prefix/Contains/Exists/And/Or/Not))` applies them to the lexical and vector candidate sets _before_ rank fusion. Attrs are persisted in the snapshot and in WAL records. `WithFilter` combines with `Explain`. Every operator matches an array attribute under "any element matches" semantics (`anyMatch` in `internal/core/index/filterspec.go`, mirrored by `pkg/zenith/filter.go`'s own `anyMatchZ` since that package builds predicates directly rather than through `FilterSpec`). `AttrValue` gained an `Arr []AttrValue` field for this, which made the struct permanently incomparable — every direct `==`/map-key use on it was replaced with the pre-existing `attrKey`/`keyOf` proxy (`internal/core/index/attrindex.go`) or a package-local equivalent.
  - A filter is data (`index.FilterSpec`, JSON ops `eq`, `in`, `range`, `prefix`, `contains`, `exists`, `and`, `or`, `not`, `none`; depth ≤ 16, ≤ 512 nodes), so the same filter works on every surface: `zenith.FilterFromJSON`, gRPC `SearchRequest.filter` (`FilterNode`, with `AttrValue`'s `array_value` oneof branch wrapping a `repeated` field in `AttrValueArray`) and `IndexRequest.attrs`, the sidecar's JSON body, and the CLI (`zenith index --attr k=v`, `zenith search --where k=v` / `--filter '<json>'`).
  - `attrIndex` (`internal/core/index/attrindex.go`) keeps per-field value → ordinal postings; an array attribute is indexed by posting each element separately, so `eq`/`in`/`range`/`prefix` postings lookups need no array-aware branch. A selective filter (estimate ≤ `max(2000, docs/50)`) is resolved to a candidate set and the vector pass scores only those; `prefix` is answered the same way (bounded by `rangeScanMax`, same as `range`); `contains` and `Not` always fall back to a scan (no ordering to narrow a substring search by). The index-path result equals the scan-path result (property test, extended to cover array attrs, `prefix` and `contains`).
  - Journal value format with attrs: `0xFF 'Z' 'A' '1' | uvarint(len) | attrs JSON | text` (`internal/core/index/journal.go`).
- **Per-query ranking overrides**: `Search(..., WithWeights(vector, phonetic, rrfConstant float64))` overrides the RRF vector-list weight, the phonetic match weight, and the RRF `k` constant for one call only — a zero argument keeps that weight's engine default. `internal/core/index.Engine.SearchFilteredWeighted` builds a throwaway `ranking.RRFRanker` for the call instead of touching `e.scorer`/`Config`, and threads the resolved phonetic weight into `lexicalPass` as a parameter instead of reading `Config.PhoneticWeight`, so the override can never leak into a concurrent or later search. `SearchFiltered` is `SearchFilteredWeighted` with a zero `Weights`. Also exposed over gRPC as `SearchRequest.vector_weight`/`phonetic_weight`/`rrf_k` (all `optional double`; unset keeps the engine default), validated by `index.Weights.Validate()` (NaN/Inf/negative rejected with `INVALID_ARGUMENT`) before reaching `SearchFilteredWeighted` — superseding an earlier "not exposed over gRPC" design note once gRPC surface parity became part of this workstream's scope.
- **Sort-by-attribute**: `Search(..., SortBy(field, desc))` replaces score ordering entirely with a stable sort by that attribute's value — not a secondary tiebreak. `Engine.SortByAttribute` treats a document missing the field, holding an array value, or holding a differently-typed value than its peer as incomparable: it always sorts after every document with a comparable scalar, and ties (including two incomparable documents) keep their relative input order. Runs over the full candidate list before the result limit is applied, both in `pkg/zenith` (`buildResults`/`buildExplained`) and over gRPC (`SearchRequest.sort_field`/`sort_desc`, applied before `paginate`).

### Frozen layer, checkpoints, ANN sidecar

- **Non-blocking flush.** A flush freezes the delta in O(1) under `Engine.mu` into `Engine.frozen` (a read-only layer that is still searched, with its own dead set), swaps in fresh sub-indexes, writes the segment with no engine lock, then swaps it in and commits the manifest. A failed write leaves the frozen layer for a retry. Deletions of frozen docs are carried in `pendingDels` to the next flush. See `internal/core/index/frozen.go`.
- **Non-blocking checkpoint** (`pkg/zenith/checkpoint.go`): under `db.mu` freeze + `WAL.Rotate` to `<db>.wal.old-NNNNNN`; then, unlocked, `FinishCheckpoint` and delete the archives. Recovery replays archives oldest first, then the live WAL (adds are idempotent, later deletes win).
- **Fault-injection filesystem** (`internal/store/fsx`): a `Recorder` that reconstructs the on-disk state after a power cut (`Nothing` / `Everything` / `Torn` at 4 KiB page granularity, directory-op prefixes, atomic rename) and a `DiskFull` byte budget (ENOSPC). `internal/core/index/powerloss_test.go` and `pkg/zenith/powerloss_test.go` sweep every cut point. Segment `Finish` syncs the directory before the manifest rename; `OpenWAL` syncs the directory when it creates the file.
- **ANN sidecar** `<db>.ann` (`internal/core/ann/persist.go`, `internal/core/index/ann_persist.go`): magic `ZANN`, version, params, embedder identity, CRC32C. It is a _hint_: nodes carry the segment-generation tag and are bound by id + tag at load; docs the graph lacks are inserted, nodes it holds for docs that are gone are tombstoned, and the file is ignored if more than half the docs would need inserting or the identity differs. Written after compaction, on `Close`, and in the background after 50,000 graph changes.
- **Real full-disk test**: `pkg/zenith/realfs_full_test.go` (`TestRealFS_DiskFull`) runs against a real small filesystem when `ZENITH_SMALLFS` points at one (e.g. a 6 MB tmpfs on Linux/WSL; cross-compile with `GOOS=linux CGO_ENABLED=0 go test -c ./pkg/zenith`). It skips otherwise. Real _power loss_ is only modelled (fsx).
- **Hybrid fusion shortcut**: `internal/core/ranking/rrf_hybrid.go` computes the exact top-N of weighted RRF without sorting every keyword candidate when the vector list is small (≤ 4096); it is tested equal to the full sort. ANN candidate counts are `annK=300` / `annEF=400` in `internal/core/index/ann_glue.go` (the knee of the measured recall/latency sweep — see ROADMAP P1-5 before changing them).
- **Query embedding overlap**: `SearchFiltered` starts the query embedding in a goroutine and runs the lexical phase meanwhile; if the embedding is not ready within `embedHoldMax` (100 ms) it releases the read lock, waits, and redoes the lexical phase.
- **Format v6**: manifest header = magic + version + embedder name + vector dim, then a JSON segment list (CRC-checked). `Load` returns `ErrEmbedderMismatch` on a different embedder identity (custom embedders opt in via an optional `Name() string`; without it they're recorded as "unknown" and never checked). Migration only from the previous format (`zenith migrate` / `zenith.Migrate`, keeps a `.v<N>.bak`); a mismatch is a hard error. `zenith compact` merges segments; `zenith doctor` re-verifies every checksum. Crash safety is exercised by `internal/core/index/crash_test.go` (named failpoints via `ZENITH_FAILPOINT` plus hard-kill loops).
- **WAL**: Put records carry text + vector + attrs so replay never re-embeds documents; a WAL over 64MB triggers a checkpoint that does not block searches (freeze + WAL rotation under the lock, the segment write outside it).
- **CLI install**: `zenith install` (per-user dir + PATH), `zenith doctor [--json]`, `zenith uninstall [--purge] [--yes]`. Uninstall keeps `~/.zenith` (the index) unless `--purge`.

### Result limits

The RRF ranker's internal candidate cap (`Config.MaxResults`) and the user-facing page size are two different things:

- **`pkg/zenith`**: `WithLimit(n)` (default 10) sets the default page size at `Open` time; `Limit(n)` overrides it per `Search` call. Both are applied in `buildResults` after the engine returns candidates — the engine itself now returns up to `MaxResults` (1000) candidates so a `Limit()` above 10 actually has something to truncate from.
- **gRPC**: `SearchRequest.limit`/`.offset` (added to `document.proto`); `internal/serve/server.paginate` applies them, defaulting to 10 when `limit` is unset.
- **CLI** (`zenith search --max N`): slices the same underlying candidate list client-side.

Before this was wired up, the ranker was always constructed with a fixed internal cap of 10 (`topN=0` defaulting via `ranking.defaultTopN`), so no caller-side limit above 10 could ever have an effect — `Limit(30)` silently still returned 10 results on all three surfaces.

Storage engine config (`internal/store/storage/storage_engine.go`, `DefaultEngineConfig()`): just `Dir` (the Pebble data directory, default `./data/pebble`) — Pebble manages its own internal tuning (memtable size, compaction, WAL) with production-ready defaults; none of that is configured by ZENITH.

## Storage implementation status

| Component                     | Status | Notes                                                                                                                                  |
| ------------------------------ | ------ | --------------------------------------------------------------------------------------------------------------------------------------- |
| Pebble-backed journal          | Done   | `internal/store/storage.Engine` wraps `github.com/cockroachdb/pebble`; provides `DocumentJournal` + `Replay`/`Snapshot`/`Prune` for both `cmd/server`'s and `cmd/zenith`'s raw-engine path (2026-10-08, replaces the earlier hand-built WAL→MemTable→SSTable→compaction pipeline, which was never load-bearing; `cmd/zenith` wiring added 2026-10-09) |
| Multi-document transactions    | Done   | `storage.Txn` (atomic Pebble batch commit, one fsync) + `index.Engine.AddTransaction`/`RemoveBatch`; exposed via `zenith txn add/remove`; still not exposed over gRPC/HTTP |
| Journal vector carry (format v2) | Done | `internal/core/index/journal.go` — replay never re-embeds a document whose vector was already journalled; legacy v1/plain-text entries still fall back to re-embedding (2026-10-09) |
| Persistent embedding cache     | Done   | Second Pebble instance per `storage.Engine` (`GetEmbedding`/`PutEmbedding`); wired into `CachingEmbedder` as an opt-in second tier in both `cmd/zenith` and `cmd/server` (2026-10-09) |
| FST dictionary                 | Done   | Owned entirely by `index.Engine` (`internal/core/analysis/fst.go`), fed by its live vocabulary, persisted via `SetFSTPath` — the storage engine does not maintain a second copy |
| `internal/store/storage/wal`         | Done   | Unrelated to the above — used directly and independently by `pkg/zenith` for its own checkpointing; CRC-framed, SyncAlways mode        |
| WAL benchmarks     | Done   | `internal/store/storage/wal/wal_bench_test.go` — append, parallel, mixed, recovery at 1K/10K/100K   |
