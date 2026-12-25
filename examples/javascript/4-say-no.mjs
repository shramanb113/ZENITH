// Show nothing instead of the least-bad guess: every passage has a relevance from 0 to 1.
import { index, search, close } from 'zenith-search';

await index({ collection: 'db-notes', documents: [
  { id: 'wal', text: 'A write-ahead log records each change before it is applied.' },
  { id: 'btree', text: 'A B-tree keeps keys sorted so lookups read few pages.' },
] });

for (const query of ['what does a write-ahead log do?', 'how do I make pizza dough?']) {
  const { sources } = await search({ collection: 'db-notes', query, minRelevance: 0.5 });
  console.log(query, '->', sources.length ? sources[0].text : 'I could not find that in the documents.');
}
await close();
