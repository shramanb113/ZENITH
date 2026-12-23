# Hand-check of 50 sampled restic labels

Task 12 of `design/AGENT_RETRIEVAL_PHASE2.md`. The seeded sample is in
`D:/gotmp/corpus/restic/code/check.csv` (kept local, with the issue text).

**Who checked:** a model (Claude), not the maintainer. For each issue it read
the issue and the fixing pull request from the local API pages, found the merge
commit in the local clone, and read its diff. Nothing from the corpus was built
or run.

**Verdicts:** ok = the listed files are where one would look to fix or
understand the issue; partial = some listed files are relevant and some are
noise; wrong = the listed files do not answer the issue.

| verdict | count |
|---|---|
| ok | 46 |
| partial | 3 |
| wrong | 1 |

- Agreement (ok + partial): 49/50 = **98%**
- Strict agreement (ok only): 46/50 = **92%**
- Wrong: 1/50 = 2%, well under the 20% threshold, so the filters stay as they are and no re-sample is needed.

**Wrong**
- 1457: the label is only `cmd/restic/cleanup.go`, where the linked fix stopped handling SIGPIPE. The part of that pull request that addresses the S3 performance problem is in another file that is not in the label.

**Partial**
- 1216: the label is only the GCS backend, from a follow-up PR that tuned its upload chunk size so the new upload limit behaves smoothly. The PR that added the limiter is not in the API pages, so its files did not make it into the label.
- 1985: the prune rewrite. `cmd_prune.go` is the answer; `global.go`, `cmd_forget.go`, `pack.go`, `blob.go` and `snapshot.go` hold small supporting edits.
- 2123: `cmd_dump.go` is the answer; `build.go` only got a minimum Go version bump in the same PR.

**What the noise looks like:** a large PR that touches many files for one fix (1985), and a PR that carries one unrelated edit (2123). Limiting queries to at most 5 answer files would drop 1985 (6 files), but it would also drop 1114 (7 files, all relevant: a CA-certificate option threaded through every HTTP backend), and it would not fix 1457 or 1216, each with one file. The bad labels come from which PR or file a link picks, not from how many files a query has.
