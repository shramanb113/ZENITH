export type Attrs = Record<string, string | number | boolean | Array<string | number | boolean>>;

/** A model served over HTTP. A prefix left out is the one the model asks for; '' is none. */
export interface OllamaOptions {
  /** Default http://localhost:11434. */
  url?: string;
  /** Default nomic-embed-text. */
  model?: string;
  queryPrefix?: string;
  documentPrefix?: string;
}

/**
 * An OpenAI-compatible /v1/embeddings API. The text of every document and query is sent to it.
 * The API key is read from the ZENITH_EMBED_API_KEY environment variable, and only from there.
 */
export interface ApiEmbedderOptions {
  /** Default https://api.openai.com. */
  url?: string;
  model: string;
  queryPrefix?: string;
  documentPrefix?: string;
  /** Send the key over plain http to a host that is not loopback. */
  allowInsecureHttp?: boolean;
}

export interface OpenOptions {
  /** Embed with a model served by Ollama. Not with model, bm25Only or apiEmbedder. */
  ollama?: OllamaOptions;
  /** Embed with an OpenAI-compatible API. Not with model, bm25Only or ollama. */
  apiEmbedder?: ApiEmbedderOptions;
  /** Keyword search only: never load an embedding model. */
  bm25Only?: boolean;
  /** Fail with SemanticUnavailableError instead of silently going keyword-only. */
  requireSemantic?: boolean;
  /** Default page size for search. */
  limit?: number;
  /** Registered embedding model id. */
  model?: string;
}

/** `relevance` (0-1) is how likely the hit truly answers the query; `score` only ranks hits against each other. */
export interface Hit { id: string; score: number; relevance: number; text: string; attrs: Attrs | null }
export interface SearchOptions { /** defaults to the limit given to open() (10 if none) */ limit?: number; /** order by this attribute instead of by score; documents without it come last */ sort?: string; /** with sort: largest first */ desc?: boolean; filter?: object; /** hide hits less relevant than this (0-1) */ minRelevance?: number }
export interface RetrieveOptions { maxTokens?: number; diversity?: number; filter?: object; /** absolute bar: passages less relevant than this are left out; negative keeps every candidate. Omit (or 0) for the default: keep those scoring at least 0.3 of the best, nothing when the best is below 0.05 */ minRelevance?: number; /** most passages taken from one document (default 1; negative: no limit) */ maxPerSource?: number }
export type BatchDoc = [id: string, text: string] | [id: string, text: string, attrs: Attrs] | { id: string; text: string; attrs?: Attrs };
export interface Citation { n: number; id: string; source: string; attrs: Attrs | null }
export interface Context { context: string; citations: Citation[]; tokens: number; truncated: boolean }

export class Database {
  constructor(file?: string | URL, options?: OpenOptions);
  add(id: string, text: string, attrs?: Attrs): void;
  /** Store many documents at once, all or nothing; far faster than add() in a loop. Returns how many were stored. */
  addMany(docs: Iterable<BatchDoc>): number;
  /** Read a PDF or text file, cut it into passages and store them all at once. Returns the passage count. */
  addFile(path: string, options?: { id?: string; attrs?: Record<string, string | number | boolean> }): number;
  delete(id: string): void;
  get(id: string): { id: string; text: string; attrs: Attrs | null };
  search(query: string, options?: SearchOptions): Hit[];
  searchAsync(query: string, options?: SearchOptions): Promise<Hit[]>;
  retrieve(query: string, options?: RetrieveOptions): Context;
  retrieveAsync(query: string, options?: RetrieveOptions): Promise<Context>;
  readonly size: number;
  /** True when meaning-based search is active (an embedding model loaded). */
  readonly semantic: boolean;
  readonly closed: boolean;
  close(): void;
}

export function open(file?: string | URL, options?: OpenOptions): Database;
export function libraryInfo(): { abi: number; version: string };
export const ABI_VERSION: number;

export class ZenithError extends Error { code: string }
export class InvalidArgumentError extends ZenithError {}
export class NotFoundError extends ZenithError {}
export class ClosedError extends ZenithError {}
export class LockedError extends ZenithError {}
export class SemanticUnavailableError extends ZenithError {}
export class EmbedderMismatchError extends ZenithError {}
export class IncompatibleVersionError extends ZenithError {}
export class IndexFullError extends ZenithError {}
export class EmbeddingError extends ZenithError {}
export class LibraryError extends ZenithError {}
