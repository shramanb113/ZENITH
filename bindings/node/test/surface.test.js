'use strict';
const { test } = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zenith = require('..');

const tmp = () => fs.mkdtempSync(path.join(os.tmpdir(), 'zenith-surface-'));

test('the rest of the database surface', async () => {
  const db = new zenith.Database(':memory:', { bm25Only: true, fuzzyDistance: 1, chunking: { maxTokens: 100 }, queryCache: { size: 4, ttl: 60 } });
  db.add('a', 'raft elects a leader', { team: 'x' });
  db.add('b', 'raft keeps a leader log', { team: 'y' });
  assert.deepStrictEqual(db.ids(), ['a', 'b']);
  assert.deepStrictEqual(db.facets(['team']).team.map((c) => c.value), ['x', 'y']);
  assert.strictEqual(db.searchFacets('leader', ['team'], { limit: 1 }).facets.team.length, 2);
  assert.ok(db.suggest('lea').includes('leader'));
  const all = db.search('leader', { explain: true, vectorWeight: 2, groupFiles: true });
  assert.ok(all[0].signals.queryTerms.length > 0);
  assert.strictEqual(db.search('leader', { offset: 1, limit: 1 })[0].id, db.search('leader')[1].id);
  assert.strictEqual(db.retrieve('leader', { maxPassages: 1, tailWords: -1, fileTerms: 0.5 }).citations.length, 1);
  assert.strictEqual(db.read('a').startLine, 1);
  assert.strictEqual(db.status().count, 2);
  assert.strictEqual(db.passages('a'), 1);
  db.removeMany(['a']);
  assert.strictEqual(db.removePrefix('b'), 1);
  assert.strictEqual(db.size, 0);
  db.close();
});

test('folders, maintenance and models', async () => {
  const dir = tmp();
  fs.writeFileSync(path.join(dir, 'a.md'), 'zebra crossing');
  const file = path.join(tmp(), 'i.db');
  const db = new zenith.Database(file, { bm25Only: true });
  assert.strictEqual(db.addDir(dir).added, 1);
  assert.strictEqual((await db.addDirAsync(dir)).unchanged, 1);
  await assert.rejects(db.addUrl('not-an-address'), zenith.InvalidArgumentError);
  db.close();
  assert.ok(zenith.compact(file).after >= 1);
  assert.ok(zenith.models(tmp()).some((m) => m.id === 'gte-small'));
  await assert.rejects(zenith.pullModel('no-such-model', tmp()));
});

test('status and the dashboard of the collections', async () => {
  zenith.configure({ dir: tmp(), embedder: 'keyword' });
  await zenith.index({ collection: 'notes', documents: [{ id: 'a', text: 'raft elects a leader' }] });
  assert.deepStrictEqual((await zenith.status({ collection: 'notes' })).ids, ['a']);
  const ui = await zenith.ui();
  assert.match(ui.url, /^http:\/\/127\.0\.0\.1:\d+\/\?token=[A-Z2-7]{26,}$/);
  const { origin, searchParams } = new URL(ui.url);
  const target = `${origin}/?c=notes&q=leader`;
  assert.strictEqual((await fetch(target)).status, 401);
  const headers = { Authorization: `Bearer ${searchParams.get('token')}` };
  const page = await (await fetch(target, { headers })).text();
  assert.ok(page.includes('elects'));
  ui.close();
  await assert.rejects(fetch(ui.url));
  await zenith.close();
  zenith.configure();
});

test('a dashboard asked for while close() runs outlives it', async () => {
  zenith.configure({ dir: tmp(), embedder: 'keyword' });
  await zenith.index({ collection: 'notes', documents: [{ id: 'a', text: 'raft elects a leader' }] });
  const closed = zenith.close();
  const ui = await zenith.ui();
  await closed;
  assert.strictEqual((await fetch(ui.url, { redirect: 'manual' })).status, 303);
  ui.close();
  await zenith.close();
  zenith.configure();
});
