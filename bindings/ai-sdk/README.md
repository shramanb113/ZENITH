# @zenith-search/ai-sdk

A search tool for [Vercel AI SDK](https://ai-sdk.dev) agents, backed by [ZENITH](https://github.com/shramanb113/ZENITH): keyword,
typo-tolerant, phonetic and meaning-based search that runs inside your Node process. No search server,
no vector database, no embedding API key.

## Install

```bash
npm install @zenith-search/ai-sdk zenith-search ai
```

## Use

```js
import { generateText, stepCountIs } from 'ai';
import zenith from 'zenith-search';
import { zenithSearchTool } from '@zenith-search/ai-sdk';

await zenith.index({ collection: 'docs', path: './handbook' }); // a folder, a file, or { documents: [...] }

const { text } = await generateText({
  model, // any AI SDK model
  tools: { search_documents: zenithSearchTool({ collection: 'docs' }) },
  stopWhen: stepCountIs(5),
  prompt: 'How long do customers have to ask for a refund?',
});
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
