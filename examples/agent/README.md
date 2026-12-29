# Ask a folder

A small agent in one file. It indexes a folder, searches it, and answers with the file and lines.

```bash
npm install zenith-search
node agent.mjs ../sample-docs "can I get my money back?"
```

```
indexed ../sample-docs: 3 added, 0 updated, 0 unchanged

[1] .../sample-docs/refunds.md:1-3 (relevance 0.8x)
# Refunds

Refunds are accepted within 30 days of delivery. ...
```

That needs no model and no key. For a written answer, run a model that can call tools in
[Ollama](https://ollama.com) and name it in `ZENITH_CHAT_MODEL`. The agent gets two tools,
`search_files` and `read_more`, and is told to say so when the files do not answer.
