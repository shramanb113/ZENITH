# @zenith-search/mcp

The ZENITH MCP server, ready to run: no Go or C compiler needed. It gives a
coding agent (Claude Code, Cursor, Codex) search over your code and documents,
on your own machine.

```bash
npm install -g @zenith-search/mcp
zenith-mcp install
```

To let the agent index a folder:

```bash
zenith-mcp install --allow-dir /path/to/project
```

To read documents with an OpenAI-compatible embeddings API instead of the bundled model:

```bash
zenith-mcp install --embedder api --embed-model text-embedding-3-small
```

Set `ZENITH_EMBED_API_KEY` in the environment your agent starts from; `install` never writes it to a file.
The text of every document and query is sent to the provider. `--embed-url` picks another provider.

Install it globally: `install` writes the program's location into your agent's
settings, so it must stay put.

Builds: Linux x64 (glibc), Windows x64, macOS arm64 and x64.
