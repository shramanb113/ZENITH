# Hard problems solved in ZENITH

The unusual ones, each with what was seen, why it happened, what changed and what was measured. Numbers come
from [DECISIONS.md](DECISIONS.md) and the commit history; check there before quoting one.

## Ranking and search quality

### A scorer that ran on every query and changed nothing
**Seen:** keyword-only Recall@10 was 0.406, against 0.594 for Bleve on the same data.
**Cause:** BM25 was computed, then used only to break ties closer than `1e-6`. Neighbouring fused scores differ
by about `2.6e-4`, so the tie-break never fired. Results were ordered by n-gram coverage, which has no IDF.
**Fix:** rank the lexical candidates (typo and sound-alike matches included) by BM25.
**Result:** 0.406 → 0.594.

### Fusion that was worse than one of its inputs
**Seen:** hybrid search did not improve after that fix.
**Cause:** first, the measurement: the benchmark scored only 32 queries, so it moved in steps of 0.031. On 6,980
queries, equal-weight rank fusion (0.918) scored below vector search alone (0.947): the weaker keyword list
was pushing right answers out.
**Fix:** weighted rank fusion, with the constants taken from the middle of a flat region of a grid, not its peak.
**Result:** 0.918 → 0.960.

### A fact buried in a long passage
**Seen:** a question answered by one sentence of a long passage missed it: one vector averages that sentence
with a dozen others.
**Tried:** re-reading sentences during each search. It was slow and made search on a real code repository worse.
**Fix:** store one vector per group of sentences when a passage is added, through the segment format, the
write-ahead log and the journal, so nothing is ever embedded twice.
**Cost:** slower indexing and a larger index.

### A threshold left over from an old scoring scale
**Seen:** every query cost about twice what it should.
**Cause:** an expansion step meant for weak results ran when the top score was below `5.0`. After the change of
scoring method, no score could exceed about `0.033`, so it always ran.
**Why it is interesting:** nothing failed and every test passed.

## Performance

### Indexing far slower than the arithmetic said
**Seen:** 100k passages took about 3,600 s against an estimate of a few hundred.
**Causes, three at once:** every input padded to 256 tokens (the average was 76); documents embedded one at a
time; a warm-up writing 70,880 words into a 10,000-entry cache, so most were embedded twice.
**Fix:** real lengths, length-sorted batches of 64 running ahead of index building, warm-up written straight
to the vector store.
**Result:** about 890 s. Also measured: batch 128 and four parallel model sessions were both much slower.

### A full corpus scan hidden in "explain"
Every search over the HTTP API scored the whole corpus again only to produce highlights. Now only the returned
documents are explained, with a test that the output is bit-identical to the full scan.

## Concurrency, crashes and platforms

| Problem | Cause and fix |
|---|---|
| A killed server's lock sometimes still read as held | The OS reused its process id. The lock now records the process start time on Windows too |
| An exited process kept its lock on Windows | Windows keeps it openable while a handle exists; the exit code is read as well |
| The file watcher could deadlock | Events are drained on their own goroutine |
| About 40 MB of native memory leaked at every database open | One model session is now shared by the process |
| The same document scored differently in the last bit on arm64 | The compiler fused a multiply-add on one code path only. Both paths now compute in the same order |
| The same documents could rank differently between builds | The quantised model's output depends on what else is in the batch. Batches are now built in id order |

## Durability

- A flush and a checkpoint that do not block searches: the in-memory layer is frozen in constant time and
  written without the engine lock.
- A fault-injecting filesystem that rebuilds the disk as it would be after a power cut at any write, including
  torn pages, and a test that sweeps every cut point. It finds what killing the process cannot.

## A check for one change found an older bug (2026-12-31)

Two-pass indexing was meant to give the same Retrieve results as one pass. On 902 files it differed on 16 of 16 queries, on 160 files on none, and the two full indexes agreed again once reopened from disk. The cause was older than the change: relevance is calibrated on a sample of 3,000 passages taken from a list in map order on a fresh index, so two processes could score the same index differently. Sorting before sampling fixes it. Small-corpus tests never sample, so they could not see it.

## A newer binding in someone else's program broke the GPU path (2026-12-31)

The DirectML build of ONNX Runtime stops at API 23. A program whose module graph picks a newer onnxruntime_go asks for API 25, and loading the model failed outright instead of using the CPU. The load is now retried with the bundled runtime. It showed up only because the benchmark module resolves a newer version than the library pins.
