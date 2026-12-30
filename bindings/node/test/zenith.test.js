'use strict';
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const zenith = require('..');

const open = (p, o) => zenith.open(p, { bm25_only: true, ...o });

test('add, search, get, delete round trip', () => {
  const db = open();
  db.add('a', 'kubernetes operators guide', { lang: 'en', year: 2024 });
  db.add('b', 'cooking with tomatoes');
  assert.equal(db.size, 2);
  const hits = db.search('kubernetes');
  assert.deepEqual(hits.map((h) => h.id), ['a']);
  assert.equal(hits[0].attrs.lang, 'en');
  assert.equal(db.get('a').text, 'kubernetes operators guide');
  db.delete('a');
  assert.deepEqual(db.search('kubernetes'), []);
  db.close();
});

test('addFile indexes a pdf with pages and a text file', () => {
  const pdf = path.join(__dirname, '..', '..', '..', 'internal', 'ingest', 'pdf', 'testdata', 'multipage.pdf');
  const db = open();
  const n = db.addFile(pdf, { id: 'manual', attrs: { team: 'docs' } });
  assert.ok(n >= 2);
  assert.equal(db.size, n);
  // A passage is an exact slice of the source, so it may start with a newline.
  const hit = db.search(db.get('manual#p1#c0').text.trim().split(/\s+/)[0], { limit: 1 })[0];
  assert.equal(hit.attrs.team, 'docs');
  assert.equal(hit.attrs.page, 1);
  assert.equal(db.addFile(pdf, { id: 'manual' }), n);
  assert.equal(db.size, n);
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'zenith-file-'));
  const empty = path.join(dir, 'empty.txt');
  fs.writeFileSync(empty, '');
  assert.throws(() => db.addFile(empty), zenith.InvalidArgumentError);
  assert.throws(() => db.addFile(path.join(dir, 'missing.pdf')), zenith.NotFoundError);
  fs.rmSync(dir, { recursive: true });
  db.close();
});

test('filter and retrieve', () => {
  const db = open();
  db.add('en', 'kubernetes guide', { lang: 'en' });
  db.add('fr', 'kubernetes guide', { lang: 'fr' });
  assert.deepEqual(db.search('kubernetes', { filter: { op: 'eq', field: 'lang', value: 'fr' } }).map((h) => h.id), ['fr']);
  db.add('go', 'Go channels let goroutines communicate safely');
  const r = db.retrieve('goroutines channels', { maxTokens: 200 });
  assert.ok(r.context.startsWith('[1] Go channels'));
  assert.equal(r.citations[0].id, 'go');
  db.close();
});

test('errors are typed', () => {
  const db = open();
  assert.throws(() => db.add('', 'x'), zenith.InvalidArgumentError);
  assert.throws(() => db.add('a||b', 'x'), zenith.InvalidArgumentError);
  assert.throws(() => db.get('missing'), zenith.NotFoundError);
  db.close();
  assert.throws(() => db.search('x'), zenith.ClosedError);
  assert.ok(new zenith.NotFoundError('x') instanceof zenith.ZenithError);
  db.close(); // twice is harmless
});

test('bad values are rejected before reaching the library', () => {
  const db = open();
  for (const bad of [{ x: NaN }, { x: Infinity }, { x: { nested: 1 } }, { x: undefined === 1 ? 1 : () => 1 }, { '': 1 }]) {
    assert.throws(() => db.add('a', 'text', bad), zenith.InvalidArgumentError, JSON.stringify(Object.keys(bad)));
  }
  assert.throws(() => db.add(123, 'text'), zenith.InvalidArgumentError);
  assert.throws(() => db.add('a', 'lone surrogate \ud800'), zenith.InvalidArgumentError);
  assert.throws(() => db.search('q', { limit: 0 }), zenith.InvalidArgumentError);
  assert.throws(() => zenith.open(':memory:', { bm25only: true }), zenith.InvalidArgumentError);
  db.close();
});

test('unicode and large documents', () => {
  const db = open();
  const text = 'naïve café 東京 😀 Привет';
  db.add('é-1', text, { tag: '日本語' });
  assert.equal(db.get('é-1').text, text);
  assert.equal(db.get('é-1').attrs.tag, '日本語');
  db.add('big', 'word '.repeat(400000));
  assert.equal(db.size, 2);
  db.close();
});

test('persistence, relative paths and the file lock', () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-'));
  const p = path.join(dir, 'p.zdb');
  let db = open(p);
  db.add('a', 'durable words here');
  assert.throws(() => open(p), zenith.LockedError);
  db.close();
  db = open(p);
  assert.deepEqual(db.search('durable').map((h) => h.id), ['a']);
  db.close();
  const old = process.cwd();
  process.chdir(dir);
  try {
    const rel = open('rel.zdb');
    rel.add('a', 'relative path works');
    rel.close();
    assert.ok(fs.readdirSync(dir).some((f) => f.startsWith('rel.zdb')));
  } finally {
    process.chdir(old);
  }
});

test('async variants run off the event loop and agree with sync', async () => {
  const db = open();
  db.add('a', 'asynchronous kubernetes search');
  const [x, y] = await Promise.all([db.searchAsync('kubernetes'), db.searchAsync('asynchronous')]);
  assert.deepEqual(x.map((h) => h.id), ['a']);
  assert.deepEqual(y.map((h) => h.id), ['a']);
  const r = await db.retrieveAsync('kubernetes', { maxTokens: 100 });
  assert.equal(r.citations[0].id, 'a');
  db.close();
});

// The test needs a forced collection. Without --expose-gc (a plain `node --test`)
// there is no global.gc, so turn the flag on here instead of waiting for one.
const gc = global.gc || (require('node:v8').setFlagsFromString('--expose-gc'), require('node:vm').runInNewContext('gc'));

test('a handle dropped without close releases the file', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-gc-'));
  const p = path.join(dir, 'g.zdb');
  (() => { const d = open(p); d.add('a', 'kept'); })();
  for (let i = 0; i < 20; i++) {
    gc();
    await new Promise((r) => setTimeout(r, 25));
    try { const d = open(p); assert.equal(d.size, 1); d.close(); return; } catch (e) { if (!(e instanceof zenith.LockedError)) throw e; }
  }
  assert.fail('the file stayed locked after the handle was garbage collected');
});

test('version handshake', () => {
  const info = zenith.libraryInfo();
  assert.equal(info.abi, zenith.ABI_VERSION);
  assert.ok(info.version);
});

test('retrieve leaves out passages that do not answer the query', () => {
  const db = open();
  db.add('refunds', 'Refund policy: items may be returned within thirty days for a full refund.');
  db.add('pg', 'PostgreSQL is a relational database with strong transaction guarantees.');
  assert.deepEqual(db.retrieve('refund window', { maxTokens: 200 }).citations.map((c) => c.id), ['refunds']);
  assert.deepEqual(db.retrieve('refund window', { minRelevance: 0.9 }).citations, []);
  assert.equal(db.retrieve('refund window', { minRelevance: -1 }).citations.length, 1);
  db.close();
});

test('retrieve caps the passages per document with maxPerSource', () => {
  const db = open();
  db.add('long#c0', 'needle alpha bravo', { source: 'long' });
  db.add('long#c1', 'needle delta echo', { source: 'long' });
  assert.equal(db.retrieve('needle', { minRelevance: -1 }).citations.length, 1);
  assert.equal(db.retrieve('needle', { minRelevance: -1, maxPerSource: -1 }).citations.length, 2);
  assert.equal(db.retrieve('needle', { minRelevance: -1, maxPerSource: 1 }).citations.length, 1);
  assert.throws(() => db.retrieve('needle', { maxPerSource: 1.5 }), /maxPerSource/);
  db.close();
});

test('addMany stores everything or nothing, with attributes', () => {
  const db = open();
  assert.equal(db.addMany([['a', 'alpha beta'], { id: 'b', text: 'gamma delta', attrs: { n: 2 } }, ['c', 'epsilon', { n: 3 }]]), 3);
  assert.equal(db.size, 3);
  assert.equal(db.get('b').attrs.n, 2);
  assert.equal(db.get('c').attrs.n, 3);
  assert.throws(() => db.addMany([['d', 'fine'], ['', 'no id']]), zenith.InvalidArgumentError);
  assert.equal(db.size, 3);
  assert.throws(() => db.addMany([['x']]), zenith.InvalidArgumentError);
  db.close();
});

test('the open limit applies when search gives none', () => {
  const db = open(':memory:', { limit: 2 });
  for (let i = 0; i < 5; i++) db.add(`d${i}`, 'shared word');
  assert.equal(db.search('shared').length, 2);
  assert.equal(db.search('shared', { limit: 4 }).length, 4);
  db.close();
});

test('an empty path, bad diversity and counted duplicates', () => {
  assert.throws(() => zenith.open(''), zenith.InvalidArgumentError);
  const db = open();
  db.add('a', 'alpha');
  for (const bad of ['abc', -1, 2, NaN]) assert.throws(() => db.retrieve('alpha', { diversity: bad }), zenith.InvalidArgumentError);
  assert.equal(db.addMany([['a', 'x one'], ['a', 'x two']]), 1);
  db.close();
});

test('search can sort by an attribute', () => {
  const db = open();
  db.add('a', 'shared word', { year: 2020 });
  db.add('b', 'shared word', { year: 2024 });
  db.add('c', 'shared word', { year: 2022 });
  assert.deepEqual(db.search('shared', { sort: 'year', desc: true }).map((h) => h.id), ['b', 'c', 'a']);
  assert.deepEqual(db.search('shared', { sort: 'year' }).map((h) => h.id), ['a', 'c', 'b']);
  db.close();
});

// Waiting for a timer to fire during the write is a race that a fast machine
// loses. Another thread's result can only arrive on a later turn of the event
// loop, so the write stays pending through any number of microtasks, however
// quick it is. A write made on this thread settles within a few of them.
test('writes off the event loop', async () => {
  const db = require('..').open(':memory:', { bm25Only: true });
  let settled = false;
  const pending = db.addManyAsync(Array.from({ length: 400 }, (_, i) => [`d${i}`, `document number ${i} about kubernetes`]))
    .finally(() => { settled = true; });
  for (let i = 0; i < 100; i++) await null;
  assert.equal(settled, false, 'addManyAsync wrote on the event loop thread');
  assert.strictEqual(await pending, 400);
  assert.ok(db.get('d399'));
  db.close();
});

const manyDocs = (n) => Array.from({ length: n }, (_, i) => [`d${i}`, `note number ${i} about indexing`]);

test('addManyAsync reports progress and can be aborted', async () => {
  const db = open();
  const seen = [];
  assert.equal(await db.addManyAsync(manyDocs(300), { onProgress: (p) => seen.push(p) }), 300);
  assert.deepEqual(seen.at(-1), { done: 300, total: 300 });

  const early = new AbortController();
  early.abort();
  await assert.rejects(db.addManyAsync([['x', 'y']], { signal: early.signal }), zenith.CancelledError);

  const late = new AbortController();
  const empty = open();
  const pending = empty.addManyAsync(manyDocs(5000), { signal: late.signal });
  late.abort();
  await assert.rejects(pending, zenith.CancelledError);
  assert.equal(empty.size, 0);

  await assert.rejects(db.addManyAsync(manyDocs(300), { onProgress: () => { throw new Error('stop here'); } }), /stop here/);
  assert.throws(() => db.addMany([['a', 'b'], ['blank', ' ']]), /document 1 \('blank'\): text/);
  db.close();
  empty.close();
});

test('index takes onProgress and signal', async () => {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'zenith-job-'));
  fs.writeFileSync(path.join(dir, 'a.txt'), 'alpha beta gamma');
  zenith.configure({ dir: path.join(dir, '.collections'), embedder: 'keyword' });
  const seen = [];
  const r = await zenith.index({ collection: 'jobs', path: dir, onProgress: (p) => seen.push(p) });
  assert.equal(r.added, 1);
  assert.equal(seen.at(-1).done, seen.at(-1).total);
  const stop = new AbortController();
  stop.abort();
  await assert.rejects(zenith.index({ collection: 'jobs', path: dir, signal: stop.signal }), zenith.CancelledError);
  await zenith.close();
});

test('a filter key the operator does not read is refused', () => {
  const db = open();
  db.add('cheap', 'kubernetes guide', { price: 50 });
  db.add('dear', 'kubernetes guide', { price: 500 });
  assert.throws(() => db.search('kubernetes', { filter: { op: 'range', field: 'price', lte: 100 } }),
    (e) => e instanceof zenith.InvalidArgumentError && /unknown key "lte"/.test(e.message));
  assert.throws(() => db.retrieve('kubernetes', { filter: { op: 'range', field: 'price', lte: 100 } }),
    /unknown key "lte"/);
  db.close();
});
