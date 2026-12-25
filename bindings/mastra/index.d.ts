import type { Tool } from '@mastra/core/tools';
import type { SearchRequest } from 'zenith-search';

export interface ZenithSearchToolOptions {
  /** The ZENITH collection; configure() of zenith-search says where it lives. */
  collection: string;
  /** Most passages returned (default 4). */
  k?: number;
  filters?: SearchRequest['filters'];
  /** Leave out passages less relevant than this (0-1). */
  minRelevance?: number;
  /** Most passages of one file or document (default 1; negative: no limit). */
  maxPerSource?: number;
  /** Most tokens over all passages (default: room for k). */
  contextBudget?: number;
  /** What the model is told the tool does. */
  description?: string;
  /** The tool id (default search_documents). */
  id?: string;
}

export interface ZenithPassage { source: string; relevance: number; text: string }

export declare function zenithSearchTool(options: ZenithSearchToolOptions): Tool<{ query: string }, ZenithPassage[]>;
