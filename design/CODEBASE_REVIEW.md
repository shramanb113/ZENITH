# Codebase review (December 2026)

An opinion on every layer, ordered by how much it matters to the product. "Verdict" is what I would do next, not a grade.

## core/ — the search engine

**index (`Engine`)** Strong. Layered immutable segments plus a small delta, a non-blocking flush, and crash tests that sweep every power-cut point. This is the asset. Verdict: leave alone; its size is the only worry (`engine.go` is the file new contributors will fear).

**segment, ann, analysis, ranking, querycache** Sound and separately testable. HNSW only above 20k docs with a measured recall/latency knee. Verdict: keep. Thai and other dictionary-segmented scripts are a documented gap, not a bug.

**retrieval (new)** Token-budgeted, cited context; near-duplicate dropping; MMR ordering; one word-window chunker. Measured on a small labelled set (`retrieve_eval_test.go`): answer present 5/5, duplicates collapsed. That set is tiny. Verdict: it earns trust only after a real benchmark (BEIR-scale, with and without `Retrieve`).

**config** Fine. One place for knobs.

## store/ — persistence

**storage/wal + pkg/zenith** The single durability path for the servers now, with atomic multi-document records. Power-cut tested. Verdict: this is the right base.

**storage (Pebble)** Now two things. `EmbeddingCache` is a cache-only store and is used correctly (no fsync, a miss never fails). The document journal (`Engine.Put/Delete/Txn`) is still used by the CLI's raw-engine commands and nowhere else. Verdict: move `zenith index/search/txn/watch` onto `pkg/zenith`, then delete the journal and keep Pebble for the cache only. It is the last place two durability paths coexist.

**fsx** Excellent and rare: fault injection that reconstructs post-crash disk states. Verdict: a selling point; write it up.

**legacyimport (new)** One-time drain of the old journal, maps old `||` chunk ids to storable ids, retires the directory. Tested for idempotence. Note: the journalled vector is not carried over, so documents are re-embedded on first start.

## ai/

**embedding** Good: caching tiers, singleflight, separate query cache. **localembedder** A grab bag (ONNX session, tokenizer, CLIP, reranker, safetensors reader, pooling). Verdict: split into `onnx`, `tokenizer`, `clip`. **modelspec** a clean registry. **reranker** small, optional.

The real AI defect was silent: without CGo the build quietly became keyword-only. Fixed by `DB.Semantic()` and `WithRequireSemantic()`, and the servers log it and can refuse to start. This still matters for distribution (see below).

## ingest/

**pdf, image** Extraction is good (page boxes, OCR of embedded images). Chunking now shares one windowing function. **files (new)** one id and attribute scheme for HTTP and gRPC ingest. **crawler, fileindex, watchlist** work, but the crawler and the CLI still write the old `||` ids through the raw engine and remove by that prefix. Verdict: finishes when the CLI moves onto `pkg/zenith`.

## serve/

**server (gRPC)** Now depends on a narrow `Store` interface that `*zenith.DB` satisfies; tests run against a real DB. Behaviour change to know: scores are normalised to 0–1 (they were raw RRF), and file-chunk ids are `doc#p3#c1` with position in attributes. **sidecar (HTTP)** Broad: collections, Chroma-compatible shim, file ingest, and now `/retrieve`. **collections, metrics, activitylog, autostart** fine. **boot (new)** the one way a server opens an index.

## cmd/

**zenith-mcp** Five tools including `retrieve`; this is the cheapest distribution channel. **server, zenith serve** on the library. **zenith (CLI, ~5k lines)** the big remaining raw-engine consumer. **client** thin.

## pkg/zenith — the product surface

Good: WAL, transactions, filters, facets, explain, `Retrieve`, `Semantic`. Missing for non-Go users: a stable C ABI, which is what unlocks Python/Node/Java/Rust/.NET.

## What I would do next, in order

1. Move the CLI onto `pkg/zenith`; delete the Pebble document journal.
2. A real retrieval benchmark and a typo/phonetic recall comparison against Chroma, Qdrant and Meilisearch (your edge).
3. `libzenith` (C ABI) → Python wheel and npm package; Chroma-compat and MCP are already the low-effort doors.
4. Split `localembedder`; keep the bundled model and the lexical fallback visible.
