// A search endpoint in plain Node: GET /search?q=...
import { createServer } from 'node:http';
import { index, search, close } from 'zenith-search';

await index({ collection: 'docs', path: process.argv[2] ?? '.' });

const server = createServer(async (req, res) => {
  const query = new URL(req.url, 'http://localhost').searchParams.get('q');
  if (!query) return res.writeHead(400).end('add ?q=');
  try {
    const { sources } = await search({ collection: 'docs', query, topK: 5 });
    res.writeHead(200, { 'content-type': 'application/json' }).end(JSON.stringify(sources));
  } catch {
    res.writeHead(500).end('search failed');
  }
}).listen(Number(process.env.PORT ?? 3000), '127.0.0.1', () => console.log('listening'));

process.on('SIGINT', async () => { server.close(); await close(); });
