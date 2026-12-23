# Phase 3 plan: ranking

Status: **draft, 2026-12-23. Not reviewed by the maintainer.** It was written overnight with every decision taken by the planner (the D list at the end). Each decision gives its reason and what it costs if it is wrong. Spec: [AGENT_RETRIEVAL.md](AGENT_RETRIEVAL.md), sections 4.2, 5, 6 (items 6, 9, 10), 8 and 9 (Phase 3). The format follows [AGENT_RETRIEVAL_PHASE2.md](AGENT_RETRIEVAL_PHASE2.md). Results so far: [EVAL.md](EVAL.md), "After Phase 2". Ideas that were tried and failed: [RELEVANCE_EXPERIMENTS.md](RELEVANCE_EXPERIMENTS.md).

**Goal:** better first results and better `Retrieve` context, with no loss in any domain. Every change is an experiment. It is kept only if it passes the rule for its kind (below) on dev and then passes once on test. Code for an experiment that fails is removed, and the result goes in `RELEVANCE_EXPERIMENTS.md`.

**What changed since the spec was written.** Phase 2 cut long documents into 400-token parts with a 512-token window. That changed what limits quality:

1. **`Retrieve` is held back by its Relevance floor, not by ranking.** A fact sentence inside a 400-token passage gets a low Relevance even when its document ranks first. `MinRelevance` 0.3 then removes it. A separate study (numbers below) found 0.2 better.
2. **Passages split the evidence.** On code, whole files with a 512 window ranked better than passages (nDCG +0.033 on dev) at the same recall, and indexed about 4× faster. The likely reason is that keyword and vector evidence for a file is scattered over its passages and fused per passage, not per file. This plan tests that before anything else on the ranking side.
3. The spec's Phase 3 items are still open: identifier boost, reranker repair, newer models, and min-max fusion.

## How results are judged

**Splits.** Choose on dev: SciFact `train` (809 queries), NFCorpus `dev` (324), restic `dev` (329). Confirm once on test: SciFact `test` (300), NFCorpus `test` (323), restic `test` (193). The two book sets (`demo/eval`) have no split and were used for earlier tuning, so they are **guards** only. A guard may veto a change; it never chooses one.

**Rules by kind of change.** Every interval is a 95% paired bootstrap (`retrieval -compare`).

| Kind | Keep it when | Veto |
|---|---|---|
| General ranking: fusion, reranker, embedder | Spec section 8: nDCG@10 +0.01 or more with interval above zero on **2 of the 3** sets | nDCG@10 loss > 0.005 on any set; book top-1 down > 2 questions |
| Code only: identifier boost, path prefix | Restic gains, with interval above zero (for the identifier boost, on the identifier subset) | nDCG@10 loss > 0.005 on SciFact or NFCorpus |
| `Retrieve` only: per-source cap, sentence relevance, floor | `retrieve` config: the section 8 rule | Mean context tokens up > 15%; restic `retrieve` Recall@10 loss > 0.005 |
| Correctness fix | Failing test first | Any significant loss |
| Latency | Run alone on an idle machine; p50, p95, p99 | Reranking adds > 300 ms p95 at the chosen depth: it stays opt-in |

A code-only change cannot gain on two datasets, because only one code set exists. That is why it has its own row (D2).

**Stacking.** Experiments are measured one after another. Each is compared against the last **kept** state, not against the Phase 3 baseline, so later experiments are measured on top of earlier wins. Task 13 then makes the one test look per feature: the full kept configuration against the baseline, plus leave-one-out runs.

## Open findings: where each one goes

| Finding | Where | Decision |
|---|---|---|
| Whole files with a 512 window: code recall level with 400-token passages, nDCG +0.033 on dev, ~4× faster indexing; never run on test | Task 6 (reference arm), Task 13 (one test run) | D3: passages stay the default. Whole-w512 is the bar that per-document fusion must reach. Indexing speed goes to Phase 7. |
| One sentence inside a long passage gets a low Relevance | Task 4 | D5: score the best sentence of the leading passages, in `Retrieve` only |
| `MinRelevance` 0.3 → 0.2 (test nDCG SciFact 0.696→0.712, NFCorpus 0.318→0.328, 11–15% more tokens) | Task 5 | D6: those numbers were measured on test, so the value is re-chosen on dev after Tasks 3 and 4, from {0.1, 0.15, 0.2, 0.3} |
| At most one passage per document helped NFCorpus dev | Task 3 | D4: pulled forward from Phase 4 as `MaxPerSource`; default chosen on dev from {1, 2, unlimited} |
| Keyword and vector evidence fused per document before RRF: untested | Task 6 | D3: the first ranking experiment |
| The path prefix (last 4 components) lowers Relevance on slide decks; a shorter one is unmeasured | Task 7 | D7: arms 4, 2, 1, 0 components, heading always kept |
| Phase 2 deferred minors (10) | Task 1 (5 of them), the rest in the table below | |
| ROADMAP "Deferred backlog" E (real power cut), F (`release.yml` never run) | Left out | Hardening, not ranking: Phase 7 already lists both |

**Phase 2 deferred minors.** Taken from `.superpowers/sdd/AGENT_RETRIEVAL_PHASE2/progress.md`.

| Minor | Placement | Reason |
|---|---|---|
| `RemoveByPrefix("doc\|")` removes parts of `doc` that `IDs` does not list | Task 1 | Deletes data the caller cannot see. Cheap to fix |
| Reserved attribute names (`_part`, `_start`, ...) are not refused | Task 1 | Silent overwrite. Refusing it is cheap |
| Emptying a file removes everything under `path#`, including a sibling file `path#x` | Task 1 | Data loss. The stale rule from Phase 2's final fixes already exists and can be reused |
| gRPC `IndexPDF` answers a PDF not named `.pdf` with `Internal`, not `InvalidArgument` | Task 1 | Trivial |
| The image filename fallback indexes the temp name for HTTP uploads | Task 1 | Wrong text in the index. `FileSource` already carries the real name |
| Parts of very long documents can crowd the 1000-candidate cap | Task 6 | It is a ranking question. Per-document fusion changes what the cap counts, so it is measured there |
| The CLI removes an old whole document in a second, non-atomic step | Phase 7 | One-time migration path. A crash leaves a duplicate that the next `zenith index` removes |
| Passage text of invalid UTF-8 or Latin-1 files can differ from `_start`/`_end` | Phase 4 | Phase 4 defines `read(range)`, and the offsets must be fixed with it |
| `StaleLayout` runs on every lazy collection open | Phase 7 | Bounded by the 1000-document sample. Performance, not ranking |
| `Result.Attrs` carries the best part's position attributes, `GetAttrs` does not | Phase 4 | Phase 4 defines the `Evidence` shape. Documenting it now would be rewritten then |

## Architecture after Phase 3 (if every experiment wins)

```
query -> lexical pass + vector pass                     (unchanged)
      -> identifier list: exact identifier-phrase docs   (Task 8, a third RRF list, only when the query has an identifier)
      -> group parts and file passages by document;
         keyword = best part, vector = best part         (Task 6, before fusion)
      -> weighted RRF (or min-max, Task 12)
      -> optional reranker: best window in, rank-blended out, depth N   (Task 9)
      -> Search:   one result per document, best part shown
      -> Retrieve: documents in fused order, up to MaxPerSource passages each (Task 3),
                   relevance = max(passage, best sentence) (Task 4), floor (Task 5)
```

## Rules for every task

- Write the failing test first, run it, and see it fail for the stated reason. Then fix.
- One commit per task, on a branch `phase3-ranking` cut from `phase2-chunking` (or from `main` once Phase 2 is merged), never on `main`. **No co-author or attribution lines.**
- `go build ./... && go vet ./... && go test ./...` passes with `CGO_ENABLED=1` and with `CGO_ENABLED=0`. Model-dependent tests skip when `!db.Semantic()`.
- No new Go dependencies. No new tokenizer family (D9). Temporary files go on `D:\gotmp`. Run `gofmt` only on files you touch.
- **Measurement:** build `D:/gotmp/retrieval.exe` first. Never `go run` while measuring, never compile during a run, and never run two measurements at once. Check the CPU clock with `typeperf` before a timing run (the machine throttles).
- **Experimental knobs** are public only as far as the bench needs them. They are marked "experimental" in their doc comment and removed if their arm loses (the Phase 2 D10 rule).
- Every new search option that changes results enters the query-cache key (`bucketKey`). A test pins this for each one.

```bash
export PATH="/c/msys64/ucrt64/bin:$PATH" CGO_ENABLED=1 TMP=D:/gotmp TEMP=D:/gotmp GOTMPDIR=D:/gotmp
```

## Order, dependencies and parallel work

```
T1 (minors) ─────────────────────────────────────────────── any time; ranking-neutral
T2 (bench + baseline SHA) ─┬─ Track R: T3 cap -> T4 sentence -> T5 floor
                           ├─ Track F: T6 document fusion -> T7 path prefix
                           ├─ Track C: T8 identifier boost            (after T6 is decided)
                           ├─ Track M: T9 reranker -> T10 rerankers*; T11 embedders*
                           └─ T12 min-max fusion                      (after T6, T8, T9 are decided)
T13 test confirmation (after everything above) -> T14 close
* model downloads need the maintainer's OK
```

- **Code** for T1, T3, T6, T8, T9 and T12 can be written in parallel worktrees, since they touch mostly separate files. T3, T4 and T5 all touch `pkg/zenith/retrieve.go`, so Track R is serial. T6 and T12 both touch `rankAndFuse`; T12 rebases on T6.
- **Measurements** are one serial queue on one machine. Queue order: T3, T6, T4, T5, T7, T8, T9, T10, T11, T12, T13. Query-time arms reuse an index (T2's `-reuse`). Only T7 and T11 rebuild indexes.
- **Cost estimate:** a restic dev index takes about 12 minutes to build and a BEIR dev index 2–5 minutes. Query-time arms take minutes each. The reranker arms take about 1 s per query, so they run on the first 150 queries of each dev set (D8).

## File map

| Area | Files |
|---|---|
| Bench | `bench/cmd/retrieval/main.go`, `bench/internal/evalrun/{run,files,options(new)}.go`, `bench/internal/dataset/longfact.go` (new), `bench/testdata/longfact/` (new) |
| Retrieve | `pkg/zenith/{retrieve,relevance}.go`, `internal/core/retrieval/{group(new),sentence(new)}.go` |
| Fusion | `internal/core/index/{search,cache_key,group(new)}.go`, `internal/core/ranking/{minmax(new),scorer}.go`, `pkg/zenith/{zenith,options,chunks}.go` |
| Identifiers | `internal/core/analysis/ident.go` (new), `internal/core/index/{phrase,search}.go` |
| Context prefix | `internal/ingest/chunk/chunk.go`, `pkg/zenith/{chunking,file}.go`, `internal/ingest/fileindex` |
| Reranker | `internal/ai/reranker/reranker.go`, `internal/ai/localembedder/{reranker,tokenizer}.go`, `internal/ai/modelspec/spec.go`, `pkg/zenith/options.go` |
| Minors | `pkg/zenith/{txn,zenith,file}.go`, `cmd/zenith/dbadapters.go`, `internal/serve/server/fileindexer.go`, `internal/ingest/files/files.go` |

---

## Task 1: Phase 2 leftovers (correctness, ranking-neutral)

- `RemoveByPrefix(prefix)` matches **document** ids, never stored part ids. `doc||c3` is removed only when `doc` matches `prefix`.
- `AddWithAttrs`, `AddBatchWithAttrs` and `AddTransaction` refuse a caller attribute named in `positionAttrs` (`_start`, `_end`, `_line`, `_line_end`, `_heading`, `_part`) with `ErrInvalidOption`. File passages set these internally and are unaffected. Only these six names are refused, not every `_` name.
- Emptying a file (`crawler.ErrNotIndexable` in `cmd/zenith/dbadapters.go` and `pkg/zenith/file.go`) removes only passages that `fileChunk` confirms and whose `ref.Doc == id`. This is the same rule as AddFile's stale scan.
- gRPC `IndexPDF`: wrong extension → `codes.InvalidArgument`.
- Image filename fallback: index the `FileSource` name when given, else the base name of the path.

**Failing tests:** `TestRemoveByPrefix_MatchesDocumentsNotParts` (prefix `doc|` removes nothing and `doc` survives whole); `TestAddWithAttrs_RefusesPositionAttrs`; `TestAddFile_EmptiedFileKeepsSiblingHashFile` (`a.md` emptied, `a.md#x` survives); `TestIndexPDF_WrongExtensionInvalidArgument`; `TestAddFile_ImageFallbackUsesSourceName`.
**Neutral check:** `go test ./...` in both modes. No bench run needed, because no ranking code is touched.
**Commit:** `zenith: Phase 2 leftovers: prefix removal by document, reserved attributes, sibling files, upload names`

## Task 2: bench extensions and the Phase 3 baseline

Everything below imports only `pkg/zenith`.

- **Options (`evalrun/options.go`):** one struct for the knobs this phase adds, with matching flags: `-min-relevance F`, `-max-per-source N`, `-sentence-relevance`, `-group-files`, `-fusion rrf|minmax:A`, `-ident-boost W`, `-reranker ID`, `-rerank-depth N`, `-rerank-blend W`, `-path-parts N`. A flag left at zero means "as shipped". Each flag is wired the moment its task adds the option. This task only adds the plumbing and the `-reuse` logic.
- **`-reuse`:** keep the built index when a stamp file `<db>.stamp` (model, chunking, path parts, commit of the index-affecting code) matches. This saves about 12 minutes per query-time restic arm.
- **`-queries FILE`:** score only the listed query ids. It is used for the identifier subset (Task 8). The ids are saved in the report, so `-compare` still checks it compares the same queries.
- **Retrieve on code:** the `retrieve` config in file mode ranks distinct `Citation.Attrs["file"]`. It already exists for BEIR via `Source`; Phase 2 measured code `retrieve` only on the small in-repo set.
- **Long-fact set (`dataset/longfact.go`, `testdata/longfact/`):** recreate the nine planted-fact questions from `RELEVANCE_EXPERIMENTS.md` ("Open limit") as committed fixtures: 3 long documents × 3 positions, written for this repository and not copied from a book. Metric: how many of the 9 `Retrieve` returns with the fact inside a citation (a substring check). Config `longfact`. The original diagnostic (`D:\gotmp\diag\fact_test.go`) may be gone, so it is rebuilt from that section's description.
- **Report** gains `Config map[string]string`, which records every non-default knob.

**Failing tests:** `TestParseOptions_Defaults`; `TestReuse_StampMismatchRebuilds`; `TestQueriesFile_RestrictsAndRecords`; `TestRunFiles_RetrieveRanksFiles`; `TestLongFact_FixtureScores` (a fake DB that returns the fact → 9/9).

**Baseline run** at this commit, recorded in `EVAL.md` under "Phase 3 baseline": `hybrid,retrieve` on all three dev sets, `longfact`, and both books. Test sets are **not** run here; Phase 2's test numbers at `51fb02d` are the test baseline if this commit is ranking-neutral relative to it, which holds because Task 2 touches only `bench/`.
**Commit:** `bench: Phase 3 knobs, index reuse, query subsets, long-fact set`. **Record the SHA in `EVAL.md` as the Phase 3 baseline.**

## Task 3: at most N passages per source in `Retrieve`

```go
// RetrieveOptions
MaxPerSource int // passages kept per Citation.Source; 0 = default (chosen here), negative = unlimited
```

- Applied in `DB.Retrieve` after the relevance floor and before `DropNearDuplicates`. It keeps the first N hits per `Source` in rank order. Pure function `retrieval.CapPerSource(hits []Hit, n int) []Hit` in `internal/core/retrieval/group.go`.
- MCP `retrieve` and HTTP `/retrieve` take `max_per_source`, as they already take `min_relevance`.

**Failing tests:** `TestCapPerSource` (order kept, n = 1/2/unlimited, empty input); `TestRetrieve_MaxPerSource` (one long document matching everywhere and one short one: with cap 1 both are cited); `TestRetrieveHTTP_MaxPerSource`.
**Arms (dev, `retrieve`):** cap 1, 2, unlimited (the current behaviour).
**Accept:** the `Retrieve` row of the rules. **Choose:** the best dev nDCG@10. If 1 and 2 overlap in interval, take 2 (D4).
**Commit:** `zenith: Retrieve keeps at most N passages per source`

## Task 4: Relevance from the best sentence (`Retrieve` only)

The limit (`RELEVANCE_EXPERIMENTS.md`): one mean-pooled vector per passage dilutes a single fact sentence. Its cosine falls from 0.86–0.92 to 0.77–0.81.

- `retrieval.Sentences(text string, maxWords int) []string` (`sentence.go`): split on `. ! ?` followed by a space or newline, on blank lines, and on line ends in code. Merge pieces shorter than 8 words with a neighbour, and cut pieces longer than `maxWords` (40) at whitespace.
- In `Retrieve`, after `passageRelevance`: take the passages whose relevance is below the floor, **only among the first 8 candidates**. Split them into sentences, keeping at most 64 sentences in all, and embed them in **one** `EmbedTexts` call. A sentence's relevance is `relevance.Confidence(noise, cos, lex)`, with the passage's own lexical evidence and the **corpus** noise floor. The passage's relevance becomes `max(passage, best sentence)`.
- Option (experimental): `RetrieveOptions.SentenceRelevance int` (0 = default chosen here, −1 = off, N = how many leading candidates to check).
- Search's `Relevance` is unchanged, so the book calibration (AUC 0.945) is untouched (D5).

**Failing tests:** `TestSentences` (prose, markdown list, Go code, no empty piece, merge and cut); `TestRetrieve_SentenceRelevanceLiftsBuriedFact`, a fake embedder that maps the fact sentence near the query and the passage away from it: off → dropped, on → cited; `TestRetrieve_SentenceRelevanceOneEmbedCall`, which counts the embedder's calls; `TestRetrieve_SentenceRelevanceOffIsUnchanged`.
**Arms:** off, 4, 8 leading candidates.
**Accept:** long-fact set **≥ 7 of 9** (baseline 3 of 9) **and** the `Retrieve` row of the rules on dev. **Latency:** `retrieve` p95 rises ≤ 100 ms. **Guard:** book Search numbers identical, since Search is untouched; check this to be sure.
**Commit:** `zenith: Retrieve judges a passage by its best sentence when the passage as a whole scores low`

## Task 5: the `Retrieve` relevance floor

- Arms on dev, `retrieve`, with Tasks 3 and 4 as kept: `-min-relevance` 0.1, 0.15, 0.2, 0.3.
- **Choose:** the highest mean dev nDCG@10 over the three sets with tokens ≤ +15% over 0.3. A tie within 0.003 goes to the higher floor, which gives less noise in the prompt.
- Change the default in `retrieve.go` and its doc comment, and in MCP/HTTP docs if they state 0.3.
- **The study's numbers** (SciFact 0.696→0.712, NFCorpus 0.318→0.328) were measured on test and are not used to choose (D6). They are quoted in `EVAL.md` with that caveat.

**Failing test:** `TestRetrieve_DefaultMinRelevance` pins the chosen default, written once it is chosen. The test is the documentation guard, not the evidence.
**Commit:** `zenith: Retrieve's relevance floor is <v>, chosen on dev`

## Task 6: fuse evidence per document before RRF

The hypothesis is that whole-w512 ranks better on code because a file's keyword evidence and vector evidence are counted together. With passages, the lexical hit can be in part 3 and the vector hit in part 7, and neither part ranks high on both lists.

```go
// internal/core/index/group.go
type GroupFunc func(id uint64) (key string, ok bool) // ok=false: the document is its own group
type Aggregate int
const (AggMax Aggregate = iota; AggSumBM25)            // keyword aggregation; vector is always max
// Weights gains (it is already in the cache key):
Group     GroupFunc // nil = per stored passage, as today
GroupAgg  Aggregate
```

- `rankAndFuse` (or a wrapper `groupScores`) maps keyword and vector scores to group keys **before** the scorer. Keyword uses the best part's `kwRank` (`AggMax`) or the sum of the parts' BM25 (`AggSumBM25`, closer to whole-file BM25). Vector uses the best part's cosine. The fused score belongs to the group. Each group is returned as its **best part**: the part with the highest per-part fused score, so `Search` still shows where the match is.
- `GroupFunc` is not hashable. The cache key gets a stable tag instead: `"parts"`, `"parts+files"` or `""`. Add a `GroupTag string` beside it, and a test proves two tags never share an entry.
- `pkg/zenith` builds the function: `id||cN` → `doc`, always when this arm is on. `#` passages → the file id only when `fileChunk` confirms it **and** the experimental `GroupFiles()` search option is set.
- **Retrieve with grouping:** documents come in fused order, and each contributes up to `MaxPerSource` passages in their own score order.
- **Candidate cap (deferred minor):** the RRF cap (`MaxResults` 1000) now counts groups. Report, for the restic and NFCorpus dev runs, the number of distinct documents in the candidate list before and after.

**Failing tests:**
- `TestGroupFuse_SplitEvidence`: a document whose keyword match is in one part and vector match in another outranks a document with one middling part. It fails today.
- `TestGroupFuse_BestPartShown`: the `Result` attributes are the best part's.
- `TestGroupFuse_NoGroupUnchanged`: with `Group == nil`, results are bit-identical to `SearchFilteredWeighted` today.
- `TestGroupFuse_CacheTagSeparates`.
- `TestGroupFuse_CallerHashIDsNotGrouped`: `guide#draft` without file attributes stays its own document.
- `TestSearch_GroupFilesOneResultPerFile`.

**Arms (dev, `hybrid` and `retrieve`):** none (today); parts, `AggMax`; parts, `AggSumBM25`; parts+files, `AggMax`; parts+files, `AggSumBM25`. **Reference arm** on restic dev only: whole files, window 512 (`-whole -chunk-tokens 1000000 -window 512`), reusing Phase 2's dev figure if it was run on the same snapshots and commit range, otherwise run once.

**Accept:** the general ranking rule. Prose sets have few multi-part documents, so expect gains on restic and NFCorpus and no change on SciFact.
**Decision rule for files (D3):**
- If parts+files wins, `GroupFiles` becomes the Search default for file passages. This reverses Phase 2's D3, and the option is renamed `UngroupFiles()` for the old behaviour.
- If it reaches whole-w512's dev nDCG (within its interval), the whole-file question is closed in favour of passages.
- If it does not, passages still stay the default. The gap is recorded, and whole-w512 runs once on test in Task 13 as a reference.

**Commit:** `index: fuse keyword and vector evidence per document before ranking`

## Task 7: a shorter path prefix in embedded passages

- `chunk.Options.PathParts int` (0 = 4 as today, −1 = no path; the heading always stays). `ShortPath(p, n)` gains the count. `ChunkOptions.PathParts` is experimental.
- Arms (rebuild per arm): 4, 2, 1 (file name only), −1. Measure restic dev `hybrid,retrieve` and the Linux and database book sets.
- **Choose (D7):** the **shortest** prefix whose restic dev Recall@10 is within 0.005 of 4 components, with interval lower bound ≥ −0.02. A tie goes to the arm with more Linux paraphrases shown.
- If the default changes: `fileindex.LayoutVersion = "3"`, so the CLI re-embeds files once, and `REFERENCE.md` notes it. The library cannot detect the old prefix. Old passages keep their vectors until re-added, which is harmless (D7).

**Failing tests:** `TestShortPath_Parts` (n = 1, 2, 4, −1; backslashes); `TestEmbed_PathPartsInContext`; `TestMark_SaltedWithLayout3` (only if the default changes).
**Accept:** the code-only row, read as non-inferiority on restic (above), **plus** the Linux book: paraphrases shown not lower than with 4 parts, and rejected unanswerable down by at most 1. Removing the whole context prefix already cost code recall 0.061 in Phase 2, so the heading is not an arm.
**Commit:** `chunk: embed <n> path components with each passage` (or, if 4 stays, record the arms and remove the knob)

## Task 8: exact-match boost for identifiers

The spec's 4.3 probe: unquoted `ERR_TOKEN_EXPIRED` ranked its document last of three, while quoting it ranked it first.

```go
// internal/core/analysis/ident.go
func Identifiers(query string) []string // tokens with '_' or '.' inside, camelCase or PascalCase with an inner capital, or letters+digits mixed; ≥ 4 runes; not inside quotes
```

- In `searchUncached`: for each identifier, `analyzePhrases` its text, then `docsWithPhrase` against the **keyword candidate set only** (cap 2,000 candidates; this avoids re-analysing the whole index). The documents found form a **third RRF list**, ordered by BM25, with weight `Weights.Ident` (0 = default, chosen here). It is soft: documents without the identifier are not removed, unlike a quoted phrase.
- `ranking.RRFRanker` gains `ScoreLists(lists [][]uint64, weights []float64, ...)`, or the third list is merged into the keyword RRF term. Pick whichever keeps `rrf_hybrid.go`'s shortcut exact; the test pins equality with the full sort.
- `Weights.Ident` enters `bucketKey`.

**Failing tests:**
- `TestIdentifiers`, a table: `ERR_TOKEN_EXPIRED`, `fmt.Errorf`, `newBackend`, `IndexPDF`, `utf8` yes; `Token`, `the`, `"quoted_one"` no.
- `TestIdentBoost_ExactConstantFirst`: the 4.3 probe, keyword-only and hybrid. It fails today.
- `TestIdentBoost_NoIdentifierUnchanged`: bit-identical results.
- `TestIdentBoost_HybridShortcutExact`; `TestIdentBoost_CacheKey`.

**Identifier subset:** the restic dev and test queries for which `Identifiers` returns something, written to `bench/labels/restic/ident-{dev,test}.txt`. Report the subset size; if dev has fewer than 40 queries, also report the full set and decide on the full set.
**Arms:** weight 0 (off), 0.5, 1, 2.
**Accept:** the code-only row on the identifier subset. Also report how often an identifier is detected on SciFact and NFCorpus. Expected under 5%; if higher, list samples, because false identifiers are the main risk.
**Commit:** `index: documents holding a query's identifier exactly get their own ranked list`

## Task 9: reranker repair (current model)

The spec's 4.2 defects: it discards the fused score, reads the opening of each text, is skipped under `Explain`, and runs to depth 50 at about 1.1 s per query.

```go
// reranker
type Options struct {
	Depth  int     // candidates rescored; 0 = default chosen here
	Blend  float64 // weight of the reranker's rank against the fused rank; 0 = default chosen here
	Window int     // words of best passage fed per candidate; 0 = fit the model window
}
func RerankWith(ctx context.Context, s Scorer, query string, raw []index.SearchResponse, text TextLookup, o Options) []index.SearchResponse
// pkg/zenith
func WithRerankOptions(depth int, blend float64) Option // experimental
```

- **Input:** `retrieval.BestPassage(text, query, words)`, with `words` sized so query plus passage fit `rerankMaxLen` (256). A 400-token part no longer loses its tail to truncation.
- **Output:** a rank blend over the top `Depth` candidates, `1/(k+r_fused) + Blend·1/(k+r_rerank)` with the engine's RRF k. The tail keeps its order below the head. This replaces the sigmoid overwrite (D8).
- `Explain` with a reranker: still skipped, but `Explain`'s output says so (one field), instead of silently differing from Search.

**Failing tests:** `TestRerank_FeedsBestPassage` (a fake scorer records its inputs: the matching middle of a long text, not its opening); `TestRerank_BlendKeepsStrongFused` (a fake scorer that inverts the order cannot move the fused first result below third at Blend 1); `TestRerank_DepthBound`; `TestRerank_FailureIsNoop` (kept).
**Arms** (first 150 queries of each dev set, D8): depth 10/20/50 × blend 0.5/1/2. Pick the best on nDCG, then run that arm and depth 10 on the full dev sets.
**Accept:** the general ranking rule **and** < 300 ms p95 added at the chosen depth. Otherwise reranking stays opt-in with the repaired defaults, which is the likely outcome on this CPU.
**Commit:** `reranker: best passage in, rank-blended out, bounded depth`

## Task 10: newer rerankers (needs the maintainer's OK to download)

- **Candidates**, restricted to **WordPiece** tokenizers (D9). None was verified offline; check licence, ONNX export, vocab and opset first:
  1. `cross-encoder/ms-marco-MiniLM-L-12-v2` (same vocab as today, twice the depth);
  2. `jinaai/jina-reranker-v1-tiny-en` (JinaBERT; check that its ONNX export runs on standard ORT ops);
  3. `cross-encoder/ms-marco-TinyBERT-L-2-v2` (the latency floor).
- Rejected: `bge-reranker-*`, `mxbai-rerank-*` and `gte-reranker-modernbert`, because they need a SentencePiece or BPE tokenizer (D9).
- Each candidate gets a `RerankerSpec`, `zenith models pull <id>`, and a `TestRerankerSpec_<id>` check of output shape on two pairs (CGo, skipped without the file).
- Arms: Task 9's chosen depth and blend, per model, on the first 150 dev queries, then the best one on the full dev sets.
- **Accept:** as Task 9. A model that passes becomes `DefaultRerankerID`; reranking is still off by default unless it passes the latency bar.

**Commit:** `modelspec: <ids> rerankers` (only the ones that pass; the rest are recorded and removed)

## Task 11: newer small embedders (needs the maintainer's OK to download)

- **Candidates**, WordPiece only (D9), unverified offline:
  1. `Snowflake/snowflake-arctic-embed-s` (384 dims, 512 window, query prefix);
  2. `Snowflake/snowflake-arctic-embed-xs`;
  3. `mixedbread-ai/mxbai-embed-xsmall-v1`.
- Each gets a `Spec` (prefixes and pooling read from the model card and its `1_Pooling/config.json`, never guessed) and an int8 export, the same as gte-small. Check the ONNX output names before wiring (as for LaBSE).
- Arms: each model with every kept Phase 3 change, rebuilt indexes, all three dev sets and both books.
- **Accept:** the general ranking rule, index time ≤ 1.5× gte-small, query p95 ≤ +20%.
- **Outcome:** a winner is added to the registry as **opt-in** (`--model`, `WithModel`). Changing the **bundled** default is listed for the maintainer (D10), not done here.

**Commit:** `modelspec: <ids> embedders, measured` (registry entries only for the ones that pass)

## Task 12: min-max fusion against RRF

```go
// internal/core/ranking/minmax.go
type MinMaxFuser struct{ Alpha float64; TopN int } // score = α·norm(cosine) + (1-α)·norm(kw); norm = min-max over this query's candidates
```

- Selected with `Weights.Fusion` (`""` = RRF, `"minmax:0.5"`), which enters the cache key. It works with Task 6's groups and Task 8's list (the identifier list is a 0/1 bonus inside the keyword term).
- **Failing tests:** `TestMinMax_Normalises` (constant scores give no NaN, a single candidate); `TestMinMax_AlphaExtremes` (α = 1 gives vector order, α = 0 keyword order); `TestMinMax_ImplementsScorer`.
- Arms: α 0.3, 0.5, 0.7 against the kept RRF configuration.
- **Accept:** the general ranking rule. The spec expects RRF to sit on a broad plateau. If min-max does not pass, delete the scorer (D11).

**Commit:** `ranking: min-max fusion, measured against RRF` (or the removal commit)

## Task 13: confirm once on test

- Build the binary at the final commit. Run each test set once with `hybrid,retrieve` (+`rerank` if Task 9 or 10 made it default):
  1. the kept configuration against the Phase 3 baseline;
  2. **leave-one-out** for each kept feature (its knob set off), which is one test look per feature;
  3. restic test, whole-w512 as reference (D3), never used to choose.
- **Accept:**
  - each kept feature's leave-one-out shows the gain its rule asked for on test, or at least no significant loss;
  - the kept configuration against the baseline shows no 95% interval entirely below zero on nDCG@10 or Recall@10, on any set;
  - long-fact ≥ 7/9; books within the guards.
- **A feature that passed on dev and fails on test** is reverted, not re-tuned (D12).

## Task 14: close the phase

- `EVAL.md`: an "After Phase 3" section with every table and exact command, and the whole-w512 test reference.
- `RELEVANCE_EXPERIMENTS.md`: every losing arm, and the knobs removed.
- `CLAUDE.md`: fusion and grouping, the identifier list, reranker options, `Retrieve` defaults (`MinRelevance`, `MaxPerSource`, sentence relevance), the path prefix.
- `REFERENCE.md`: new options and defaults; re-index note if Task 7 changed the layout.
- Stop and report.

---

## Non-goals

- Learned fusion, training or fine-tuning models, GPU inference.
- A SentencePiece or BPE tokenizer, and the models that need one (D9).
- Changing the bundled default embedder (D10), or recalibrating Search's `Relevance`. That curve is measured on the books (AUC 0.945), and Task 4 deliberately touches only `Retrieve`.
- Query rewriting, decomposition, sessions, graphs (spec section 5; Phase 6).
- The `Evidence` shape, `Expand`, `ExcludeIDs`, merging adjacent passages, MCP tool changes beyond `max_per_source` (Phase 4).
- Indexing speed, including whole files being about 4× faster, an ONNX session pool, the sorted id index (Phase 7).
- ROADMAP backlog E and F (Phase 7).

## Risks

- **Test-set reuse.** SciFact and NFCorpus test have been read many times, and restic test twice. Leave-one-out on test is still one look per feature, but small test gains (< 0.01) should be read as "no loss", not as wins.
- **Noise and throttling.** Single runs; the CPU throttles about 2×. Quality numbers are deterministic (sorted batches), but latency is not. Latency bars use runs on an idle machine with `typeperf` checked.
- **Grouping cost.** `GroupFunc` parses an id per vector candidate, which can be half the corpus. Bound: p50 up ≤ 10%. If it is above that, group only the top `MaxResults` of each list.
- **Cache correctness.** Every new option (`Group`, `Ident`, `Fusion`, rerank options) must enter the cache key. A missed one returns another configuration's results. Each task has a cache-key test.
- **Identifier false positives** on prose (`COVID-19`, `p53`, `IL6`) add a third list where it does not belong. Task 8 reports the fire rate on BEIR, and the veto row catches a loss.
- **Sentence relevance inflates noise.** A maximum over many sentences is more likely to be high by chance. It is limited to 8 candidates and 64 sentences, judged against the corpus floor, and guarded by token growth and the long-fact set. Unanswerable rejection in `Retrieve` is not measured anywhere, which is a known gap (Phase 5 measures it).
- **Model downloads.** Licences, export availability and unsupported ops are unverified. Tasks 10 and 11 can end with no candidate, and that is an acceptable outcome.
- **Interactions.** Experiments are stacked in the queue order. A later change could make an earlier one redundant; leave-one-out in Task 13 detects that.

## Decisions (taken by the planner; the maintainer should check them)

1. **D1 Dev chooses, test confirms once per feature, by leave-one-out at the end.** Reason: stacked experiments need one comparison per feature without reading test after every task. Cost if wrong: a feature that helps only together with another one might be dropped. Leave-one-out shows that case as no loss, and the rule then keeps it.
2. **D2 Code-only changes need a restic gain and no prose loss, not "2 of 3 sets".** Reason: only one code set exists. Cost if wrong: a code-specific change that overfits restic. Mitigated by the identifier subset being chosen by a rule, and by the test look.
3. **D3 Passages stay the default for code. Whole files with a 512 window are only a reference.** Reason: a whole file truncates silently past 512 tokens, which is the defect Phase 2 removed, and it cannot be cited by line range (Phase 4). Per-document fusion (Task 6) tests the likely cause of its better nDCG. Cost if wrong: code nDCG about 0.03 below what is reachable, and about 4× slower indexing until Phase 7.
4. **D4 `MaxPerSource` is pulled forward from Phase 4. If 1 and 2 tie, 2 wins.** Reason: it was measured to help, and it is a `Retrieve` ranking knob. A second passage often carries adjacent context that Phase 4's merging will use. Cost if wrong: a little nDCG left on NFCorpus; Phase 4 revisits it with answer coverage.
5. **D5 Sentence-level relevance only in `Retrieve`, only for the first 8 candidates below the floor, one embedding call, at most 64 sentences.** Reason: it fixes the limiter where it bites, without touching Search's book-calibrated curve, at bounded cost. Cost if wrong: the long-fact limit remains in Search, and up to about 100 ms is added to `Retrieve`.
6. **D6 The study's `MinRelevance` 0.2 is re-chosen on dev, after Tasks 3 and 4.** Reason: the study used test sets, and the cap and sentence relevance change the relevance distribution the floor acts on. Cost if wrong: the floor stays at 0.3 a little longer, and one extra dev sweep is spent.
7. **D7 The path prefix: the shortest non-inferior on code, tie-broken by the slide deck. The heading is always kept.** Reason: the prefix helps code, hurts short slides, and dropping all context lost 0.061 recall. Cost if wrong: either the slide-deck Relevance stays low (4 kept) or a little code recall is lost. A changed default makes CLI users re-embed once.
8. **D8 The reranker blends by rank, not by score. Sweeps run on 150 queries per dev set.** Reason: neither fused nor cross-encoder scores are calibrated, and rank blending is what RRF already does. 150 queries keep a sweep under about an hour. Cost if wrong: a score blend might do better; the sample may pick a slightly wrong depth, so the winner is re-run on the full set.
9. **D9 Only WordPiece models in Phase 3.** Reason: the only tokenizer in the repo is WordPiece, and the spec flags tokenizer risk. A new tokenizer family is its own project. Cost if wrong: stronger SentencePiece rerankers (`bge-reranker-base`) are not measured this phase.
10. **D10 A better embedder is added as opt-in. The bundled default does not change in Phase 3.** Reason: the bundled model is compiled into the binary, and every existing index records `onnx:gte-small`. Switching would force a model pull or a re-index on every user. Cost if wrong: new users miss a better default until the maintainer decides.
11. **D11 Min-max fusion is measured last and deleted if it does not pass.** Reason: the spec expects no headroom, and it should be measured on top of the real inputs (groups, identifier list). Cost if wrong: none beyond one sweep.
12. **D12 A feature that passes dev and fails test is reverted, not re-tuned.** Reason: re-tuning after a test look turns test into dev. Cost if wrong: a feature that is truly good but noisy is lost; it can be re-proposed with new data.
13. **D13 Five of the ten Phase 2 minors are fixed in Task 1; five are placed in Phases 4 and 7** (the table above). Reason: data-loss and wrong-text bugs first. The rest belong with the work that redefines them. Cost if wrong: small; none of the deferred five loses data.
14. **D14 The branch is `phase3-ranking`, cut from `phase2-chunking` until Phase 2 merges.** Reason: Phase 2 is not merged yet, and Phase 3 depends on it. Cost if wrong: a rebase after the Phase 2 review.

### Critical files for implementation
- D:\golang-projects\ZENITH\pkg\zenith\retrieve.go
- D:\golang-projects\ZENITH\pkg\zenith\relevance.go
- D:\golang-projects\ZENITH\internal\core\index\search.go
- D:\golang-projects\ZENITH\internal\core\index\phrase.go
- D:\golang-projects\ZENITH\internal\ai\reranker\reranker.go
- D:\golang-projects\ZENITH\bench\internal\evalrun\run.go
