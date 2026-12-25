// Metadata filters: equals, any of, ranges, none of.
import { index, search, remove, close } from 'zenith-search';

await index({ collection: 'tickets', documents: [
  { id: 'INC-1', text: 'Login fails with an expired token.', metadata: { service: 'auth', year: 2026 } },
  { id: 'INC-2', text: 'Expired card tokens are charged twice.', metadata: { service: 'billing', year: 2025 } },
  { id: 'INC-3', text: 'Token cache is not cleared on logout.', metadata: { service: 'auth', year: 2024 } },
] });

const ids = async (filters) => (await search({ collection: 'tickets', query: 'expired token', filters, minRelevance: -1 })).sources.map((s) => s.id);

console.log('auth only      ', await ids({ service: 'auth' }));
console.log('auth or billing', await ids({ service: ['auth', 'billing'] }));
console.log('2025 and later ', await ids({ year: { gte: 2025 } }));
console.log('not billing    ', await ids({ service: { not: 'billing' } }));

await remove({ collection: 'tickets', id: 'INC-3' });
console.log('after removal  ', await ids({ service: 'auth' }));
await close();
