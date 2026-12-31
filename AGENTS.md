# AGENTS.md

Guidance for AI coding agents (Codex, Cursor, Claude Code and others). It covers two things: using ZENITH as a tool, and working on this repository.

## Using ZENITH as your memory and search tool

Run `zenith-mcp install` once. It registers an MCP server named `zenith` with Claude Code, Cursor and Codex. Then:

- Index a folder of code or documents: `index_folder` (collection, path). Offered only when the server was installed with `--allow-dir`. It answers once the files are searchable; writes to that collection wait until the background pass ends. On Windows with a graphics card, `zenith-mcp gpu-setup` makes indexing faster.
- Read more around a cited passage: `read_document` (collection, id, start_line, end_line).
- Store a fact or note: `upsert_document` (collection, id, text, optional attrs). The collection is created on first use.
- Remove one that is wrong or out of date: `delete_document` (collection, id).
- Find something: `search_collection` returns ids and scores.
- Answer a question from stored text: `retrieve` returns numbered passages within a token budget, duplicates removed, with a Sources list naming file and lines. Cite the `[n]` numbers.
- Narrow by metadata with `filter`, e.g. `{"op":"eq","field":"tenant","value":"acme"}`.

Search tolerates typos and matches by sound, so do not "clean" a query before sending it.

Libraries: Go `pkg/zenith`, TypeScript and Python ([reference/SDK.md](reference/SDK.md), built from this repo), any language through `libzenith` (`cmd/libzenith`).

## Working on this repository

- Read `CLAUDE.md` (architecture, layout) and `GLOSSARY.md` (vocabulary) first.
- Build with CGo for semantic search (`CGO_ENABLED=1`, a C compiler). Without it the engine is keyword-only; `DB.Semantic()` reports which.
- Test: `go test ./...`. Tests are written at public seams (`pkg/zenith`, `internal/serve/server`, `internal/capi`), test first.
- Durability is the library's write-ahead log. Pebble is only the embedding cache for the servers.
- Chunk ids never contain `||` (reserved); use `internal/ingest/files`.
