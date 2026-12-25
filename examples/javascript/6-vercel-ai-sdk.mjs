// A Vercel AI SDK agent that answers from your documents.
//   OPENAI_API_KEY=... node 6-vercel-ai-sdk.mjs "What is the refund window?"
import { openai } from '@ai-sdk/openai';
import { generateText, stepCountIs } from 'ai';
import { zenithSearchTool } from '@zenith-search/ai-sdk';
import { index, close } from 'zenith-search';

await index({ collection: 'docs', documents: [{ id: 'refunds', text: 'Refunds are accepted within 30 days of delivery.' }] });

const { text } = await generateText({
  model: openai(process.env.MODEL ?? 'gpt-4o-mini'),
  tools: { search_documents: zenithSearchTool({ collection: 'docs' }) },
  stopWhen: stepCountIs(5),
  system: 'Answer from the documents and name the source. If they do not say, say so.',
  prompt: process.argv[2] ?? 'What is the refund window?',
});
console.log(text);
await close();
