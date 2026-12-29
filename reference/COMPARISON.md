# ZENITH and the alternatives

Read from each project's own README on 30 December 2026. These projects move fast: check theirs before you decide,
and [open an issue](https://github.com/shramanb113/ZENITH/issues) if something here is out of date.

ZENITH is local search for AI agents: a library (Go, Node, Python) and an MCP server over one index file, returning
passages with file, line and a relevance score.

| Tool | What it is | Pick it over ZENITH when |
|---|---|---|
| `grep` and file reading | exact text matching, already in every agent | you know the string or symbol you want |
| [Semble](https://github.com/MinishLab/semble) | code search for agents, CPU, no API key | you only search code and care most about speed |
| [codebase-memory-mcp](https://github.com/DeusData/codebase-memory-mcp) | a code graph with symbol, text and semantic search | you need callers, dependencies or impact of a change |
| [qmd](https://github.com/tobi/qmd) | local search over notes and docs: BM25, vectors and LLM re-ranking | you want a re-ranker and can run its local models |
| [Orama](https://github.com/oramasearch/orama) | full-text, vector and hybrid search in JavaScript, with typo tolerance | you search in the browser or at the edge |
| [sqlite-vec](https://github.com/asg017/sqlite-vec) | a vector search extension for SQLite | your data is already in SQLite |
| [Chroma](https://github.com/chroma-core/chroma) | a vector database, local, client-server or hosted | you want a hosted service or a shared server |

## What ZENITH puts together

- One index for code, Markdown, HTML, PDF and images, with file, line or page on every passage.
- Keyword, typo, sound-alike and meaning matching on every query.
- A `relevance` from 0 to 1 per passage, so an app can answer "not found". It is a guide, not a guarantee: no cut-off
  works for every corpus ([measured](../design/EVAL.md#questions-the-corpus-cannot-answer-merged-branch-ollama)).
- The same engine in Go, Node, Python and MCP, with a write-ahead log tested against power cuts.

## Where it is behind

- Indexing a large folder is slower than the fastest code-search tools.
- No symbol graph, call paths or definition-aware ranking.
- The built-in model is English.
- It is young: small community, and no hosted version.
