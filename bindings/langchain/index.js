'use strict';

const { createHash } = require('node:crypto');
const { BaseRetriever } = require('@langchain/core/retrievers');
const { Document } = require('@langchain/core/documents');
const { tool } = require('@langchain/core/tools');
const zenith = require('zenith-search');

const scalar = (v) => ['string', 'boolean'].includes(typeof v) || Number.isFinite(v);

/** Loader metadata that ZENITH cannot store as it is (dates, lists of objects) is kept as JSON text. */
function storable(v, depth = 0) {
  if (v === null || v === undefined || scalar(v)) return v;
  if (Array.isArray(v)) return v.every(scalar) ? v : JSON.stringify(v);
  const proto = Object.getPrototypeOf(v);
  if ((proto === Object.prototype || proto === null) && depth < 8) {
    return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, storable(x, depth + 1)]));
  }
  return JSON.stringify(v) ?? String(v);
}

/** The same chunk of the same source gets the same id, so adding it again replaces it. */
const idOf = (d) => d.id ?? `lc-${createHash('sha256').update(JSON.stringify([d.metadata?.source ?? '', d.pageContent])).digest('hex').slice(0, 32)}`;

class ZenithRetriever extends BaseRetriever {
  static lc_name() { return 'ZenithRetriever'; }

  constructor({ collection, k = 4, filters, minRelevance, maxPerSource, contextBudget, ...rest } = {}) {
    super(rest);
    if (!collection) throw new Error('@zenith-search/langchain: collection is required');
    this.lc_namespace = ['zenith', 'retrievers'];
    this.collection = collection;
    this.k = k;
    this.filters = filters;
    this.minRelevance = minRelevance;
    this.maxPerSource = maxPerSource;
    this.contextBudget = contextBudget;
  }

  /** Index LangChain documents, such as a text splitter's output. Returns their ids. */
  async addDocuments(documents, { ids } = {}) {
    if (ids && ids.length !== documents.length) throw new Error('ids must have one id per document');
    const byId = new Map();
    const out = documents.map((d, i) => {
      const id = ids?.[i] ?? idOf(d);
      byId.set(id, { id, text: d.pageContent, metadata: storable(d.metadata ?? {}) });
      return id;
    });
    await zenith.index({ collection: this.collection, documents: byId.values() });
    return out;
  }

  /** Remove documents by the ids addDocuments returned. */
  async delete({ ids }) {
    for (const id of ids) await zenith.remove({ collection: this.collection, id });
  }

  async _getRelevantDocuments(query) {
    let found;
    try {
      found = await zenith.search({
        collection: this.collection,
        query,
        topK: this.k,
        filters: this.filters,
        minRelevance: this.minRelevance,
        maxPerSource: this.maxPerSource,
        // Room for k whole chunks, so that k and not the budget decides.
        contextBudget: this.contextBudget ?? Math.max(2000, this.k * 500),
      });
    } catch (e) {
      // Nothing has been indexed yet.
      if (e instanceof zenith.NotFoundError) return [];
      throw e;
    }
    return found.sources.map((s) => {
      if (typeof s.text !== 'string') throw new Error('@zenith-search/langchain needs zenith-search 0.2.1 or newer');
      const metadata = { ...s.metadata, id: s.id, relevance: s.relevance };
      for (const key of ['file', 'startLine', 'endLine', 'page']) if (s[key] !== null) metadata[key] = s[key];
      return new Document({ id: s.id, pageContent: s.text, metadata });
    });
  }
}

/**
 * The retriever as a tool for an agent (LangGraph's createReactAgent or ToolNode).
 * The model reads each passage as a JSON string, so that a document cannot pass
 * its own words off as another source's.
 */
function zenithTool(retriever, { name = 'search_documents', description } = {}) {
  return tool(
    async ({ query }) => {
      const docs = await retriever.invoke(query);
      if (docs.length === 0) return ['No passage answers this query.', docs];
      return [JSON.stringify(docs.map((d) => ({ source: d.metadata.source ?? d.metadata.id, relevance: d.metadata.relevance, text: d.pageContent }))), docs];
    },
    {
      name,
      description: description ?? 'Search the indexed documents. Low relevance on every result means the answer is probably not there.',
      schema: { type: 'object', properties: { query: { type: 'string', description: 'What to look for, in plain words.' } }, required: ['query'] },
      responseFormat: 'content_and_artifact',
    },
  );
}

module.exports = { ZenithRetriever, zenithTool };
