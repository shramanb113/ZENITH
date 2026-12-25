import type { BaseRetriever, BaseRetrieverInput } from '@langchain/core/retrievers';
import type { Document } from '@langchain/core/documents';
import type { DynamicStructuredTool } from '@langchain/core/tools';
import type { SearchRequest } from 'zenith-search';

export interface ZenithRetrieverInput extends BaseRetrieverInput {
  /** The ZENITH collection; configure() of zenith-search says where it lives. */
  collection: string;
  /** Most documents returned (default 4). */
  k?: number;
  filters?: SearchRequest['filters'];
  /** Leave out passages less relevant than this (0-1). */
  minRelevance?: number;
  /** Most passages of one file or long document (default 1; negative: no limit). */
  maxPerSource?: number;
  /** Most tokens over all passages (default: room for k). */
  contextBudget?: number;
}

/** Documents carry id, relevance (0-1) and, for files, file, startLine, endLine or page in their metadata. */
export declare class ZenithRetriever extends BaseRetriever {
  constructor(input: ZenithRetrieverInput);
  lc_namespace: string[];
  addDocuments(documents: Document[], options?: { ids?: string[] }): Promise<string[]>;
  delete(params: { ids: string[] }): Promise<void>;
}

export declare function zenithTool(retriever: ZenithRetriever, options?: { name?: string; description?: string }): DynamicStructuredTool;
