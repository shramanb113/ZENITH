// A LangGraph.js agent that answers from your own documents.
//
//   npm install @zenith-search/langchain zenith-search @langchain/core @langchain/langgraph @langchain/openai @langchain/textsplitters
//   OPENAI_API_KEY=... node agent.mjs "What is the refund window?"
//
// Any OpenAI-compatible endpoint works: set OPENAI_BASE_URL and MODEL.
import { Document } from '@langchain/core/documents';
import { createReactAgent } from '@langchain/langgraph/prebuilt';
import { ChatOpenAI } from '@langchain/openai';
import { RecursiveCharacterTextSplitter } from '@langchain/textsplitters';
import { ZenithRetriever, zenithTool } from '@zenith-search/langchain';
import { close } from 'zenith-search';

const retriever = new ZenithRetriever({ collection: 'example', k: 4 });
const splitter = new RecursiveCharacterTextSplitter({ chunkSize: 800, chunkOverlap: 80 });
await retriever.addDocuments(await splitter.splitDocuments([
  new Document({ pageContent: 'Refunds are accepted for 30 days for retail and 14 days for digital goods.', metadata: { source: 'refunds.md' } }),
  new Document({ pageContent: 'Orders ship within two working days.', metadata: { source: 'shipping.md' } }),
]));

const agent = createReactAgent({
  llm: new ChatOpenAI({ model: process.env.MODEL ?? 'gpt-4o-mini', configuration: { baseURL: process.env.OPENAI_BASE_URL } }),
  tools: [zenithTool(retriever)],
  prompt: 'Answer from the documents and name the source. If they do not say, say so.',
});
const question = process.argv[2] ?? 'What is the refund window?';
const out = await agent.invoke({ messages: [['user', question]] }, { recursionLimit: 8 });
console.log(out.messages.at(-1).content);
await close();
