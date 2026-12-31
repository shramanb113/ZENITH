'use strict';
const { test, after } = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zenith = require('zenith-search');
const { Document } = require('@langchain/core/documents');
const { AIMessage } = require('@langchain/core/messages');
const { RecursiveCharacterTextSplitter } = require('@langchain/textsplitters');
const { ToolNode } = require('@langchain/langgraph/prebuilt');
const { StateGraph, MessagesAnnotation, START, END } = require('@langchain/langgraph');
const { ZenithRetriever, zenithTool } = require('..');

const home = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-lc-'));
zenith.configure({ dir: home, embedder: 'keyword' });
after(async () => {
  await zenith.close();
  fs.rmSync(home, { recursive: true, force: true });
});

test('splitter output goes in and comes back as documents', async () => {
  const retriever = new ZenithRetriever({ collection: 'docs' });
  // Nothing added yet is an error, as in zenith-search and the Python retriever.
  await assert.rejects(retriever.invoke('refunds'), zenith.NotFoundError);

  const splitter = new RecursiveCharacterTextSplitter({ chunkSize: 60, chunkOverlap: 0 });
  const chunks = await splitter.splitDocuments([new Document({
    pageContent: 'Refunds are accepted for thirty days.\n\nShipping takes a week to arrive.',
    metadata: { source: 'policy.md', tags: [{ a: 1 }], when: new Date(0), gone: null },
  })]);
  assert.strictEqual(chunks.length, 2);
  const ids = await retriever.addDocuments(chunks);
  assert.deepStrictEqual(await retriever.addDocuments(chunks), ids);

  const [hit, ...rest] = await retriever.invoke('how long are refunds accepted');
  assert.strictEqual(rest.length, 0);
  assert.strictEqual(hit.pageContent, 'Refunds are accepted for thirty days.');
  assert.strictEqual(hit.id, ids[0]);
  assert.strictEqual(hit.metadata.source, 'policy.md');
  assert.strictEqual(hit.metadata['loc.lines.from'], 1);
  assert.strictEqual(typeof hit.metadata.relevance, 'number');

  // The tool, run by a LangGraph graph as an agent would.
  const app = new StateGraph(MessagesAnnotation)
    .addNode('tools', new ToolNode([zenithTool(retriever)]))
    .addEdge(START, 'tools').addEdge('tools', END).compile();
  const out = await app.invoke({ messages: [new AIMessage({ content: '', tool_calls: [{ name: 'search_documents', args: { query: 'shipping' }, id: '1' }] })] });
  const reply = out.messages.at(-1);
  assert.strictEqual(JSON.parse(reply.content)[0].text, 'Shipping takes a week to arrive.');
  assert.strictEqual(reply.artifact[0].id, ids[1]);

  await retriever.delete({ ids });
  assert.deepStrictEqual(await retriever.invoke('refunds'), []);
});

test('a retriever without a collection is refused when it is made', () => {
  assert.throws(() => new ZenithRetriever(), /collection is required/);
  assert.throws(() => new ZenithRetriever({ k: 2 }), /collection is required/);
});
