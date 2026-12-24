# ZENITH

[![CI](https://github.com/shramanb113/ZENITH/actions/workflows/ci.yml/badge.svg)](https://github.com/shramanb113/ZENITH/actions/workflows/ci.yml)

A search engine you embed instead of run. It lives in your process, stores everything in one file, and handles the things people actually get wrong when they type: typos, names that sound alike, and questions that share no words with the answer.

It is written in Go. There is a command line tool, a Go library, Python and Node packages, and an MCP server so coding agents can use it.

```
$ zenith index ./notes
  ✓  3 indexed · 2 skipped
     skipped empty.txt: file is empty
     skipped blob.md: looks like a binary file

$ zenith search "point in time recovery"
   1  pg.txt     notes/sub/pg.txt     █████  1.000
      PostgreSQL has point-in-time recovery.
```

## What it does that's a bit unusual

Most search libraries are good at one of these. ZENITH runs all of them on every query and blends the results.

- **Typos.** `kubernetse clustr` finds the page about Kubernetes clusters.
- **Sounds-alike names.** `Smyth invoice` finds the note about Smith.
- **Meaning.** `how do I look after my vehicle` finds a note about engine oil that never says "vehicle".
- **Saying no.** Every result has a `relevance` between 0 and 1: how likely it is that the result really answers the question. Ask about pizza in a folder of database notes and the best match scores about 0.1, so you can show nothing instead of the least-bad guess. This is separate from `score`, which only orders results against each other.

For the meaning part, the recommended setup is `nomic-embed-text` served by [Ollama](https://ollama.com) on your own machine. A small model (gte-small) is also built into the binary as the fallback: it needs no server and no API key, and it is what runs when you choose nothing.

## Try it

The quickest way is a binary from the [releases page](https://github.com/shramanb113/ZENITH/releases): the built-in model is inside, and you need no Go and no compiler. To build from source you need Go 1.25 or newer, and for the built-in model a C compiler (gcc or MinGW) because it runs through ONNX Runtime. `zenith doctor` tells you which mode you're in.

```bash
git clone https://github.com/shramanb113/ZENITH && cd ZENITH
go run scripts/download_assets.go   # fetches the built-in model
go install ./cmd/zenith
# no C compiler? skip the download and use: CGO_ENABLED=0 go install ./cmd/zenith
zenith install              # puts it on your PATH, safe to re-run

# recommended: meaning search with Ollama
ollama pull nomic-embed-text
zenith index --embedder ollama ~/Documents
zenith search --embedder ollama "quarterly invoice"

# fallback: the built-in model, no flags
#   zenith index ~/Documents
#   zenith search "quarterly invoice"

zenith status --embedder ollama   # what's indexed, what's stale, what it costs on disk
```

From the first release after 0.2.0, `go install github.com/shramanb113/ZENITH/cmd/zenith@latest` works too. A build from the Go module does not carry the model (it is too big for git): fetch it once with `go run github.com/shramanb113/ZENITH/cmd/zenith-assets@latest`.

The index follows your files. Delete one and `zenith index` (or `zenith prune`) drops its documents; `zenith prune --dry-run` shows what would go first. Only files that are certainly gone are dropped, and `zenith search` hides their results meanwhile. Run the dry run first on Linux and macOS: files on a drive or share that is not mounted look deleted there. `zenith watch run ~/Documents` keeps it up to date as you work (`zenith watch add` and `zenith watch start` for a saved list), and `zenith search` in another terminal can read it meanwhile. Later commands read the Ollama model from the index, so you only name it when you first build it (give `--ollama-url` again if Ollama is not on `localhost`). An API index needs the same `--embedder` flags on every command. While the model is not answering, the watcher keeps the old version of a changed file and retries.

## From Go

`go get github.com/shramanb113/ZENITH` (from the first release after 0.2.0). For the built-in model, run `zenith-assets` (above) once on each machine your program runs on; until then search is keyword-only and says so. Ollama and API models need nothing extra.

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

`db.Retrieve` is the one to use when the text is going into an LLM prompt. It returns numbered passages with citations, trimmed to a token budget, with near-duplicates removed and passages far less relevant than the best one left out. A non-empty result does not mean the answer is in it ([measured](design/EVAL.md#questions-the-corpus-cannot-answer-merged-branch-ollama)). It takes one passage per document unless you raise `MaxPerSource` (negative: no limit). With an embedding model, each passage also gets a vector per group of sentences when it is added, so `Retrieve` can find a fact in one sentence of a long passage; `WithoutSentenceVectors()` turns that off for smaller, faster-to-build indexes. Documents added by an earlier release need re-indexing to get them; `zenith index` does it. A `Retrieve` call takes hundreds of milliseconds to seconds, much more than a search.

## From Python or Node

One call to index, one to ask. The Node package is on npm, for Linux x64, Windows x64 and macOS:

```bash
npm install zenith-search
```

TypeScript:

```ts
import { index, search } from 'zenith-search';

await index({ collection: 'engineering', path: './services' });

const evidence = await search({
  collection: 'engineering',
  query: 'Why does token refresh intermittently return 401?',
  topK: 10,
  contextBudget: 4000,
});
evidence.context;   // numbered passages for a prompt
evidence.sources;   // text, file, startLine, endLine and relevance of each
```

Python is the same in snake_case: `zenith.index(...)`, `zenith.search(..., top_k=10, context_budget=4000)`.

**[The full TypeScript and Python guide](reference/SDK.md)** covers filters, reading more of a result, removing, Ollama and errors. The Python package is not on PyPI yet: build it from this repo. The lower-level `open()` / `add()` / `retrieve()` API, for one index file you manage yourself, is still there.

Any other language can load `libzenith`, which is two C functions: `zenith_call(method, json)` and `zenith_free(reply)`.

### LangChain.js and LangGraph.js

[`bindings/langchain`](bindings/langchain/README.md) is a `ZenithRetriever` and an agent tool, `@zenith-search/langchain`. It is not on npm yet: install it from this repo.

## Your own embedding model

Ollama with `nomic-embed-text` is the primary setup; the built-in model is the fallback and needs nothing else. Neither wins everywhere: on our code test set `nomic-embed-text` scores lower than the built-in model ([results](design/EVAL.md#long-facts-sentence-group-vectors-shipped-configuration)). To use Ollama, or an OpenAI-compatible API with your own key:

```bash
zenith index --embedder ollama --ollama-model nomic-embed-text ~/Documents

export ZENITH_EMBED_API_KEY=...
zenith index --embedder api --embed-model text-embedding-3-small ~/Documents
```

With Ollama, later commands take the model from the index; with an API, pass the same flags to every command. In Go: `zenith.WithOllama("", "nomic-embed-text")` or `zenith.WithAPIEmbedder("", "text-embedding-3-small", key)`.

With an API model, **your document and query text is sent to the provider**. Changing the model requires re-indexing. A model that fails is an error, never a quiet fall back to another. Details: [Bring your own model](reference/REFERENCE.md#bring-your-own-model-ollama-or-an-api).

## For coding agents

```bash
# from the clone above (or take zenith-mcp from the releases page)
go install ./cmd/zenith-mcp
zenith-mcp install      # registers it with Claude Code, Cursor and Codex, and notes in CLAUDE.md/AGENTS.md when to use it
```

To let it index your code and documents, name the folders it may read, and optionally use Ollama:

```bash
zenith-mcp install --allow-dir ~/projects/myapp --embedder ollama
```

The agent gets `index_folder` (only with `--allow-dir`), `retrieve` (passages with file and lines), `read_document` (read more around them), `search_collection`, `upsert_document`, `get_document`, `delete_document` and `list_collections`. See [AGENTS.md](AGENTS.md) and [llms.txt](llms.txt).

The release archives have `zenith-mcp` too, model included. The `zenith-mcp` package on npm is somebody else's program, not this one.

## Things worth knowing

- **Durability.** Every write goes to a write-ahead log before anything else, and a batch is all-or-nothing. The crash tests replay every possible power-cut point, not just a few.
- **One file, no daemon.** The index is a file plus a few siblings (`.wal`, segments, a fuzzy dictionary). Copy them together to move it.
- **Relevance is calibrated against your own index.** The first search measures how similar the model finds unrelated text, and once an index holds 50+ passages it re-measures against the index itself, so a book on databases is not fooled by "capital city of Australia". Questions of three or more words lean on meaning; one or two words are looked up as keywords. Measured on two real PDFs with hand-labelled questions (`demo/eval/`), at `min_relevance` 0.5: a 590-page database book (54 answerable, 30 unanswerable) returns the right page first for 85% of questions, answers 96%, and correctly returns nothing for 93% of unanswerable ones; a 276-slide Linux deck (46 and 30) gets 78%, 100% and 97%. The misses are paraphrases with no shared vocabulary ("show how much disk space is left" for a slide about `df`) and a few questions that share real words with the document ("heartbeat monitor for patients"). These book sets were measured with the bundled model only; check the 0.5 default on your own data (`zenith search --explain` shows the evidence behind each number).
- **Leave the project's name out of the question.** A word that is all over your documents can make `relevance` high for something they never mention.
- **Paraphrases with no shared words.** The bundled `gte-small` finds "how do I stop two copies of the same data from disagreeing" but struggles with "how do I find out how much free space I have" (a slide about `df`): on 10 such questions per document it shows the right page for 9 of 10 in the book and 5 of 10 in the Linux deck. The larger `gte-base` (`zenith models pull gte-base`, then `zenith.open(path, model="gte-base")`) lifts the deck to 7 of 10 and the first-result rate from 78% to 85%, but rejects more unanswerable questions wrongly on the book (80% against 93%) and is about three times slower to index. `bge-base-en-v1.5` and `e5-base-v2` were measured too and did not beat it.
- **Languages.** The bundled model is English, and `relevance` is not to be trusted for other languages: an unrelated file can score 0.7 or more. Multilingual models are available (`zenith models list`) but less tested. Thai and other scripts that need a dictionary to split words are not handled.
- **Plain text, Markdown, code, HTML, PDF and images** (OCR) are supported. Empty, binary and very large files are skipped with a reason rather than indexed.
- **Hosted version.** Not built.

## More

| | |
|---|---|
| [reference/REFERENCE.md](reference/REFERENCE.md) | Every command, option, filter, endpoint and setting |
| [design/](design/) | Why it is built the way it is, on-disk format, query cache |
| [GLOSSARY.md](GLOSSARY.md) | What "relevance", "chunk", "in sync" and friends mean here |
| [CONTRIBUTING.md](CONTRIBUTING.md) | Building, testing, and what a good change looks like |
| `demo/zenith_tour.py` | A guided Python tour that doubles as a smoke test |

## License

MIT. See [LICENSE](LICENSE).
