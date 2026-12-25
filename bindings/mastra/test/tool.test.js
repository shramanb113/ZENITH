import test, { after } from 'node:test';
import assert from 'node:assert';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import zenith from 'zenith-search';
import { Agent } from '@mastra/core/agent';
import { MockLanguageModelV3 } from 'ai/test';
import { zenithSearchTool } from '../index.js';

const home = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-tool-'));
zenith.configure({ dir: home, embedder: 'keyword' });
after(async () => {
  await zenith.close();
  fs.rmSync(home, { recursive: true, force: true });
});

const usage = { inputTokens: { total: 1 }, outputTokens: { total: 1 } };
const turn = (content, finish) => ({ content, finishReason: { unified: finish, raw: finish }, usage, warnings: [] });
/** A model that calls the tool once, then answers: no network, no key. */
const scripted = () => new MockLanguageModelV3({
  doGenerate: [
    turn([{ type: 'tool-call', toolCallId: '1', toolName: 'search_documents', input: JSON.stringify({ query: 'how long are refunds accepted' }) }], 'tool-calls'),
    turn([{ type: 'text', text: 'thirty days' }], 'stop'),
  ],
});
const seed = () => zenith.index({ collection: 'docs', documents: [
  { id: 'policy', text: 'Refunds are accepted for thirty days.' },
  { id: 'ship', text: 'Shipping takes a week to arrive.' },
] });

test('a Mastra agent calls the tool and gets the passage', async () => {
  await seed();
  const agent = new Agent({ id: 'support', name: 'support', instructions: 'Answer from the documents.', model: scripted(), tools: { search_documents: zenithSearchTool({ collection: 'docs' }) } });
  const out = await agent.generate('refund window?', { maxSteps: 3 });
  const seen = JSON.stringify(out.toolResults ?? out.steps.flatMap((s) => s.toolResults));
  assert.match(seen, /Refunds are accepted for thirty days\./);
  assert.match(seen, /"source":"policy"/);
  assert.strictEqual(out.text, 'thirty days');
});

test('a misspelt option or a bad k is refused when the tool is made', () => {
  assert.throws(() => zenithSearchTool({ collection: 'docs', topK: 1 }), /unknown option "topK"/);
  assert.throws(() => zenithSearchTool({ collection: 'docs', k: 0 }), /k must be a positive integer/);
});

test('a collection is required', () => {
  assert.throws(() => zenithSearchTool({}), /collection is required/);
});
