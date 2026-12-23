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

## Phase 3 baseline

Commit `c452c21`, measured 2026-12-23 on `dev` (SciFact uses `train`, its only other split).
`Retrieve` here is as shipped with a 2000-token budget. Some reports are labelled with a later
commit (`6d5c3aa`), which adds `MaxPerSource` with no cap by default. Latency is not recorded:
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

These are below the 400/512 row above (54/54, 46, 28, 9 and 46/46, 36, 27, 5). The cause is not
yet known. The PDF cache was rebuilt for this run.
