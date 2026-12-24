'use strict';
const { test, after } = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zenith = require('..');

const home = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-home-'));
const src = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-src-'));
zenith.configure({ dir: home, embedder: 'keyword' });
after(async () => {
  await zenith.close();
  fs.rmSync(home, { recursive: true, force: true });
  fs.rmSync(src, { recursive: true, force: true });
});

test('index a folder, search it, read the cited lines, remove it', async () => {
  fs.writeFileSync(path.join(src, 'token.js'), '// nothing here\n'.repeat(100) + 'function refreshToken() { return 401; }\n');
  const collection = 'engineering';

  const report = await zenith.index({ collection, path: src, metadata: { service: 'authentication' } });
  assert.strictEqual(report.added, 1);
  await zenith.index({ collection, documents: [{ id: 'n1', text: 'billing refresh token notes', metadata: { service: 'billing' } }] });

  const evidence = await zenith.search({
    query: 'Why does token refresh intermittently return 401?',
    collection,
    mode: 'hybrid',
    topK: 10,
    filters: { service: 'authentication' },
    contextBudget: 4000,
  });
  assert.match(evidence.context, /refreshToken/);
  assert.strictEqual(evidence.sources.length, 1);
  const [hit] = evidence.sources;
  assert.strictEqual(path.basename(hit.file), 'token.js');
  assert.strictEqual(hit.endLine, 101);
  assert.deepStrictEqual(hit.metadata, { service: 'authentication' });

  const span = await zenith.read({ collection, file: hit.file, startLine: 101, endLine: 101 });
  assert.strictEqual(span.text, 'function refreshToken() { return 401; }');
  assert.strictEqual(span.startLine, 101);

  await zenith.remove({ collection, path: src });
  const rest = await zenith.search({ collection, query: 'refresh token' });
  assert.deepStrictEqual(rest.sources.map((s) => s.id), ['n1']);
});

test('mistakes are named, not ignored', async () => {
  await assert.rejects(zenith.search({ collection: 'engineering', query: 'x', topk: 3 }), /unknown option "topk".*topK/);
  await assert.rejects(zenith.search({ query: 'x' }), /collection/);
  await assert.rejects(zenith.search({ collection: 'never', query: 'x' }), zenith.NotFoundError);
  await assert.rejects(zenith.read({ collection: 'engineering' }), /file or id/);
  assert.throws(() => zenith.configure({ embeder: 'ollama' }), /unknown option/);
});

test('nested metadata, as LangChain splitters write it, is flattened', async () => {
  const collection = 'nested';
  await zenith.index({ collection, documents: [{ id: 'a', text: 'refunds take thirty days', metadata: { loc: { lines: { from: 1, to: 9 } }, page: null, x: undefined } }] });
  const r = await zenith.search({ collection, query: 'refunds', filters: { 'loc.lines.from': 1 } });
  assert.deepStrictEqual(r.sources[0].metadata, { 'loc.lines.from': 1, 'loc.lines.to': 9 });
});
