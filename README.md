<div align="center">

<h1><img src="assets/banner.png" alt="ZENITH" width="100%"></h1>

**ZENITH is an AI-native search library you drop into your code, for agents and apps.**
It searches code and documents by words, typos, sound and meaning, with file and line. Your coding agent can use it while you write code.
One install, no server, and no API key with the built-in model.

**Your agent reads less.** It gets the few passages that answer the question, each with its source, instead of opening whole files, so it spends fewer tokens.

[![CI](https://github.com/shramanb113/ZENITH/actions/workflows/ci.yml/badge.svg)](https://github.com/shramanb113/ZENITH/actions/workflows/ci.yml)
[![codecov](https://codecov.io/gh/shramanb113/ZENITH/branch/main/graph/badge.svg)](https://codecov.io/gh/shramanb113/ZENITH)
[![Go Reference](https://pkg.go.dev/badge/github.com/shramanb113/ZENITH.svg)](https://pkg.go.dev/github.com/shramanb113/ZENITH/pkg/zenith)
[![npm](https://img.shields.io/npm/v/zenith-search)](https://www.npmjs.com/package/zenith-search)
[![Release](https://img.shields.io/github/v/release/shramanb113/ZENITH)](https://github.com/shramanb113/ZENITH/releases)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue)](LICENSE)
[![Zenith MCP on mcprush](https://mcprush.com/badge/shramanb113-zenith-mcp/score.svg)](https://mcprush.com/to/shramanb113-zenith-mcp?ref=badge)

[What it is for](#what-it-is-for) · [Demo](#try-the-demo) · [Quick start](#quick-start) · [Agents](#use-it-with-your-agent-framework) · [Compare](reference/COMPARISON.md) · [Feedback](#feedback)

</div>

---

https://github.com/user-attachments/assets/5a48ee23-573d-47ab-8241-335c8b9b2589

<sub>The papers and project searched in the video are demo data written for it. The search results shown are real output from ZENITH 0.3.0.</sub>

## What it is for

| You want | Use | Start with |
|---|---|---|
| **Your coding agent to find things** in your repo and its documents (Claude Code, Cursor, Codex) | the MCP server | `npm install -g @zenith-search/mcp` |
| **A support or docs bot** that answers from your documents and says "not found" | the library and `relevance` | `pip install zenith-search` |
| **Search inside your own app** with no search server to run | Node, Python or Go library | `npm install zenith-search` |

Why it is different: it is a library and a file, not a service. Every query is matched by keyword, typo,
sound-alike and meaning, and each passage carries a `relevance` from 0 to 1. With the built-in model your text stays
on your machine. [How it compares](reference/COMPARISON.md), including where another tool is the better choice.

## Try the demo

A folder of three documents, and an agent that cites the line it used:

```bash
git clone https://github.com/shramanb113/ZENITH && cd ZENITH/examples/agent
npm install zenith-search
node agent.mjs ../sample-docs "can I get my money back?"
```

```
[1] .../sample-docs/refunds.md:1-3 (relevance 0.96)
# Refunds

Refunds are accepted within 30 days of delivery. The money goes back to the card that paid, within five business days.
```

Ask it how to make pizza dough and it answers `I could not find that in these files.` To have a local model write the
answer, see [the agent example](examples/agent).

## Quick start

```bash
npm install zenith-search
```

```js
import { index, search, close } from 'zenith-search';

await index({ collection: 'handbook', documents: [
  { id: 'refunds', text: 'Refunds are accepted within 30 days of delivery.' },
  { id: 'shipping', text: 'Standard shipping takes five business days.' },
] });

const evidence = await search({ collection: 'handbook', query: 'can I get my money back?' });
for (const s of evidence.sources) console.log(s.relevance.toFixed(2), s.id, s.text);
// 0.84 refunds Refunds are accepted within 30 days of delivery.
await close();
```

Point it at a folder instead with `index({ collection: 'project', path: './services' })`. Text, Markdown, code,
HTML, Word (.docx) and PDF are read; you get back the file and lines of each passage. Documents you pass to `index` carry
`metadata`; documents you `add` to an opened file carry `attrs`.

npm may warn that `koffi` has an install script not yet allowed. ZENITH ran without approving it in our clean-folder
test on Windows with a prebuilt `koffi`.

Python is the same in snake_case (`zenith.index`, `zenith.search`). Install it with `pip install zenith-search`.

## Give your coding agent search

```bash
npm install -g @zenith-search/mcp
zenith-mcp install --allow-dir .     # inside the project to search
```

This registers ZENITH with Claude Code, Cursor and Codex (`--client` picks one). It writes `.mcp.json` and
`.cursor/mcp.json` in the project and your Codex config, and adds a short "when to search" note to `CLAUDE.md`,
`AGENTS.md` and Codex's `AGENTS.md`. Restart the agent and ask:

> Use the zenith tools to index this folder, then find where request authentication happens. Cite the file and lines.

Tools: `retrieve`, `read_document`, `search_collection`, `index_folder` (only with `--allow-dir`), `upsert_document`,
`get_document`, `delete_document`, `list_documents`, `list_collections`, and `index_address` (only with
`--allow-remote`). More in [AGENTS.md](AGENTS.md). The `zenith-mcp` package on
npm **without** the scope is somebody else's program.

[![Zenith MCP server](https://mcprush.com/badge/shramanb113-zenith-mcp/card.svg)](https://mcprush.com/to/shramanb113-zenith-mcp?ref=badge)

## Use it with your agent framework

The LangChain, Vercel AI SDK and Mastra adapters are on npm: `@zenith-search/langchain`, `@zenith-search/ai-sdk` and `@zenith-search/mastra`.

<details open>
<summary><b>Vercel AI SDK</b></summary>

```js
import { generateText, stepCountIs } from 'ai';
import { zenithSearchTool } from '@zenith-search/ai-sdk';

const { text } = await generateText({
  model,
  tools: { search_documents: zenithSearchTool({ collection: 'handbook' }) },
  stopWhen: stepCountIs(5),
  prompt: 'What is the refund window?',
});
```
[Package](bindings/ai-sdk) · [full example](examples/javascript/6-vercel-ai-sdk.mjs)
</details>

<details>
<summary><b>Mastra</b></summary>

```js
import { Agent } from '@mastra/core/agent';
import { zenithSearchTool } from '@zenith-search/mastra';

const support = new Agent({
  id: 'support',
  name: 'support',
  instructions: 'Answer from the documents and name your source.',
  model,
  tools: { search_documents: zenithSearchTool({ collection: 'handbook' }) },
});
```
[Package](bindings/mastra) · [full example](examples/javascript/7-mastra.mjs)
</details>

<details>
<summary><b>LangChain.js and LangGraph.js</b></summary>

```js
import { createAgent } from 'langchain';
import { ZenithRetriever, zenithTool } from '@zenith-search/langchain';

const retriever = new ZenithRetriever({ collection: 'handbook', k: 4 });
const agent = createAgent({ model, tools: [zenithTool(retriever)] });
```
[Package](bindings/langchain) · [full example](bindings/langchain/examples/agent.mjs)
</details>

<details>
<summary><b>An app that already uses Chroma</b></summary>

```bash
zenith serve --http 127.0.0.1:7700
```

```js
const client = new ChromaClient({ host: '127.0.0.1', port: 7700 });
```
Works with the JavaScript and Python clients for the common collection calls; see
[what is supported](reference/REFERENCE.md#chroma-clients).
</details>

**Building an agent with an AI assistant?** Copy [`skills/zenith`](skills/zenith/SKILL.md) into `.claude/skills/`, or
point your assistant at that file. It says which package to use and how to get good answers.

## Examples

| Example | Shows |
|---|---|
| [Agent over a folder](examples/agent) | an agent loop with search and read tools, citations, "not found" |
| [Support documents, Python](examples/python/support_docs.py) | answer or say "not in the documents" |
| [Search in a Go program](examples/go/main.go) | typos, filters, passages for a prompt |
| [Quick start](examples/javascript/1-quickstart.mjs) | index documents, ask a question |
| [A folder](examples/javascript/2-folder.mjs) | cite file and lines, read around a hit |
| [Filters](examples/javascript/3-filters.mjs) | equals, any of, ranges, none of, removing |
| [Saying no](examples/javascript/4-say-no.mjs) | "not found" instead of a bad guess |
| [HTTP endpoint](examples/javascript/5-http-server.mjs) | search over your docs in plain Node |

## How it works

```mermaid
flowchart LR
    A["Coding agent<br>(MCP)"] --> E
    B["Your app<br>(Node, Python, Go)"] --> E
    C["HTTP clients<br>(Chroma, gRPC)"] --> E
    subgraph E["ZENITH, on your machine"]
        P["Cut files into passages<br>with line numbers"] --> I[("Index file<br>+ write-ahead log")]
        Q["Question"] --> K["Keyword, typo,<br>sound-alike"]
        Q --> M["Meaning<br>(built-in model, Ollama or your API)"]
        I --> K
        I --> M
        K --> F["Blend and score relevance"]
        M --> F
    end
    F --> R["Cited passages,<br>or nothing"]
```

- **Typos.** `kubernetse clustr` finds the page about Kubernetes clusters.
- **Sounds-alike names.** `Smyth invoice` finds the note about Smith.
- **Meaning.** `how do I look after my vehicle` finds a note about engine oil that never says "vehicle".
- **Saying no.** Ask about pizza in a folder of database notes and the best match scores about 0.1. `score` only
  orders results; `relevance` says how likely a result answers the question.

## Dashboard

```bash
zenith ui      # opens the dashboard in your browser, at 127.0.0.1:7710
```

Only the link it prints, which holds a secret made for that run, lets a browser in.

Ask a question, read the passages it found with their file and lines, and add folders. See [`zenith ui`](reference/REFERENCE.md#zenith-ui).

## Command line

Download `zenith` for your system from the [releases page](https://github.com/shramanb113/ZENITH/releases): `zenith_...` includes the built-in model, `zenith-lexical_...` is a smaller keyword-only build. Unpack it, then:

```bash
./zenith install                    # puts it on your PATH, safe to re-run
zenith index ~/Documents
zenith search "quarterly invoice"
zenith status                       # what's indexed, what's stale, what it costs on disk
zenith ui                           # dashboard over its own collections (add folders there)
zenith serve --http 127.0.0.1:7700  # HTTP collections for other programs
```

[Every command and flag](reference/REFERENCE.md#cli-reference).

To build from source with the model you need Go 1.26 or newer, a C compiler (gcc or MinGW) and a clone:

```bash
git clone https://github.com/shramanb113/ZENITH && cd ZENITH
go run scripts/download_assets.go   # the model and ONNX Runtime
CGO_ENABLED=1 go build ./cmd/zenith
```

`go install github.com/shramanb113/ZENITH/cmd/zenith@latest` works too. It does not carry the model (too big for git): with a compiler, fetch it once with `go run github.com/shramanb113/ZENITH/cmd/zenith-assets@latest`; without one, you get the keyword-only build. `zenith doctor` tells you which one you are running.

On macOS the downloaded binaries are not signed, so a browser download is blocked at first: run `xattr -d com.apple.quarantine zenith` once after unpacking.

The index follows your files. Delete one and `zenith index` (or `zenith prune`) drops its documents; `zenith prune --dry-run` shows what would go first. Only files that are certainly gone are dropped, and `zenith search` hides their results meanwhile. Run the dry run first on Linux and macOS: files on a drive or share that is not mounted look deleted there. `zenith watch run ~/Documents` keeps it up to date as you work (`zenith watch add` and `zenith watch start` for a saved list), and `zenith search` in another terminal can read it meanwhile.

### Index a git repository or a bucket

```bash
zenith index https://github.com/owner/repo
zenith index git@github.com:owner/repo.git --ref v1.2.0
zenith index s3://your-bucket/docs
```

A tool you already have copies it into `~/.zenith/sources` with your own login, then ZENITH indexes the copy, and results cite the files there. Run the command again to bring it up to date, deletions included. ZENITH never reads or stores a password or key, and nothing it copies is run.

| Address | Needs |
|---|---|
| `https://...`, `ssh://...`, `user@host:path` (git) | `git` |
| `s3://bucket/folder` | AWS CLI (`aws`), signed in |
| `gs://bucket/folder` | Google Cloud SDK (`gsutil`), signed in |
| `https://account.blob.core.windows.net/container` | `azcopy`, signed in or with a SAS token |

A bucket is downloaded in full, so point at a folder in a large one. Web pages are not supported. From Go it is `db.AddURL`; the Python and Node packages take the address as `path`.

## Server and HTTP collections

`zenith serve --http 127.0.0.1:7700 --key "$ZENITH_KEY"` serves persistent collections over HTTP, each with its own key and its own files on disk. Call it from any language ([Python example](examples/http/server_collections.py)) or with the Go client, `zenith.NewClient` ([example](examples/go-client/main.go)). The [endpoints](reference/REFERENCE.md#persistent-collections-v1collections) include Chroma-compatible ones.

## Faster indexing on a graphics card

Measured on one laptop (RTX 3050): indexing 902 files took 212 s on the card against 316 s on the CPU.

On Windows (x64) with a graphics card, indexing with the built-in model can
run on the card. Run this once; it downloads about 280 MB, checks each file
against a fixed checksum and puts them in `~/.zenith/gpu`:

```sh
zenith gpu setup
```

Searches stay on the CPU. Delete the folder, or set `ZENITH_GPU_DIR=off`, to
turn it off.

## From Go

`go get github.com/shramanb113/ZENITH/pkg/zenith` (0.2.1 or later). For search by meaning, pass your API key (`zenith.WithAPIEmbedder`) or Ollama (`zenith.WithOllama`): no C compiler, no download. The offline alternative is the smaller built-in model: build with CGO and run `zenith-assets` (above) once on each machine your program runs on. With neither, search is keyword-only and says so.

```go
db, err := zenith.Open("notes.db")
if err != nil {
    log.Fatal(err)
}
defer db.Close()

db.Add(ctx, "k8s", "Kubernetes operators let stateful software manage itself.")
results, _ := db.Search(ctx, "kubernetse", zenith.MinRelevance(0.5))
for _, r := range results {
    fmt.Println(r.ID, r.Relevance)
}
```

`db.Retrieve` is the one to use when the text is going into an LLM prompt. It returns numbered passages with citations, trimmed to a token budget, with near-duplicates removed and passages far less relevant than the best one left out. A non-empty result does not mean the answer is in it ([measured](design/EVAL.md#questions-the-corpus-cannot-answer-merged-branch-ollama)). It takes one passage per document unless you raise `MaxPerSource` (negative: no limit); with one, each file is ranked once, so a long file does not crowd out the others. With an embedding model, each passage also gets a vector per group of sentences when it is added, so `Retrieve` can find a fact in one sentence of a long passage; `WithoutSentenceVectors()` turns that off for smaller, faster-to-build indexes. Documents added by an earlier release need re-indexing to get them; `zenith index` does it. A `Retrieve` call takes hundreds of milliseconds to seconds, much more than a search.

## Your own embedding model

A small model (gte-small) is built in and needs no server and no key: it runs when you choose nothing. For meaning search the recommended setup is `nomic-embed-text` on your own [Ollama](https://ollama.com). Neither wins everywhere: on our code test set `nomic-embed-text` scores lower than the built-in model ([results](design/EVAL.md#long-facts-sentence-group-vectors-shipped-configuration)). To use Ollama, or an OpenAI-compatible API with your own key:

```bash
zenith index --embedder ollama --ollama-model nomic-embed-text ~/Documents

export ZENITH_EMBED_API_KEY=...
zenith index --embedder api --embed-model text-embedding-3-small ~/Documents
```

With Ollama, later commands take the model from the index (give `--ollama-url` again if Ollama is not on `localhost`); with an API, pass the same flags to every command. While the model is not answering, the watcher keeps the old version of a changed file and retries. In Go: `zenith.WithOllama("", "nomic-embed-text")` or `zenith.WithAPIEmbedder("", "text-embedding-3-small", key)`.

With an API model, **your document and query text is sent to the provider**. Changing the model requires re-indexing. A model that fails is an error, never a quiet fall back to another. Step by step for every language, with `.env` and troubleshooting: **[Use Ollama or your own API key](reference/EMBEDDERS.md)**.

## Things worth knowing

- **Durability.** Every write goes to a write-ahead log before anything else, and a batch is all-or-nothing. The crash tests replay every possible power-cut point, not just a few.
- **One file, no daemon.** The index is a file plus a few siblings (`.wal`, segments, a fuzzy dictionary). Copy them together to move it.
- **Relevance is calibrated against your own index.** The first search measures how similar the model finds unrelated text, and once an index holds 50+ passages it re-measures against the index itself, so a book on databases is not fooled by "capital city of Australia". Questions of three or more words lean on meaning; one or two words are looked up as keywords. Measured on two real PDFs with hand-labelled questions (`demo/eval/`), at `min_relevance` 0.5: a 590-page database book (54 answerable, 30 unanswerable) returns the right page first for 85% of questions, answers 96%, and correctly returns nothing for 93% of unanswerable ones; a 276-slide Linux deck (46 and 30) gets 78%, 100% and 97%. The misses are paraphrases with no shared vocabulary ("show how much disk space is left" for a slide about `df`) and a few questions that share real words with the document ("heartbeat monitor for patients"). These book sets were measured with the bundled model only; check the 0.5 default on your own data (`zenith search --explain` shows the evidence behind each number).
- **Words that are everywhere.** In an index of 50 passages or more, a word found in most of them, such as your product's name, is left out when judging `relevance`. In a smaller index it can still make `relevance` high for something your documents never mention.
- **Paraphrases with no shared words.** The bundled `gte-small` finds "how do I stop two copies of the same data from disagreeing" but struggles with "how do I find out how much free space I have" (a slide about `df`): on 10 such questions per document it shows the right page for 9 of 10 in the book and 5 of 10 in the Linux deck. The larger `gte-base` (`zenith models pull gte-base`, then `zenith.open(path, model="gte-base")`) lifts the deck to 7 of 10 and the first-result rate from 78% to 85%, but rejects more unanswerable questions wrongly on the book (80% against 93%) and is about three times slower to index. `bge-base-en-v1.5` and `e5-base-v2` were measured too and did not beat it.
- **Languages.** The bundled model is English, and `relevance` is not to be trusted for other languages: an unrelated file can score 0.7 or more. Multilingual models are available (`zenith models list`) but less tested. Thai and other scripts that need a dictionary to split words are not handled.
- **Plain text, Markdown, code, HTML, Word (.docx), PDF and images** (OCR) are supported. Empty, binary and very large files are skipped with a reason rather than indexed.
- **Hosted version.** Not built.

## Documentation

| | |
|---|---|
| [reference/SDK.md](reference/SDK.md) | TypeScript and Python guide |
| [reference/EMBEDDERS.md](reference/EMBEDDERS.md) | Ollama or your own API key |
| [reference/REFERENCE.md](reference/REFERENCE.md) | Every command, option, filter and endpoint |
| [skills/zenith](skills/zenith/SKILL.md) | Guide for AI assistants building with ZENITH |
| [design/](design/) | Why it is built this way, on-disk format, measurements |
| [GLOSSARY.md](GLOSSARY.md) | What "relevance", "chunk" and "in sync" mean here |
| [CHANGELOG.md](CHANGELOG.md) · [SECURITY.md](SECURITY.md) · [CONTRIBUTING.md](CONTRIBUTING.md) | Releases, reporting, contributing |

## Feedback

Tried it? [Tell us what broke or was confusing](https://tally.so/r/8NGGj5), five questions, no account needed. You can also
[ask in Discussions](https://github.com/shramanb113/ZENITH/discussions) or
[report a bug](https://github.com/shramanb113/ZENITH/issues/new/choose). ZENITH sends no telemetry, so this is the
only way we find out.

## License

MIT. See [LICENSE](LICENSE).
