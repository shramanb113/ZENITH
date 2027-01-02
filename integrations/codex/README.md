# ZENITH for Codex

Run `zenith-mcp install --client codex`. This appends to `~/.codex/config.toml`:

```toml
[mcp_servers.zenith]
command = '/path/to/zenith-mcp'
args = []
```

Restart Codex. The tools are `upsert_document`, `delete_document`, `search_collection`, `retrieve`, `read_document`, `get_document`, `list_documents`, `list_collections`, with `zenith-mcp install --allow-dir <folder>` also `index_folder`, and with `--allow-remote` also `index_address`. `AGENTS.md` in this repository tells Codex how to use them.
