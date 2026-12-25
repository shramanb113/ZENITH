import { jsonSchema, tool } from 'ai';
import zenith from 'zenith-search';

/**
 * A ZENITH collection as a Vercel AI SDK tool: the model passes a query and
 * gets the best passages back, each with its source and relevance.
 */
export function zenithSearchTool({ collection, k = 4, filters, minRelevance, maxPerSource, contextBudget, description, ...unknown } = {}) {
  if (!collection) throw new Error('@zenith-search/ai-sdk: collection is required');
  // A misspelt option (topK for k) would otherwise be ignored without a word.
  const [extra] = Object.keys(unknown);
  if (extra !== undefined) throw new Error(`@zenith-search/ai-sdk: unknown option "${extra}"`);
  if (!Number.isInteger(k) || k < 1) throw new Error('@zenith-search/ai-sdk: k must be a positive integer');
  return tool({
    description: description ?? 'Search the indexed documents. Low relevance on every result means the answer is probably not there.',
    inputSchema: jsonSchema({
      type: 'object',
      properties: { query: { type: 'string', description: 'What to look for, in plain words.' } },
      required: ['query'],
      additionalProperties: false,
    }),
    execute: async ({ query }) => {
      let found;
      try {
        found = await zenith.search({
          collection, query, topK: k, filters, minRelevance, maxPerSource,
          // Room for k whole passages, so that k and not the budget decides.
          contextBudget: contextBudget ?? Math.max(2000, k * 500),
        });
      } catch (e) {
        // Nothing has been indexed yet.
        if (e instanceof zenith.NotFoundError) return [];
        throw e;
      }
      return found.sources.map((s) => ({ source: s.file ?? s.metadata?.source ?? s.id, relevance: s.relevance, text: s.text }));
    },
  });
}
