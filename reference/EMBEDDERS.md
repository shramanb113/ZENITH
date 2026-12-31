# Use Ollama or your own API key

ZENITH ships with a small embedding model, so search by meaning works with no setup. You can swap it
for a model on your own [Ollama](https://ollama.com), or for any API that has OpenAI's `/v1/embeddings` shape.

[Which one](#which-one) · [Ollama](#ollama) · [API key](#your-own-api-key) · [`.env`](#keep-the-key-in-env) ·
[Agents and MCP](#agents-and-mcp) · [Switching models](#switching-models) · [Troubleshooting](#troubleshooting)

## Which one

| | Built-in (`gte-small`) | Ollama | Embeddings API |
|---|---|---|---|
| Setup | None | Install Ollama, pull a model | A key from your provider |
| Where your text goes | Stays in the process | To your Ollama server | **To the provider** |
| Cost | Free | Free | Billed by the provider |
| Pick it when | You want it to just work | You want a stronger local model | You already pay for one, or need a particular model |

A bigger model is not always better on your data. On our code test set, `nomic-embed-text` scores lower than
the built-in model ([measurements](../design/EVAL.md#long-facts-sentence-group-vectors-shipped-configuration)).
Try your own questions against both.

## Ollama

### 1. Get the model

```bash
ollama pull nomic-embed-text
```

Check that Ollama answers:

```bash
curl http://localhost:11434/api/embed -d '{"model":"nomic-embed-text","input":"hello"}'
```

### 2. Point ZENITH at it

**Command line**

```bash
zenith index  --embedder ollama ~/Documents
zenith search "how do we rotate the signing key"
```

`search` needs no flag: the index remembers its Ollama model.

**Node**

```js
import { configure, index, search, close } from 'zenith-search';

configure({ embedder: 'ollama' });                       // nomic-embed-text on localhost

await index({ collection: 'docs-ollama', path: './docs' });
const { context } = await search({ collection: 'docs-ollama', query: 'what to do when logins fail' });
console.log(context);
await close();
```

**Python**

```python
import zenith

zenith.configure(embedder="ollama")                      # nomic-embed-text on localhost

zenith.index(collection="docs-ollama", path="./docs")
print(zenith.search(collection="docs-ollama", query="what to do when logins fail")["context"])
```

**Go**

```go
db, err := zenith.Open("notes.db", zenith.WithOllama("", "nomic-embed-text"))
```

### Another model, or Ollama on another machine

The one-word `embedder` setting means `nomic-embed-text` on `localhost`. For anything else, open a
database file and name both:

```js
import zenith from 'zenith-search';

const db = zenith.open('notes.zdb', { ollama: { url: 'http://gpu-box:11434', model: 'mxbai-embed-large' } });
```

```python
db = zenith.open("notes.zdb", ollama={"url": "http://gpu-box:11434", "model": "mxbai-embed-large"})
```

On the command line: `--ollama-url` and `--ollama-model`. Give `--ollama-url` on every command when Ollama
is not on `localhost`.

## Your own API key

> **Your text leaves your machine.** Every document and query is sent to the provider, along with file names,
> the last few folders of each path, and headings. Searching sends text too. The provider bills all of it.

### 1. Set the key

ZENITH reads it from `ZENITH_EMBED_API_KEY` and nowhere else. There is no flag and no option for it, and
ZENITH does not save or log it. (Go is the exception: you pass the key to the function yourself.)

```bash
export ZENITH_EMBED_API_KEY="your-key"          # bash, zsh
```

```powershell
$env:ZENITH_EMBED_API_KEY = "your-key"
```

### 2. Name the model

**Command line** (pass the same flags to every command)

```bash
zenith index  --embedder api --embed-model text-embedding-3-small ~/Documents
zenith search --embedder api --embed-model text-embedding-3-small "how do we rotate the signing key"
```

**Node**

```js
import { configure, index, search, close } from 'zenith-search';

configure({ apiEmbedder: { model: 'text-embedding-3-small' } });

await index({ collection: 'docs-api', path: './docs' });
const { context } = await search({ collection: 'docs-api', query: 'what to do when logins fail' });
console.log(context);
await close();
```

**Python**

```python
import zenith

zenith.configure(api_embedder={"model": "text-embedding-3-small"})

zenith.index(collection="docs-api", path="./docs")
print(zenith.search(collection="docs-api", query="what to do when logins fail")["context"])
```

**Go**

```go
db, err := zenith.Open("notes.db",
    zenith.WithAPIEmbedder("", "text-embedding-3-small", os.Getenv("ZENITH_EMBED_API_KEY")))
```

### A provider other than OpenAI

Give its address: the base address, with or without `/v1`, or the full `.../embeddings` address.

```js
configure({ apiEmbedder: { url: 'https://api.example.com/v1', model: 'their-model-name' } });
```

```python
zenith.configure(api_embedder={"url": "https://api.example.com/v1", "model": "their-model-name"})
```

```bash
zenith index --embedder api --embed-url https://api.example.com/v1 --embed-model their-model-name ~/Documents
```

A server on your own machine that needs no key works at `http://localhost:...`; leave the variable unset.
A key is never sent over plain `http://` to another machine unless you ask for it
(`--embed-allow-insecure-http`, `allowInsecureHttp`, `allow_insecure_http`, `zenith.AllowInsecureHTTP()`).

## Keep the key in `.env`

Copy [`.env.example`](../.env.example) to `.env`, fill in the key, and add `.env` to your `.gitignore`.
ZENITH does not read the file by itself:

```bash
node --env-file=.env app.mjs                    # Node 20.6 or newer
```

```python
from dotenv import load_dotenv                  # pip install python-dotenv
load_dotenv()
```

Already have the key under another name? Copy it before the first call:

```js
process.env.ZENITH_EMBED_API_KEY = process.env.OPENAI_API_KEY;
```

## Agents and MCP

**LangChain, LangGraph, Vercel AI SDK, Mastra.** The tools and retriever search `zenith-search` collections,
so call `configure` once, before you create them:

```js
import { configure } from 'zenith-search';

configure({ embedder: 'ollama' });              // or { apiEmbedder: { model: '...' } }
```

**MCP** (Claude Code, Cursor, Codex):

```bash
zenith-mcp install --embedder ollama --allow-dir ~/code/my-project
```

```bash
zenith-mcp install --embedder api --embed-model text-embedding-3-small --allow-dir ~/code/my-project
```

The key is not written to any config file: set `ZENITH_EMBED_API_KEY` in the environment your agent starts
from. For another Ollama model or address, add `--embed-model` and `--embed-url` to the server's `args` in your
agent's config.

## Indexing speed

Folders are indexed several files at once, and texts from different files are sent together, so many small
files do not mean many small requests. When a provider answers 429 (too many requests), every request waits for
the time it asks, up to a minute.

## Switching models

An index remembers the model that built it, and refuses to open with another: vectors from two models cannot
be compared. To switch, use a new collection name (or a new database file) and index again. Your source files
are not touched.

Some models expect a short instruction before queries and documents. ZENITH adds it for
`nomic-embed-text`, the E5 family and `mxbai-embed-large`; override with `queryPrefix` / `documentPrefix`,
`query_prefix` / `document_prefix`, `--embed-query-prefix` / `--embed-doc-prefix`, or `zenith.EmbedPrefixes`.

`Relevance` thresholds such as `minRelevance` were chosen on the built-in model. Check them on your data
after switching.

## Troubleshooting

| What you see | What to do |
|---|---|
| `EmbeddingError`, "embedding model request failed" | Is Ollama running and the model pulled? For an API: check the key, the model name and the address |
| `EmbedderMismatchError` | The index was built with another model. Use that one, or index into a new collection |
| A key is refused for an `http://` address | Use `https://`, or opt in as shown above |
| The command line has no effect from `ZENITH_EMBEDDER` | That variable is for the gRPC server only; use `--embedder` |

A model you chose is never quietly replaced by another: if it cannot answer, the call fails. Requests
answered with 429 or 5xx are retried four times first.

The full list of flags and behaviours is in [REFERENCE.md](REFERENCE.md#bring-your-own-model-ollama-or-an-api).
