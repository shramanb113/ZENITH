# @zenith-search/mcp

ZENITH is embedded search for agents: one install, runs on your machine, returns cited passages.

This is its MCP server, ready to run: no Go or C compiler needed. It gives a coding agent (Claude Code, Cursor,
Codex) search over your code and documents.

```bash
npm install -g @zenith-search/mcp
```

Then, inside the project you want your agent to search:

```bash
zenith-mcp install --allow-dir .
```

Restart your agent and ask it:

> Use the zenith tools to index this folder, then find where request authentication happens. Cite the file and lines.

`install` writes a project config for Claude Code (`.mcp.json`) and Cursor (`.cursor/mcp.json`), and the user config
for Codex. Use `--global` for every project, or `--client claude-code|cursor|codex` for one agent.
Install the package globally: `install` writes the program's location into those files, so it must stay put.

## Tools

| Tool | What it does |
|---|---|
| `index_folder` | Indexes a folder you allowed with `--allow-dir` (without it the tool is not offered) |
| `retrieve` | Passages with their file and lines, trimmed to a token budget |
| `read_document` | Reads more around a passage |
| `search_collection` | Ranked search |
| `upsert_document`, `get_document`, `delete_document`, `list_collections` | Store and manage notes of its own |

## Your text and your model

By default a small model built into the program reads your text, and nothing leaves your machine.
`--embedder ollama` uses [Ollama](https://ollama.com) instead. For an OpenAI-compatible embeddings API:

```bash
zenith-mcp install --embedder api --embed-model text-embedding-3-small
```

Set `ZENITH_EMBED_API_KEY` in the environment your agent starts from; `install` never writes it to a file.
**The text of every document and query is sent to the provider.** `--embed-url` picks another provider.

Builds: Linux x64 (glibc), Windows x64, macOS arm64 and x64.

[Source and full guide](https://github.com/shramanb113/ZENITH) · MIT licence.
