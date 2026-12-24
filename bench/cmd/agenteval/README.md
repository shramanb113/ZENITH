# agenteval: does ZENITH help an agent more than grep?

30 questions about this repository at commit `da16a71` (`questions.json`), each asked once per arm with the same model and loop:

| arm | tools |
|---|---|
| `grep` | grep, list_files, read_file |
| `keyword` | retrieve (ZENITH, keyword only), read_file |
| `zenith` | retrieve (ZENITH as `zenith-mcp` ships it), read_file |

Run from `bench/`. The `zenith` arm needs CGo and the model files (`go run scripts/download_assets.go` in the repository root), or `-embedder ollama`.

```bash
go run ./cmd/agenteval                              # dry run: sends nothing
go run ./cmd/agenteval -index                       # build the indexes first (kept and reused)
export ANTHROPIC_API_KEY=...
go run ./cmd/agenteval -run -max-usd 2 -only q01,q26     # trial, 6 runs
go run ./cmd/agenteval -run -max-usd 40             # everything; resumes, skipping finished runs
go run ./cmd/agenteval -report                      # writes judge.md and verdicts.csv
```

Fill `correct` (y/n) in `results/agenteval/verdicts.csv` from `judge.md`, which does not say which arm answered, then run `-report` again.

Indexing the whole corpus with the built-in model is slow: over 12 minutes and not finished on the development laptop (CPU throttled), against 10 s for the keyword index.

## NVIDIA NIM instead of Anthropic

```bash
export NVIDIA_API_KEY=...
go run ./cmd/agenteval -run -provider nvidia -model <id> -max-requests 60 -max-tokens 600000 -only q01,q26
```

The key is sent only to `integrate.api.nvidia.com`. There are no prices, so the two caps replace `-max-usd`. Requests are spaced 2 s apart and 429/5xx answers are retried; that waiting is left out of the recorded seconds. `-effort` does not apply. Use a separate `-out` from an Anthropic run.

## Spending limit

`-max-usd` covers every run sharing `-out`: each response is written to `spend.jsonl`, and a request is not sent unless its worst case (8,000 output tokens and a generous input estimate) still fits. It is a client-side guard; set a workspace limit in the Console as well. Retries the SDK makes itself are not visible to it.

## Limits of the result

One run per question and arm, one model, one repository, and questions written by someone who had the code open. Refusals are recorded as such; no fallback model is used, so that every answer comes from the same model. `claude-opus-5-6` needs 30-day data retention.
