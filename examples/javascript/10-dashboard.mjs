// Open the dashboard over your collections. It listens on 127.0.0.1 only.
//   node 10-dashboard.mjs        Enter stops it
import { fileURLToPath } from 'node:url';
import { index, ui, close } from 'zenith-search';

await index({ collection: 'handbook', path: fileURLToPath(new URL('../sample-docs', import.meta.url)) });

const dashboard = await ui(); // or ui({ port: 7710 })
// The address holds a secret made for this run: do not log or share it.
console.log('open', dashboard.url);
console.log('press Enter to stop');
process.stdin.once('data', async () => {
  dashboard.close();
  await close();
  process.stdin.pause();
});
