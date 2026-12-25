// A Mastra agent that answers from your documents.
//   OPENAI_API_KEY=... node 7-mastra.mjs "What is the refund window?"
import { Agent } from '@mastra/core/agent';
import { zenithSearchTool } from '@zenith-search/mastra';
import { index, close } from 'zenith-search';

await index({ collection: 'docs', documents: [{ id: 'refunds', text: 'Refunds are accepted within 30 days of delivery.' }] });

const support = new Agent({
  id: 'support',
  name: 'support',
  instructions: 'Answer from the documents and name the source. If they do not say, say so.',
  model: `openai/${process.env.MODEL ?? 'gpt-4o-mini'}`,
  tools: { search_documents: zenithSearchTool({ collection: 'docs' }) },
});
const { text } = await support.generate(process.argv[2] ?? 'What is the refund window?');
console.log(text);
await close();
