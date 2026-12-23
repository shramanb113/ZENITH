# Design: sentence-group vectors stored at index time

Status: **built**, on branch `phase3-integration`; not yet released. Written 2026-12-23 as a proposal,
updated 2026-12-24. Sentence-group vectors are on by default; `SentenceRank` is off. Results and limits
are in `EVAL.md`, "Long facts: sentence-group vectors". The disk format is in `FORMAT.md`.

## Why

A passage of 200 to 350 words gets one vector. One sentence that answers a question is averaged in with a
dozen that do not, so the passage looks unrelated. On the long-fact set the fact sentence alone ranked
first in 17 of 18 cases, while the passage holding it ranked anywhere from 1st to 40th.

An earlier fix read sentences during each search. It could not reach facts beyond the first 30 results,
it was slow with a remote model, and it made code search clearly worse.

## Goals

- Find a fact that sits in one sentence of a long passage, with any embedder.
- A search embeds only the query.
- Indexes built before this keep working unchanged.

Not goals: changing keyword search, the reranker, chunk sizes, or the ANN graph.

## Approaches

| | How | Good | Bad |
|---|---|---|---|
| **A. Second pass over the top results** (chosen) | Search as now, take the top 300 by passage vector, rescore each by its best sentence group | ANN graph and sidecar unchanged; extra cost per search is fixed; reaches ranks 31 to 300 | A fact whose passage ranks below 300 is still missed |
| B. Sentence vectors everywhere | Every group is searched in the first pass and in the ANN graph | Nothing is cut off early | Graph several times larger, much more memory and build time, sidecar format changes |
| C. Read sentences at search time only | No format change | Slow with a remote model; cannot reach past the first 30 |

## Design (approach A), as built

**What is stored.** For each passage of two or more sentence groups (about 40 words each,
`retrieval.SentenceGroups`), one vector per group. Word ranges are not stored: the grouping is a fixed
function of the text. Its version number is in the segment's metadata; vectors made under another rule are
ignored until the text is indexed again.

**Segment, WAL and journal.** See `FORMAT.md`. An earlier release opens the new segments and ignores the
group vectors, and its compaction drops them. One that replays a new write-ahead log after a crash
**loses the attributes** of those documents.

**Write path.** `Add`, `AddBatch` and `AddFile` embed the groups outside `db.mu`.
`WithoutSentenceVectors()` turns this off.

**Search.** `Retrieve` rescores the top 300 vector candidates by the larger of the passage score and the
best group score, then fuses ranks as before. `Search` is unchanged.

**Relevance.** `Relevance`, `EmptyBelow` and `FloorFrom` use the passage score.

**Sentence reading that remains.** `SentenceTrim` (default 10) still embeds sentences of long passages of
the leading sources during a search, to cut them around the closest sentence. `SentenceRank` stays in the
code, off by default, for indexes without group vectors.

**Old indexes.** Without group vectors there is no group rescoring. `zenith index` re-indexes files that
lack them; `DB.StaleLayout` and `DB.LacksSentenceVectors` report them.

## Costs

Adding is slower and the index several times larger. Neither has been measured for the real build.
A search takes hundreds of milliseconds to seconds.

## What is left

- **Speed.** Branch `phase3-groups-speed` cuts the passage around its best stored group, so a search embeds
  only the query. It is not merged: it found 24 of 27 long facts on Ollama against a bar of 25. It is the
  first thing to look at again.
- Index size, adding time and search p95 on a quiet machine.
- Short embedder windows: when `PassageWords` is under about 40, a long passage is cut from the start of its
  best group and may miss the sentence.
