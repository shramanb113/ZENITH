# Phase 1 plan: measure the shipped path, fix what it exposes

Status: **approved by the maintainer (2026-12-22), in progress.** See [AGENT_RETRIEVAL.md](AGENT_RETRIEVAL.md), section 10.
Written so an implementing session (Sonnet) can work through it in order without re-auditing.

**Goal:** one command scores ZENITH through its public API; `Retrieve` and `Search` rank alike;
synonyms stop beating exact words; chunks have one identity.

**Rules for every task**
- Write the failing test first, run it, see it fail for the stated reason, then fix.
- One commit per task, on a branch, not `main`. No Claude attribution line in commits.
- `go build ./... && go vet ./... && go test ./...` with `CGO_ENABLED=1` and with `CGO_ENABLED=0`.
- No on-disk format change and no re-index in this phase. If a task seems to need one, stop and ask.
- Never run two measurements at once, or compile during one. Put temporary files on `D:\gotmp`.
- `gofmt` only the files you touch.

**Environment (Git Bash)**

```bash
export PATH="/c/msys64/ucrt64/bin:$PATH" CGO_ENABLED=1 TMP=D:/gotmp TEMP=D:/gotmp GOTMPDIR=D:/gotmp
```

Dependencies: 1 -> 2 -> 3, then 4 and 5 (they need the baseline). 6 and 7 are independent.

---

## Task 1: ranking metrics

**Files:** create `bench/internal/metrics/ranking.go` and `ranking_test.go`. Leave `RecallAt10` alone.

```go
// Rel is the graded relevance of each document for one query; absent or 0 = not relevant.
type Rel map[string]int

func NDCG(ranked []string, rel Rel, k int) float64      // gain = grade, discount = log2(rank+1)
func Recall(ranked []string, rel Rel, k int) float64
func Precision(ranked []string, rel Rel, k int) float64 // divides by k, even for a short list
func MRR(ranked []string, rel Rel, k int) float64
func Hit(ranked []string, rel Rel, k int) float64       // 1 or 0

// PairedBootstrap returns the mean of b-a and its 95% interval. a and b hold
// one score per query, in the same query order. The seed makes it repeatable.
func PairedBootstrap(a, b []float64, rounds int, seed int64) (mean, lo, hi float64)
```

`beir_test.go` uses binary gain. Keep a `Binary(rel Rel) Rel` helper so new and old numbers can be compared.

**Tests:** a perfect ranking scores 1 on NDCG, Recall and MRR; hand-computed NDCG for relevant items at ranks 2
and 3; an empty ranking scores 0; a query with no relevant documents scores 0, never NaN; a duplicate id in
`ranked` counts once; bootstrap of identical arrays gives `0, 0, 0`; a constant +0.1 shift gives an interval of exactly +0.1.

**Run:** `cd bench && go test ./internal/metrics/`

## Task 2: dataset loader with splits

**Files:** create `bench/internal/dataset/beir.go`, `beir_test.go`, and a 3-document fixture in `testdata/`.

```go
type Set struct {
	Name, Split string
	Docs        map[string]string      // id -> "title. text", as beir_test.go builds it
	Queries     map[string]string
	Qrels       map[string]metrics.Rel // only queries that have a judgement
}
func LoadBEIR(dir, split string) (*Set, error) // split is the qrels file name: test, dev, train
func (s *Set) QueryIDs() []string              // sorted, so runs are repeatable
```

Return an error naming the missing file. Do not skip silently. Some lines exceed `bufio.Scanner`'s default buffer: raise it to 64 MB.

## Task 3: the runner, and the baseline

**Files:** create `bench/cmd/retrieval/main.go`, `bench/internal/evalrun/{run,run_test}.go`, `design/EVAL.md`.

```
go run ./cmd/retrieval -data .cache/beir/scifact -split test -work D:/gotmp/eval \
    -config bm25,dense,hybrid,hybrid-w2,rerank,retrieve -models .cache/models -out scifact.json
```

Import **only** `pkg/zenith`; the point is to measure what users get.

| Config | How |
|---|---|
| `bm25` | a separate index opened with `WithBM25Only()` |
| `dense` | `WithWeights(1e6, 0, 0)`; label it "dense-dominant", because the public API cannot remove the keyword list |
| `hybrid` | shipped defaults, no overrides |
| `hybrid-wN` | `WithWeights(N, 0, 0)` |
| `rerank` | `WithReranker(true)`, `WithModelsDir(...)` |
| `retrieve` | `DB.Retrieve` with `MaxTokens: 2000`; ranked list = `Citations[].ID` in order; also report `Tokens` |

- Open with `WithRequireSemantic()` for every config but `bm25`: a silent fallback would fake the results.
- Open with `WithQueryCacheSize(0)`, `Limit(10)` and `WithoutRelevance()`. `Retrieve` keeps its default relevance floor.
- Discard one warm-up pass before timing.
- Output per config: NDCG@10, Recall@10, Precision@3, MRR@10, Hit@10, p50/p95/p99, index time, on-disk bytes, git commit, model, CPU.
- Never mask a failed run: exit non-zero if any config produced no rows.
- Save **per-query** scores to the JSON. `-compare a.json b.json` prints the paired-bootstrap interval per metric.

**Test:** run `bm25` end to end on the Task 2 fixture.

**Baseline:** run SciFact and NFCorpus (`test`), then both `demo/eval` sets with `demo/eval/run_eval.py`. Record the tables in
`design/EVAL.md` with the exact commands. The probe numbers in `AGENT_RETRIEVAL.md` section 4.2 should reproduce to within
0.002. If they do not, find out why before going on.

## Task 4: `Retrieve` and `Search` rank alike

**Files:** `pkg/zenith/retrieve.go`, `pkg/zenith/relevance.go`, new `pkg/zenith/rank_parity_test.go`.

1. **Failing test** (`package zenith`, CGo-only: skip when `!db.Semantic()`). Index about 30 short texts. For several queries of
   three or more words, check that `Retrieve` with `Diversity: 1, DuplicateThreshold: -1, MinRelevance: -1, MaxTokens: 100000,
   Candidates: 30` cites ids in the same order as `Search` with `Limit(30)`. Choose texts whose order differs between
   weights 2 and 8, or the test proves nothing: assert that difference first.
2. **Fix:** `retrieve.go` passes `weightsFor(query, so.weights)` to `SearchFilteredWeighted`.
3. **Weight:** set `questionVectorWeight` according to the maintainer's answer to decision 2. To choose a new value, sweep
   {2, 3, 4, 6, 8} on **SciFact `train` and NFCorpus `dev`** plus both `demo/eval` sets, and confirm once on `test`.
4. Update the comment above `questionVectorWeight` with the numbers, and add the sweep to `EVAL.md`.

## Task 5: a synonym counts for less than the word typed

**Files:** `internal/core/analysis/analyzer.go`, `internal/core/ranking/bm25.go`, `internal/core/index/{search,engine}.go`,
`internal/core/config/config.go`, with tests beside each.

1. **Failing test** in `internal/core/index`, keyword-only engine. Documents: `exact` = "the token was rejected by the gateway
   after the session closed", `syn` = "word term lexeme". Query `token` must rank `exact` first. Today `syn` can win, because three
   rare synonyms outscore one exact word.
2. `AnalyzeQuery` marks both prefix-resolved terms and synonyms as `SYNONYM`. Add a token type `RESOLVED` and use it for the first, so
   **prefix completion keeps its full weight**. Find other readers of `Token.Type` before changing it.
3. `BM25Scorer`: add

   ```go
   type WeightedTerm struct { Term string; Weight float64 }
   func (s *BM25Scorer) QueryWeighted(terms []WeightedTerm) []BM25Result
   ```

   and make `Query` call it with weight 1. A repeated term adds up, as `termCount` does now. Keep the **sorted accumulation order**
   (the comment there explains the arm64 bug it prevents). With all weights at 1 the result must be bit-identical:
   `bm25_postings_test.go`, `bm25_determinism_test.go` and `oracle_test.go` must pass unchanged.
4. `Config.SynonymWeight float64`. `lexicalPhase` drops synonym tokens when it is 0. Otherwise it passes the weight to BM25 and multiplies
   the synonym's fragment and phonetic contributions in `lexicalPass`. Do not fuzzy-expand synonyms.
5. **Explain must agree with search.** `planExplain` builds `lexTerms` from the same synonyms, and `ExplainFiltered` and `ExplainIDs` score with
   it. Relevance depends on those scores, so apply the same weight there. `explain_ids_test.go` guards the two paths against each other.
6. Synonyms loaded with `--synonyms` share the table (`LoadSynonyms` merges into `synonymMap`). Keep them in a separate map, because they are
   the user's explicit intent: `SynonymWeight` governs the built-in table, and loaded ones keep a fixed 0.4 even when it is 0.
7. **Default:** the maintainer's answer to decision 3. SciFact and NFCorpus cannot decide it: turning synonyms off moved them by at most 0.001.
   Use them only to confirm no loss, and re-check on the code corpus in Phase 2.
8. Golden-file tests record search results. If one changes only because of synonyms, set `SynonymWeight: 1` in that test. Do not regenerate the file.

## Task 6: one chunk identity

**Files:** create `internal/core/chunkid/{chunkid,chunkid_test}.go`; edit `pkg/zenith/{zenith,file,retrieve}.go`, `internal/ingest/files/files.go`.

```go
type Ref struct {
	Doc   string // the file or document the chunk came from
	Page  int    // 0 = none
	Index int
	Kind  string // "", "img" or "ocr"
}
func (r Ref) String() string
func Parse(id string) (Ref, bool) // false = not a chunk id
```

`Parse` must read every form already stored: `doc||p3||c1||text||x,y,w,h`, `doc#p3#c1`, `doc#p3#img2`, `doc#ocr#c1`, `doc#ocr3#c1`, `doc#c4`.
Match from the **end**, with a strict pattern. A user's own id such as `issue#c` or `guide#chapter` must not parse.

An id a user chose can still look like a chunk (`notes#c1`). So only treat a `#` id as a chunk when its attributes confirm it: `AddFile` sets
`source`, and `ingest/files` sets `_page` or `_chunk`. Test this case explicitly.

1. **Failing tests:** after `AddFile(auth.go, FileID("auth.go"))`, `Retrieve` gives `Citation.Source == "auth.go"` and the full chunk id in
   `Citation.ID`; `Result.Chunks` is filled with the right index and page.
2. Use `chunkid` in all three places that build ids. **Emit the same strings as today**, so existing indexes keep working.
3. **Leave `Search` grouping alone.** Collapsing `#` chunks into one result per file changes results for every caller, including the demo and
   `run_eval.py`. It belongs to Phase 4 as an explicit option.

## Task 7: HTTP retrieve parity

**Files:** `internal/serve/sidecar/collections_http.go`, its test, `pkg/zenith/client.go`, `reference/REFERENCE.md`.

`POST /v1/collections/{id}/retrieve` accepts `min_relevance` with the same meaning as MCP: omitted means 0.3, -1 keeps everything. **Failing
test:** an unrelated passage appears with `-1` and is absent with `0.9`. Add the field to the Go client if it wraps this route.

## Task 8: close the phase

- Run Task 3's full matrix again. `EVAL.md` gets before and after tables with bootstrap intervals.
- Move anything that did not help to `design/RELEVANCE_EXPERIMENTS.md`, and remove its code.
- Update `CLAUDE.md` (weights, synonyms, chunk ids) and the stale statements it contradicts.
- Stop and report. Do not start Phase 2.

**Done when:** all tests pass with and without CGo; every defect above has a regression test that failed first; no dataset shows a
significant loss against the baseline; anyone can rebuild the tables from the commands in `EVAL.md`.
