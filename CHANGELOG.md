# Changelog

Every release is also on the [releases page](https://github.com/shramanb113/ZENITH/releases), with downloads.

## Unreleased

- New: `@zenith-search/ai-sdk` and `@zenith-search/mastra`, search tools for Vercel AI SDK and Mastra agents.
- Docs: a guide to using Ollama or your own API key (`reference/EMBEDDERS.md`) and a `.env.example`.
- Fix (`@zenith-search/langchain` 0.2.3): `zenithTool()` now type-checks when passed to `ToolNode`,
  `createReactAgent` or `createAgent`; a retriever without a collection is refused when it is made.

## 0.2.2

- Chroma: the Python client now connects (it did not in 0.2.1), and `update` works.
- Chroma: vector queries are answered from the embeddings sent with documents, so your own embedding
  function works.
- Relevance: naming the product in a question no longer lifts unrelated passages in larger collections.
- MCP: the tool descriptions name every filter operator.

## 0.2.1

- `go install` works, with `zenith-assets` to fetch the model.
- Indexing: copies of a file stored under another spelling of its path are removed; `.gitignore` handling fixed.
- Durability: an index whose manifest is missing is reported as damaged instead of opening empty; a damaged
  log record no longer hides the ones after it; indexes are locked by the operating system.
- Security: a server without a key answers no web page; downloaded models are checked against a SHA-256.
- Index rebuilds no longer block searches.
- Node and Python: indexing progress and cancel.
- New: `@zenith-search/langchain`, a LangChain.js retriever and LangGraph tool.

**Upgrading:** read the notes on the
[0.2.1 release](https://github.com/shramanb113/ZENITH/releases/tag/v0.2.1) first.

## 0.2.0 and 0.1.0

See the [releases page](https://github.com/shramanb113/ZENITH/releases).
