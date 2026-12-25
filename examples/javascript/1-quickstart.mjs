// Index a few documents and ask a question. No server, no API key.
import { index, search, close } from 'zenith-search';

await index({ collection: 'handbook', documents: [
  { id: 'refunds', text: 'Refunds are accepted within 30 days of delivery.' },
  { id: 'shipping', text: 'Standard shipping takes five business days.' },
  { id: 'support', text: 'Support is open on weekdays from 9 to 5.' },
] });

const evidence = await search({ collection: 'handbook', query: 'can I get my money back?' });
for (const s of evidence.sources) console.log(s.relevance.toFixed(2), s.id, s.text);
await close();
