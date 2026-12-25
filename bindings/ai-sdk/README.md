# @zenith-search/ai-sdk

A search tool for [Vercel AI SDK](https://ai-sdk.dev) agents, backed by [ZENITH](https://github.com/shramanb113/ZENITH): keyword,
typo-tolerant, phonetic and meaning-based search that runs inside your Node process. No search server,
no vector database, no embedding API key.

## Install

```bash
npm install @zenith-search/ai-sdk zenith-search ai @ai-sdk/openai
```

## Use

```js
import { openai } from '@ai-sdk/openai'; // reads OPENAI_API_KEY; any AI SDK provider works
import { generateText, stepCountIs } from 'ai';
import zenith from 'zenith-search';
import { zenithSearchTool } from '@zenith-search/ai-sdk';

await zenith.index({
  collection: 'docs',
  documents: [ // or path: './handbook', a folder or a file
    { id: 'refunds', text: 'Refunds are accepted for thirty days.' },
    { id: 'shipping', text: 'Orders ship within two working days.' },
  ],
});

const { text } = await generateText({
  model: openai('gpt-4o-mini'),
  tools: { search_documents: zenithSearchTool({ collection: 'docs' }) },
  stopWhen: stepCountIs(5),
  prompt: 'How long do customers have to ask for a refund?',
});
console.log(text);
await zenith.close();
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

An option the tool does not have, or a `k` below 1, throws when the tool is made. A collection with nothing
indexed yet gives no passages. Needs Node 22 or newer.
