'use strict';
// Remote embedding models, against a local fake server (no real provider).
const test = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { Worker } = require('node:worker_threads');
const zenith = require('..');

const KEY = 'sk-node-test-77';

// The server runs in a worker: the library's synchronous calls block this
// thread, so a server on it could never answer. It serves both the Ollama and
// the OpenAI-compatible endpoint.
const SERVER = `
const { parentPort, workerData } = require('node:worker_threads');
const broken = new Int32Array(workerData.broken);
const server = require('node:http').createServer((req, res) => {
  let body = '';
  req.on('data', (c) => { body += c; });
  req.on('end', () => {
    const { input } = JSON.parse(body);
    parentPort.postMessage({ auth: req.headers.authorization || null, input });
    if (Atomics.load(broken, 0)) { res.writeHead(401); return res.end(); }
    res.setHeader('content-type', 'application/json');
    res.end(JSON.stringify({
      embeddings: input.map(() => [1, 2, 3]),
      data: input.map((_, index) => ({ index, embedding: [1, 2, 3] })),
    }));
  });
});
server.listen(0, '127.0.0.1', () => parentPort.postMessage({ port: server.address().port }));
`;

let worker;
let url;
const seen = [];
const broken = new Int32Array(new SharedArrayBuffer(4));
const tick = () => new Promise((resolve) => setTimeout(resolve, 100));
const oldKey = process.env.ZENITH_EMBED_API_KEY;

test.before(async () => {
  process.env.ZENITH_EMBED_API_KEY = KEY;
  worker = new Worker(SERVER, { eval: true, workerData: { broken: broken.buffer } });
  url = await new Promise((resolve) => {
    worker.on('message', (m) => {
      if (m.port) resolve(`http://127.0.0.1:${m.port}`);
      else seen.push(m);
    });
  });
});

test.after(async () => {
  if (oldKey === undefined) delete process.env.ZENITH_EMBED_API_KEY;
  else process.env.ZENITH_EMBED_API_KEY = oldKey;
  await worker.terminate();
});

test('ollama model', async () => {
  seen.length = 0;
  const db = zenith.open(':memory:', { ollama: { url, model: 'my-model', documentPrefix: 'doc! ', queryPrefix: undefined } });
  db.add('a', 'alpha');
  assert.deepEqual(db.search('alpha').map((h) => h.id), ['a']);
  assert.deepEqual((await db.searchAsync('alpha')).map((h) => h.id), ['a']);
  assert.equal(db.semantic, true);
  db.close();
  await tick();
  assert.equal(seen[0].input[0], 'doc! alpha');
  assert.deepEqual([...new Set(seen.map((s) => s.auth))], [null], 'Ollama gets no key');
});

test('the API key comes from the environment and is not stored', async () => {
  seen.length = 0;
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'zenith-remote-'));
  const file = path.join(dir, 'z.db');
  const db = zenith.open(file, { apiEmbedder: { url, model: 'm' } });
  db.add('a', 'alpha');
  db.search('alpha');
  db.close();
  for (const name of fs.readdirSync(dir)) {
    assert.ok(!fs.readFileSync(path.join(dir, name)).includes(KEY), `the key is in ${name}`);
  }
  assert.throws(() => zenith.open(file), zenith.EmbedderMismatchError);
  fs.rmSync(dir, { recursive: true });
  await tick();
  assert.deepEqual([...new Set(seen.map((s) => s.auth))], [`Bearer ${KEY}`]);
});

test('a failing model throws EmbeddingError and stores nothing', () => {
  Atomics.store(broken, 0, 1);
  const db = zenith.open(':memory:', { apiEmbedder: { url, model: 'm' } });
  assert.throws(() => db.add('a', 'alpha'), (e) => e instanceof zenith.EmbeddingError && e.code === 'embedding' && !e.message.includes(KEY));
  assert.equal(db.size, 0);
  db.close();
  Atomics.store(broken, 0, 0);
});

test('the key is not an option', () => {
  for (const name of ['apiKey', 'api_key']) {
    assert.throws(() => zenith.open(':memory:', { apiEmbedder: { url, model: 'm', [name]: 'sk-inline' } }),
      (e) => e instanceof zenith.InvalidArgumentError && !e.message.includes('sk-inline'));
  }
});

test('plain http to another host needs the opt-in', () => {
  const remote = { url: 'http://example.test', model: 'm' };
  assert.throws(() => zenith.open(':memory:', { apiEmbedder: remote }), zenith.InvalidArgumentError);
  zenith.open(':memory:', { apiEmbedder: { ...remote, allowInsecureHttp: true } }).close();
});

test('configure() with an API reads and writes collections', async () => {
  await tick(); // messages from the synchronous tests above arrive late
  seen.length = 0;
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'zenith-remote-'));
  const collection = 'docs';
  try {
    zenith.configure({ dir, apiEmbedder: { url, model: 'm', documentPrefix: 'doc! ' } });
    await zenith.index({ collection, documents: [{ id: 'a', text: 'alpha' }] });
    const found = await zenith.search({ collection, query: 'alpha' });
    assert.deepEqual(found.sources.map((s) => s.id), ['a']);
    assert.equal((await zenith.read({ collection, id: 'a' })).text, 'alpha');
    await zenith.close();
    for (const name of fs.readdirSync(dir)) {
      assert.ok(!fs.readFileSync(path.join(dir, name)).includes(KEY), `the key is in ${name}`);
    }
    zenith.configure({ dir, apiEmbedder: { url, model: 'other' } });
    await assert.rejects(zenith.search({ collection, query: 'alpha' }), zenith.EmbedderMismatchError);
    await tick();
    assert.equal(seen[0].input[0], 'doc! alpha');
    assert.deepEqual([...new Set(seen.map((s) => s.auth))], [`Bearer ${KEY}`]);
  } finally {
    await zenith.close();
    zenith.configure();
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test('configure() refuses a key, a typo and two models', () => {
  const bad = [
    { apiEmbedder: { model: 'm', apiKey: 'sk-inline' } },
    { apiEmbedder: { model: 'm', api_key: 'sk-inline' } },
    { apiEmbedder: {} },
    { apiEmbedder: 'm' },
    { apiEmbedder: { model: 'm' }, embedder: 'ollama' },
  ];
  for (const o of bad) {
    assert.throws(() => zenith.configure(o),
      (e) => e instanceof zenith.InvalidArgumentError && !e.message.includes('sk-inline'), JSON.stringify(Object.keys(o)));
  }
});
