# zenith-search

Search your own code and documents from Node, and get back cited text that is ready to put in a prompt.
Keyword, typo-tolerant, phonetic and meaning-based search in one call. It runs inside your process: no server,
no API key, and your text stays on your machine.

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

await index({
  collection: 'engineering',
  documents: [
    { id: 'INC-204', text: 'Clock skew made fresh tokens look expired.', metadata: { service: 'authentication', year: 2026 } },
    { id: 'INC-198', text: 'Billing retried a charge twice.', metadata: { service: 'billing', year: 2025 } },
  ],
});
```

| Option | Meaning |
|---|---|
| `collection` | Name: letters, digits, `.` `-` `_`, up to 64. Created on first use |
| `path` | A file or a folder. Text, code, Markdown, HTML and PDF |
| `documents` | A list of `{ id, text, metadata }`. Give `path` or `documents`, not both |
| `metadata` | Attached to everything this call adds, for `filters` |

It returns `{ added, updated, unchanged, removed, failed }`.

Run it again after changes: on a folder, new and changed files are indexed and deleted files are dropped. Hidden
files and folders (so `.env` and `.git`), `node_modules`, `vendor`, `venv`, symbolic links and images are skipped.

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
| `filters` | A value means *equals*, a list *any of*, `{ gte, lte }` a range. All fields must match |

```ts
const recent = await search({
  collection: 'engineering',
  query: 'expired tokens',
  filters: { service: ['authentication', 'billing'], year: { gte: 2026 } },
});
console.log(recent.sources.map((s) => s.id));       // ['INC-204']
```

It returns `{ context, sources, tokens, truncated }`. Each source has `n` (its number in `context`), `id`,
`file`, `startLine`, `endLine`, `page` (PDFs) and `metadata`. `file` and the line numbers are `null` for
documents you passed as text.

At most one passage is taken from each file, and weak matches are left out, so you may get fewer than `topK`.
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

Call `configure` before the other functions. A collection remembers its model, so use a new collection name
when you change it. `dir` changes where collections are saved.

```ts
configure({ embedder: 'ollama' });
await index({ collection: 'engineering-ollama', path: './docs' });
```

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
`EmbedderMismatchError` (built with a different model) and `EmbeddingError` (Ollama did not answer). Each has a
stable `.code`.

## Good to know

- One process per collection at a time. `close()` releases it.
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
db.close();
```

- Another model: `zenith.open(path, { ollama: { model: 'nomic-embed-text' } })`, or
  `{ apiEmbedder: { model: 'text-embedding-3-small' } }` for an OpenAI-compatible API (`url`, `queryPrefix`,
  `documentPrefix` too). With an API, **the text of every document and query is sent to the provider**. The key is
  read from `ZENITH_EMBED_API_KEY`, and only from there; it is not sent over plain `http://` to a host other than
  loopback unless `allowInsecureHttp: true`. Use `searchAsync` / `retrieveAsync` to search off the event loop.
- `db.semantic` says whether meaning-based search is active; `{ requireSemantic: true }` fails instead of
  silently falling back to keyword-only.
- One open handle per file; opening the same file twice throws `LockedError`.
- `ZENITH_LIB` points at a library you built yourself.

## Links

[Source and full guide](https://github.com/shramanb113/ZENITH) · MIT licence. Third-party licences are in each
platform package (`THIRD_PARTY_NOTICES.txt`).
