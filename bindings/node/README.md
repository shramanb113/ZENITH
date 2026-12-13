# zenith-search (Node)

Embedded hybrid search: keyword, typo-tolerant, phonetic and semantic, with prompt-ready retrieval. No server to run.

```js
const zenith = require('zenith-search');

const db = zenith.open('notes.zdb');
db.add('a', 'Kubernetes operators guide', { lang: 'en' });
db.search('kubernetse');                              // typo-tolerant
const { context, citations } = db.retrieve('how do operators work?');
await db.searchAsync('operators');                    // off the event loop
db.close();
```

- Errors are typed (`NotFoundError`, `InvalidArgumentError`, `LockedError`, ...), each with a stable `.code`.
- `db.semantic` says whether meaning-based search is active; open with `{ requireSemantic: true }` to fail instead of silently falling back to keyword-only.
- One open handle per file; opening the same file twice throws `LockedError`.
- The native library ships inside the package (`prebuilds/<platform>-<arch>/`). `ZENITH_LIB` overrides the path.
- Native code is loaded with `koffi`, which ships prebuilt binaries, so installing needs no compiler. If your package manager blocks install scripts, that is fine: nothing in the install step is required at run time.
