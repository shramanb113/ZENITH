# ZENITH over MCP

```bash
npm install -g @zenith-search/mcp
zenith-mcp install --allow-dir ./docs                       # Claude Code, Cursor and Codex
zenith-mcp install --client cursor --allow-dir ./docs       # one of them
```

Restart the agent and ask it to "use the zenith tools".

## What `install` writes

`.mcp.json` (Claude Code) and `.cursor/mcp.json` (Cursor), in the project:

```json
{
  "mcpServers": {
    "zenith": {
      "command": "/path/to/zenith-mcp",
      "args": ["--allow-dir", "/path/to/project/docs"]
    }
  }
}
```

Codex, in `~/.codex/config.toml`:

```toml
[mcp_servers.zenith]
command = '/path/to/zenith-mcp'
args = ['--allow-dir', '/path/to/project/docs']
```

| Argument | Effect |
|---|---|
| `--allow-dir <folder>` | a folder `index_folder` may read; repeat for more. Without one the tool is not offered |
| `--allow-remote` | offers `index_address`, which fetches git repositories and buckets with your own logins. Off by default: a model can be talked into fetching an address |
| `--embedder ollama\|api\|local\|bm25` | which model reads the text; `api` also needs `--embed-model`, and reads its key from `ZENITH_EMBED_API_KEY` |

## Tools

| Tool | Arguments (required in bold) |
|---|---|
| `list_collections` | |
| `index_folder` | **`collection`**, **`path`** |
| `index_address` | **`collection`**, **`address`**, `ref` |
| `upsert_document` | **`collection`**, **`id`**, **`text`**, `attrs` |
| `search_collection` | **`collection`**, **`query`**, `limit`, `offset`, `filter`, `sort`, `desc`, `facets`, `min_relevance` |
| `retrieve` | **`collection`**, **`query`**, `max_tokens`, `max_per_source`, `diversity`, `filter`, `min_relevance` |
| `read_document` | **`collection`**, **`id`**, `start_line`, `end_line`, `page`, `max_tokens` |
| `get_document` | **`collection`**, **`id`** |
| `list_documents` | **`collection`**, `prefix`, `limit` |
| `delete_document` | **`collection`**, **`id`** |

## See it work without an agent

[client.py](client.py) speaks MCP to the server over stdin and stdout, with the Python standard library only:

```bash
python client.py ../sample-docs
```
