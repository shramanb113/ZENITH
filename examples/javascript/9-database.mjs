// One index file that you manage yourself: every method of Database.
//   node 9-database.mjs
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import { open, compact, models, libraryInfo } from 'zenith-search';

const docs = fileURLToPath(new URL('../sample-docs', import.meta.url));
const tmp = mkdtempSync(join(tmpdir(), 'zenith-'));
const path = join(tmp, 'notes.zdb');
const db = open(path);

// Store
db.add('k8s', 'Kubernetes operators manage stateful software.', { lang: 'en', year: 2026 });
db.addMany([['helm', 'Helm charts package an application.'],
  ['wal', 'A write-ahead log records a change first.', { lang: 'en', year: 2025 }]]);
await db.addManyAsync([{ id: 'btree', text: 'A B-tree keeps keys sorted.' }], { onProgress: () => {} });
console.log('file passages:', db.addFile(join(docs, 'refunds.md'), { id: 'refunds', attrs: { team: 'support' } }));
console.log('async file:', await db.addFileAsync(join(docs, 'shipping.md'), { id: 'shipping' }));
console.log('folder:', db.addDir(docs).added, 'added;', (await db.addDirAsync(docs)).unchanged, 'unchanged');

// Find
console.log('search:', db.search('kubernetse', { limit: 3 }).map((h) => h.id));
console.log('async:', (await db.searchAsync('log', { sort: 'year', desc: true, filter: { op: 'exists', field: 'year' } })).map((h) => h.id));
console.log('signals:', db.search('kubernetes operators', { explain: true, vectorWeight: 2 })[0].signals.queryTerms);
console.log('retrieve:', db.retrieve('what does a write-ahead log do?', { maxTokens: 500, maxPassages: 3 }).context.split('\n')[0]);
console.log('retrieveAsync:', (await db.retrieveAsync('how are keys kept?')).citations[0]?.id);
console.log('facets:', db.facets(['lang']));
console.log('searchFacets:', db.searchFacets('log', ['lang']).facets);
console.log('suggest:', db.suggest('oper'));

// Look
console.log('ids:', db.ids().length, 'size:', db.size, 'semantic:', db.semantic);
console.log('get:', db.get('k8s').attrs, 'passages:', db.passages('k8s'));
console.log('read:', db.read('refunds', { startLine: 1, endLine: 1 }).text.trim());
const part = db.ids().find((id) => id.includes('sample-docs')); // a passage addDir stored
console.log('indexed from:', db.indexedRoot(part));
console.log('status:', db.status());

// Remove
db.delete('k8s');
db.removeMany(['helm', 'wal']);
console.log('removed by prefix:', db.removePrefix('refunds'));
db.close();
console.log('closed:', db.closed);

console.log('compact:', compact(path));
console.log('models:', models().filter((m) => m.installed).map((m) => m.id));
console.log('library:', libraryInfo().version);
rmSync(tmp, { recursive: true, force: true });
// Also: migrate(path) converts an index of an older release, pullModel(id) downloads
// another model, setupGpu() downloads GPU support (Windows x64).
