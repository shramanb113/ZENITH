# zenith-search

ZENITH is embedded search for agents: one install, runs on your machine, returns cited passages.

Search your own code and documents from Node, and get back cited text that is ready to put in a prompt.
Keyword, typo-tolerant, phonetic and meaning-based search in one call. It runs inside your process: no server.
With the built-in model there is no API key and your text stays on your machine; you can also
[use your own embeddings API](#use-an-embeddings-api).

```bash
npm install zenith-search
```

Node 18 or newer. The download is about 37 MB (the search library and its embedding model); no compiler is needed.

## Quick start

Two calls: `index` what you want to search, then `search` it.

```ts
import { index, search, read, remove, configure, close, NotFoundError } from 'zenith-search';

await index({ collection: 'engineering', path: './docs' });

const evidence = await search({ collection: 'engineering', query: 'what to do when logins fail' });

console.log(evidence.context);                      // "[1] ...\n\n[2] ..." ready to put in a prompt
for (const s of evidence.sources) {
  console.log(`[${s.n}] ${s.file}:${s.startLine}-${s.endLine}`);
}
await close();
```

With CommonJS: `const { index, search, close } = require('zenith-search');`. TypeScript types are included.

Collections are saved in `~/.zenith/sdk`, so you index once and search in later runs.

## index

Add a file, a folder, or text you already have.

```ts
await index({ collection: 'engineering', path: './services/auth', metadata: { service: 'authentication' } });
await index({ collection: 'engineering', path: './services/billing', metadata: { service: 'billing' } });
await index({ collection: 'engineering', path: 'https://github.com/owner/repo', ref: 'main' });
await index({ collection: 'engineering', path: 's3://your-bucket/docs' });

await index({
  collection: 'engineering',
  documents: [
    { id: 'INC-204', text: 'Clock skew made fresh tokens look expired.', metadata: { service: 'authentication', year: 2026 } },
    { id: 'INC-198', text: 'Billing retried a charge twice.', metadata: { service: 'billing', year: 2025 } },
  ],
});
```

`path` can also be an address. It is copied to your machine by a tool you already have, with your own login, and then indexed; running it again brings it up to date, deletions included.

| Address | Needs |
|---|---|
| `https://github.com/owner/repo`, `git@host:owner/repo` | `git` |
| `s3://bucket/folder` | AWS CLI (`aws`) |
| `gs://bucket/folder` | Google Cloud SDK (`gsutil`) |
| `https://account.blob.core.windows.net/container` | `azcopy` |

| Option | Meaning |
|---|---|
| `collection` | Name: letters, digits, `.` `-` `_`, up to 64. Created on first use |
| `path` | A file or a folder. Text, code, Markdown, HTML and PDF |
| `documents` | A list of `{ id, text, metadata }`. Give `path` or `documents`, not both |
| `metadata` | Attached to everything this call adds, for `filters` |

It returns `{ added, updated, unchanged, removed, failed }`.

Run it again after changes: on a folder, new and changed files are indexed and deleted files are dropped. Hidden
files and folders (so `.env` and `.git`), `node_modules`, `vendor`, `venv`, symbolic links and images are skipped.

A long run can be followed and stopped. `onProgress` counts the passages embedded of the
documents or the file at hand; aborting `signal` rejects with `CancelledError`. A batch of
documents is then not stored at all; files of a folder already finished stay.

```js
const stop = new AbortController();
await zenith.index({ collection: 'docs', path: './docs', signal: stop.signal,
  onProgress: ({ done, total }) => console.log(`${done}/${total}`) });
```

`addManyAsync` and `addFileAsync` take the same two options.

## search

```ts
const found = await search({
  collection: 'engineering',
  query: 'Why does token refresh intermittently return 401?',
  topK: 10,
  filters: { service: 'authentication' },
  contextBudget: 4000,
});
console.log(found.context);
```

| Option | Meaning |
|---|---|
| `collection`, `query` | Required |
| `topK` | Most passages to return |
| `contextBudget` | Most tokens in `context`, at about 4 characters a token. Default 2000 |
| `filters` | A value means *equals*, a list *any of*, `{ gte, lte }` a range, `{ not }` *none of*, `{ exists }` has the field. All fields must match |
| `minRelevance` | Leave out passages less relevant than this (0 to 1). Negative keeps every candidate |
| `maxPerSource` | Most passages from one file or document. Default 1; negative: no limit |

```ts
const recent = await search({
  collection: 'engineering',
  query: 'expired tokens',
  filters: { service: ['authentication', 'billing'], year: { gte: 2026 } },
});
console.log(recent.sources.map((s) => s.id));       // ['INC-204']
```

It returns `{ context, sources, tokens, truncated }`. Each source has `n` (its number in `context`), `text`, `id`,
`relevance`, `file`, `startLine`, `endLine`, `page` (PDFs) and `metadata`. `file` and the line numbers are `null` for
documents you passed as text.

By default one passage is taken from each file, and weak matches are left out, so you may get fewer than `topK`.
A non-empty result does not prove the answer is in it.

### Use it with a model

```ts
const question = 'Why do logins fail?';
const { context } = await search({ collection: 'engineering', query: question });
const prompt = `Answer from the sources below and cite their numbers.\n\n${context}\n\nQuestion: ${question}`;
// Send `prompt` to the model of your choice.
```

## read and remove

`read` returns more of a file or document around a result. It reads what was indexed, not the file on disk.

```ts
const hit = found.sources.find((s) => s.file)!;
const around = await read({
  collection: 'engineering',
  file: hit.file!,
  startLine: Math.max(1, hit.startLine! - 20),
  endLine: hit.endLine! + 20,
});
console.log(around.text);

await remove({ collection: 'engineering', id: 'INC-198' });
await remove({ collection: 'engineering', path: './services/billing' });
```

## Choosing the model

| `embedder` | What reads your text | Needs |
|---|---|---|
| left out | gte-small, built in | Nothing |
| `'ollama'` | `nomic-embed-text` on your Ollama | `ollama pull nomic-embed-text`, Ollama running locally |
| `'keyword'` | No model: word matching only | Nothing |

For an OpenAI-compatible API, give `apiEmbedder` in place of `embedder`: see the next section.

Call `configure` before the other functions. A collection remembers its model, so use a new collection name
when you change it. `dir` changes where collections are saved.

```ts
configure({ embedder: 'ollama' });
await index({ collection: 'engineering-ollama', path: './docs' });
```

## Use an embeddings API

ZENITH can embed with any API that has OpenAI's `/v1/embeddings` shape.

> **Your text leaves your machine.** The text of every document and every query is sent to the provider, and so
> are the file names, the last few folders of each file's path, and headings. Searching sends text too: sentences
> from the passages found are embedded to pick the lines to show. Your provider bills all of it.

Put the key in a file named `.env`, and add `.env` to your `.gitignore`:

```ini
ZENITH_EMBED_API_KEY=your-key
```

Then name the model. Save this as `search.mjs`:

```js
import { configure, index, search, close } from 'zenith-search';

configure({ apiEmbedder: { model: 'text-embedding-3-small' } });

await index({ collection: 'engineering-api', path: './docs' });
const { context } = await search({ collection: 'engineering-api', query: 'what to do when logins fail' });
console.log(context);
await close();
```

On Node 20.6 or newer, Node reads the file itself:

```bash
node --env-file=.env search.mjs
```

On Node 18, install [dotenv](https://www.npmjs.com/package/dotenv) (`npm install dotenv`), add this as the first
line of `search.mjs`, and run `node search.mjs`:

```js
import 'dotenv/config';
```

In CommonJS the line is `require('dotenv').config();`.

The key is read from the `ZENITH_EMBED_API_KEY` environment variable and nowhere else. It is not an option: passing
`apiKey` throws. ZENITH does not save it or log it. If your key is already in another variable, copy it before the
first call:

```js
process.env.ZENITH_EMBED_API_KEY = process.env.OPENAI_API_KEY;
```

### Another provider

Give its address as `url`: a base address, with or without `/v1`, or the full `.../embeddings` address.

```js
configure({ apiEmbedder: { url: 'https://api.example.com/v1', model: 'their-model-name' } });
```

| `apiEmbedder` | Meaning |
|---|---|
| `model` | Required. The name the provider gives the model |
| `url` | Default `https://api.openai.com` |
| `queryPrefix`, `documentPrefix` | Text put before each query or document, if the model asks for it. Known models (E5, `nomic-embed-text`, `mxbai-embed-large`) get theirs without it |
| `allowInsecureHttp` | The key is refused over plain `http://` to another machine unless this is `true` |

A server on your own machine that needs no key works over `http://localhost:...`; leave the variable unset.

### Changing the model

A collection remembers the provider's host, the model and the document prefix. Opening it with another one, or
with the built-in model, throws `EmbedderMismatchError`, because vectors from different models cannot be compared.
Use a new collection name and index again. Every program that reads the collection needs the same `configure` call
and the key.

A request the provider refuses (a wrong key, say) throws `EmbeddingError`. It is not replaced by another model.

## Faster indexing on a graphics card

Measured on one laptop (RTX 3050): indexing 902 files took 212 s on the card against 316 s on the CPU.

On Windows (x64) with a graphics card, indexing with the built-in model can
run on the card. Run this once; it downloads about 280 MB, checks each file
against a fixed checksum and puts them in `~/.zenith/gpu`:

```js
await require('zenith-search').setupGpu();
```

Searches stay on the CPU. Delete the folder, or set `ZENITH_GPU_DIR=off`, to
turn it off.

## Errors

A misspelled option, a missing collection or a bad filter throws; nothing is silently ignored.

```ts
try {
  await search({ collection: 'nothing-here', query: 'x' });
} catch (e) {
  if (e instanceof NotFoundError) console.log('index something first');
  else throw e;
}
await close();
```

`InvalidArgumentError`, `NotFoundError`, `LockedError` (another process has the collection open),
`EmbedderMismatchError` (built with a different model) and `EmbeddingError` (Ollama or the API did not answer).
Each has a stable `.code`.

## Good to know

- One process per collection at a time. `close()` releases it. What `index` has returned from is saved even without it.
- npm 11 may warn that the `koffi` install script was not approved. The package comes with its prebuilt binary; if loading it fails, run `npm approve-scripts koffi` and reinstall.
- The first call takes a second or two while the model loads. Indexing a large folder takes minutes.
- **Platforms:** Windows x64, macOS (Apple silicon 11+, Intel 10.15+), Linux x64 with glibc 2.35+ (Ubuntu 22.04+).
  Alpine and ARM Linux are not supported yet.
- **"Could not find libzenith":** your package manager skipped optional dependencies. Reinstall without
  `--omit=optional`.

## One index file, managed by you

`open` gives a lower-level API over a single file.

```js
const zenith = require('zenith-search');

const db = zenith.open('notes.zdb');
db.add('a', 'Kubernetes operators guide', { lang: 'en' });
db.search('kubernetse');                              // typo-tolerant
const { context, citations } = db.retrieve('how do operators work?');
await db.searchAsync('operators');                    // off the event loop
await db.addManyAsync([['b', 'Helm charts']]);        // so are writes, and addFileAsync
db.close();
```

- `db.addFile(path, { id })` cuts a file into passages, and `db.delete(id)` removes them all.
- In a passage's `attrs`, `_line` and `_line_end` are its lines, `page` its PDF page, and `source` the file's full
  path on this machine: take it out before sending results to a model or a browser.
- Another model: `zenith.open(path, { ollama: { model: 'nomic-embed-text' } })`, or
  `{ apiEmbedder: { model: 'text-embedding-3-small' } }` for an OpenAI-compatible API (`url`, `queryPrefix`,
  `documentPrefix` too). With an API, **the text of every document and query is sent to the provider**. The key is
  read from `ZENITH_EMBED_API_KEY`, and only from there; it is not sent over plain `http://` to a host other than
  loopback unless `allowInsecureHttp: true`. Use `searchAsync` / `retrieveAsync` to search off the event loop.
- `db.semantic` says whether meaning-based search is active; `{ requireSemantic: true }` fails instead of
  silently falling back to keyword-only.
- One open handle per file; opening the same file twice throws `LockedError`.
- `ZENITH_LIB` points at a library you built yourself.

## Every call

Collections (`~/.zenith/sdk` unless you `configure` another folder):

```js
import { configure, index, search, read, remove, status, ui, close } from 'zenith-search';

configure({ dir: './collections' });                      // optional, before the first call
await index({ collection: 'docs', path: './docs' });      // a file, a folder, an address, or documents: [...]
const found = await search({ collection: 'docs', query: 'can I get my money back?' });
const first = found.sources[0];                          // none when nothing matches
if (first) console.log((await read({ collection: 'docs', file: first.file, startLine: 1, endLine: 5 })).text);
console.log((await status({ collection: 'docs' })).count);
await remove({ collection: 'docs', path: './docs' });     // or id: '...'
const dashboard = await ui();                             // 127.0.0.1 only; the URL holds a per-run secret
console.log(dashboard.url);
dashboard.close();
await close();
```

A `Database` (`open(path)`, or `open()` for one in memory):

| To | Call |
|---|---|
| store | `add(id, text, attrs)`, `addMany(docs)`, `addFile(path, { id })`, `addDir(path)`, `addUrl(address, { ref })` |
| search | `search(query, { filter, sort, explain })`, `retrieve(query, { maxTokens })`, `searchFacets(query, fields)`, `facets(fields)`, `suggest(prefix)` |
| look | `ids()`, `size`, `get(id)`, `read(id, { startLine })`, `passages(id)`, `indexedRoot(id)`, `status()`, `semantic`, `closed` |
| remove | `delete(id)`, `removeMany(ids)`, `removePrefix(prefix)`, `close()` |

`addManyAsync`, `addFileAsync`, `addDirAsync`, `addUrl`, `searchAsync` and `retrieveAsync` run off the event loop.
Functions for files and models: `compact(path)`, `migrate(path)`, `models()`, `pullModel(id)`, `libraryInfo()`,
`setupGpu()`.

Runnable examples that use each of them: [a folder](https://github.com/shramanb113/ZENITH/blob/main/examples/javascript/2-folder.mjs),
[addresses](https://github.com/shramanb113/ZENITH/blob/main/examples/javascript/8-addresses.mjs), [every `Database` method](https://github.com/shramanb113/ZENITH/blob/main/examples/javascript/9-database.mjs),
[the dashboard](https://github.com/shramanb113/ZENITH/blob/main/examples/javascript/10-dashboard.mjs). All options are in the
[SDK reference](https://github.com/shramanb113/ZENITH/blob/main/reference/SDK.md#the-rest-of-the-library).

## Links

[Source and full guide](https://github.com/shramanb113/ZENITH) · MIT licence. Third-party licences are in each
platform package (`THIRD_PARTY_NOTICES.txt`).
