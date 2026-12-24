# Phase 4: evidence for agents

Status: **approved by the maintainer, 2026-12-24** (all recommendations). Parent: [AGENT_RETRIEVAL.md](AGENT_RETRIEVAL.md).
Launch: 2027-01-02.

## Goal

An agent connected over MCP can point ZENITH at a folder, ask a question, cite the file and lines of the
answer, and read more around them.

## What exists today

Read from the code at `2aafa38`, not probed.

| Need | State |
|---|---|
| Search within a token budget | **Done.** `retrieve` takes `max_tokens` |
| File and line, or page, in results | **Stored, not shown.** Passages carry `_line`, `_line_end`, `_page`. HTTP `/retrieve` returns them; MCP `retrieve` prints only the source name |
| `search_collection` | Returns ids and scores only |
| Read a range | **Missing.** `get_document` returns a whole document. It looks up one stored id, so a file added as passages is probably not found by its path |
| Get files in through MCP | **Missing.** `upsert_document` takes text only. `zenith index` writes `zenith.db`, which `zenith-mcp` does not read |
| Ollama | `zenith-mcp install` writes no flags, so an installed server uses the bundled model |

## Approaches: how files get in

| | How | For | Against |
|---|---|---|---|
| **A** (recommended) | New MCP tool `index_folder`, limited to folders allowed at start (`--allow-dir`) | One process, no file locks, the agent can do it itself | The server reads disk, so the limit has to be tested well |
| B | `zenith index <dir> --collection <name>` in the CLI | The server never reads disk | The user runs a second command; two processes contend for the collection lock |
| C | `zenith-mcp` opens `zenith.db` read-only | Reuses the watcher | Two storage layouts in one server; the reader may not see new writes |

## Changes

1. **Locations in results.** `retrieve` lists sources as `internal/auth/token.go:40-62` or
   `manual.pdf, page 12`. `search_collection` adds the same location to each hit. Documents added as plain
   text keep their id.
2. **`read_document`** (new): `collection`, `id`, and `start_line`/`end_line` or `page`, with `max_tokens`.
   It reads from the index, not from disk, so it matches what was cited. `get_document` is unchanged.
3. **`index_folder`** (new): `collection`, `path`. Uses the existing `Manager.AddFile`. Running it again
   updates changed files and drops deleted ones. Refuses any path outside `--allow-dir`, including through
   links. With no `--allow-dir`, the tool is not offered.
4. **`zenith-mcp install --embedder ollama`**, and `--allow-dir`, written into the client's config.
5. **Offsets for non-UTF-8 files** (deferred from Phase 3): line ranges must point at the right text for
   invalid UTF-8 and Latin-1 input.

Existing tool names and arguments keep working.

## Node and Python (added by the maintainer, 2026-12-24)

One intuitive call each to index and to search, the same words in both languages (`topK` in Node is
`top_k` in Python).

```js
const zenith = require('zenith-search');

await zenith.index({ collection: 'engineering', path: './services', metadata: { service: 'authentication' } });

const evidence = await zenith.search({
  query: 'Why does token refresh intermittently return 401?',
  collection: 'engineering',
  mode: 'hybrid',
  topK: 10,                              // most passages
  filters: { service: 'authentication' },
  contextBudget: 4000,                   // most tokens
});

evidence.context;   // "[1] ... [2] ..." ready for a prompt
evidence.sources;   // [{ n, id, file, startLine, endLine, page, metadata }]

await zenith.read({ collection: 'engineering', file: evidence.sources[0].file, startLine: 30, endLine: 80 });
await zenith.remove({ collection: 'engineering', path: './services/old' });
```

- `index` takes a file, a folder, or `documents: [{ id, text, metadata }]`. Running it again on a folder
  updates changed files and drops deleted ones.
- `filters`: a plain value means equals, a list means any of, `{ gte, lte }` means a range. Several keys
  must all match.
- A collection is one index under `~/.zenith/sdk`. `zenith.configure({ dir, embedder })` changes where,
  and which model: `'ollama'`, `'keyword'`, or the bundled one. Keyword-only search is chosen this way, not
  by `mode`, so that a search never needs a second ranking path.
- The existing `open()` / `db.add()` API stays.
- The collections are not the ones `zenith-mcp` serves. Sharing them is after launch.

The folder indexing is written once, in Go, and used by these calls and by `index_folder`.

## Tasks

Each starts with a failing test.

1. Check that file passages can be rebuilt into the original by line. Probe `get_document` on a file.
2. Locations in `retrieve` and `search_collection`.
3. `read_document`, with the non-UTF-8 offset fix.
4. `index_folder` and `--allow-dir`, including escape attempts (`..`, links, other drives).
5. Install flags, README and REFERENCE.
6. End to end from a real MCP client: index a folder, ask, cite, read the range. Once with the bundled
   model, once with Ollama.

## Accept

- Task 6 passes on both models, and every cited range holds the quoted text.
- No path outside an allowed folder can be read through any tool.
- `go test ./...` passes on all CI platforms.

## Not before launch

`Expand`, merging adjacent passages, `ExcludeIDs`, a content-hash version field, structured (JSON) MCP
output, the coverage study across token budgets.

## Decisions for you

1. **How files get in.** Recommended: A.
2. **Embedder for MCP installs.** Recommended: keep the bundled model as the default and add
   `--embedder ollama`, with the docs showing Ollama first. Making Ollama the default would break installs
   on machines without it.
