// Index a git repository by its address. Runs offline: it makes a small repository
// in a temporary folder and uses its file:// address.
//   node 8-addresses.mjs                                   (needs git)
//   node 8-addresses.mjs https://github.com/owner/repo     a real one
// s3://bucket/folder, gs://bucket/folder and Azure blob addresses work the same way,
// through your own aws, gsutil or azcopy and your own login.
import { execFileSync } from 'node:child_process';
import { cpSync, mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { open } from 'zenith-search';

const work = mkdtempSync(join(tmpdir(), 'zenith-'));

function demoRepository() {
  const repo = join(work, 'handbook');
  cpSync(fileURLToPath(new URL('../sample-docs', import.meta.url)), repo, { recursive: true });
  const git = (...args) => execFileSync('git', ['-C', repo, ...args]);
  git('init', '-q');
  git('add', '-A');
  git('-c', 'user.name=demo', '-c', 'user.email=demo@example.com', 'commit', '-qm', 'docs');
  return pathToFileURL(repo).href;
}

const db = open(); // in memory
const report = await db.addUrl(process.argv[2] ?? demoRepository(), { cacheDir: join(work, 'copies') }); // { ref: 'v1.2.0' } picks a tag
console.log('added', report.added, 'updated', report.updated, 'removed', report.removed);
for (const hit of db.search('can I get my money back?', { limit: 1 })) {
  console.log(hit.relevance.toFixed(2), hit.attrs.source);
}
db.close();
rmSync(work, { recursive: true, force: true });
