# ZENITH from TypeScript and Python

Two calls do most of the work: `index` puts files or text into a named **collection**, and `search` returns the
passages that answer a question, with the file and line of each. Everything runs on your machine. There is no
server to start.

| | TypeScript / JavaScript | Python |
|---|---|---|
| Put something in | `await index({ collection, path })` | `zenith.index(collection=..., path=...)` |
| Ask | `await search({ collection, query })` | `zenith.search(collection=..., query=...)` |
| Read more of a result | `await read({ collection, file, startLine, endLine })` | `zenith.read(collection=..., file=..., start_line=..., end_line=...)` |
| Take something out | `await remove({ collection, path })` | `zenith.remove(collection=..., path=...)` |
| Choose folder and model | `configure({ dir, embedder })` | `zenith.configure(dir=..., embedder=...)` |
| Finish | `await close()` | `zenith.close()` |

The names are the same in both. TypeScript writes them in camelCase (`topK`), Python in snake_case (`top_k`).

## Install

**TypeScript and JavaScript:** install from npm.

```bash
npm install zenith-search
```

The native library for your machine comes with it: Linux x64 (glibc 2.35 or newer), Windows x64, or macOS on
Apple silicon or Intel.

**Python:** install from PyPI, then `import zenith`.

```bash
pip install zenith-search
```

The wheels cover the same machines as the npm package.

### Build from source

To build the Python or Node package from your own changes, work from a clone of the repository. You need Go and a
C compiler (on Windows, MinGW-w64 from MSYS2).

```powershell
go run scripts/download_assets.go
```

```powershell
$env:CGO_ENABLED = "1"; go build -buildmode=c-shared -o libzenith.dll ./cmd/libzenith
```

Name the file `libzenith.so` on Linux and `libzenith.dylib` on macOS. Then make the package for your platform
(`--plat` is `win_amd64` / `win32-x64` here; see [bindings.yml](../.github/workflows/bindings.yml) for the others):

```powershell
python bindings/python/build_wheel.py --lib libzenith.dll --plat win_amd64
```

```powershell
node bindings/node/build_package.js --lib libzenith.dll --plat win32-x64
```

The wheel script needs the `build` package (`pip install build`).

Each prints what it built. Give the wheel to `pip install`. The Node script builds two files in
`bindings/node/dist/`; give both to one `npm install`. To work straight from the
clone instead, set `ZENITH_LIB` to the library's path.

## A first run

The examples below use this folder:

```text
services/
  auth/token.js      the token refresh code
  billing/charge.js
docs/
  runbook.md
```

Each example continues the one before it.

### TypeScript

```ts
import { configure, index, search, read, remove, close, NotFoundError } from 'zenith-search';

await index({
  collection: 'engineering',
  path: './services/auth',
  metadata: { service: 'authentication' },
});
await index({ collection: 'engineering', path: './services/billing', metadata: { service: 'billing' } });

const evidence = await search({
  query: 'Why does token refresh intermittently return 401?',
  collection: 'engineering',
  mode: 'hybrid',
  topK: 10,
  filters: { service: 'authentication' },
  contextBudget: 4000,
});

console.log(evidence.context);                      // "[1] ...\n\n[2] ..." ready to put in a prompt
for (const s of evidence.sources) {
  console.log(`[${s.n}] ${s.file}`, s.page ? `page ${s.page}` : `lines ${s.startLine}-${s.endLine}`);
}
```

Read around the first result:

```ts
const hit = evidence.sources[0]; // undefined when nothing matches
if (!hit) process.exit(0);
const around = await read({
  collection: 'engineering',
  file: hit.file!,
  startLine: Math.max(1, hit.startLine! - 20),
  endLine: hit.endLine! + 20,
});
console.log(around.text);
```

### Python

```python
import zenith

zenith.index(collection="engineering", path="./services/auth",
             metadata={"service": "authentication"})
zenith.index(collection="engineering", path="./services/billing",
             metadata={"service": "billing"})

evidence = zenith.search(
    query="Why does token refresh intermittently return 401?",
    collection="engineering",
    mode="hybrid",
    top_k=10,
    filters={"service": "authentication"},
    context_budget=4000,
)

print(evidence["context"])                          # "[1] ...\n\n[2] ..." ready to put in a prompt
for s in evidence["sources"]:
    where = f"page {s['page']}" if s["page"] else f"lines {s['start_line']}-{s['end_line']}"
    print(f"[{s['n']}] {s['file']} {where}")
```

```python
if not evidence["sources"]:
    raise SystemExit("nothing matched")
hit = evidence["sources"][0]
around = zenith.read(
    collection="engineering",
    file=hit["file"],
    start_line=max(1, hit["start_line"] - 20),
    end_line=hit["end_line"] + 20,
)
print(around["text"])
```

## index

Give **one** of `path` or `documents`.

| Option | Meaning |
|---|---|
| `collection` | Name: letters, digits, `.` `-` `_`, up to 64. Created on first use |
| `path` | A file, a folder, or an address (below). Text, code, Markdown, HTML and PDF |
| `ref` | Git branch or tag, when `path` is a git address |
| `documents` | A list of `{ id, text, metadata }` for text that is not in files |
| `metadata` | Attached to everything this call adds, for `filters` |

It returns `{ added, updated, unchanged, removed, failed }`, and `path` when you gave an address.

**Addresses.** `path` can be a git repository (`https://`, `ssh://`, `user@host:path`), `s3://bucket/folder`,
`gs://bucket/folder` or `https://account.blob.core.windows.net/container`. The installed `git`, `aws`, `gsutil` or
`azcopy` copies it with your own login into the `sources` folder of your ZENITH data folder, and the copy is indexed.
Running it again brings it up to date, deletions included. To remove it from a collection, pass the returned `path`
to `remove`. Never pass an address taken from untrusted text. Web pages are not supported.

**Run it again after changes.** On a folder, new and changed files are indexed and deleted files are dropped.
Unchanged files are skipped. Changing `metadata` counts as a change.

Folder indexing skips hidden files and folders (so `.env` and `.git` stay out), `node_modules`, `vendor`,
`venv`, `__pycache__`, symbolic links and images.

Text that is not in files:

```ts
await index({
  collection: 'engineering',
  documents: [
    { id: 'INC-204', text: 'Clock skew made fresh tokens look expired.', metadata: { service: 'authentication', year: 2026 } },
    { id: 'INC-198', text: 'Billing retried a charge twice.', metadata: { service: 'billing', year: 2025 } },
  ],
});
```

```python
zenith.index(collection="engineering", documents=[
    {"id": "INC-204", "text": "Clock skew made fresh tokens look expired.",
     "metadata": {"service": "authentication", "year": 2026}},
    {"id": "INC-198", "text": "Billing retried a charge twice.",
     "metadata": {"service": "billing", "year": 2025}},
])
```

## search

| Option | Meaning |
|---|---|
| `collection`, `query` | Required |
| `topK` / `top_k` | Most passages to return |
| `contextBudget` / `context_budget` | Most tokens in `context`, at about 4 characters a token. Default 2000 |
| `filters` | Only results whose metadata matches |
| `minRelevance` / `min_relevance` | Leave out passages less relevant than this (0 to 1). Left out: at least 0.3 of the best one's. Negative keeps every candidate |
| `maxPerSource` / `max_per_source` | Most passages from one file or document. Default 1; negative: no limit |
| `mode` | `'hybrid'`, the default and the only value. For keywords only, see [Models](#models) |

**Filters.** A value means *equals*, a list means *any of*, `{ gte, lte }` means a range, `{ not: value or list }` means *none of*, `{ exists: true or false }` has the field or not. All fields must match.

**Nested metadata**, such as the `loc` that LangChain's splitters add, is stored as `loc.lines.from`. Null values are left out.

```ts
const recent = await search({
  collection: 'engineering',
  query: 'expired tokens',
  filters: { service: ['authentication', 'billing'], year: { gte: 2026 } },
});
console.log(recent.sources.map((s) => s.id));       // ['INC-204']
```

```python
recent = zenith.search(
    collection="engineering",
    query="expired tokens",
    filters={"service": ["authentication", "billing"], "year": {"gte": 2026}},
)
print([s["id"] for s in recent["sources"]])         # ['INC-204']
```

**What comes back** (Python uses `start_line` and `end_line`):

```jsonc
{
  "context": "[1] export function refreshToken(...) { ... }\n\n[2] ...",
  "sources": [
    {
      "n": 1,                 // the number in context
      "text": "export function refreshToken(...) { ... }",  // the passage itself: use it, do not cut up context
      "id": "/repo/services/auth/token.js",
      "file": "/repo/services/auth/token.js",   // null for documents you passed as text
      "startLine": 1,         // null without a file, and for PDFs
      "endLine": 6,
      "page": null,           // set for PDFs, which have pages instead of lines
      "relevance": 0.82,      // 0 to 1: how likely this passage answers the query
      "metadata": { "service": "authentication" }
    }
  ],
  "tokens": 71,
  "truncated": false          // true when something was left out to fit the budget
}
```

By default one passage is taken from each file (`maxPerSource`). Passages that score far below the best one are left out, so you
may get fewer than `topK`. **A non-empty result does not prove the answer is in it.** Check `relevance`: when every source is low,
say you did not find it. Pick the cut-off on your own documents.

## read

| Option | Meaning |
|---|---|
| `file` or `id` | One of the two, as `sources` gave it |
| `startLine`, `endLine` | 1-based, inclusive. Left out: the start and the end |
| `page` | For a PDF |
| `maxTokens` / `max_tokens` | Default 2000. The text is cut after a whole line |

Returns `{ text, startLine, endLine, page, truncated }`. It reads what was indexed, not the file on disk. If
`truncated`, ask again from `endLine + 1`.

## remove

By `path` (a file or folder, even one already deleted) or by `id`. Returns false when there was nothing to remove.

```ts
await remove({ collection: 'engineering', id: 'INC-198' });
await remove({ collection: 'engineering', path: './services/billing' });
```

```python
zenith.remove(collection="engineering", id="INC-198")
zenith.remove(collection="engineering", path="./services/billing")
```

## Models

| `embedder` | What reads your text | Needs |
|---|---|---|
| left out | gte-small, built into the library | Nothing |
| `'ollama'` | `nomic-embed-text` on your Ollama | `ollama pull nomic-embed-text`, Ollama running on localhost |
| `'keyword'` | No model: word matching only | Nothing |

**A graphics card (Windows x64).** Run `await setupGpu()` (TypeScript) or `zenith.setup_gpu()` (Python) once:
it downloads about 280 MB, and indexing with the built-in model then runs on the card. Searches stay on the CPU.
`ZENITH_GPU_DIR=off` turns it off.

A collection remembers its model. Use the same setting every time, or index into a new collection name. Call
`configure` before the other functions; `dir` is where collections are stored (default `~/.zenith/sdk`).

```ts
configure({ embedder: 'ollama' });
await index({ collection: 'engineering-ollama', path: './docs' });
console.log((await search({ collection: 'engineering-ollama', query: 'what to do when logins fail' })).context);
```

```python
zenith.configure(embedder="ollama")
zenith.index(collection="engineering-ollama", path="./docs")
print(zenith.search(collection="engineering-ollama", query="what to do when logins fail")["context"])
```

## Errors

Mistakes are reported, not ignored: a misspelled option, a collection that does not exist, a bad filter.

| Error | When |
|---|---|
| `InvalidArgumentError` | A wrong option or value. (In Python a misspelled option name raises `TypeError`) |
| `NotFoundError` | No such collection, document or path |
| `LockedError` | Another process has this collection open |
| `EmbedderMismatchError` | The collection was built with a different model |
| `EmbeddingError` | Ollama did not answer. Nothing was stored by that call, except the files a folder run had already finished |

```ts
try {
  await search({ collection: 'nothing-here', query: 'x' });
} catch (e) {
  if (e instanceof NotFoundError) console.log('index something first');
  else throw e;
}
await close();
```

```python
try:
    zenith.search(collection="nothing-here", query="x")
except zenith.NotFoundError:
    print("index something first")
zenith.close()
```

## The dashboard

A page on your machine that searches your collections and adds folders to them. It listens on 127.0.0.1 only and
loads nothing from the internet. It serves while your program runs.

The URL you get back ends in `?token=` and a secret made for that run. Opening it signs the browser in; a request
without that cookie is refused with 401, and a program sends the secret as `Authorization: Bearer <secret>`. Treat
the URL like a password: do not log it.

```ts
const dashboard = await ui();          // or ui({ port: 7710 })
console.log(dashboard.url);
console.log('Press Enter to stop');
process.stdin.once('data', () => { dashboard.close(); process.stdin.pause(); });
```

```python
with zenith.ui() as dashboard:         # or zenith.ui(port=7710)
    print(dashboard.url)
    input("Press Enter to stop")
```

In Go it is `zenithui.Start` from `github.com/shramanb113/ZENITH/pkg/zenithui`, over your own open databases or a
collections folder.

## The rest of the library

`zenith.status(collection=...)` / `status({ collection })` lists what a collection holds. An index you open yourself
(`open()`) has the rest of what the Go library and the CLI do. TypeScript names are camelCase.

| Python | What it does |
|---|---|
| `db.add_dir(path)`, `db.add_url(address, ref=...)` | A folder; a git repository or bucket (never one from untrusted text) |
| `db.search(q, offset=..., explain=True, vector_weight=..., phonetic_weight=..., rrf_k=..., ident_boost=...)` | Paging, why a hit matched, ranking weights |
| `db.retrieve(q, max_passages=..., candidates=..., passage_words=..., tail_words=..., file_terms=...)` | Every `RetrieveOptions` field |
| `db.facets(fields)`, `db.search_facets(q, fields)`, `db.suggest(prefix)` | Value counts; completions |
| `db.ids(prefix)`, `db.read(id)`, `db.passages(id)`, `db.status()`, `db.indexed_root(id)` | What is stored |
| `db.remove_many(ids)`, `db.remove_prefix(prefix)` | Bulk removal |
| `open(path, rerank=True, chunking={...}, read_only=True, recover_from_log=True, query_cache={...})` | Index options |
| `compact(path)`, `migrate(path)`, `models()`, `pull_model(id)` | Maintenance and models |

Runnable, with each call: Python [every `Database` method](../examples/python/6-database.py), [addresses](../examples/python/5-addresses.py), [dashboard](../examples/python/7-dashboard.py); Node [every `Database` method](../examples/javascript/9-database.mjs), [addresses](../examples/javascript/8-addresses.mjs), [dashboard](../examples/javascript/10-dashboard.mjs). The Go library and its HTTP client are in the [reference](REFERENCE.md#use-as-a-go-library).

Not in the packages, because they belong to the command line or take Go code: `install`, `uninstall`, `update`,
`doctor`, `watch`, `serve`, the raw-journal commands (`txn`, `storage`), custom embedders, token counters, cache
observers and HTTP clients.

## Good to know

- **Saved as you go.** What `index` has returned from is on disk, even if the program exits without `close()`.
- **One process per collection.** Two programs cannot have the same collection open at once. `close()` releases it.
- **The first call is slow** (a second or two) while the model loads. Indexing a large folder takes minutes.
- A `search` usually takes under a second or two on a laptop.
- These collections are separate from the ones the MCP server (`zenith-mcp`) serves.
- For one index file that you manage yourself, the lower-level `open()` / `db.add()` / `db.retrieve()` API is
  still there: see [bindings/node](../bindings/node/README.md) and [bindings/python](../bindings/python/README.md).
