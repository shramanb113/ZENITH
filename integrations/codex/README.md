# ZENITH for Codex

Run `zenith-mcp install --client codex`. This appends to `~/.codex/config.toml`:

```toml
[mcp_servers.zenith]
command = '/path/to/zenith-mcp'
args = []
```

Restart Codex. The tools are `upsert_document`, `delete_document`, `search_collection`, `retrieve`, `read_document`, `get_document`, `list_collections` and, with `zenith-mcp install --allow-dir <folder>`, `index_folder`. `AGENTS.md` in this repository tells Codex how to use them.
