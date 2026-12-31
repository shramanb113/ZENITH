# Retrieval evaluation

Scores for ZENITH as a library user gets it: everything goes through `pkg/zenith`, or through the
Python binding for the two book sets. Every table can be rebuilt with the commands below.

## How to run

Data: the BEIR `scifact` and `nfcorpus` sets in `bench/.cache/beir/`. Machine for all numbers below:
12 logical CPUs, windows/amd64, Go 1.26.1, bundled model (`gte-small`, int8).

```bash
export PATH="/c/msys64/ucrt64/bin:$PATH" CGO_ENABLED=1 TMP=D:/gotmp TEMP=D:/gotmp GOTMPDIR=D:/gotmp
cd bench
go run ./cmd/retrieval -data .cache/beir/scifact -split test -work D:/gotmp/eval \
    -config bm25,dense,hybrid,hybrid-w2,retrieve -out results/phase1/scifact.json
# the reranker is about 1 s per query, so it runs on the first 100 queries
go run ./cmd/retrieval -data .cache/beir/scifact -split test -work D:/gotmp/eval \
    -models .cache/models -config hybrid,rerank -max-queries 100 -out results/phase1/scifact-rerank.json
# compare two runs: mean change and 95% paired-bootstrap interval per metric
go run ./cmd/retrieval -compare results/phase1/before.json results/phase1/after.json
```

The same two commands with `nfcorpus` give the second set. The book sets need the C library and your
own copy of each PDF, with an empty `demo/.pdf_cache`:

```bash
go build -buildmode=c-shared -o D:/gotmp/libzenith.dll ./cmd/libzenith
export ZENITH_LIB=D:/gotmp/libzenith.dll PYTHONIOENCODING=utf-8
python demo/eval/run_eval.py database_internals "path/to/Database Internals.pdf"
python demo/eval/run_eval.py linux_basics "path/to/Linux-Basics-Course-Study-Guide-1-1.pdf"
```

Run one measurement at a time, and do not compile while one runs.

## Baseline (commit af6b8f2, before any ranking change)

### SciFact `test` (5,183 documents, 300 queries)

| config | nDCG@10 | Recall@10 | P@3 | MRR@10 | Hit@10 | p50 ms | p95 ms | tokens |
|---|---|---|---|---|---|---|---|---|
| keyword only | 0.6887 | 0.8202 | 0.2544 | 0.6526 | 0.8400 | 7.6 | 15.0 | |
| dense-dominant | 0.7174 | 0.8279 | 0.2622 | 0.6863 | 0.8400 | 11.5 | 15.1 | |
| shipped `Search` | 0.7285 | 0.8412 | 0.2644 | 0.6973 | 0.8533 | 11.1 | 15.0 | |
| `Search`, vector weight 2 | 0.7410 | 0.8696 | 0.2667 | 0.7046 | 0.8800 | 11.0 | 15.0 | |
| shipped `Retrieve`, 2000 tokens | 0.6937 | 0.7904 | 0.2522 | 0.6686 | 0.8033 | 27.0 | 194.1 | 1375 |

### NFCorpus `test` (3,633 documents, 323 queries)

| config | nDCG@10 | Recall@10 | P@3 | MRR@10 | Hit@10 | p50 ms | p95 ms | tokens |
|---|---|---|---|---|---|---|---|---|
| keyword only | 0.3323 | 0.1606 | 0.3715 | 0.5349 | 0.7028 | 2.7 | 6.3 | |
| dense-dominant | 0.3557 | 0.1744 | 0.3839 | 0.5554 | 0.7121 | 7.0 | 9.5 | |
| shipped `Search` | 0.3619 | 0.1765 | 0.3953 | 0.5699 | 0.7245 | 7.0 | 9.5 | |
| `Search`, vector weight 2 | 0.3613 | 0.1755 | 0.3953 | 0.5764 | 0.7399 | 6.5 | 9.5 | |
| shipped `Retrieve`, 2000 tokens | 0.3189 | 0.1442 | 0.3932 | 0.5663 | 0.6687 | 14.5 | 168.9 | 1218 |

### Reranker (first 100 queries)

| set | config | nDCG@10 | Recall@10 | p50 ms |
|---|---|---|---|---|
| SciFact | shipped `Search` | 0.7250 | 0.8380 | 11 |
| SciFact | with reranker | 0.6291 | 0.6787 | 1123 |
| NFCorpus | shipped `Search` | 0.3600 | 0.1519 | 7 |
| NFCorpus | with reranker | 0.3380 | 0.1393 | 1149 |

The current reranker loses quality on both sets and is about 100 times slower. It stays off.

### Book sets (threshold 0.5)

| set | answered | first result right | precision@3 | unanswerable rejected | hard paraphrases: shown / first / top 3 (of 10) |
|---|---|---|---|---|---|
| Database Internals | 54/54 | 47/54 (87%) | 99/160 (62%) | 28/30 | 9 / 4 / 8 |
| Linux Basics | 46/46 | 36/46 (78%) | 90/132 (68%) | 27/30 | 5 / 5 / 5 |

## Reproducibility

The first baseline run did not repeat: two index builds of the same data ranked 6 of 100 SciFact
queries and 25 of 100 NFCorpus queries differently. `AddBatch` embedded documents in Go's random map
order, and the int8 model's output for a text depends on the other texts in its batch (up to 0.008
per component). Since af6b8f2 the batch is sorted by id, and two builds score every query
identically.

This also explains the gap to the earlier probe in `AGENT_RETRIEVAL.md` section 4.2, which was run
with random batch order. On SciFact with weight 2 it read nDCG@10 0.7384 against 0.7410 here, outside
the 0.002 the Phase 1 plan asked for; its other figures for `Search` are within 0.004.

Vectors still depend on how documents are grouped into calls: adding them one at a time and adding
them in one batch do not give bit-identical indexes.

## Question weight sweep

The weight of the semantic list for queries of three or more words. Tuned on splits the tables
above do not use. Rebuild with `-config q-w2,q-w3,q-w4,q-w6,q-w8` on `-split train` (SciFact,
809 queries) and `-split dev` (NFCorpus, 324 queries), and by changing `questionVectorWeight`,
rebuilding the C library and running the book sets.

| weight | SciFact nDCG@10 | SciFact Recall@10 | NFCorpus nDCG@10 | NFCorpus Recall@10 | Database book: first right / P@3 | Linux guide: first right / P@3 |
|---|---|---|---|---|---|---|
| 2 | 0.7325 | 0.8555 | 0.3462 | 0.1631 | 78% / 61% | 74% / 65% |
| 3 | 0.7298 | 0.8479 | 0.3470 | 0.1613 | 80% / 62% | 76% / 68% |
| 4 | 0.7263 | 0.8433 | 0.3445 | 0.1575 | 83% / 62% | 76% / 69% |
| 6 | 0.7253 | 0.8412 | 0.3457 | 0.1589 | 85% / 62% | 78% / 68% |
| **8** | 0.7244 | 0.8385 | 0.3485 | 0.1588 | 87% / 62% | 78% / 68% |

Paired bootstrap, 2 against 8 (95% interval):

| set | nDCG@10 | Recall@10 | MRR@10 |
|---|---|---|---|
| SciFact train | +0.0082 [-0.0000, +0.0166] | +0.0170 [+0.0047, +0.0303] | +0.0045 [-0.0055, +0.0146] |
| NFCorpus dev | -0.0023 [-0.0084, +0.0033] | +0.0043 [-0.0027, +0.0134] | -0.0109 [-0.0247, +0.0021] |

**Kept: 8.** The rule was the smallest worst-case loss against the best value on any set. For 8 that
is 1.7 points of SciFact recall; for 6, 2 points of first-right on the database book; for 2, 9 points
of the same. The margin between 8 and 6 is too small to matter.

Read it with two cautions. 8 was first chosen on the two book sets, so their scores favour it. And
the public sets prefer 2 on recall, which matters more to `Retrieve`, where several passages are
passed on. Keeping one weight means accepting that.

## After Phase 1 (commit 630b529; reranker runs at 44488bf)

Same sets, queries and commands as the baseline.

| set | config | nDCG@10 before → after | Recall@10 before → after | p50 ms |
|---|---|---|---|---|
| SciFact | shipped `Search` | 0.7285 → 0.7287 | 0.8412 → 0.8412 | 10.5 |
| SciFact | shipped `Retrieve` | 0.6937 → 0.6962 | 0.7904 → 0.7854 | 25.7 |
| SciFact | keyword only | 0.6887 → 0.6877 | 0.8202 → 0.8202 | 7.0 |
| NFCorpus | shipped `Search` | 0.3619 → 0.3618 | 0.1765 → 0.1764 | 7.0 |
| NFCorpus | shipped `Retrieve` | 0.3189 → 0.3181 | 0.1442 → 0.1462 | 13.7 |
| NFCorpus | keyword only | 0.3323 → 0.3323 | 0.1606 → 0.1606 | 2.5 |

Change with 95% paired-bootstrap interval, for the configs that moved:

| set | config | nDCG@10 | Recall@10 | MRR@10 |
|---|---|---|---|---|
| SciFact | `Retrieve` | +0.0025 [-0.0093, +0.0142] | -0.0050 [-0.0233, +0.0125] | +0.0045 [-0.0091, +0.0181] |
| NFCorpus | `Retrieve` | -0.0008 [-0.0047, +0.0030] | +0.0020 [+0.0006, +0.0036] | -0.0102 [-0.0220, +0.0014] |

**No set shows a significant loss.** Turning the built-in synonyms off moved nothing outside noise.
`Retrieve` moving to the question weight did not cost what `Search` loses on the train split: it
reads the best window of each passage and drops near-duplicates, so its list is not `Search`'s.

Book sets after: identical to the baseline, except precision@3 on the Linux guide (68% → 69%).

`Retrieve` still scores below `Search` on both public sets. It returns passages within a token
budget after trimming, filtering by relevance and diversifying; which of those costs the most has
not been measured.

## Phase 2 baseline

Commit `c89c86e` is the baseline for Phase 2: the last state before documents are cut into
passages the model can read whole. Compare later runs against a build of that commit.

`-code DIR` scores a code collection (`snapshots/<id>/`, `queries.jsonl`, `qrels/`) by file:

```bash
cd bench && go run ./cmd/retrieval -code .cache/code/<name> -split dev -config hybrid,retrieve -out code.json
```

## After Phase 2: long documents are cut into passages

Measured 2026-12-23 against the baseline `c89c86e`. The default is **400 tokens per passage with a
512-token window** for gte-small. A model that reads fewer than 400 tokens gets 200.

### Choosing the size (restic code search)

522 queries from closed restic issues; the answers are the files the fixing commit changed.
Each query runs on the release before its fix (329 dev, 193 test). A model checked 50 sampled
labels: 46 right, 3 partial, 1 wrong (`bench/labels/restic/CHECK.md`). All rows are shipped `Search`.

```bash
cd bench && go run ./cmd/retrieval -code <snapshots> -split dev -config hybrid -out c400.json -chunk-tokens 400 -window 512
```

| dev arm | nDCG@10 | Recall@10 | MRR@10 | p50 / p95 / p99 ms | index s | MB |
|---|---|---|---|---|---|---|
| baseline (whole documents, 256) | 0.1191 | 0.1969 | 0.1176 | 31 / 49 / 77 | 153 | 13.4 |
| 200 tokens, window 256 | 0.2597 | 0.3802 | 0.2570 | 37 / 41 / 45 | 617 | 38.2 |
| 128 tokens, window 256 | 0.2504 | 0.3814 | 0.2426 | 42 / 82 / 146 | 687 | 52.8 |
| **400 tokens, window 512** | 0.2594 | **0.3837** | 0.2582 | 56 / 81 / 102 | 717 | 25.7 |
| whole documents, window 512 | 0.2930 | 0.3792 | 0.3237 | 55 / 118 / 200 | 179 | 14.1 |
| 200 tokens, no context prefix | 0.1905 | 0.3193 | 0.1712 | 41 / 65 / 129 | 528 | 38.2 |

Timings are indicative: other work ran on the machine during some arms.

The arm with the highest dev Recall@10 was 400/512. On dev it is not distinguishable from
200/256 (recall +0.0035 [-0.018, +0.025]). On test:

| test | nDCG@10 | Recall@10 |
|---|---|---|
| baseline | 0.1152 | 0.2047 |
| 200 tokens, window 256 | 0.2369 | 0.3658 |
| 400 tokens, window 512 | 0.2556 | 0.4052 |

400/512 against the baseline: nDCG@10 +0.140 [+0.106, +0.176], Recall@10 +0.201 [+0.144, +0.258].
Against 200/256: Recall@10 +0.039 [+0.006, +0.076]. The 200/256 test run was added after the
first test result, to compare the two sizes on the same queries.

Keeping files whole with a 512 window matches 400/512 on dev recall, ranks better
(nDCG@10 +0.033 [+0.013, +0.054] over 200/256) and indexes about four times faster. It was not
run on test. It is worth measuring again before Phase 3 settles the code path.

### Acceptance: no loss on prose, gain on code

400/512 against the baseline, BEIR `test`:

| set | config | nDCG@10 | Recall@10 | change in Recall@10 |
|---|---|---|---|---|
| SciFact | `Search` | 0.7287 → 0.7322 | 0.8412 → 0.8462 | +0.0050 [-0.012, +0.023] |
| SciFact | `Retrieve` | 0.6962 → 0.7209 | 0.7854 → 0.8239 | +0.0385 [+0.015, +0.065] |
| NFCorpus | `Search` | 0.3618 → 0.3603 | 0.1764 → 0.1772 | +0.0008 [-0.008, +0.011] |
| NFCorpus | `Retrieve` | 0.3181 → 0.3156 | 0.1462 → 0.1450 | -0.0012 [-0.007, +0.007] |

No interval is entirely below zero, so the rule passes. Keyword search is unchanged.

200/256 failed that rule: NFCorpus `Retrieve` Recall@10 -0.0081 [-0.017, -0.001]. On the dev
split most of the loss was already in `Search`: ranking passages instead of documents.

The code set from this repository (29 queries, `Retrieve`): Recall@10 0.517 → 0.690
(+0.172 [+0.034, +0.310]); indexing 55 s → 258 s.

Book sets (threshold 0.5), baseline → 200/256 → 400/512:

| set | answered | top-1 | rejected | paraphrases shown |
|---|---|---|---|---|
| Database Internals | 54/54 → 53/54 → 54/54 | 47 → 47 → 46 | 28 → 27 → 28 of 30 | 9 → 8 → 9 of 10 |
| Linux Basics | 46/46 → 44/46 → 46/46 | 36 → 36 → 36 | 27 → 28 → 27 of 30 | 5 → 2 → 5 of 10 |

On short slides the context prefix (the last four path components) lowers the relevance score,
and many short passages raise the noise floor the score is measured against. Longer passages
remove most of the second effect. The first remains.

## Long facts: sentence-group vectors (shipped configuration)

This section is the one place for these numbers; other documents point here.

Each passage gets one vector per group of sentences when it is added (`SENTENCE_VECTORS.md`).
`Retrieve` uses them by default, with `FloorFrom` 0.3 and `SentenceTrim` 10; `SentenceRank` is off.
**Ollama (`nomic-embed-text`) is the primary variant; the bundled `gte-small` is the fallback.**

Measured at `c8bafd3` (branch `phase3-sentence-groups`) and measured again at `fbdfcb1` after all
Phase 3 branches were merged: every query scored the same on all three sets with both embedders, and
the long facts found were the same. First 100
queries of each choosing split (SciFact `train`, NFCorpus `dev`, restic `dev`), `Retrieve` nDCG@10,
"without" (`-floor-from -1 -sentence-trim -1 -sentence-rank -1`, no group vectors) -> "with" (the
defaults). Long facts are the three planted-fact sets, 9 questions each.

| embedder | SciFact | NFCorpus | restic code | long facts (of 27) |
|---|---|---|---|---|
| Ollama `nomic-embed-text` | .722 -> .736 (not significant) | .300 -> .320 (significant) | .197 -> .199 | 6 -> 26 |
| bundled `gte-small` | .722 -> .723 | .320 -> .321 | .238 -> .227 (not significant) | 8 -> 26 |

Limits:

- A `Retrieve` call takes hundreds of milliseconds to seconds on the test laptop, far more than
  `Search`. The machine was loaded, so no exact latency is given.
- On the code set `nomic-embed-text` scores lower than `gte-small` (.199 against .227).
- A faster variant (branch `phase3-groups-speed`: cut the passage around its best stored group, so
  that a search embeds only the query) is not merged. It found 24 of 27 long facts on Ollama; the
  bar was 25.
- Indexes built before this have no group vectors. `zenith index` re-indexes them.

### Questions the corpus cannot answer (merged branch, Ollama)

`bench/cmd/unanswerable`, 100 questions per pair, at the default `EmptyBelow` 0.05. "Empty" is
`Retrieve` returning nothing.

| questions -> corpus | answerable | empty |
|---|---|---|
| long facts -> long facts | yes (9) | 0% |
| SciFact -> SciFact | yes | 0% |
| NFCorpus -> NFCorpus | yes | 4% |
| SciFact -> long facts | no | 74% |
| NFCorpus -> long facts | no | 47% |
| NFCorpus -> SciFact | no | 9% |
| SciFact -> NFCorpus | no | 0% |
| SciFact -> restic code | no | 80% |
| NFCorpus -> restic code | no | 61% |

The bundled `gte-small` gives nearly the same figures: answerable 0-2% empty; unanswerable 1% to 79%,
with the same pairs weakest.

So `Retrieve` often returns passages for a question the corpus cannot answer, above all when the
topics are close. No single `EmptyBelow` value fixes it for every corpus: at 0.1 a third of the
answerable long facts come back empty. Callers must not read a non-empty result as "the answer is here".

## Phase 3 baseline

Commit `c452c21`, measured 2026-12-23 on `dev` (SciFact uses `train`, its only other split).
`Retrieve` here is as shipped at that commit, with a 2000-token budget. The long-fact and restic
reports are labelled with a later commit (`6d5c3aa`), which adds `MaxPerSource` with no cap by
default, and the NFCorpus report with `c452c21` plus uncommitted changes. Latency is not recorded:
other work ran on the machine.

| set | queries | `Search` nDCG@10 / Recall@10 | `Retrieve` nDCG@10 / Recall@10 | tokens returned |
|---|---|---|---|---|
| SciFact | 809 | 0.7254 / 0.8330 | 0.7082 / 0.7977 | 1661 |
| NFCorpus | 324 | 0.3448 / 0.1580 | 0.2889 / 0.1160 | 1238 |
| restic code | 329 | 0.2594 / 0.3837 | 0.2116 / 0.2790 | 1415 |

`Retrieve` is below `Search` on all three.

Long facts (`testdata/longfact`, 9 questions): 0 found, and every answer was empty.

Books (threshold 0.5):

| set | answered | top-1 | rejected | paraphrases shown |
|---|---|---|---|---|
| Database Internals | 53/54 | 44 | 24 of 30 | 8 of 10 |
| Linux Basics | 44/46 | 35 | 28 of 30 | 3 of 10 |

These are below the 400/512 row above (54/54, 46, 28, 9 and 46/46, 36, 27, 5). The PDF cache was
rebuilt for this run, and that is the difference. A later audit found that the 400/512 book row, and
the "baseline" book figures beside it, were measured on a cached index built on 2026-12-14, before
passages existed: `demo/pdf_search.py` keyed its cache only on the PDF's path, size and the model.
The current library on that old index gives the Phase 2 numbers, and on a fresh index gives the
numbers in this table. Treat this table as the book guard. Phase 2's 400/512 passages were never
checked against the books. The cache key now includes the library file (`4ddb4b6`, branch
`phase3-integration`).

## After Phase 3 (draft, 2026-12-23)

This section is a draft. The confirmation run on the `test` splits (Task 13) has not been made, and
nothing from Phase 3 is merged into `main`. The Phase 3 work is merged on branch
`phase3-integration`. What is on by default: the three `Retrieve` defaults below and the
sentence-group vectors above. Document grouping, min-max fusion, the identifier boost, the reranker
and the new models are in the code and off unless asked for. Rows marked **pending** have no result
recorded here. The tables below predate sentence groups.

Everything below is on the choosing splits: SciFact `train` (809 queries; it has no `dev` split),
NFCorpus `dev` (324) and restic `dev` (329), with the bundled model. `longfact` is nine planted-fact
questions (`bench/testdata/longfact`). Cells are nDCG@10 / Recall@10 / mean tokens returned.
Intervals are 95% paired-bootstrap intervals from `retrieval -compare`.

Latency is left out. All these runs were made on a loaded machine, so their timings are not reliable.

### Commands

Build the bench at the commit named above each table, then run one arm at a time:

```bash
export PATH="/c/msys64/ucrt64/bin:$PATH" CGO_ENABLED=1 TMP='D:\gotmp' TEMP='D:\gotmp' GOTMPDIR='D:\gotmp'
cd bench && go build -o D:/gotmp/p3/retrieval.exe ./cmd/retrieval
R=D:/gotmp/p3/retrieval.exe; B=.cache/beir; W=D:/gotmp/p3/work; CODE=D:/gotmp/corpus/restic/code

$R -data $B/scifact  -split train -work $W -reuse -config retrieve $FLAGS -out scifact.json
$R -data $B/nfcorpus -split dev   -work $W -reuse -config retrieve $FLAGS -out nfcorpus.json
$R -code $CODE       -split dev   -work $W -reuse -config retrieve $FLAGS -out restic.json
$R -config longfact -longfact testdata/longfact $FLAGS -out longfact.json
$R -compare before.json after.json
```

`$FLAGS` is the "flags" column of each table. Task 6, 8, 9 and 12 runs use `-config hybrid,retrieve`
or `-config rerank` instead, as noted. The restic collection is built from the repository's git
history and issues by `bench/cmd/codelabels`; its labels are in `bench/labels/restic/`.

### Ablation: each `Retrieve` step off on its own

Commit `09c45ab`, the defaults before this phase's change (absolute floor 0.3, no per-source cap).
`-config retrieve`.

| arm | flags | SciFact | NFCorpus | restic | longfact |
|---|---|---|---|---|---|
| as shipped | none | 0.7082 / 0.7977 / 1661 | 0.2889 / 0.1160 / 1238 | 0.2116 / 0.2790 / 1415 | 0 of 9 |
| no floor | `-min-relevance -1` | 0.7145 / 0.8107 / 1941 | 0.3105 / 0.1364 / 1937 | 0.2119 / 0.2793 / 1444 | 2 of 9 |
| no MMR | `-diversity 1` | 0.7109 / 0.7987 / 1662 | 0.2887 / 0.1160 / 1238 | 0.2084 / 0.2774 / 1414 | 0 of 9 |
| no duplicate drop | `-dup-threshold -1` | 0.7082 / 0.7977 / 1661 | 0.2899 / 0.1170 / 1245 | 0.2116 / 0.2790 / 1416 | 0 of 9 |
| whole passages | `-passage-words -1` | 0.7013 / 0.7789 / 1726 | 0.2588 / 0.1028 / 1355 | 0.2060 / 0.2697 / 1422 | 0 of 9 |
| 100,000-token budget | `-max-tokens 100000` | 0.7127 / 0.8114 / 4311 | 0.3108 / 0.1274 / 2378 | 0.2483 / 0.3566 / 5293 | 0 of 9 |
| 100 candidates | `-candidates 100` | 0.7054 / 0.7924 / 1664 | 0.2892 / 0.1163 / 1296 | **not finished** | 0 of 9 |
| all of the first five off | the five flags above | 0.7254 / 0.8330 / 9786 | 0.3448 / 0.1580 / 10567 | 0.2494 / 0.3574 / 6213 | 7 of 9 |

Change against "as shipped", nDCG@10:

| arm | SciFact | NFCorpus | restic |
|---|---|---|---|
| no floor | +0.0063 [+0.0014, +0.0120] | +0.0216 [+0.0113, +0.0328] | +0.0003 [+0.0000, +0.0008] |
| no MMR | +0.0027 [+0.0007, +0.0047] | -0.0002 [-0.0015, +0.0010] | -0.0032 [-0.0109, +0.0041] |
| no duplicate drop | +0.0000 [+0.0000, +0.0000] | +0.0010 [+0.0001, +0.0023] | +0.0000 [+0.0000, +0.0000] |
| whole passages | -0.0069 [-0.0105, -0.0036] | -0.0301 [-0.0368, -0.0237] | -0.0056 [-0.0116, -0.0002] |
| 100,000-token budget | +0.0045 [+0.0024, +0.0069] | +0.0219 [+0.0170, +0.0271] | +0.0367 [+0.0258, +0.0487] |
| 100 candidates | -0.0028 [-0.0048, -0.0012] | +0.0003 [-0.0017, +0.0023] | not finished |
| all of the first five off | +0.0172 [+0.0115, +0.0237] | +0.0559 [+0.0441, +0.0682] | +0.0378 [+0.0260, +0.0508] |

The restic run with 100 candidates was stopped after 38 minutes and was not repeated: that binary
predates the MMR speed fix (`5004942`), and the arm gained nothing on the two finished sets.

What this shows:

- The floor costs quality on both prose sets and does almost nothing on restic.
- On restic the token budget is the main loss: several passages of the same file fill it.
- Trimming passages to 150 words helps: without it all three sets lose.
- With all five steps off, SciFact and NFCorpus score the same as `Search` (0.7254, 0.3448).
- Long facts need several steps off at once. With every step off, two facts are still missed.

The query-level analysis of these losses (samples of 10 to 25 queries) found that much of the gap
to `Search` comes from `Retrieve` returning fewer than 10 sources while being scored at 10. The
bench therefore also scores `Search` cut to the same number of sources per query.

### Per-source cap and relative floor (Tasks 3 and 5)

Commit `5004942` (branch `phase3-fix-retrieve`), `-config retrieve`. The defaults in that build are
still the old ones, so "as shipped" means absolute floor 0.3 and no cap. Every relative-floor arm
also used `-empty-below 0.05`; no other value of it was tried.

| arm | flags | SciFact | NFCorpus | restic | longfact |
|---|---|---|---|---|---|
| as shipped | none | 0.7082 / 0.7977 / 1661 | 0.2889 / 0.1160 / 1238 | 0.2116 / 0.2790 / 1415 | 0 of 9 |
| cap 1 | `-max-per-source 1` | 0.7083 / 0.7980 / 1632 | 0.2924 / 0.1186 / 1226 | 0.2479 / 0.3513 / 1224 | 0 of 9 |
| cap 2 | `-max-per-source 2` | 0.7082 / 0.7977 / 1660 | 0.2889 / 0.1160 / 1238 | 0.2381 / 0.3259 / 1328 | 0 of 9 |
| relative 0.3 | `-relative-floor 0.3` | 0.7169 / 0.8125 / 1744 | 0.3033 / 0.1303 / 1494 | 0.2116 / 0.2790 / 1423 | 3 of 9 |
| relative 0.5 | `-relative-floor 0.5` | 0.7167 / 0.8079 / 1528 | 0.2904 / 0.1148 / 1306 | 0.2113 / 0.2786 / 1418 | 3 of 9 |
| relative 0.7 | `-relative-floor 0.7` | 0.7102 / 0.7922 / 1287 | 0.2761 / 0.1047 / 1110 | 0.2110 / 0.2778 / 1405 | 1 of 9 |
| cap 1, relative 0.3 | both | 0.7170 / 0.8129 / 1716 | 0.3067 / 0.1328 / 1479 | 0.2479 / 0.3513 / 1231 | 3 of 9 |
| cap 2, relative 0.3 | both | 0.7169 / 0.8125 / 1742 | 0.3033 / 0.1303 / 1494 | 0.2381 / 0.3259 / 1335 | 3 of 9 |
| cap 2, relative 0.5 | both | 0.7167 / 0.8079 / 1526 | 0.2904 / 0.1148 / 1304 | 0.2381 / 0.3259 / 1330 | 3 of 9 |

Change in nDCG@10:

| comparison | SciFact | NFCorpus | restic |
|---|---|---|---|
| cap 1 against as shipped | +0.0001 [-0.0003, +0.0007] | +0.0035 [+0.0016, +0.0057] | +0.0363 [+0.0248, +0.0488] |
| cap 2 against as shipped | +0.0000 [+0.0000, +0.0001] | +0.0000 [+0.0000, +0.0000] | +0.0265 [+0.0160, +0.0377] |
| cap 1 against cap 2 | +0.0001 [-0.0004, +0.0006] | +0.0035 [+0.0016, +0.0057] | +0.0098 [+0.0047, +0.0156] |
| relative 0.3 against as shipped | +0.0087 [+0.0038, +0.0145] | +0.0143 [+0.0083, +0.0215] | +0.0000 [+0.0000, +0.0000] |
| cap 1 and relative 0.3 against as shipped | +0.0088 [+0.0039, +0.0146] | +0.0178 [+0.0115, +0.0253] | +0.0363 [+0.0248, +0.0488] |

### The new `Retrieve` defaults

`0d5414c` sets `MaxPerSource` 1, `RelativeFloor` 0.3 and `EmptyBelow` 0.05. The numbers are the
"cap 1, relative 0.3" runs, made at `5004942` with those values as flags. The benchmark was not run
again at `0d5414c`.

| set | defaults | nDCG@10 | Recall@10 | MRR@10 | Hit@10 | tokens | sources per query | `Search` cut to as many sources |
|---|---|---|---|---|---|---|---|---|
| SciFact | old defaults | 0.7082 | 0.7977 | 0.6869 | 0.8109 | 1661 | 6.45 | 0.7137 / 0.8031 |
| SciFact | new defaults | 0.7170 | 0.8129 | 0.6938 | 0.8257 | 1716 | 7.02 | 0.7182 / 0.8099 |
| NFCorpus | old defaults | 0.2889 | 0.1160 | 0.5196 | 0.6358 | 1238 | 4.93 | 0.2856 / 0.1118 |
| NFCorpus | new defaults | 0.3067 | 0.1328 | 0.5386 | 0.6883 | 1479 | 6.10 | 0.3036 / 0.1281 |
| restic | old defaults | 0.2116 | 0.2790 | 0.2349 | 0.3891 | 1415 | 3.11 | 0.2158 / 0.2891 |
| restic | new defaults | 0.2479 | 0.3513 | 0.2562 | 0.4681 | 1231 | 5.30 | 0.2463 / 0.3499 |

| set | nDCG@10 change | Recall@10 change | change in tokens |
|---|---|---|---|
| SciFact | +0.0088 [+0.0039, +0.0146] | +0.0151 [+0.0074, +0.0241] | +3.3% |
| NFCorpus | +0.0178 [+0.0115, +0.0253] | +0.0168 [+0.0094, +0.0263] | +19.4% |
| restic | +0.0363 [+0.0248, +0.0488] | +0.0724 [+0.0482, +0.0992] | -13.0% |

Read this with these limits:

- **The plan's token veto is exceeded on NFCorpus.** The plan rejects a `Retrieve`-only change that
  raises mean context tokens by more than 15%; here NFCorpus rises 19.4%. The maintainer ruled on
  2026-12-23 to keep the defaults anyway.
- The relative floor alone reaches +0.01 nDCG@10 on NFCorpus only. The cap and floor together reach
  it on NFCorpus and restic. SciFact gains +0.0088.
- 0.3 is the lowest relative floor that was tried. The absolute values the plan listed for Task 5
  (0.1, 0.15, 0.2) were not run.
- Against hybrid `Search` at 10 (0.7254, 0.3448, 0.2594), `Retrieve` is still lower on all three sets.
- One passage per source may hurt when the answer is spread over one large file or book. No set
  here measures that. A collection of one document now gets at most one passage.
- How often `Retrieve` returns nothing for a question the collection cannot answer is **pending**.

### Task 4: long facts

An earlier sentence-by-sentence experiment was dropped in favour of the sentence-group vectors
above. Its options are not in the code.

### Task 6: fusing evidence per document (off by default)

Commit `4f41148` (from branch `phase3-t6-group`), `-config hybrid,retrieve -candidate-docs`. **Measured on
the old floor, with `-max-per-source 2` in every arm.** "parts" groups the parts of one `Add`
document; "files" also groups a file's passages. BEIR sets have no file passages, and restic is
all files.

`Search` (hybrid), nDCG@10 / Recall@10:

| arm | flags | SciFact | NFCorpus | restic |
|---|---|---|---|---|
| no grouping | none | 0.7254 / 0.8330 | 0.3448 / 0.1580 | 0.2594 / 0.3837 |
| parts, best part | `-group max` | 0.7267 / 0.8343 | 0.3451 / 0.1581 | 0.2594 / 0.3837 |
| parts, BM25 sum | `-group sum` | 0.7261 / 0.8343 | 0.3429 / 0.1569 | 0.2594 / 0.3837 |
| files, best part | `-group max -group-files` | 0.7267 / 0.8343 | 0.3451 / 0.1581 | 0.2694 / 0.3938 |
| files, BM25 sum | `-group sum -group-files` | 0.7261 / 0.8343 | 0.3429 / 0.1569 | 0.2648 / 0.3982 |

`Retrieve`, nDCG@10 / Recall@10 / tokens:

| arm | SciFact | NFCorpus | restic | longfact |
|---|---|---|---|---|
| no grouping | 0.7082 / 0.7977 / 1660 | 0.2889 / 0.1160 / 1238 | 0.2381 / 0.3259 / 1328 | 0 of 9 |
| parts, best part | 0.7087 / 0.7974 / 1658 | 0.2883 / 0.1164 / 1229 | 0.2381 / 0.3259 / 1328 | 0 of 9 |
| parts, BM25 sum | 0.7086 / 0.7971 / 1659 | 0.2861 / 0.1160 / 1224 | 0.2381 / 0.3259 / 1328 | 0 of 9 |
| files, best part | 0.7087 / 0.7974 / 1658 | 0.2883 / 0.1164 / 1229 | 0.2409 / 0.3224 / 1420 | not run |
| files, BM25 sum | 0.7086 / 0.7971 / 1659 | 0.2861 / 0.1160 / 1224 | 0.2387 / 0.3264 / 1417 | not run |

Change in `Search` nDCG@10 and Recall@10 on restic against no grouping:

| arm | nDCG@10 | Recall@10 |
|---|---|---|
| files, best part | +0.0100 [+0.0028, +0.0177] | +0.0101 [-0.0024, +0.0240] |
| files, BM25 sum | +0.0054 [-0.0048, +0.0155] | +0.0145 [+0.0004, +0.0302] |

On SciFact and NFCorpus no nDCG@10 interval is above zero. Grouping files, best part, reaches restic
nDCG@10 0.2694. The whole-file, 512-window arm of Phase 2 scored 0.2930 on the same split (an earlier
commit, so it is a reference and not a paired comparison).

### Task 8: identifier boost (off by default)

Commit `6ed170f` (branch `phase3-t8-ident`), `-config hybrid,retrieve -ident-boost W`. **Measured on
the old defaults.** restic uses the identifier subset,
`-queries labels/restic/ident-dev.txt` (301 of 329 queries).

`Search` (hybrid), nDCG@10 / Recall@10:

| weight | SciFact | NFCorpus | restic (subset) |
|---|---|---|---|
| 0 | 0.7254 / 0.8330 | 0.3448 / 0.1580 | 0.2612 / 0.3890 |
| 0.5 | 0.7251 / 0.8318 | 0.3448 / 0.1580 | 0.2616 / 0.3908 |
| 1 | 0.7269 / 0.8359 | 0.3448 / 0.1580 | 0.2611 / 0.3908 |
| 2 | 0.7289 / 0.8433 | 0.3448 / 0.1580 | 0.2582 / 0.3860 |

`Retrieve`, nDCG@10 / Recall@10 / tokens:

| weight | SciFact | NFCorpus | restic (subset) |
|---|---|---|---|
| 0 | 0.7082 / 0.7977 / 1661 | 0.2889 / 0.1160 / 1238 | 0.2141 / 0.2844 / 1414 |
| 0.5 | 0.7082 / 0.7977 / 1660 | 0.2889 / 0.1160 / 1239 | 0.2131 / 0.2836 / 1414 |
| 1 | 0.7096 / 0.7977 / 1661 | 0.2889 / 0.1160 / 1239 | 0.2136 / 0.2872 / 1412 |
| 2 | 0.7099 / 0.8002 / 1662 | 0.2889 / 0.1160 / 1239 | 0.2116 / 0.2861 / 1414 |

Change in `Search` nDCG@10 against weight 0:

| weight | SciFact | NFCorpus | restic (subset) |
|---|---|---|---|
| 0.5 | -0.0003 [-0.0033, +0.0027] | +0.0000 [+0.0000, +0.0000] | +0.0004 [-0.0042, +0.0050] |
| 1 | +0.0015 [-0.0031, +0.0060] | +0.0000 [+0.0000, +0.0000] | -0.0001 [-0.0062, +0.0061] |
| 2 | +0.0035 [-0.0021, +0.0091] | +0.0000 [+0.0000, +0.0000] | -0.0030 [-0.0115, +0.0054] |

No restic interval is above zero, and the identifier boost is a code-only change that needs a restic
gain. An identifier is detected in 301 of 329 restic `dev` queries (91.5%), 257 of 809 SciFact
`train` queries (31.8%) and 4 of 324 NFCorpus `dev` queries (1.2%). The plan expected under 5% on
the prose sets; on SciFact the matches are mostly gene and protein names.

### Task 9: repaired reranker (off by default)

Commit `60052fa` (branch `phase3-t9-reranker`), `ms-marco-MiniLM-L-6-v2`, the first 150 queries of
each set (`-queries`, `-config rerank -rerank-depth D -rerank-blend B`). `Retrieve` is not measured.
The added latency, measured on 2026-12-24 (first 150 queries, SciFact `train`, NFCorpus `dev`,
`gte-small`, blend does not change the cost). The CPU was throttled to about 60% of its nominal
speed and no other benchmark ran, though a network-bound job ran during NFCorpus depths 20 and 50.
Treat the figures as an order of magnitude:

| arm | SciFact p50 / p95 ms | NFCorpus p50 / p95 ms |
|---|---|---|
| no reranker | 10 / 12 | 6 / 8 |
| depth 10 | 382 / 591 | 323 / 495 |
| depth 20 | 623 / 786 | 612 / 725 |
| depth 50 | 1047 / 1167 | 1104 / 1316 |

The quality cells below that are still pending have not been run on the split of the table.

| arm | SciFact | NFCorpus | restic |
|---|---|---|---|
| no reranker (`-config hybrid`) | 0.7267 / 0.8500 | **pending** | **pending** |
| depth 10, blend 0.5 | 0.7421 / 0.8500 | **pending** | **pending** |
| depth 10, blend 1 | 0.7338 / 0.8500 | **pending** | **pending** |
| depth 10, blend 2 | 0.7204 / 0.8500 | **pending** | **pending** |
| depth 20, blend 0.5 | 0.7466 / 0.8600 | **pending** | **pending** |
| depth 20, blend 1 | 0.7325 / 0.8600 | **pending** | **pending** |
| depth 20, blend 2 | 0.7272 / 0.8567 | **pending** | **pending** |
| depth 50, blend 0.5 | 0.7416 / 0.8633 | **pending** | **pending** |
| depth 50, blend 1 | 0.7294 / 0.8567 | **pending** | **pending** |
| depth 50, blend 2 | 0.7255 / 0.8533 | **pending** | **pending** |
| best arm, full set | **pending** | **pending** | **pending** |
| depth 10, full set | **pending** | **pending** | **pending** |

### Tasks 10, 11 and 12: not measured

The models and the min-max scorer are in the code, opt-in. Task 12 was cut: rank fusion (RRF) stays.

| task | arm | SciFact | NFCorpus | restic |
|---|---|---|---|---|
| 10 | `ms-marco-MiniLM-L-12-v2` reranker | **pending** | **pending** | **pending** |
| 10 | `ms-marco-TinyBERT-L-2-v2` reranker | **pending** | **pending** | **pending** |
| 11 | `snowflake-arctic-embed-s` embedder | **pending** | **pending** | **pending** |
| 11 | `mxbai-embed-xsmall-v1` embedder | **pending** | **pending** | **pending** |
| 12 | RRF (`-config hybrid,retrieve`) | **pending** | **pending** | **pending** |
| 12 | `-fusion minmax:0.3` | **pending** | **pending** | **pending** |
| 12 | `-fusion minmax:0.5` | **pending** | **pending** | **pending** |
| 12 | `-fusion minmax:0.7` | **pending** | **pending** | **pending** |

Tasks 10 and 11 are first screened at shipped settings (rerankers on 150 queries). Task 7 (a shorter
path prefix) is deferred: embedded passages are unchanged.

### `test` confirmation (Task 13): pending

| run | SciFact | NFCorpus | restic |
|---|---|---|---|
| kept configuration against the Phase 3 baseline | **pending** | **pending** | **pending** |
| leave-one-out for each kept feature | **pending** | **pending** | **pending** |
| whole files, window 512 (reference only) | | | **pending** |

The long-fact set and the book guards for the final configuration are also **pending**. `Search` is
not changed by the new `Retrieve` defaults.

## Words most passages share

A question that names the product ("Kerberos login ZENITH configuration") was judged relevant (0.99) against
ZENITH's own manual, which says nothing about Kerberos. In an index of 50 passages or more, relevance now
ignores the question's words found in 70% or more of passages. Ranking is unchanged.

Measured on `reference/` and the README (95 passages), best relevance over ten unanswerable questions naming
the product went from 0.94-1.00 to 0.06-0.38, with one still at 0.79 ("how does ZENITH shard an index across a
cluster"); fourteen answerable ones stayed at 0.91 or higher. The relevance gate's scores did not change. The
name was in 84% of passages there, ordinary subject words ("index", "search") in up to 64%. A name in fewer
than 70% of passages is still counted.

## Retrieve ranks each file once (2026-12-31)

Retrieve on the restic code set, test split (193 queries), built-in model, 2000 tokens.
Chosen on the dev split, then checked once on test.

| | before | file ranked once | change (95% interval) |
|---|---|---|---|
| nDCG@10 | 0.2076 | 0.2417 | +0.034 [+0.014, +0.055] |
| recall@10 | 0.3083 | 0.4006 | +0.092 [+0.054, +0.134] |
| hit@10 | 0.4456 | 0.5544 | +0.109 [+0.062, +0.161] |
| p50 time per query (dev split, quiet laptop) | 619 ms | 207 ms | |
| tokens returned | 984 | 1516 | |

It applies when one passage per source is wanted (the default). Search is unchanged.
One code corpus: it has not been measured on prose.
