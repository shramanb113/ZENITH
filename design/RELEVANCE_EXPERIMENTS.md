# Relevance experiments that did not help

Measured on two labelled documents (`demo/eval/`): a 590-page database book and a
276-slide Linux deck, with the bundled `gte-small`. Each idea was judged by how
well it separates a correct top result from a wrong one (91 correct, 89 wrong,
including 60 unanswerable questions), as AUC, and by the end-to-end numbers the
evaluator prints.

The failures that remain look like lexical coincidences ("make a big file take
less space" returns the slide about the `less` pager, "become the administrator
for one command" returns "Basic Linux Commands"). They are not lexical: the
embedding itself gives those passages a cosine of 0.84 to 0.86, which is 3.5 to
4.4 standard deviations above this index's noise, so the semantic term alone
puts relevance at 0.9 or more.

| Idea | Result |
|---|---|
| Corpus-calibrated cosine (what ships) | AUC 0.945 |
| The same, judged against this query's own cosine spread over the corpus | AUC 0.835 |
| Lead of the best passage over the fifth best | AUC 0.768 |
| Corpus calibration plus either of the two above | AUC 0.953 (+0.01) |
| Cross-encoder (`ms-marco-MiniLM-L-6-v2`) logit on the top result | AUC 0.923; combined with the cosine 0.940 (no gain) |
| Weigh each matched query word by how rare it is in the index (IDF), so "command" and "file" count for little | No change with embeddings; with keyword-only search it rejected more unanswerable questions (83% to 93%) but answered fewer answerable ones (94% to 89%, 70% to 63%). Not kept. |
| Pseudo-relevance feedback (re-search with the query nudged toward its own top results) | Right page first fell by 1 to 2 on both documents. Not kept. |
| Cross-encoder reranking of the whole shortlist | Better on the book, much worse on the deck (37 to 29 right first). Off by default. |
| Raising `min_relevance` to 0.85 | Deck rejects 90% to 97% but hard paraphrases fall from 5 to 2. No free lunch. |
| A lower question weight (2, 3, 4 or 6 instead of 8) | Gains SciFact recall (up to +0.017 at 2) and loses first-result rate on both books (up to 9 points). Not kept; see `EVAL.md`. |
| The built-in synonym table | No measurable benefit on SciFact, NFCorpus or either book, and three rare synonyms could outrank the typed word. Off by default. |

What did move the numbers: calibrating against the index itself, discounting
partial keyword matches the meaning model does not back, and weighting meaning
more for questions of three or more words. A larger embedding model helps most
on slide text (`gte-base`: first-result rate 78% to 85%), at three times the
indexing time.

## Open limit: one sentence inside a long document

Measured after long documents were cut into passages of about 200 tokens. One
fact sentence was planted in a document about something else and asked for in
other words.

| | fact passage cosine | Relevance, floor from probes | Relevance, floor from the index |
|---|---|---|---|
| Fact sentence alone | 0.86 to 0.92 | about 0.99 | about 0.99 |
| Inside a 200-token passage of real prose | 0.77 to 0.81 | 0.04 to 0.57 | 0.00 to 0.40 |

A passage has one mean-pooled vector, so the other sentences dilute the fact.
`Relevance` can stay below the 0.3 that `Retrieve` kept by default when this was measured
(it now keeps passages relative to the best one), even when the
right document ranks first. Across nine such questions `Retrieve` returned the
fact for 3; before passages it was 0, because the model never read past the first
256 tokens and keyword matching was all that could find it.

Not changed, with reasons:

- Using the probe floor for a few long documents would also use it for one long
  book, which is the case the index floor was measured on (AUC 0.945).
- Smaller passages (120 or 80 tokens) raise Relevance on some questions and
  lower the first-result rate on others. The size is chosen on dev recall.

Judging Relevance on the best sentence of the leading passages has since been tried in `Retrieve`
(Task 4, see below). It is not decided, and on its own it does not solve this.

## Phase 2 passage-size arms that did not win

Numbers are in `EVAL.md`, "After Phase 2".

- **128 tokens:** the same recall as 200 and 400 with twice the index of 400.
- **Embedding passages without their path and heading:** code recall@10 fell 0.061
  [-0.092, -0.032]. The `ChunkOptions.NoContext` knob was removed. It did help one slide
  deck (Linux paraphrases 2 → 3 of 10), so a shorter prefix is worth trying.
- **200 tokens, window 256:** tied with 400/512 on code dev, behind it on code test, and it lost
  recall on NFCorpus `Retrieve` and on the Linux guide.
- **Whole documents, window 512:** not rejected on quality (see `EVAL.md`). It is not the
  default because a file longer than 512 tokens is cut off and cannot be cited by passage.

## Phase 3 arms (draft, 2026-12-23)

Numbers, commits and settings are in `EVAL.md`, "After Phase 3". All were measured on the choosing
splits only. No experimental knob has been removed yet.

### Did not help

- **100 `Retrieve` candidates instead of 30:** loses on SciFact and gains nothing on NFCorpus or the
  long facts. Not finished on restic.
- **Whole passages instead of the 150-word window:** loses nDCG@10 on all three sets.
- **Dropping the near-duplicate step:** no change on SciFact or restic, +0.001 on NFCorpus. Kept.
- **Dropping MMR:** +0.0027 on SciFact, nothing elsewhere. Kept at 0.5.
- **At most 2 passages per source:** better than no cap on restic, worse than 1 on NFCorpus and
  restic. The default is 1.
- **Relative floor 0.5 or 0.7:** lower than 0.3 on NFCorpus; 0.7 also loses on the other sets and on
  long facts.

### Measured, not decided

The Task 4, 6 and 8 arms ran on the old `Retrieve` defaults (absolute floor 0.3).

- **Sentence relevance (`lift`):** small gains on SciFact and NFCorpus, none on restic, and 1 of 9
  long facts alone.
- **Trimming around the best sentence (`trim`):** no measurable change, and 0 of 9 long facts alone.
- **Fusing evidence per document:** grouping parts changes little. Grouping files helps restic
  `Search` with the best-part rule (+0.0100 nDCG@10) and not `Retrieve`. No change on the prose sets
  that is above zero.
- **Identifier list:** no restic gain at weight 0.5, 1 or 2, although 91.5% of restic `dev` queries
  hold an identifier by the detector's rule.
- **Reranker, newer models, min-max fusion:** pending.
