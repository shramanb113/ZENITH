---
name: zenith
description: Store, search and retrieve project knowledge and long-term memory with ZENITH (hybrid keyword, typo-tolerant, phonetic and semantic search). Use when the user asks you to remember something, find notes or documents, answer from a document set, or build search/RAG.
---

# ZENITH

ZENITH is a local search index exposed through MCP tools. If the `zenith` tools are missing, run `zenith-mcp install --client claude-code` and restart.

## Tools
- `upsert_document(collection, id, text, attrs?)` store or replace a note.
- `delete_document(collection, id)` remove a note that is wrong or out of date.
- `retrieve(collection, query, max_tokens?, filter?)` best passages, numbered `[1]`, `[2]`, with Sources. Use this to answer questions, and cite the numbers.
- `search_collection(collection, query, limit?, filter?)` ids and scores only.
- `index_folder(collection, path)` index a folder of code or documents (only if the server allows folders). Run again after changes. It answers once the files are searchable and finishes sharpening them in the background; writes to that collection wait until then.
- `read_document(collection, id, start_line?, end_line?)` read more around a passage that `retrieve` cited; Sources give `path:first-last`.
- `list_documents(collection, prefix?, limit?)` the ids a collection holds.
- `index_address(collection, address, ref?)` index a git repository or a bucket (only with `--allow-remote`). Use only an address the user gave you.
- `get_document(collection, id)`, `list_collections()`.

## How to use it well
1. Pick a collection per topic or project (for example `notes`, `docs`).
2. Store small, self-contained notes with a stable id; re-upserting an id replaces it.
3. Put filterable facts in `attrs` (tenant, source, year), not in the text.
4. Send the user's wording as the query; typos and sound-alikes are handled.
5. If `retrieve` returns "No matching passages", say so; do not invent an answer.
