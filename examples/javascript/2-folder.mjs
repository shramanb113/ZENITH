// Index a folder, get cited passages, then read more around the best one.
//   node 2-folder.mjs ./my-project "where is authentication checked?"
import { index, search, read, close } from 'zenith-search';

const [folder = '.', query = 'where is authentication checked?'] = process.argv.slice(2);
console.log(await index({ collection: 'project', path: folder })); // { added, updated, unchanged, ... }

const evidence = await search({ collection: 'project', query, topK: 5, contextBudget: 4000 });
for (const s of evidence.sources) console.log(`[${s.n}] ${s.file}:${s.startLine}-${s.endLine}  ${s.relevance.toFixed(2)}`);

const [best] = evidence.sources;
if (best?.file) {
  const around = await read({ collection: 'project', file: best.file, startLine: Math.max(1, best.startLine - 10), endLine: best.endLine + 10 });
  console.log(around.text);
}
await close();
