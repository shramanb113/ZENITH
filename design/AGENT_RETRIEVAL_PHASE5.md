# Phase 5: does it help an agent?

Status: **approved by the maintainer, 2026-12-24** (all recommendations). Parent: [AGENT_RETRIEVAL.md](AGENT_RETRIEVAL.md).
Needs [Phase 4](AGENT_RETRIEVAL_PHASE4.md): without `index_folder` an agent cannot search a repository.

## Goal

An honest first answer to "does an agent do better with ZENITH?" before the launch says so.

## Setup

- **Corpus:** the restic repository and its docs, at one fixed commit. Its code is read, never built or run.
- **Questions:** 30, about 20 on code and 10 on docs, each with the expected answer and the files that
  prove it. Written and frozen before any run. Issue text is not committed.
- **Agent:** one fixed model and tool loop, with no other tools, plugins or project instructions.

| Arm | Tools |
|---|---|
| No tools | None. Shows what the model already knows about restic |
| Grep | Grep, Glob, file reading |
| ZENITH keyword only | `zenith-mcp` with `--embedder bm25` |
| ZENITH | `zenith-mcp` with Ollama, `retrieve` and `read_document` |
| Grep + ZENITH | Both. This is how people would really use it |

## Approaches: what runs the agent

| | How | For | Against |
|---|---|---|---|
| **A** (recommended) | Claude Code in headless mode (`claude -p`), one run per question and arm | A real agent, no API key, reports tokens and time | Uses your plan's limit; behaviour can change between versions, so record the version |
| B | A small script against a model API | Exact control | Needs an API key and a spending limit from you; a loop we wrote ourselves |
| C | A local Ollama model | Free | Too weak and slow on this laptop to say much about real agents |

## Measures

- **Correct:** judged by hand against the expected answer, with the arm name hidden and the order shuffled.
- **Tokens** and **time** per question, and whether the expected file was cited.

## The claim rule, fixed before running

Compare "Grep + ZENITH" with "Grep".

- Say ZENITH **helps** if it answers at least 4 more of 30 correctly, or answers no fewer and uses at least
  25% fewer tokens.
- Otherwise say nothing about agents, and publish the table as it is.

With 30 questions and one run each, a difference of one or two answers is noise. This is a first look, not
a benchmark.

## Tasks

1. Prove the harness isolates an arm: only its tools are available, and tokens are recorded.
2. Write and freeze the 30 questions.
3. Index the corpus, check each expected file is in the index.
4. Run one question through all five arms, then all 30. Arms run one at a time.
5. Judge blind, fill the table, record it in `EVAL.md` with the claim the rule allows.

## After launch

A larger question set, a second model, three runs per question, a second repository that is not well known.

## Decisions for you

1. **What runs the agent.** Recommended: A. It is about 150 runs against your plan's limit.
2. **Model.** Recommended: Sonnet.
3. **Questions.** Recommended: I draft them, you skim them before they are frozen.
4. **If time runs short before launch:** skip Phase 5 and make no agent claim.
