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
