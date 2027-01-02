// An agent that answers questions about a folder and cites the file and lines.
//
//   node agent.mjs ../sample-docs "can I get my money back?"
//
// With no model it prints the evidence it found. To have a model write the answer,
// name a tool-calling model you have in Ollama:
//
//   ZENITH_CHAT_MODEL=llama3.2 node agent.mjs ../sample-docs "can I get my money back?"
import { createHash } from 'node:crypto';
import { resolve } from 'node:path';
import { index, search, read, close } from 'zenith-search';

const [folder, question] = process.argv.slice(2);
if (!folder || !question) {
  console.error('usage: node agent.mjs <folder> "<question>"');
  process.exit(1);
}
const model = process.env.ZENITH_CHAT_MODEL;
const ollama = process.env.OLLAMA_URL ?? 'http://localhost:11434';
// One collection per folder, so an answer never comes from a folder you asked about earlier.
const collection = `agent-${createHash('sha256').update(resolve(folder)).digest('hex').slice(0, 12)}`;
const notFound = 'I could not find that in these files.';
// The passages behind the answer, numbered across every search so [1] always means one place.
const cited = [];

// A PDF passage has a page, a text passage has lines.
function place(s) {
  if (s.page != null) return `${s.file} (page ${s.page})`;
  return s.startLine != null ? `${s.file}:${s.startLine}-${s.endLine}` : s.file;
}

async function searchFiles(query) {
  const { sources } = await search({ collection, query, topK: 5, minRelevance: 0.5 });
  return sources.map((s) => {
    cited.push(`[${cited.length + 1}] ${place(s)}`);
    return `[${cited.length}] ${place(s)} (relevance ${s.relevance.toFixed(2)})\n${s.text}`;
  }).join('\n\n') || 'No passage is relevant.';
}

async function readMore({ file, startLine, endLine }) {
  return (await read({ collection, file, startLine: Number(startLine), endLine: Number(endLine) })).text;
}

const tool = (name, description, properties) => ({
  type: 'function',
  function: { name, description, parameters: { type: 'object', properties, required: Object.keys(properties) } },
});
const tools = [
  tool('search_files', 'Search the folder. Returns numbered passages with their file and lines or page.', { query: { type: 'string' } }),
  tool('read_more', 'Read lines of a file a search returned.', { file: { type: 'string' }, startLine: { type: 'integer' }, endLine: { type: 'integer' } }),
];

async function chat(messages) {
  const res = await fetch(`${ollama}/api/chat`, {
    method: 'POST',
    headers: { 'content-type': 'application/json' },
    body: JSON.stringify({ model, messages, tools, stream: false }),
  });
  if (!res.ok) throw new Error(`Ollama answered ${res.status}: ${await res.text()}`);
  return (await res.json()).message;
}

async function answer() {
  const messages = [
    { role: 'system', content: `Answer only from what search_files returns. Cite passages like [1]. If they do not answer the question, reply: ${notFound}` },
    { role: 'user', content: question },
  ];
  for (let step = 0; step < 6; step++) {
    const reply = await chat(messages);
    messages.push(reply);
    if (!reply.tool_calls?.length) return reply.content;
    for (const { function: call } of reply.tool_calls) {
      let result;
      try {
        if (call.name === 'search_files') result = await searchFiles(call.arguments.query);
        else if (call.name === 'read_more') result = await readMore(call.arguments);
        else result = `There is no tool named ${call.name}.`;
      } catch (error) {
        result = `Error: ${error.message}`;
      }
      messages.push({ role: 'tool', tool_name: call.name, content: result });
    }
  }
  return 'The model did not finish within 6 steps.';
}

try {
  const report = await index({ collection, path: folder });
  console.log(`indexed ${folder}: ${report.added} added, ${report.updated} updated, ${report.unchanged} unchanged`);
  if (model) {
    console.log(`\n${await answer()}`);
    if (cited.length) console.log(`\nPassages searched:\n${cited.join('\n')}`);
  } else {
    const found = await searchFiles(question);
    console.log(`\n${cited.length ? found : notFound}`);
  }
} finally {
  await close();
}
