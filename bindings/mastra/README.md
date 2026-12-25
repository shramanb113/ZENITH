# @zenith-search/mastra

A search tool for [Mastra](https://mastra.ai) agents, backed by [ZENITH](https://github.com/shramanb113/ZENITH): keyword,
typo-tolerant, phonetic and meaning-based search that runs inside your Node process. No search server,
no vector database, no embedding API key.

## Install

```bash
npm install @zenith-search/mastra zenith-search @mastra/core zod
```

## Use

```js
import { Agent } from '@mastra/core/agent';
import zenith from 'zenith-search';
import { zenithSearchTool } from '@zenith-search/mastra';

await zenith.index({ collection: 'docs', path: './handbook' }); // a folder, a file, or { documents: [...] }

const support = new Agent({
  id: 'support',
  name: 'support',
  instructions: 'Answer from the documents and name your source.',
  model, // any model Mastra accepts
  tools: { search_documents: zenithSearchTool({ collection: 'docs' }) },
});

const { text } = await support.generate('How long do customers have to ask for a refund?');
```

The model gets up to `k` passages, each as `{ source, relevance, text }`. `relevance` (0 to 1) says how
likely the passage answers the query; when every result is low, the answer is probably not in your documents.

## Options

| Option | Meaning | Default |
|---|---|---|
| `collection` | the collection to search (required) | |
| `k` | most passages returned | 4 |
| `filters` | metadata filters, as in `zenith.search` | none |
| `minRelevance` | leave out passages less relevant than this | 0.3 of the best one's |
| `maxPerSource` | most passages from one document | 1 |
| `contextBudget` | most tokens over all passages | room for `k` |
| `description` | what the model is told the tool does | a general one |
| `id` | the tool id | `search_documents` |
