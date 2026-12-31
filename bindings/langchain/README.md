# @zenith-search/langchain

A [LangChain.js](https://docs.langchain.com/oss/javascript/langchain/overview) retriever
and tool over [ZENITH](https://github.com/shramanb113/ZENITH): keyword, typo-tolerant and
semantic search that runs inside your process. No server, no key.

```sh
npm install @zenith-search/langchain zenith-search @langchain/core
```

```js
import { ZenithRetriever, zenithTool } from '@zenith-search/langchain';

const retriever = new ZenithRetriever({ collection: 'handbook', k: 4 });
const ids = await retriever.addDocuments(chunks); // Document[], e.g. from a text splitter
const docs = await retriever.invoke('How long is the refund window?');
await retriever.delete({ ids });

const tools = [zenithTool(retriever)]; // for LangChain's createAgent, or LangGraph's ToolNode
```

Run it without a model or a key (save as `quickstart.mjs`):

```js
import { Document } from '@langchain/core/documents';
import { ZenithRetriever, zenithTool } from '@zenith-search/langchain';
import { close } from 'zenith-search';

const retriever = new ZenithRetriever({ collection: 'quickstart' });
await retriever.addDocuments([
  new Document({ pageContent: 'Refunds are accepted for thirty days.', metadata: { source: 'refunds.md' } }),
  new Document({ pageContent: 'Orders ship within two working days.', metadata: { source: 'shipping.md' } }),
]);
console.log(await zenithTool(retriever).invoke({ query: 'how long are refunds accepted' }));
await close();
```

[examples/agent.mjs](examples/agent.mjs) is a complete LangChain.js agent.

- **Options**: `collection`, `k`, `filters`, `minRelevance`, `maxPerSource`, `contextBudget`.
  `configure()` from `zenith-search` sets the folder and the embedding model.
- **Results**: `Document`s with your metadata plus `id` and `relevance` (0-1). Nested
  metadata is stored under dotted names (`loc.lines.from`), and what cannot be filtered
  on (dates, lists of objects) as JSON text.
- A search of a collection that nothing has been added to throws `NotFoundError` from
  `zenith-search`, so a misspelt collection name does not look like "no answer".
- A passage is at most about 150 words: for a longer chunk, the stretch that best
  matches the query.
- ZENITH embeds the text itself, so this is a retriever, not a `VectorStore`: it takes no
  LangChain `Embeddings` object.
