# Phase 2 plan: every word reaches the index

Status: **approved by the maintainer, 2026-12-22** (all recommendations). Not started. Downloading the code corpus (Task 12) still needs a separate OK. Spec: [AGENT_RETRIEVAL.md](AGENT_RETRIEVAL.md), sections 4.1, 4.4, 4.5, 8 and 9 (Phase 2). The format follows [AGENT_RETRIEVAL_PHASE1.md](AGENT_RETRIEVAL_PHASE1.md). It is written so an implementing session can work through it in order without auditing the code again.

**Goal:** the embedder sees every word that is stored. Code and markdown keep their text, structure and line numbers. A user who added one document still gets one result under the id they chose.

**Architecture**

```
file (AddFile, watcher, CLI index, HTTP ingest, gRPC IndexPDF, C ABI add_file)
  -> internal/ingest/files.Extract(path, ext, id, splitter)   one extractor for every surface
       text: crawler.ExtractText (raw source for every code type, Go included)
       pdf:  page text -> splitter (bbox from byte->word ranges)
       image: OCR, unchanged
  -> pkg/zenith.AddFile: one atomic WAL entry = new passages + deletion of the old version's leftover passages

text (DB.Add/AddBatch/AddTransaction, MCP upsert, HTTP PUT, namespaces, Chroma shim, C ABI add)
  -> fits the model window?  yes: stored whole, exactly as today
                             no:  parts "id||c0..n-1" (|| is already reserved, so no caller id can collide)
  -> Search, Retrieve, Get, Delete, IDs and Count treat the parts as the document "id"

internal/ingest/chunk.Split(src, Options) -> []Chunk{Text, Embed, Start, End, Line, LineEnd, Heading}
  Text  = src[Start:End]; the chunks are contiguous and rebuild src exactly
  Embed = short path + heading + Text, used only for the vector (BM25 and Get see Text)
  sized in model tokens: the counter comes from the embedder (embedding.TokenCounter)
```

## Where the spec and the code differ today

| Spec claim | Code now |
|---|---|
| 4.5: `Citation.Source` is the chunk id, and `Result.Chunks` is always empty | Fixed in Phase 1 (`pkg/zenith/chunks.go` `fileChunk`). Search still does not group `#` passages: one file can fill the page. |
| 4.2: `Retrieve` skips `weightsFor`; HTTP retrieve lacks `min_relevance` | Both fixed in Phase 1. |
| Phase 2 file list | Missing places: `internal/serve/server/fileindexer.go` (gRPC IndexPDF has its own replace loop); `cmd/zenith/{dbadapters,sync,watch}.go` (the watcher's DB adapter lives there, not in `crawler`); `internal/ingest/reconcile` (`missingSource` does not know `#c<n>`); `internal/ingest/fileindex` (the hash cache would skip unchanged files, so a re-index would never happen); `internal/ai/{localembedder,embedding}` (token counting, window); `internal/store/storage/wal` (needs a helper that builds a batch record). |
| `AddFile` adds "as one atomic batch" | It calls `AddBatchWithAttrs`, which is not atomic (`AppendBatch`), and then removes stale passages in a second, separate write. The same add-then-remove pattern is copied in `server/fileindexer.go`, `sidecar/ingest_http.go` (+`DropStale`) and the watcher, which instead clears first and then adds. |
| — | **Latent bug:** `AddFile`'s stale scan `db.IDs(id+"#")` also deletes a caller's own document such as `guide#draft` when the file id is `guide`. |
| — | `Engine.IDsWithPrefix` is a full O(N) scan, and `AddFile` and the watcher call it once per file. Phase 2 roughly triples the number of documents. |
| "a parser per language" is a non-goal | `crawler/extractor.go` already imports `go/parser` (stdlib, no new dependency). `extractGo` keeps every identifier and comment and drops all string literals; 4.4 is accurate. |
| CLAUDE.md: without CGo the engine falls back to a "hash-based embedder" | `DeterministicEmbedder.Embed` returns `ErrEmbeddingUnavailable`: a no-CGo build stores **no vectors at all**. |
| Tokenizer | `maxLen=256` is one package constant shared by the embedder and the reranker. `encodeIDs` WordPiece-tokenizes the **whole** text before truncating it. `tokenizeWord` lacks BERT's 100-character word cap, so a long blob costs O(n²). `assets/vocab.txt` is committed (only `model.onnx` and the ORT libraries are gitignored), so exact token counts can be tested with `CGO_ENABLED=0` by reading the file from disk. |
| One chunk identity (Phase 1) | Ids are built in one place, but `ingest/files` and `AddFile` still emit different OCR ids (`#p3#img2` vs `#ocr3#c2`) and different attributes (`_page,_chunk,_bbox` vs `source,page`). |
| HTTP ingest | The `/ingest` route accepts only PDFs and images. Text reaches HTTP through `PUT docs`. |
| Batches sorted by id (Phase 1) | Still needed. Part ids sort `id||c10` before `id||c2`: deterministic, and harmless. |

## Rules for every task

- Write the failing test first, run it, and see it fail for the stated reason. Then fix.
- One commit per task, on branch `phase2-chunking`, never `main`. **No co-author or attribution lines** (the maintainer's rule).
- `go build ./... && go vet ./... && go test ./...` must pass with `CGO_ENABLED=1` **and** with `CGO_ENABLED=0`. Tests that need the model skip when `!db.Semantic()`. Every write-path test uses a fake embedder that implements `TokenCounter` (whitespace counting, window 32, hash vectors), so those tests run in both modes.
- No new dependencies. Temporary files go on `D:\gotmp`. Run `gofmt` only on files you touch.
- Timing: build the binary first (`go build -o D:/gotmp/retrieval.exe ./cmd/retrieval`), then run it. Never `go run` during a measurement, never compile while one runs, never run two measurements at once.
- Public API: additions only. Listed in decision D10. No signature in `pkg/zenith`, `internal/capi`, Python or Node changes.
- A test that changes only because a long document is now stored in parts gets its expectation updated, and the commit message says why. Never regenerate a golden file.

```bash
export PATH="/c/msys64/ucrt64/bin:$PATH" CGO_ENABLED=1 TMP=D:/gotmp TEMP=D:/gotmp GOTMPDIR=D:/gotmp
```

**Dependencies:** 1 -> 2. 3 is independent, but **must land before 4, 5 and 7**: its commit is the baseline. 4 -> 5 -> 6. 1, 2 -> 7 -> 8 -> 9. 10 after 7. 11 after 6 and 7. 12 needs the maintainer's permission only. 13 after 8 and 12. 14 last.

## Review focus: the five likeliest failure modes

1. **Replacing a document leaves stale or mixed passages** (short to long, long to short, shrinking, a crash halfway). Pinned by `TestAdd_ReplaceLongShortLong`, `TestAdd_ShrinkRemovesTailParts` and `TestPowerLoss_ChunkedReplace` (fsx sweep: after every cut point `Get` returns exactly the old version or exactly the new one).
2. **Stored chunks do not rebuild the original** (CRLF, leading whitespace, whitespace-only pieces, invalid UTF-8 removed by `sanitiseText`). Pinned by `FuzzSplit` / `TestSplit_RebuildsExactly` and `TestGet_ChunkedRoundTrip`. "Original" means the sanitised extracted text; this is documented.
3. **Truncation stays silent**, because the path and heading context pushes a chunk over the window. Pinned by `TestSplit_FitsWindow_RepoFiles` (real vocabulary, every `.go`/`.md` file in this repo) and `TestAddFile_EveryPassageFits`.
4. **Part ids leak, results duplicate, or attributes go missing** in Search, Explain, SortBy, facets, filters or the collection quota. Pinned by `TestSearch_ChunkedDocOneResult` (a table over all options) and `TestManager_UpsertLongDocCountsOnce`.
5. **Caller ids containing `#` are damaged**: AddFile's stale removal deletes `guide#draft`, or the parts of `notes#c1` get confused with file passages. Pinned by `TestAddFile_DoesNotRemoveCallerHashIDs` and `TestAdd_HashInCallerID`.

## File map

| Area | Files |
|---|---|
| Splitter (new) | `internal/ingest/chunk/{chunk,boundaries,estimate,chunk_test}.go`, `testdata/` |
| Tokens and window | `internal/ai/localembedder/{tokenizer,counter(new),embedder,reranker}.go`, `internal/ai/embedding/{tokens(new),cache}.go` |
| Identity and WAL | `internal/core/chunkid/chunkid.go`, `internal/store/storage/wal/atomic.go` |
| Library | `pkg/zenith/{chunking(new),zenith,txn,chunks,file,retrieve,relevance,result,options}.go` |
| Extraction | `internal/ingest/{crawler/extractor.go,pdf/indexer.go,files/files.go}` |
| Surfaces | `cmd/zenith/{dbadapters,sync,watch,doctor}.go`, `internal/ingest/{crawler/watcher.go,reconcile,fileindex}`, `internal/serve/server/{server,fileindexer}.go`, `internal/serve/collections/manager.go`, `internal/serve/sidecar/ingest_http.go`, `cmd/zenith-mcp/tools.go` |
| Engine (small) | `internal/core/index`: `IDsWithPrefixN` (stops early) and facet counting with a filter (Task 6) |
| Bench | `bench/internal/{dataset/code.go,evalrun/files.go,labels/}`, `bench/cmd/{retrieval,codelabels}`, `design/EVAL.md` |

---

## Task 1: the splitter

**Files:** create `internal/ingest/chunk/` as listed. It has no imports beyond the standard library.

```go
type Counter func(text string) int // model tokens, excluding [CLS]/[SEP]
type Lang int
const (Prose Lang = iota; Markdown; Code; Data)
func LangOf(path string) Lang      // by extension; unknown = Prose

type Options struct {
	MaxTokens int     // content budget per chunk (> 0)
	Window    int     // hard cap on Count(Embed): model window minus specials and DocPrefix
	Count     Counter // nil = Estimate
	Lang      Lang
	Path      string  // shown in Embed as ShortPath(Path); "" = none
	NoContext bool    // Embed == Text
}
type Chunk struct {
	Text, Embed   string
	Start, End    int    // bytes; Text == src[Start:End]
	Line, LineEnd int    // 1-based lines of the first and last non-space byte
	Heading       string // markdown heading path "A > B", or the enclosing declaration line
}
func Split(src string, o Options) []Chunk
func Estimate(text string) int
func ShortPath(p string) string // last 4 components, '/'-separated
```

**Algorithm (decisions, not code).**
- Boundary strength, from strongest:
  - (3) a markdown ATX heading outside ``` fences, or a code line in column 0 that opens a declaration. Declarations come from a keyword table per language family: Go `func/type/var/const/import`, Python `def/class/@`, JS/TS `export/function/class/interface/type/const`, Rust `fn/impl/struct/enum/trait/mod/pub`. The boundary moves up to include the comment or decorator lines directly above.
  - (2) a blank line.
  - (1) the end of a line.
  - (0) whitespace inside a line, then a rune boundary (never inside a UTF-8 sequence).
- Split recursively at the strongest boundary present; a piece over budget is split again at the next level. Then merge neighbours greedily while the sum stays within `MaxTokens`.
- Whitespace between pieces goes to the end of the preceding piece; leading whitespace goes to the first. No chunk is whitespace-only unless `src` is.
- Counts add up when a cut is at whitespace (WordPiece splits on whitespace and punctuation), so each piece is counted once. Only a rune-level cut is recounted.
- If the context line would break `Window`, shorten the heading first, then drop the path.
- Leave the heading out of `Embed` when `Text` already starts with it.
- **Choice of method:** a keyword table, not `go/parser`; see D5.

**Failing tests** (`chunk_test.go`):
- `TestSplit_RebuildsExactly` plus `FuzzSplit`: the texts concatenated equal `src`; `c[i].Start == c[i-1].End`; the chunks cover `[0, len)`.
- `TestSplit_NoWhitespaceOnlyChunk`.
- `TestSplit_RespectsBudget`: `Count(Text) <= MaxTokens` and `Count(Embed) <= Window`, with `Estimate` and with a stub counter.
- `TestSplit_PrefersStructure`: markdown cuts at headings before blank lines; a Go fixture chunk that starts at a declaration starts at its doc comment; a short function is never split.
- `TestSplit_FencedHashIsNotAHeading`.
- `TestSplit_Lines`: hand-computed `Line`/`LineEnd`; the CRLF fixture gives the same numbers as LF.
- `TestSplit_Heading`: `"Install > Windows"`; a chunk that starts inside a long function carries that function's signature line.
- `TestSplit_HugeLine`: a 1 MB single line splits in under 1 s, every `Text` is valid UTF-8, and every chunk fits.
- `TestSplit_Deterministic`; `TestSplit_SmallInputOneChunk`; `TestEmbed_Context` (format, `NoContext`, heading de-duplication, shortening).

**Run:** `go test ./internal/ingest/chunk/ -count=1` -> `ok  github.com/shramanb113/ZENITH/internal/ingest/chunk`, in both CGo modes.
**Commit:** `chunk: split text on headings, declarations and blank lines, sized in model tokens`

## Task 2: token counting and window size

**Files:** as in the file map. `counter.go` is pure Go (no build tag).

```go
// localembedder
func NewWordPieceCounter(vocab []byte, cased bool) (func(string) int, error)
func (e *Embedder) CountTokens(text string) int   // DocPrefix not included
func (e *Embedder) TokenBudget() int              // window - 2 - tokens(DocPrefix)
func (e *Embedder) WithWindow(n int) (*Embedder, error) // 128..512; shares the ONNX session
// embedding
type TokenCounter interface { CountTokens(string) int; TokenBudget() int } // budget 0 = unknown
```

- `maxLen` becomes a field `window` (default 256). The reranker keeps its own constant `rerankMaxLen = 256`.
- `Name()` does not change. A chunk that fits gets the same vector under any window at least as long as it.
- `CachingEmbedder` forwards `TokenCounter` and returns budget 0 when its base does not implement it.
- `tokenizeWord`: a word longer than 100 runes becomes `[UNK]`, as in the reference BERT tokenizer (D9). Counting and embedding use the same rule.

**How sizing works with `CGO_ENABLED=0`:** no model is available, so `buildEmbedder` returns the deterministic embedder, which has no `TokenCounter` and produces no vectors. `AddFile` sizes passages with `chunk.Estimate` (window 254, target 200). That is only lexical granularity; nothing is truncated. `Add` stores text whole (Task 5's rule). Because the counter is chosen by the embedder, not by the build, a `WithBM25Only` index chunks identically on both builds.

**Failing tests:**
- `TestWordPieceCounter_MatchesEncodeIDs`: on 50 texts, counter == `len(encodeIDs(t, 1<<20)) - 2`.
- `TestWordPieceCounter_LongWordIsLinear`: a 200k-rune word in under 50 ms.
- `TestEstimate_Calibration`: on this repo's `.go` and `.md` windows, `Estimate`/WordPiece is within [0.8, 1.6] for 90% of them. Tune `Estimate`'s constants here.
- `TestCachingEmbedder_ForwardsTokenCounter`.
- `TestTokenBudget_SubtractsDocPrefix` (a spec with a prefix).
- CGo only: `TestWithWindow512`: a 400-token text's vector differs between windows 256 and 512; a 100-token text's vector is bit-identical.

**Run:** `go test ./internal/ai/... -count=1` in both modes -> `ok` for each package.
**Commit:** `embedder: count tokens as the model does; window per embedder`

## Task 3: code-corpus tooling and the baseline commit (no download)

**Files:** `bench/internal/dataset/code.go` (+test, `testdata/code/` with 2 tiny snapshots), `bench/internal/evalrun/files.go` (+test), `-code DIR` in `bench/cmd/retrieval`, `bench/internal/labels/{labels,labels_test}.go`, `bench/cmd/codelabels/main.go`. Import only `pkg/zenith`; git runs through `os/exec` behind an interface.

```go
type Code struct {
	Name, Split string
	Snapshots   map[string]string      // snapshot id -> directory
	SnapshotOf  map[string]string      // query id -> snapshot id
	Queries     map[string]string
	Qrels       map[string]metrics.Rel // query id -> relative '/' paths
}
func LoadCode(dir, split string) (*Code, error) // <dir>/snapshots/<id>/, queries.jsonl, qrels/{dev,test}.tsv
func (c *Code) QueryIDs() []string
// labels
func FixedIssues(msg string) []int                // fixes/closes/resolves #N, same repo only
func Answers(changed []string) []string           // .go, not _test.go/vendor/testdata/generated
func Assign(fixParent string, snaps []string, isAncestor func(a, b string) bool) (string, bool)
func Query(title, body string) string             // title + "\n" + first 1000 bytes of body
```

**Runner, file mode:**
- Per snapshot: a fresh DB; walk the files in sorted order, skipping `.git`, `vendor` and `node_modules`. The extension list mirrors `crawler.SupportedExt` text types.
- Each file goes in with `AddFile(path, FileID(rel), FileAttrs{"file": rel})`. Files whose name contains `#` are skipped and counted.
- Ranked list: `Search(Limit(100), WithoutRelevance())`, then distinct `Attrs["file"]` in order. For `retrieve`: citations' `Attrs["file"]`, de-duplicated.
- Per-query scores are stored in query-id order, so `-compare` works across commits.
- **Also in this task:** for the BEIR `retrieve` config, rank `Citation.Source`, de-duplicated. That equals `ID` today, so the baseline is unchanged; it becomes necessary once BEIR documents have parts.

**Failing tests:** `TestFixedIssues` (table: "Fixes #12", "closes #3, #4", "other/repo#5" ignored); `TestAnswers`; `TestAssign`; `TestLoadCode_Fixture`; `TestRunFiles_FixtureBM25` (Recall@10 = 1 on the fixture).

**Run:** `cd bench && go test ./internal/... ./cmd/... -count=1` -> `ok`.
**Commit:** `bench: code corpus loader, label rules and file-level runner`. **Record this SHA in `EVAL.md` as the Phase 2 baseline.**

## Task 4: part ids and batch records

- `chunkid`: `func Part(doc string, i int) string` returns `doc||c<i>`. `Parse` reads it as `Ref{Doc, Index, Kind: "part"}`, splitting at the **first** `||` (callers cannot use `||`).
- `pkg/zenith.parseChunkID` delegates to `chunkid`.
- `wal`: `func BatchRecord(records []*Record) (*Record, error)` returns an `OpTypeBatch` record usable inside `AppendBatch`.

**Tests:** `TestPart_RoundTrip` (`"a#b||c12"` -> Doc `a#b`, Index 12); the legacy forms still parse; `TestBatchRecord_InAppendBatch` (replay expands the members in order; a torn tail drops whole groups, never part of one).
**Commit:** `chunkid: part ids for documents stored in pieces; wal: batch record helper`

## Task 5: long documents in the Add family

**Rule:** `Add`, `AddBatch` and `AddTransaction` (with and without attrs) split a text only when all of these hold:
- the embedder implements `TokenCounter` (the bundled models do);
- chunking is not `Disabled`;
- `CountTokens(text) > TokenBudget()`.

Short texts are stored byte for byte as today, with no new attributes. BM25-only and custom embedders are unchanged.

**Write path (under `db.mu`, `pkg/zenith/chunking.go`):**
- Parts are `chunkid.Part(id, i)`. Attrs = the user's attrs plus `_start, _end, _line, _line_end, _heading`; the chunk's own values win.
- Embedded text = `Chunk.Embed`: heading only, no path.
- Deletions: the whole `id` if it was stored whole, plus parts `>= n`. Existing parts are found by probing `GetText(Part(id, i))` until a miss, which is O(parts), not an `IDsWithPrefix` scan.
- WAL: each document that has parts or deletions is one `BatchRecord` inside `AppendBatch` (`AddBatch`), or the whole call is one `AppendAtomic` (`AddTransaction`).

```go
type ChunkOptions struct {
	MaxTokens int  // 0 = 200, capped at the model budget
	Window    int  // 0 = model default; experimental
	NoContext bool // experimental
	Disabled  bool // store text whole
}
func WithChunking(c ChunkOptions) Option
```

**Read side of ids:**
- `Get(id)` probes `Part(id, i)` and concatenates. It checks that each part's `_start` equals the previous part's `_end`, and returns an error naming the gap if not.
- `GetAttrs(id)` returns part 0's attributes without the position keys.
- `Delete` and `RemoveBatch` expand to every part and refuse a `||` id (`ErrInvalidID`). `RemoveByPrefix` refuses a prefix containing `||`.
- `IDs()` collapses parts to their document id.
- `Count()` counts documents as the caller sees them. Part statistics are computed lazily, then kept up to date by the write path (D2).
- The memory limit counts stored passages.

**Failing tests** (fake counting embedder, both modes):
- `TestAdd_LongDocStoredInParts`: `IDs() == ["doc"]`, `Count() == 1`, `Get` exact.
- `TestAdd_ShortDocUnchanged`.
- `TestAdd_ReplaceLongShortLong`; `TestAdd_ShrinkRemovesTailParts`.
- `TestAdd_IdempotentReAdd`: ids, `Get` and Search scores identical.
- `TestAdd_HashInCallerID`.
- `TestDelete_RemovesAllParts`; `TestDelete_PartIDRefused`; `TestRemoveByPrefix_RefusesPartSeparator`.
- `TestGetAttrs_Chunked`.
- `TestReopen_ReplaysParts`: after WAL replay and after a checkpoint.
- `TestPowerLoss_ChunkedReplace`.
- `TestAddTransaction_LongDocAtomic`.
- `TestWithChunking_Disabled`; `TestBM25Only_StoresWhole`.

**Run:** `go test ./pkg/zenith/ ./internal/store/... -count=1` in both modes -> `ok`.
**Commit:** `zenith: a document longer than the model window is stored in parts and read back as one`

## Task 6: reading grouped results

- `buildResults` keeps, internally, the best raw part id behind each result. It is used for `Result.Attrs` (the best part's attributes, so `_line` shows where the match is), for `sortResultsByAttribute` and for facets.
- `buildExplained` groups hits by document and keeps the best part's signals.
- `SearchWithFacets` passes one part per document to `FacetCounts`.
- Corpus `Facets`: parts get `_part` = index, and counting skips `_part > 0` through a new engine method `CorpusFacetCountsWhere(fields, topK, f *Filter)`. If that is not feasible on postings, document the over-count and say so in the report.
- `Retrieve`: `Citation.Source` = the document id; `Citation.ID` = the part id (D13).
- `zenith.Chunk` gains `Start, End, Line, LineEnd int; Heading string`, filled for the returned page. These are additive fields.

**Failing tests:**
- `TestSearch_ChunkedDocOneResult`: a table over plain search, `Explain`, `SortBy`, a filter on a user attr, a filter on `_line` with `Range`, `MinRelevance` and `SearchWithFacets`. Each case returns exactly one result `"doc"` with Score > 0, the user's attributes and Line > 0, and facets count it once.
- `TestFacets_ChunkedDocCountedOnce`; `TestRetrieve_ChunkedCitesParent`; `TestExplain_ChunkedGrouped`.

**Commit:** `zenith: Search, Explain, Retrieve and facets report a document in parts once, under its own id`

## Task 7: one way to extract files

- **crawler:** `.go` becomes raw source; delete `extractGo`. Fix the stale "Nerve sidecar" messages.
- **pdf:**
  - `ExtractChunks(path string, split func(page string) []chunk.Chunk)`; nil means the estimator default, used by the raw-engine indexer.
  - The page text is kept verbatim.
  - Bboxes come from byte ranges mapped to word ranges.
  - Delete `SplitPassages` and the 300/50-word windows.
- **files:**
  - `type Splitter func(text string, lang chunk.Lang, path string) []chunk.Chunk`, and `Extract(path, ext, docID string, split Splitter)` (plus `WithOCRStatus`).
  - It handles text, PDFs and images.
  - Passage attributes: `source`, `page` (PDF), `_page`, `_chunk`, `_bbox`, `_image`, and the five position keys.
  - Ids: `#c<n>`, `#p<p>#c<n>`, `#p<p>#img<n>` (D4).
- **AddFile:**
  - Calls `files.Extract` with the DB's splitter: target 200, `Path` = the FileID or source.
  - Replaces atomically: new passages plus stale deletions in one `AppendAtomic`.
  - Stale passages are the ids under `id#` that `fileChunk` confirms, so caller documents survive.
  - Accepts images.
  - New option `func FileSource(name string) FileOption` for uploads, where the path is a temp file.

**Failing tests:**
- `TestExtractText_GoIsRawSource`: contains `zorblax lease revoked: status 401` and equals the file bytes.
- `TestExtractChunks_PageRebuild`; `TestExtract_TextPassagesCarryPositions`.
- `TestAddFile_RebuildsFile`: on this repo's `README.md` and one `.go` file.
- `TestAddFile_EveryPassageFits`: real counter, CGo only; fake counter in both modes.
- `TestAddFile_EmbedsPathAndHeading`: the fake embedder records its inputs; the stored text has no prefix.
- `TestAddFile_ReplaceIsAtomic`: fsx sweep.
- `TestAddFile_DoesNotRemoveCallerHashIDs`; `TestAddFile_SourceOverride`.
- Update `chunk_identity_test.go` for the OCR id change.

**Commit:** `ingest: one extractor for every file surface; raw Go source; AddFile replaces a file atomically`

## Task 8: surfaces

- **cmd/zenith:**
  - `dbFileIndexer` is registered for every supported extension and calls `db.AddFile`.
  - After a successful add it deletes the old whole document at the absolute path, if there is one.
  - On `crawler.ErrNotIndexable` (the file was emptied) it removes the file's passages.
- **crawler watcher:** a `FileIndexer` that implements `interface{ ReplacesAtomically() bool }` is not cleared first.
- **reconcile:** `missingSource` uses `chunkid.Parse`.
- **fileindex:** `const LayoutVersion = "2"`.
  - `Mark` stores `LayoutVersion + ":" + hash`, so old entries never match and every file is re-indexed once.
  - Add `func (fi *Index) Outdated() int`.
- **gRPC:** `server.Store` gains `AddFile(ctx, path string, opts ...zenith.FileOption) (int, error)`, and `FileIndexer.Index` calls it.
- **collections:** `func (m *Manager) AddFile(ctx context.Context, id, path string, opts ...zenith.FileOption) (UpsertResult, error)`. The quota is the change in `IDs(docID+"#")`.
- **HTTP ingest:** uses `Manager.AddFile` with `FileSource(header.Filename)`. `DropStale` is no longer called there.
- **MCP:** the upsert reply says "stored as N passages" when a document was split.

**Failing tests:**
- `TestWatcher_SelfReplacingIndexerNotPreCleared`.
- `TestIndexDirectory_TextFilesBecomePassages`: `.md`/`.go` files become passages with `source`; the old whole document is gone after re-indexing; an emptied file loses its passages.
- `TestSourceOf_PlainChunk`; `TestMark_SaltedWithLayout`; `TestFileIndexer_UsesAddFile`.
- `TestManager_AddFileQuota`; `TestManager_UpsertLongDocCountsOnce`.
- `TestPutLongDoc_GetReturnsWhole` (sidecar).
- MCP `TestUpsertLongDocument_GetDocumentWhole`: one search hit.

**Commit:** `cli, http, grpc, mcp: every file goes through AddFile; long documents through Add`

## Task 9: detect old layouts

- `func (db *DB) StaleLayout(sample int) (stale, checked int)` checks up to `sample` documents, using the new `Engine.IDsWithPrefixN`, which stops early. A document is stale if it is:
  - a file passage without `_start`, or
  - (when chunking is active) a whole document over the token budget.
- `zenith index` prints "chunk layout changed: re-indexing N files once" when `Outdated() > 0`.
- `zenith doctor` adds a "layout" row with the fix: `zenith index <dir>` or re-add.
- `watch start` warns.
- A collection logs one warning when it opens.

**Tests:** `TestStaleLayout_DetectsOldPassages` (an old-style `f#c0` added with a `source` attr counts as stale); `TestStaleLayout_CleanAfterReAdd`; a doctor test.
**Commit:** `zenith: report documents stored in an older layout and how to re-index`

## Task 10: acceptance checks that need no corpus

- **`TestFactAnyPosition`** (CGo only):
  - Three long documents (about 3,000 tokens of distinct, realistic text) with a planted fact at 2%, 50% and 98%.
  - A paraphrased query; documents added through `Add` and through `AddFile`.
  - Expect the document ranked first with Relevance >= 0.5 at every position.
  - Run it once at the baseline SHA and record in the commit message that it fails there. (The 4.1 probe gave a fact at the end Relevance 0.00.)
- **`TestRebuild_RepoFiles`:** every `.go` and `.md` file in this repo, added with `AddFile`, rebuilds exactly.
- **Growth:** run the runner's file mode on this repo itself, at the baseline SHA and at HEAD. Record passages, bytes, index seconds and p50/p95 in `EVAL.md`.

**Commit:** `zenith: a fact anywhere in a long document is found by meaning`

## Task 11: no loss on prose

Run SciFact and NFCorpus `test` (`bm25,hybrid,retrieve`) and both book sets, at the baseline SHA and at HEAD. Long BEIR documents now get parts.

**Accept:** no significant loss, meaning no 95% interval entirely below zero on nDCG@10 or Recall@10. Report the change in index time and bytes. A gain is reported as a measurement, not tuned for.

---

### Go/no-go gate: everything above is mergeable without the corpus

## Task 12: the code corpus (needs the maintainer's permission)

**Candidates.** None of the following could be verified offline: repository sizes, issue counts, how consistently fixes are linked, licences, or current activity. Check size and licence at `https://api.github.com/repos/<o>/<r>` before cloning.

1. **navidrome/navidrome**: a Go music server, relatively little known. Fixes are squash-merged with `(#NNNN)`, so the issue link is in the PR body and the PR list API is required.
2. **woodpecker-ci/woodpecker**: Go CI (Drone fork), little known, squash merges, "closes #N" in PRs.
3. **restic/restic**: Go only, with merge commits. Its `changelog/unreleased/issue-NNNN` files link the issue and the PR in git itself, so it has the best label provenance. It is better known, which matters for Phase 5.

**Download** (only once approved), into its own directory `D:/gotmp/corpus/<r>/`. The data is treated as untrusted: nothing inside it is built or run, it is only read.
- `git clone https://github.com/<o>/<r> repo`. A full clone is needed, because old snapshots need their blobs. Likely tens to a few hundred MB.
- Page through `https://api.github.com/repos/<o>/<r>/issues?state=closed&per_page=100` and the same for `pulls`. Likely 5–30 MB. The maintainer has no `gh` CLI, and unauthenticated access allows 60 requests an hour, so the fetch must pause and resume at the limit.
- Issue text stays local, never committed. Labels (ids and paths) and the scripts are committed.

**Labels (`codelabels`):**
- Link: the PR body or commit message names the fixed issue; the issue is closed as completed and is not a PR.
- Changed files: `git diff --name-only M^1 M` for merge commits, `M^ M` for squash commits.
- Answers: non-test `.go` files that exist in the snapshot. Keep queries with 1–10 answers.
- Query: `Query(title, body)`.
- Snapshots: 6–8 release tags. Each query uses the newest snapshot that is an ancestor of the fix's first parent, so the answer cannot leak (D11).
- Split: older snapshots are **dev**, the newest 2 are **test**. Target at least 300 queries in all, at least 150 in test.

**Hand-check 50:** a seeded sample goes to `check.csv` (issue, title, url, files, verdict ok/partial/wrong). Report the agreement rate. If more than 20% are wrong, tighten the filters (for example at most 5 files) and re-sample.

## Task 13: measure and decide

- Build the binary, then run each arm alone.
- **Baseline:** `git worktree add D:/gotmp/zenith-base <BASELINE>` and run `hybrid` there.
- **Arms**, each varying one thing from the default `c200` (200 tokens, window 256, context prefix on):
  - `c128`
  - `c400-w512` (400 tokens cannot fit a 256 window, so the two go together)
  - `whole-w512`: chunking `Disabled` plus window 512, the cheap alternative
  - `c200-noctx`
- Choose the size and prefix on **dev** by Recall@10; ties go to the smaller index.
- Confirm **once** on **test**: chosen vs baseline, paired bootstrap, 95% interval.
- **Accept:** test Recall@10 interval above zero; Task 10 passes; Task 11 shows no significant loss.
- Report index seconds and bytes per arm, and query p50/p95/p99 (the 512 window costs about 3–4× per document).
- If the interval does not clear zero, follow D12.

## Task 14: close the phase

- `EVAL.md` gets the tables and exact commands.
- Arms that lost go to `RELEVANCE_EXPERIMENTS.md`, and their knobs are removed (D10).
- `CLAUDE.md`: chunking, part ids, the no-CGo vector statement, the attribute list.
- `REFERENCE.md`: attributes, `WithChunking`, `FileSource`, `StaleLayout`, the re-index note.
- Stop and report.

---

## Decisions for the maintainer

1. **Chunk inside `DB.Add` and its family, transparently.** *Recommended: yes*, using `id||c<n>` parts and grouping, only for bundled models, with `WithChunking{Disabled}` to opt out. It covers MCP, HTTP PUT, namespaces, the Chroma shim, the C ABI, Python and Node with no API change. The alternative is a new `AddDocument` method, which leaves `Add` truncating silently.
2. **`Count()` and `IDs()` report documents as the caller sees them, not stored passages.** *Recommended: yes.*
3. **File passages (`#c`) stay ungrouped in Search** (Phase 1's decision; grouping is a Phase 4 option). *Recommended: keep.*
4. **Every file surface goes through `AddFile`, with one attribute set and one OCR id form** (`#p<p>#img<n>`; `AddFile`'s old `#ocr<p>#c<n>` is dropped). *Recommended: yes*, since a re-index is already approved.
5. **`go/parser` or a keyword table.** *Recommended: the keyword table, for every language.* gofmt puts every top-level declaration in column 0 under its doc comment, so the table finds the same boundaries on formatted Go. One code path serves all languages, in line with the non-goal. `go/parser` fails on partial or build-tagged files and would need this fallback anyway. A boundary placed inside a raw string costs only a less tidy cut, never correctness. Try `go/parser` only if dev shows boundary errors.
6. **No overlap between chunks.** *Recommended.* Rebuilding is plain concatenation, and storage shrinks. `_start`/`_end` would allow overlap later.
7. **Defaults:** 200 tokens and window 256 provisionally, final values chosen on dev in Task 13.
8. **Context prefix:** the last 4 path components plus the heading path; `Add` documents get the heading only. *Recommended.* It is the same wherever the files are checked out, so bench runs repeat.
9. **WordPiece: a word over 100 runes becomes `[UNK]`.** *Recommended: yes.* It matches the reference tokenizer and removes the O(n²) case. It changes vectors only for such words.
10. **Public additions:**
    - `WithChunking`/`ChunkOptions`
    - `FileSource`
    - `DB.StaleLayout`
    - new `Chunk` fields
    - `collections.Manager.AddFile` (internal)

    *Recommended:* keep `MaxTokens` and `Disabled`; `Window` and `NoContext` stay only if their arm wins. Two behaviour changes need calling out: `Citation.ID` becomes `id||cN` for long `Add` documents, and `AddFile` accepts images.
11. **Corpus:**
    - which repository, and permission to download it;
    - labels from the public list APIs, rate-limited, with no token;
    - query = title plus 1,000 bytes of the body;
    - answers = non-test `.go` files;
    - snapshots grouped by release tag;
    - who hand-checks the 50.

    *Recommended:* restic for label quality, or navidrome if a lesser-known repository matters more (Phase 5).
12. **If Recall@10 does not clear zero.** *Recommended:* keep the splitter as a correctness fix, provided nothing shows a significant loss, mark the code criterion as failed in `EVAL.md`, and let the maintainer decide.
13. **`Citation.ID` for a long `Add` document is the part id; `Source` is the caller's id.** *Recommended: accept.*

## Risks

- **Growth:** roughly 3–4× the passages for code and 2–3× for markdown. Total embedded tokens roughly triple for Go, at shorter sequences. Indexes cross the 20k-document HNSW threshold sooner. All of this is measured in Tasks 10 and 13; flag anything over 4×.
- **O(N) prefix scans:** `IDsWithPrefix` runs once per PDF file during replace, and in reconcile and `StaleLayout` sampling. The part probe avoids it on the hot path. A sorted id index is Phase 7.
- **BEIR scores move** because long documents get parts. Task 11 reports the change both ways.
- **Corpus facets** may over-count parts if the engine cannot filter postings (Task 6 fallback).
- **Label noise and leakage:** handled by the hand-check, grouped snapshots and existence filters. A famous repository may already be known to the Phase 5 agent.
- **Users must re-index.** The CLI re-indexes once by itself (salted hashes). Library, MCP and HTTP users get the `StaleLayout` and doctor messages and must re-add.
- **Reserved attributes:** a user attribute named `_start`, `_line` and so on is overwritten on parts. Document it.
- **The raw-engine path** (`zenith index --storage-dir`, `ingest/pdf.PDFIndexer`) keeps its `||` ids and uses the estimator. It is out of scope.
- **The window 512 arm** also lengthens query embedding (to 512). Read that arm with that confound in mind.

### Critical Files for Implementation
- D:\golang-projects\ZENITH\pkg\zenith\zenith.go
- D:\golang-projects\ZENITH\pkg\zenith\file.go
- D:\golang-projects\ZENITH\internal\ingest\files\files.go
- D:\golang-projects\ZENITH\internal\ai\localembedder\tokenizer.go
- D:\golang-projects\ZENITH\bench\internal\evalrun\run.go
