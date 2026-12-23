# ZENITH for Codex

Run `zenith-mcp install --client codex`. This appends to `~/.codex/config.toml`:

```toml
[mcp_servers.zenith]
command = '/path/to/zenith-mcp'
args = []
```

Restart Codex. The tools are `upsert_document`, `delete_document`, `search_collection`, `retrieve`, `get_document` and `list_collections`. `AGENTS.md` in this repository tells Codex how to use them.
