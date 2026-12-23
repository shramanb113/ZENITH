# ZENITH as a retrieval engine for agents: audit and roadmap

Status: **approved by the maintainer, 2026-12-22** (all section 10 recommendations). Phase 1 is in progress.
Phase 1 tasks: [AGENT_RETRIEVAL_PHASE1.md](AGENT_RETRIEVAL_PHASE1.md).

"Probed" means the behaviour was reproduced by running the public library at commit `af2fc58`.
"Read" means it comes from reading the code. "Hypothesis" means not yet measured.

## 1. Verdict

The storage and index layers are strong and should be left alone. The weakness is between a
file and the model, and between the engine and the agent:

1. **Much of what users index is invisible to semantic search**, because text is cut to the
   embedder's 256-token window without warning.
2. **The path agents use is not the path that was tuned or benchmarked.** `Retrieve` ranks
   differently from `Search`, and every BEIR and MS MARCO test calls the engine directly,
   below `pkg/zenith`.
3. **Agents get too little back** to cite, expand or follow up on evidence.

None of these needs a new ranking algorithm. Fix them before fusion research, query
classification or graphs, or those experiments will be measuring the defects.

## 2. How a query runs today

```
query -> AnalyzeQuery (stem, stop words, prefix resolve, built-in synonyms)
      -> lexical: edge n-grams + Soundex + FST fuzzy -> candidates, ordered by BM25
      -> vector:  exact scan below 20k docs, HNSW above; filter applied inside
      -> weighted RRF (k=20, vector weight 2; pkg/zenith raises it to 8 for 3+ words, Search only)
      -> optional cross-encoder over the top 50 (replaces the fused score)
      -> Search:   group by parent, relevance 0-1, limit
      -> Retrieve: relevance floor, best 150-word window, drop near-duplicates, MMR, token budget
```

Surfaces: Go library, HTTP (plus a Chroma-compatible shim), gRPC, MCP, C ABI, Python, Node, CLI.

## 3. Component audit

Class: **1** correct, **2** incomplete, **3** technically weak, **4** planned, **5** missing.

| Component | Class | Evidence |
|---|---|---|
| Segments, frozen delta, compaction | 1 | `internal/core/index/{layers,frozen,compact,persist}.go`; differential, crash and power-cut tests |
| WAL, checkpoints, transactions | 1 | `pkg/zenith/{checkpoint,txn}.go`, `internal/store/storage/wal`; power loss is modelled, not tested on hardware |
| Add, replace, delete, concurrent reads and writes | 1 | `Engine.AddBatch`, `RemoveBatch`; race tests in CI |
| Dense retrieval, HNSW | 1 | `Engine.vectorPass`, `internal/core/ann`; recall 0.986 against exact at 1M docs (`ROADMAP.md` item D) |
| BM25 | 1 | `internal/core/ranking/bm25.go`; oracle tests; level with Bleve on MS MARCO |
| Metadata filtering | 1 | `filterspec.go`, `attrindex.go`; applied before fusion, index path tested equal to scan path |
| Query cache | 1 | `internal/core/querycache` |
| Weighted RRF | 2 | `rrf.go`, `rrf_hybrid.go`. The algorithm is sound; the weights are not settled (section 4.2) |
| Relevance score | 2 | `internal/core/relevance`; a useful abstention signal, tuned on two documents. Not a probability |
| Context assembly | 2 | `internal/core/retrieval`, `DB.Retrieve`; no neighbours, no merging of overlapping chunks, evaluated on 5 questions |
| Reranking | 3 | `internal/ai/reranker`: one 2021-era model, discards the fused score, feeds the opening of each text rather than the best passage, skipped when `Explain` is set (`DB.search`); lowers quality on SciFact (section 4.2) |
| Embedding input | 3 | `internal/ai/localembedder/tokenizer.go` `maxLen = 256`; silent truncation |
| Chunking | 3 | `internal/ingest/pdf/indexer.go`: 300-word windows, larger than the embedder's window; whitespace flattened; no structure |
| Source-code ingestion | 3 | `internal/ingest/crawler/extractor.go` `extractGo` drops all string literals and structure |
| Identifier search | 3 | `segment.go`, `analyzer.go`: `ERR_TOKEN_EXPIRED` becomes three unrelated words |
| Built-in synonyms | 3 | `synonyms.go`, `BM25Scorer.Query`: a synonym counts as much as the word typed |
| Chunk identity and provenance | 3 | Three id schemes: `parseChunkID` reads `\|\|`, `AddFile` writes `#c`, `ingest/files` writes `#p#c` with different attribute names |
| MCP | 2 | `cmd/zenith-mcp/tools.go`: five tools; search returns ids and scores only; no delete, file ingest, expansion or structured output |
| Retrieval evaluation | 2 | `beir_test.go`, `demo/eval`: nDCG and recall only, engine level only, sweeps scored on test sets |
| Agent evaluation | 5 | Nothing |
| Neighbour expansion, exclusion lists, related documents | 5 | Nothing |
| Entities and graph | 5 | Nothing; see section 7 |
| Distributed operation | 5 | Correctly absent. Keep it that way |

## 4. The gaps that matter

### 4.1 Text the embedder never sees (highest impact)

- `zenith index <dir>` and `watch` store each `.md`, `.go`, `.py` or `.txt` file as **one
  document** (`crawler/watcher.go`, `w.indexer.Add(ctx, absPath, text)`). MCP
  `upsert_document`, HTTP `PUT docs` and `DB.Add` also store text whole. The embedder reads
  the first 256 tokens, roughly 190 words.
- **Probed:** a sentence scoring cosine 0.902 on its own scored 0.706 at the end of a long
  document. That is close to unrelated text (0.683), and its relevance was 0.00.
- Chunked files are affected too. A chunk is 300 words, which is more than 256 tokens.
  **Measured** with the bundled vocabulary, the median share of a full chunk that gets embedded:

  | Text | Tokens in a 300-word chunk | Share embedded |
  |---|---|---|
  | Go source (this repo) | 768 | 33% |
  | Python source (this repo) | 826 | 33% |
  | Markdown docs (this repo) | 585 | 44% |
  | NFCorpus prose | 450 | 57% |

  Chunks overlap by only 50 words, so the next chunk does not cover the loss. 71% of SciFact and 79% of
  NFCorpus documents are also over the limit, so the published hybrid numbers were measured on truncated text.

### 4.2 The shipped ranking is unproven

- `Search` applies `weightsFor` (vector weight 8 for three or more words). `Retrieve` does
  not (`pkg/zenith/retrieve.go` passes `so.weights`). MCP agents are told to prefer `retrieve`,
  so they get the ranking that was *not* chosen.
- The value 8 was tuned on two documents. An earlier sweep (`ROADMAP.md`, item 6) found that
  weight 4 already lost quality on SciFact.

**Measured** through `pkg/zenith` with `gte-small`, on the test splits:

| Config | SciFact nDCG@10 | SciFact Recall@10 | NFCorpus nDCG@10 | NFCorpus Recall@10 |
|---|---|---|---|---|
| keyword-dominant (0.01) | 0.6887 | 0.8202 | 0.3322 | 0.1604 |
| weight 1 | 0.7352 | 0.8679 | 0.3631 | 0.1745 |
| weight 2 (`Retrieve`) | **0.7384** | 0.8662 | 0.3621 | 0.1739 |
| weight 4 | 0.7288 | 0.8596 | 0.3587 | 0.1709 |
| weight 8 for every query | 0.7274 | 0.8446 | 0.3559 | 0.1702 |
| **shipped `Search`** (8 only for 3+ words) | 0.7274 | 0.8446 | 0.3618 | 0.1740 |
| dense-dominant (100) | 0.7119 | 0.8179 | 0.3552 | 0.1729 |

Weight 8 costs SciFact 0.011 nDCG and 0.022 recall; on NFCorpus the shipped rule is level with weight 2. On the
database book it raised the right-first rate from 76% to 87%. So it is a trade between domains, not a win.
These are single runs without intervals, so the SciFact gap may be partly noise.

**The current reranker is harmful out of domain.** On the first 100 SciFact queries it took nDCG@10 from 0.720 to 0.642
and Recall@10 from 0.863 to 0.681, at about 1.5 s per query. On 60 NFCorpus queries nDCG went from 0.318 to 0.306. This agrees
with the slide-deck result already in `RELEVANCE_EXPERIMENTS.md`. It is off by default and should stay off.

### 4.3 Exact terms lose to synonyms

**Probed** (keyword-only): searching `token` ranked the document `word term lexeme`, which does
not contain "token", above two documents that do. Searching `ERR_TOKEN_EXPIRED` ranked the
document holding that exact constant **last of three**. Quoting it returned the right document,
so the engine can already do exact matching and just does not use it unasked.

**Measured:** switching synonym expansion off changed nDCG@10 by at most 0.001 on SciFact and NFCorpus, at every weight.
The table is almost entirely programming vocabulary, which those sets barely contain. So it is demonstrably wrong on a small
technical example and of no benefit where it has been measured. Its effect on a real code corpus is unknown.

### 4.4 Code is stored as a bag of words

**Probed:** a Go file containing `fmt.Errorf("zorblax lease revoked: status 401")` was stored as
`auth Refresh renews a token. auth Refresh t string error expired t fmt Errorf callBillingGateway t nil`.
The error message, the usual thing an agent searches for, is gone. Python keeps its strings but
loses all line breaks and indentation. Nothing records line numbers.

### 4.5 Evidence is hard to use

- **Probed:** for a file added with `AddFile`, `Citation.Source` is the chunk id
  (`auth.go#c0`), not the file. `Result.Chunks` is always empty, and one file can fill the
  whole result page because its chunks are never grouped.
- `search_collection` returns no text or metadata, so each hit costs another call.
- `get_document` returns a whole document regardless of size.
- There is no way to ask for surrounding text or for "more, but not what I have seen".
- HTTP `/retrieve` does not accept `min_relevance`, although MCP does.

## 5. Preserve, redesign, leave out

**Preserve:** segments, WAL, checkpoints, fault injection, HNSW, BM25, pre-fusion filtering,
RRF as the fusion method, the replaceable `Embedder` and reranker interfaces, the keyword-only
fallback, one binary with no services.

**Redesign:** chunking and extraction (one structure-aware splitter that keeps byte and line
offsets), chunk identity (one scheme, one parser), reranker score merging, MCP results.

**Do not build:**

| Idea in the brief | Why not |
|---|---|
| Query classification, decomposition, rewriting inside ZENITH | The calling agent is a far better model for this and already has the context. ZENITH should make several cheap searches easy |
| Retrieval sessions held on the server | State to expire, persist and secure. An `exclude_ids` argument gives the same result with none |
| Score normalisation as a new fusion method | Only if Phase 3 shows headroom. RRF sits on a broad plateau; the inputs are the problem |
| LLM entity extraction, a graph database | Section 7 |
| LangGraph, LlamaIndex and Mastra adapters | All can use MCP or the existing Python package. Add one when a user asks |
| Calibrated confidence | `Relevance` is a hand-tuned curve. Keep documenting it as a threshold, not a probability |
| Distributed anything | No demonstrated need |

## 6. Ranked improvements

| # | Improvement | Impact | Effort | Needs |
|---|---|---|---|---|
| 1 | Evaluation through the public API, with held-out sets | Enables the rest | M | - |
| 2 | `Retrieve` and `Search` share one ranking, with a justified weight | High | S | 1 |
| 3 | Whole text reaches the embedder (chunking everywhere) | Very high | M | 1 |
| 4 | Code keeps its text, lines and structure | Very high for code | M | 3 |
| 5 | Synonyms no longer outrank exact words | None on BEIR; unknown on code | S | 1 |
| 6 | Unquoted identifiers get an exact-match boost | High for code | S-M | 1 |
| 7 | One chunk identity, correct sources, grouping | High for agents | S | - |
| 8 | Evidence results: text, lines, neighbours, exclusions | High for agents | M | 3, 7 |
| 9 | Reranker: best passage in, blended score out, newer models | Uncertain | M | 1, 3 |
| 10 | Better default embedder | Medium | S to try | 1, 3 |
| 11 | Agent-level evaluation | Decides the product claim | L | 8 |
| 12 | Link-aware expansion | Uncertain | M | 11 |

## 7. Graphs: a narrow experiment

The example "which services depend on the module that caused the incident" is answerable from
links that already exist in the text: imports, markdown links, file paths, issue and PR
numbers. Those can be extracted exactly, without a model. LLM entity extraction is slow and
costly to index, produces unresolved duplicates, and would put a model in the write path.

The experiment (Phase 6): store outgoing links as an array attribute, which the attribute index
can already look up, and expand the top hits by one hop. Compare four arms on multi-hop
questions: hybrid; hybrid plus one hop; hybrid with a second agent search; one hop plus rerank.
**The third arm is the real competitor.** If an agent that simply searches twice does as well,
drop the feature.

## 8. How anything gets kept

- **Tune on dev, report on test.** SciFact train and NFCorpus dev/train exist locally. Past sweeps
  used test sets, so treat their winners as provisional.
- **Paired bootstrap, 95% interval.** SciFact has 300 test queries; differences near 0.01 nDCG can
  be noise.
- **Keep** a ranking change if it gains at least 0.01 nDCG@10 on two or more datasets with an
  interval above zero, and loses no more than 0.005 on any other. Otherwise record it in
  `RELEVANCE_EXPERIMENTS.md` and remove the code.
- **A correctness fix** needs a failing test first and no significant loss.
- **Latency** is run alone on an idle machine, and reported as p50, p95 and p99.
- Established: hybrid beats either signal alone on the measured sets; cross-encoders often help
  but depend on domain (here they hurt the slide deck). Hypotheses: everything in Phases 3 and 6.

**Datasets:** SciFact, NFCorpus, SciDocs, MS MARCO (cached); the book and the slide deck
(`demo/eval`); and a new **code corpus**. Take an open-source Go project, use closed issues as
queries, and use the files changed by the pull request that fixed each one as the answers. These
labels are free, large in number and not written by us. They are noisy, so hand-check 50.
Index the repository as it was *before* each fix, or the answer leaks.

## 9. Roadmap

Each phase ends with a results table and a go/no-go decision.

### Phase 1: measure the shipped path and fix what it exposes
- **Objective:** one command scores the public API; agent-path ranking defects are gone.
- **Components:** `bench/`, `pkg/zenith/{retrieve,relevance,zenith}.go`, `internal/core/{analysis,ranking,index}`.
- **Changes:** evaluation runner; shared weights; synonym weighting; chunk identity; HTTP parity.
- **Tests and benchmark:** unit tests per fix; SciFact, NFCorpus and both `demo/eval` sets before and after.
- **Accept:** baseline published; each defect has a regression test; no significant loss anywhere.
- **Risks:** a weight that suits the book may hurt BEIR. Report both and let the maintainer choose.
- **Non-goals:** new models, chunking changes, format changes. No re-index needed.

### Phase 2: every word reaches the index
- **Objective:** no silent truncation; code and markdown keep structure and line numbers.
- **Changes:** new `internal/ingest/chunk`: splits original text without rewriting it, on headings,
  declarations and blank lines, sized in **model tokens**; attributes `_start`, `_end`, `_line`,
  `_line_end`, `_heading`. `AddFile`, the watcher, MCP upsert and HTTP ingest all use it. Raw source
  for Go. File path and heading added to the *embedded* text only.
- **Files:** `internal/ingest/{chunk,crawler,files,pdf}`, `pkg/zenith/file.go`, `internal/serve/{collections,sidecar}`, `cmd/zenith-mcp`.
- **Depends on:** Phase 1 and the code corpus.
- **Benchmark:** ablate chunk size (128, 200, 400 tokens), a 512-token window, and the path prefix, one at a time.
- **Accept:** a fact at any position is found semantically; stored chunks rebuild the original
  exactly; recall@10 on the code corpus improves with an interval above zero.
- **Risks:** more vectors per file (disk, indexing time); users must re-index. Detect old chunk layouts and say so.
- **Non-goals:** a parser per language, late chunking, LLM-written summaries.

### Phase 3: ranking
- **Objective:** better first results without hurting any domain.
- **Changes, each its own experiment:** identifier boost using the existing phrase machinery
  (`phrase.go`, no format change); reranker fed the best passage, blended with the fused score, depth
  10/20/50; two or three newer small ONNX rerankers and embedders; min-max score fusion against RRF.
- **Files:** `internal/core/index/{search,phrase}.go`, `internal/ai/{reranker,modelspec,localembedder}`.
- **Accept:** the rule in section 8, and reranking adding under 300 ms p95 on this CPU at the chosen depth, or it stays opt-in.
- **Risks:** some modern models need a different tokenizer; check that before choosing. CPU cost. GPU is out of scope.
- **Non-goals:** learned fusion, training models, changing the default embedder without a migration path.

### Phase 4: evidence for agents
- **Objective:** an agent can cite, expand and follow up without wasting context.
- **Changes:** one `Evidence` shape everywhere (document id, chunk id, source, line or page range, text,
  score, relevance, attributes, content hash as version); `ExcludeIDs`; `Expand(id, before, after)`; merging of
  overlapping and adjacent chunks; optional per-source cap; MCP tools `search` (with text and budget),
  `read` (range), `expand`, `add_file`, `delete`, with structured results.
- **Files:** `pkg/zenith/{retrieve,result}.go`, `internal/core/retrieval`, `cmd/zenith-mcp`, `internal/serve/sidecar`, `internal/capi`, both bindings.
- **Benchmark:** answer coverage per 1,000 tokens at budgets of 1k, 2k, 4k and 8k. Ablate MMR, duplicate dropping, merging and expansion.
- **Accept:** coverage at 2k tokens improves; any step that does not help is turned off by default. MMR at 0.5 has never been justified.
- **Risks:** surface sprawl. Keep the existing MCP tool names working for one release.
- **Non-goals:** sessions, query planning, framework adapters.

### Phase 5: does it help an agent?
- **Objective:** answer the success criterion honestly.
- **Changes:** `bench/agent`: a fixed model, prompt and tool loop over the code corpus and its docs; 60 to 100
  questions, including multi-document and unanswerable ones.
- **Arms:** no retrieval; **grep and file reading**; keyword only; dense only; hybrid; hybrid with rerank; with context optimisation.
  Grep is the baseline coding agents actually use, so it is the one to beat.
- **Metrics:** correctness (blind grading, a sample checked by hand), citation correctness, unsupported claims, tokens, calls, time. Three runs per question.
- **Accept:** ZENITH beats grep and dense-only on correctness, or matches them with significantly fewer tokens. If not, publish that and revisit.
- **Risks:** API cost, grader bias, and the model already knowing a famous repository. Choose a recent or lesser-known one.
- **Non-goals:** a chatbot or a reusable agent framework. This doubles as the demonstration.

### Phase 6: link-aware expansion (experiment)
Section 7. Behind an option, in its own package. **Accept:** beats "search twice" on multi-hop questions
and does not hurt single-hop ones. **Otherwise delete it.** Depends on Phases 4 and 5.

### Phase 7: hardening
- **Objective:** evidence for a production claim.
- **Changes:** HTTP admission control (scoped but never started), a release dry run (item F), sustained mixed
  read/write load, latency at 100k and 1M chunks after Phase 2, a relevance regression gate in CI on a small set.
- **Accept:** documented limits, and no quality regression can merge unnoticed.
- **Non-goals:** replication, sharding, hosted service.

## 10. Decisions for the maintainer

1. **Direction.** The October decisions were "integration first" and "breadth to v1.0", with audio and video planned
   (R8, R9). This plan puts retrieval depth first and pauses those. *Recommended: yes.*
2. **Question weight.** Keep 8, return to 2, or pick a compromise. *Recommended:* sweep on development splits plus both
   labelled documents, choose the value with the smallest worst-case loss, and use it in both `Search` and `Retrieve`. Do not
   copy 8 into `Retrieve` first.
3. **Built-in synonyms.** Off by default, or down-weighted. *Recommended:* off, since they show no benefit anywhere measured.
   Synonyms a user loads with `--synonyms` would still apply.
4. **Re-indexing in Phase 2.** Better chunks mean users rebuild indexes. *Recommended: yes, before 1.0, not after.*
5. **Code corpus.** Needs permission to download a public repository with its issues and PRs, and a choice of project.
6. **Agent evaluation.** Needs a model, an API key you provide and a spending limit. Not needed until Phase 5.
