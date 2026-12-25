import test, { after } from 'node:test';
import assert from 'node:assert';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import zenith from 'zenith-search';
import { generateText, stepCountIs } from 'ai';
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

test('an agent loop calls the tool and gets the passage', async () => {
  const search_documents = zenithSearchTool({ collection: 'docs' });
  assert.deepStrictEqual(await search_documents.execute({ query: 'refunds' }, {}), []);
  await seed();
  const out = await generateText({ model: scripted(), tools: { search_documents }, stopWhen: stepCountIs(3), prompt: 'refund window?' });
  const [result] = out.steps[0].toolResults;
  assert.strictEqual(result.output[0].source, 'policy');
  assert.strictEqual(result.output[0].text, 'Refunds are accepted for thirty days.');
  assert.strictEqual(out.text, 'thirty days');
});

test('a misspelt option or a bad k is refused when the tool is made', () => {
  assert.throws(() => zenithSearchTool({ collection: 'docs', topK: 1 }), /unknown option "topK"/);
  assert.throws(() => zenithSearchTool({ collection: 'docs', k: 0 }), /k must be a positive integer/);
});

test('a collection is required', () => {
  assert.throws(() => zenithSearchTool({}), /collection is required/);
});
