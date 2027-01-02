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
  /** Rerank with a cross-encoder (see pullModel). */
  rerank?: boolean;
  rerankModel?: string;
  rerankDepth?: number;
  rerankBlend?: number;
  modelsDir?: string;
  readOnly?: boolean;
  /** Rebuild from the log when the index is damaged. */
  recoverFromLog?: boolean;
  withoutWordVectors?: boolean;
  withoutSentenceVectors?: boolean;
  fuzzyDistance?: number;
  cacheSize?: number;
  /** Bytes. */
  memoryLimit?: number;
  /** Seconds. */
  checkpointInterval?: number;
  annThreshold?: number;
  annThresholdBand?: number;
  chunking?: { maxTokens?: number; window?: number; disabled?: boolean };
  /** ttl is in seconds. */
  queryCache?: { size?: number; ttl?: number; redisAddr?: string; namespace?: string; semanticThreshold?: number };
}

/** `relevance` (0-1) is how likely the hit truly answers the query; `score` only ranks hits against each other. */
export interface Hit { id: string; score: number; relevance: number; text: string; attrs: Attrs | null; chunks?: Chunk[]; /** with explain */ signals?: Signals }
export interface Chunk { page: number; index: number; start: number; end: number; line: number; lineEnd: number; heading: string; bbox: number[] }
export interface Signals { queryTerms: string[]; lexical: number; semantic: number; terms: Array<{ term: string; matched: string; dist: number; synonym: boolean }>; rerankSkipped: boolean }
export interface RankingOptions { vectorWeight?: number; phoneticWeight?: number; rrfK?: number; identBoost?: number; /** experimental */ fuseByDocument?: 'best' | 'sum'; /** experimental */ groupFiles?: boolean; /** experimental */ minMaxAlpha?: number }
export type Facets = Record<string, Array<{ value: string | number | boolean; count: number }>>;
export interface FolderOptions { attrs?: Attrs; /** most documents the call may add */ maxNew?: number }
export interface FolderReport { added: number; updated: number; unchanged: number; removed: number; failed: string[]; skipped: string[]; /** the local copy, for addUrl */ path?: string }
export interface SearchOptions extends RankingOptions { /** skip this many of the best hits */ offset?: number; /** fill Hit.signals */ explain?: boolean; withoutRelevance?: boolean; /** defaults to the limit given to open() (10 if none) */ limit?: number; /** order by this attribute instead of by score; documents without it come last */ sort?: string; /** with sort: largest first */ desc?: boolean; filter?: object; /** hide hits less relevant than this (0-1) */ minRelevance?: number }
export interface RetrieveOptions extends RankingOptions { maxPassages?: number; candidates?: number; duplicateThreshold?: number; passageWords?: number; relativeFloor?: number; emptyBelow?: number; floorFrom?: number; sentenceTrim?: number; sentenceRank?: number; maxSentences?: number; /** experimental */ fileTerms?: number; tailWords?: number; maxTokens?: number; diversity?: number; filter?: object; /** absolute bar: passages less relevant than this are left out; negative keeps every candidate. Omit (or 0) for the default: keep those scoring at least 0.3 of the best, nothing when the best is below 0.05 */ minRelevance?: number; /** most passages taken from one document (default 1; negative: no limit) */ maxPerSource?: number }
export type BatchDoc = [id: string, text: string] | [id: string, text: string, attrs: Attrs] | { id: string; text: string; attrs?: Attrs };
export interface Citation { n: number; id: string; source: string; attrs: Attrs | null; /** 0-1: how likely the passage answers the query */ relevance: number }
export interface Context { context: string; citations: Citation[]; tokens: number; truncated: boolean }

/** Follow or stop a long call. */
export interface JobOptions {
  /** Passages embedded so far, of the document batch or file being stored (a folder starts again with every file). */
  onProgress?: (progress: { done: number; total: number }) => void;
  /** Aborting rejects with CancelledError. A batch or a file is then not stored at all; files of a folder already finished stay. */
  signal?: AbortSignal;
}

export class Database {
  constructor(file?: string | URL, options?: OpenOptions);
  add(id: string, text: string, attrs?: Attrs): void;
  /** Store many documents at once, all or nothing; far faster than add() in a loop. Returns how many were stored. */
  addMany(docs: Iterable<BatchDoc>): number;
  /** addMany off the event loop. */
  addManyAsync(docs: Iterable<BatchDoc>, options?: JobOptions): Promise<number>;
  /** Read a PDF or text file, cut it into passages and store them all at once. Returns the passage count. */
  addFile(path: string, options?: { id?: string; attrs?: Attrs; source?: string; root?: string; replaceDocument?: boolean; maxNew?: number }): number;
  /** addFile off the event loop. */
  addFileAsync(path: string, options?: { id?: string; attrs?: Attrs; source?: string; root?: string; replaceDocument?: boolean; maxNew?: number } & JobOptions): Promise<number>;
  /** Index every text file and PDF of a folder; running it again picks up changes. */
  addDir(dir: string, options?: FolderOptions): FolderReport;
  addDirAsync(dir: string, options?: FolderOptions & JobOptions): Promise<FolderReport>;
  /** A git repository or bucket, copied with your own login. Never pass an address from untrusted text. */
  addUrl(address: string, options?: FolderOptions & JobOptions & { ref?: string; cacheDir?: string }): Promise<FolderReport>;
  removeMany(ids: string[]): void;
  removePrefix(prefix: string): number;
  ids(prefix?: string): string[];
  passages(id: string): number;
  indexedRoot(id: string): string;
  read(id: string, options?: { startLine?: number; endLine?: number; page?: number; maxTokens?: number }): { text: string; startLine: number; endLine: number; page: number; truncated: boolean };
  status(sample?: number): { count: number; semantic: boolean; stale: number; checked: number };
  suggest(prefix: string, n?: number): string[];
  facets(fields: string[], topK?: number): Facets;
  searchFacets(query: string, fields: string[], options?: SearchOptions & { topK?: number }): { results: Hit[]; facets: Facets };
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

/**
 * Where collections live (default ~/.zenith/sdk) and which model reads them (default: the bundled one).
 * Give embedder or apiEmbedder, not both. A collection remembers its model.
 */
export function configure(options?: { dir?: string; embedder?: 'ollama' | 'keyword'; apiEmbedder?: ApiEmbedderOptions; requireSemantic?: boolean }): void;
export type Metadata = Attrs;
export interface IndexRequest extends JobOptions {
  collection: string;
  /** A file, a folder, a git address, or s3://, gs:// or Azure blob. Give path or documents.
   *  An address is copied by your installed git, aws, gsutil or azcopy; never pass one taken from untrusted text. */
  path?: string;
  /** Git branch or tag, when path is a git address. */
  ref?: string;
  documents?: Iterable<{ id: string; text: string; metadata?: Metadata }>;
  metadata?: Metadata;
}
export interface IndexReport { added: number; updated: number; unchanged: number; removed: number; failed: string[]; /** false: the collection is searched by keywords only */ semantic: boolean; /** the local copy, when path was an address */ path?: string }
export interface SearchRequest {
  collection: string;
  query: string;
  mode?: 'hybrid';
  /** Most passages returned. */
  topK?: number;
  /** A value means equals, a list any of, {gte, lte} a range, {not} none of, {exists} has the field. All must match. */
  filters?: Record<string, string | number | boolean | Array<string | number | boolean> | { gte?: number; lte?: number; not?: string | number | boolean | Array<string | number | boolean>; exists?: boolean }>;
  /** Leave out passages less relevant than this (0-1). Omit for the default: at least 0.3 of the best one's. Negative keeps every candidate. */
  minRelevance?: number;
  /** Most passages taken from one file or document (default 1; negative: no limit). */
  maxPerSource?: number;
  /** Most tokens in context (default 2000). */
  contextBudget?: number;
}
export interface Source { n: number; /** the passage itself, as it appears in context */ text: string; id: string; file: string | null; startLine: number | null; endLine: number | null; page: number | null; /** 0-1: how likely the passage answers the query; low on every source means the answer is probably not there */ relevance: number; metadata: Metadata }
export interface Evidence { context: string; sources: Source[]; tokens: number; truncated: boolean; /** false: the search was by keywords only */ semantic: boolean }
export function index(request: IndexRequest): Promise<IndexReport>;
export function search(request: SearchRequest): Promise<Evidence>;
export function read(request: { collection: string; file?: string; id?: string; startLine?: number; endLine?: number; page?: number; maxTokens?: number }): Promise<{ text: string; startLine: number; endLine: number; page: number; truncated: boolean }>;
export function remove(request: { collection: string; path?: string; file?: string; id?: string }): Promise<boolean>;
export function close(): Promise<boolean>;
export function status(request: { collection: string; prefix?: string }): Promise<{ ids: string[]; count: number; semantic: boolean; stale: number; checked: number }>;
/** The dashboard over the collections, on 127.0.0.1 only. It keeps the process alive until closed.
 *  url ends in ?token= and a secret made for this run, without which every request is refused: do not log it. */
export function ui(options?: { port?: number }): Promise<{ url: string; close(): void }>;
/** Merge the segments of an index that is not open. */
export function compact(path: string): { before: number; after: number };
/** Convert an index of an older release, keeping a backup. */
export function migrate(path: string, embedder?: string): { fromVersion: number; docs: number; embedder: string; backup: string };
export function models(dir?: string): Array<{ id: string; kind: 'embedding' | 'reranker'; dims?: number; sizeMb: number; description: string; languages?: string; bundled: boolean; installed: boolean }>;
export function pullModel(id: string, dir?: string): Promise<{ path: string }>;

/** Downloads what GPU indexing needs (Windows x64, about 280 MB, once). */
export function setupGpu(): Promise<{ dir: string; adapter: string }>;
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
export class CancelledError extends ZenithError {}
export class CorruptIndexError extends ZenithError {}
export class UnreadableFileError extends ZenithError {}
export class ReadOnlyError extends ZenithError {}
