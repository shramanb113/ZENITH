import { createTool } from '@mastra/core/tools';
import { z } from 'zod';
import zenith from 'zenith-search';

/**
 * A ZENITH collection as a Mastra tool: the model passes a query and
 * gets the best passages back, each with its source and relevance.
 */
export function zenithSearchTool({ collection, k = 4, filters, minRelevance, maxPerSource, contextBudget, description, id = 'search_documents' } = {}) {
  if (!collection) throw new Error('@zenith-search/mastra: collection is required');
  return createTool({
    id,
    description: description ?? 'Search the indexed documents. Low relevance on every result means the answer is probably not there.',
    inputSchema: z.object({ query: z.string().describe('What to look for, in plain words.') }),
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
