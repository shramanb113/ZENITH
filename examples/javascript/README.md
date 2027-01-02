# JavaScript examples

```bash
npm install zenith-search
node 1-quickstart.mjs
```

| File | Shows | Also needs |
|---|---|---|
| [1-quickstart.mjs](1-quickstart.mjs) | index documents, ask a question | |
| [2-folder.mjs](2-folder.mjs) | index a folder, cite file and lines, read around a hit | |
| [3-filters.mjs](3-filters.mjs) | metadata filters and removing | |
| [4-say-no.mjs](4-say-no.mjs) | answering "not found" with `relevance` | |
| [5-http-server.mjs](5-http-server.mjs) | a search endpoint in plain Node | |
| [6-vercel-ai-sdk.mjs](6-vercel-ai-sdk.mjs) | an agent with the Vercel AI SDK | `@zenith-search/ai-sdk ai @ai-sdk/openai`, an API key |
| [7-mastra.mjs](7-mastra.mjs) | a Mastra agent | `@zenith-search/mastra @mastra/core zod`, an API key |
| [8-addresses.mjs](8-addresses.mjs) | index a git repository or a bucket by address (offline by default) | `git` |
| [9-database.mjs](9-database.mjs) | one index file you manage: every `Database` method | |
| [10-dashboard.mjs](10-dashboard.mjs) | open the dashboard over your collections | |
| [An agent over a folder](../agent) | search and read tools, citations | a chat model in Ollama, optional |
| [LangChain and LangGraph](../../bindings/langchain/examples/agent.mjs) | retriever and agent tool | `@zenith-search/langchain`, see the file |

The `@zenith-search/*` adapters are on npm: `npm install` the ones an example names, together with `zenith-search`.
