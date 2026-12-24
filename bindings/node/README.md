# zenith-search (Node)

Embedded hybrid search: keyword, typo-tolerant, phonetic and semantic, with prompt-ready retrieval. No server to run.

**Most people want `index` and `search`** on named collections: see the [TypeScript and Python guide](../../reference/SDK.md). What follows is the lower-level API for one index file you manage yourself.

```js
const zenith = require('zenith-search');

const db = zenith.open('notes.zdb');
db.add('a', 'Kubernetes operators guide', { lang: 'en' });
db.search('kubernetse');                              // typo-tolerant
const { context, citations } = db.retrieve('how do operators work?');
await db.searchAsync('operators');                    // off the event loop
db.close();
```

- Your own embedding model: `zenith.open(path, { ollama: { model: 'nomic-embed-text' } })`, or `{ apiEmbedder: { model: 'text-embedding-3-small' } }` for an OpenAI-compatible API (`url`, `queryPrefix`, `documentPrefix` too). With an API, **the text of every document and query is sent to the provider**. The key is read from `ZENITH_EMBED_API_KEY`, and only from there; it is not sent over plain `http://` to a host other than loopback unless `allowInsecureHttp: true`. A model that fails throws `EmbeddingError` and stores nothing. `add`, `addMany` and `search` wait for the server on the event loop; use `searchAsync` / `retrieveAsync` to search off it.
- Errors are typed (`NotFoundError`, `InvalidArgumentError`, `LockedError`, ...), each with a stable `.code`.
- `db.semantic` says whether meaning-based search is active; open with `{ requireSemantic: true }` to fail instead of silently falling back to keyword-only.
- One open handle per file; opening the same file twice throws `LockedError`.
- The native library comes in a per-platform package (`@zenith-search/<platform>-<arch>`) that npm installs with this one. `ZENITH_LIB` overrides the path.
- Native code is loaded with `koffi`, which ships prebuilt binaries, so installing needs no compiler. If your package manager blocks install scripts, that is fine: nothing in the install step is required at run time.
