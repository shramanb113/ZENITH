'use strict';
const path = require('node:path');
const os = require('node:os');
const native = require('./native');
const errors = require('./errors');
const { InvalidArgumentError, ClosedError, CancelledError } = errors;

const wellFormed = (s) => (typeof s.isWellFormed === 'function' ? s.isWellFormed() : !/[\ud800-\udbff](?![\udc00-\udfff])|(?<![\ud800-\udbff])[\udc00-\udfff]/.test(s));

function text(name, v, allowEmpty = false) {
  if (typeof v !== 'string') throw new InvalidArgumentError(`${name} must be a string, not ${typeof v}`);
  if (!wellFormed(v)) throw new InvalidArgumentError(`${name} contains an unpaired surrogate and cannot be stored`);
  if (!allowEmpty && v.trim() === '') throw new InvalidArgumentError(`${name} must not be empty`);
  return v;
}

function attrValue(key, v) {
  if (typeof v === 'string') return text(`attribute '${key}'`, v, true);
  if (typeof v === 'boolean') return v;
  if (typeof v === 'number') {
    if (!Number.isFinite(v)) throw new InvalidArgumentError(`attribute '${key}' must be a finite number`);
    return v;
  }
  if (Array.isArray(v)) {
    return v.map((e) => {
      if (Array.isArray(e) || (e && typeof e === 'object')) throw new InvalidArgumentError(`attribute '${key}': arrays may not be nested`);
      return attrValue(key, e);
    });
  }
  throw new InvalidArgumentError(`attribute '${key}' must be a string, number, boolean or a flat array of those, not ${v === null ? 'null' : typeof v}`);
}

function attrs(a) {
  if (a === undefined || a === null) return null;
  if (typeof a !== 'object' || Array.isArray(a)) throw new InvalidArgumentError('attrs must be an object');
  const keys = Object.keys(a);
  if (keys.length === 0) return null;
  const out = {};
  for (const k of keys) {
    if (k === '') throw new InvalidArgumentError('attribute names must be non-empty');
    out[k] = attrValue(k, a[k]);
  }
  return out;
}

const snake = (k) => k.replace(/[A-Z]/g, (c) => `_${c.toLowerCase()}`);
const snakeKeys = (o) => Object.fromEntries(Object.entries(o).filter(([, v]) => v !== undefined).map(([k, v]) => [snake(k), v]));
const camelKeys = (o) => Object.fromEntries(Object.entries(o).map(([k, v]) => [k.replace(/_([a-z])/g, (_, c) => c.toUpperCase()), v]));
const REMOTE_KEYS = { queryPrefix: 'query_prefix', documentPrefix: 'document_prefix', allowInsecureHttp: 'allow_insecure_http' };
function remoteOptions(name, v) {
  if (typeof v !== 'object' || v === null || Array.isArray(v)) throw new InvalidArgumentError(`${name} must be an object`);
  const out = {};
  for (const [k, x] of Object.entries(v)) if (x !== undefined) out[REMOTE_KEYS[k] || k] = x;
  return out;
}
function openOptions(o) {
  const out = {};
  for (const [k, v] of Object.entries(o || {})) {
    if (v === undefined) continue;
    if (k === 'ollama' || k === 'apiEmbedder') out[snake(k)] = remoteOptions(k, v);
    else if (k === 'chunking' || k === 'queryCache') out[snake(k)] = snakeKeys(v);
    else out[snake(k)] = v;
  }
  return out;
}

function positiveInt(name, v) {
  if (!Number.isInteger(v) || v < 1) throw new InvalidArgumentError(`${name} must be a positive integer`);
  return v;
}

/**
 * Run a long native call with progress reports and an AbortSignal. run is given
 * the job number to send with the call (undefined when neither is wanted).
 */
async function withJob({ onProgress, signal } = {}, run) {
  if (onProgress !== undefined && typeof onProgress !== 'function') throw new InvalidArgumentError('onProgress must be a function');
  if (signal !== undefined && typeof signal?.addEventListener !== 'function') throw new InvalidArgumentError('signal must be an AbortSignal');
  if (!onProgress && !signal) return run(undefined);
  if (signal?.aborted) throw new CancelledError('cancelled before it started');
  const { job } = native.call('job_start', {});
  const cancel = () => native.call('job_cancel', { job });
  let seen = 0;
  let failed;
  const report = () => {
    if (!onProgress || failed) return;
    const { done, total, seq } = native.call('job_status', { job });
    if (seq === seen) return;
    seen = seq;
    try { onProgress({ done, total }); } catch (e) { failed = { error: e }; cancel(); }
  };
  const timer = onProgress ? setInterval(report, 50) : undefined;
  signal?.addEventListener('abort', cancel, { once: true });
  try {
    const result = await run(job);
    report();
    if (failed) throw failed.error;
    return result;
  } catch (e) {
    throw failed ? failed.error : e;
  } finally {
    clearInterval(timer);
    signal?.removeEventListener('abort', cancel);
    native.call('job_end', { job });
  }
}

const closer = new FinalizationRegistry((handle) => {
  try { native.call('close', { handle }); } catch (_) { /* finalizers must not throw */ }
});

// Passed to the library as they are (it checks the values), named in snake case.
const SEARCH_EXTRA = ['offset', 'explain', 'withoutRelevance', 'vectorWeight', 'phoneticWeight', 'rrfK', 'identBoost', 'fuseByDocument', 'groupFiles', 'minMaxAlpha'];
const RETRIEVE_EXTRA = ['vectorWeight', 'phoneticWeight', 'rrfK', 'identBoost', 'fuseByDocument', 'groupFiles', 'minMaxAlpha', 'maxPassages', 'candidates', 'duplicateThreshold', 'passageWords', 'relativeFloor', 'emptyBelow', 'floorFrom', 'sentenceTrim', 'sentenceRank', 'maxSentences', 'fileTerms', 'tailWords'];
const pick = (o, names) => snakeKeys(Object.fromEntries(names.map((k) => [k, o[k]])));

function hit(h) {
  if (h.chunks) h.chunks = h.chunks.map(camelKeys);
  if (h.signals) h.signals = camelKeys(h.signals);
  return h;
}

const strings = (name, v) => {
  if (!Array.isArray(v)) throw new InvalidArgumentError(`${name} must be an array of strings`);
  return v.map((s) => text(name, s));
};

function folderOptions({ attrs: a, maxNew, ref, cacheDir } = {}) {
  return snakeKeys({ attrs: attrs(a) || undefined, maxNew, ref, cacheDir: cacheDir === undefined ? undefined : path.resolve(cacheDir) });
}

const report = ({ path: p, ...r }) => (p ? { ...r, path: p } : r);

class Database {
  constructor(file = ':memory:', options = {}) {
    let p = file instanceof URL ? require('node:url').fileURLToPath(file) : file;
    if (typeof p !== 'string') throw new InvalidArgumentError('path must be a string or file URL');
    if (!p.trim()) throw new InvalidArgumentError('path must not be empty (use ":memory:" for an in-memory index)');
    if (p !== ':memory:') {
      if (p.startsWith('~')) p = path.join(os.homedir(), p.slice(1));
      p = path.resolve(p);
    }
    this._h = native.call('open', { path: p, options: openOptions(options) }).handle;
    this._token = {};
    closer.register(this, this._h, this._token);
  }

  _handle() {
    if (this._h === null) throw new ClosedError('database is closed');
    return this._h;
  }

  add(id, body, a) {
    native.call('add', { handle: this._handle(), id: text('id', id), text: text('text', body), attrs: attrs(a) });
  }

  /** Store many documents at once, all or nothing. Items: [id, text], [id, text, attrs] or {id, text, attrs}. */
  addMany(docs) {
    const batch = this._batch(docs);
    if (batch.length === 0) return 0;
    return native.call('add_many', { handle: this._handle(), docs: batch });
  }

  /** addMany on another thread: a large batch takes seconds to embed, which would stall the event loop. */
  async addManyAsync(docs, options) {
    const batch = this._batch(docs);
    if (batch.length === 0) return 0;
    return withJob(options, (job) => native.callAsync('add_many', { handle: this._handle(), docs: batch, ...(job && { job }) }));
  }

  _batch(docs) {
    const batch = [];
    let i = 0;
    for (const d of docs) {
      let id, body, a;
      if (Array.isArray(d) && (d.length === 2 || d.length === 3)) [id, body, a] = d;
      else if (d && typeof d === 'object' && !Array.isArray(d)) {
        const unknown = Object.keys(d).filter((k) => !['id', 'text', 'attrs'].includes(k));
        if (unknown.length) throw new InvalidArgumentError(`document ${i}: unknown keys ${unknown.join(', ')}`);
        ({ id, text: body, attrs: a } = d);
      } else throw new InvalidArgumentError(`document ${i} must be [id, text], [id, text, attrs] or {id, text, attrs}`);
      batch.push({ id: text(`document ${i}: id`, id), text: text(`document ${i} ('${id}'): text`, body), attrs: attrs(a) });
      i++;
    }
    return batch;
  }

  /**
   * Read a PDF or text file, cut it into passages and store them all at once. Each passage keeps
   * `source` and (for a PDF) `page` as attributes. Returns how many passages were stored.
   */
  addFile(filePath, options) { return native.call('add_file', this._fileArgs(filePath, options)); }

  /** addFile on another thread. */
  async addFileAsync(filePath, options) {
    const args = this._fileArgs(filePath, options);
    return withJob(options, (job) => native.callAsync('add_file', { ...args, ...(job && { job }) }));
  }

  _fileArgs(filePath, { id, attrs: a, source, root, replaceDocument, maxNew } = {}) {
    const options = snakeKeys({ source, root: root === undefined ? undefined : path.resolve(root), replaceDocument, maxNew });
    const args = { handle: this._handle(), path: text('path', String(filePath)), attrs: attrs(a), options };
    if (id !== undefined) args.id = text('id', id);
    return args;
  }

  delete(id) { native.call('delete', { handle: this._handle(), id: text('id', id) }); }

  get(id) { return native.call('get', { handle: this._handle(), id: text('id', id) }); }

  _call(method, args, opts) {
    return native.call(method, { handle: this._handle(), ...args, ...(opts && { options: opts }) });
  }

  async _long(method, args, opts, job) {
    const all = { handle: this._handle(), ...args, options: opts };
    return withJob(job, (j) => native.callAsync(method, { ...all, ...(j && { job: j }) }));
  }

  /** Index every text file and PDF of a folder; running it again picks up changes. */
  addDir(dir, options) { return report(this._call('add_dir', { path: text('path', String(dir)) }, folderOptions(options))); }

  /** addDir off the event loop. */
  async addDirAsync(dir, options = {}) {
    return report(await this._long('add_dir', { path: text('path', String(dir)) }, folderOptions(options), options));
  }

  /**
   * Index a git repository or a bucket, off the event loop. Your installed git, aws, gsutil or
   * azcopy copies it with your own login: never pass an address taken from untrusted text.
   */
  async addUrl(address, options = {}) {
    return report(await this._long('add_url', { path: text('address', address) }, folderOptions(options), options));
  }

  /** Remove every document in ids, all in one step. */
  removeMany(ids) { this._call('remove_many', { ids: strings('ids', ids) }); }

  /** Remove every document whose id starts with prefix. Returns how many. */
  removePrefix(prefix) { return this._call('remove_prefix', { prefix: text('prefix', prefix) }); }

  /** Stored ids that start with prefix. */
  ids(prefix = '') { return this._call('ids', { prefix: text('prefix', prefix, true) }); }

  /** How many passages a document is stored as. */
  passages(id) { return this._call('passages', { id: text('id', id) }); }

  /** The folder or file that was asked to be indexed when this id was stored. */
  indexedRoot(id) { return this._call('indexed_root', { id: text('id', id) }); }

  /** Lines of a stored document or file. */
  read(id, { startLine, endLine, page, maxTokens } = {}) {
    return camelKeys(this._call('read', { id: text('id', id) }, snakeKeys({ startLine, endLine, page, maxTokens })));
  }

  /** {count, semantic, stale, checked}: stale of checked long documents were stored before passages. */
  status(sample = 0) {
    const { lacks_sentence_vectors: _, ...s } = this._call('status', { top_k: sample });
    return s;
  }

  /** Words of the index that start with prefix. */
  suggest(prefix, n = 10) { return this._call('suggest', { prefix: text('prefix', prefix), top_k: positiveInt('n', n) }); }

  /** Value counts of attributes over every document: {field: [{value, count}]}. */
  facets(fields, topK = 10) { return this._call('facets', { fields: strings('fields', fields), top_k: positiveInt('topK', topK) }); }

  /** search plus value counts over all the matching documents: {results, facets}. */
  searchFacets(query, fields, o = {}) {
    const { handle, options } = this._searchArgs(query, o);
    const r = native.call('search_facets', { handle, query, fields: strings('fields', fields), top_k: o.topK === undefined ? 10 : positiveInt('topK', o.topK), options });
    return { results: r.results.map(hit), facets: r.facets };
  }

  _searchArgs(query, o = {}) {
    const options = {};
    if (o.limit !== undefined) options.limit = positiveInt('limit', o.limit);
    if (o.sort !== undefined) {
      options.sort = text('sort', o.sort);
      options.desc = Boolean(o.desc);
    }
    if (o.minRelevance !== undefined) {
      if (typeof o.minRelevance !== 'number' || !(o.minRelevance >= 0 && o.minRelevance <= 1)) throw new InvalidArgumentError('minRelevance must be a number between 0 and 1');
      if (o.minRelevance > 0) options.min_relevance = o.minRelevance;
    }
    if (o.filter) options.filter = o.filter;
    Object.assign(options, pick(o, SEARCH_EXTRA));
    return { handle: this._handle(), query: text('query', query), options };
  }

  search(query, o) { return native.call('search', this._searchArgs(query, o)).map(hit); }

  async searchAsync(query, o) { return (await native.callAsync('search', this._searchArgs(query, o))).map(hit); }

  _retrieveArgs(query, o = {}) {
    const options = {
      max_tokens: o.maxTokens === undefined ? 2000 : positiveInt('maxTokens', o.maxTokens),
      diversity: o.diversity === undefined ? 0.5 : o.diversity,
    };
    if (typeof options.diversity !== 'number' || !(options.diversity >= 0 && options.diversity <= 1)) throw new InvalidArgumentError('diversity must be a number between 0 and 1');
    if (o.minRelevance !== undefined) {
      if (typeof o.minRelevance !== 'number' || Number.isNaN(o.minRelevance) || o.minRelevance > 1) throw new InvalidArgumentError('minRelevance must be a number up to 1');
      if (o.minRelevance !== 0) options.min_relevance = o.minRelevance;
    }
    if (o.maxPerSource !== undefined) {
      if (!Number.isSafeInteger(o.maxPerSource)) throw new InvalidArgumentError('maxPerSource must be an integer');
      if (o.maxPerSource !== 0) options.max_per_source = o.maxPerSource;
    }
    if (o.filter) options.filter = o.filter;
    Object.assign(options, pick(o, RETRIEVE_EXTRA));
    return { handle: this._handle(), query: text('query', query), options };
  }

  retrieve(query, o) { return native.call('retrieve', this._retrieveArgs(query, o)); }

  retrieveAsync(query, o) { return native.callAsync('retrieve', this._retrieveArgs(query, o)); }

  get size() { return native.call('count', { handle: this._handle() }); }

  get semantic() { return native.call('semantic', { handle: this._handle() }); }

  get closed() { return this._h === null; }

  close() {
    const h = this._h;
    this._h = null;
    if (h !== null) {
      closer.unregister(this._token);
      native.call('close', { handle: h });
    }
  }
}

function open(file, options) { return new Database(file, options); }

// ---- Named collections: index(), search(), read(), remove() ----

let config = {};

/** Refuses an option name that is not in names, so that a typo is not silently ignored. */
function options(what, o, names) {
  if (typeof o !== 'object' || o === null || Array.isArray(o)) throw new InvalidArgumentError(`${what}() takes one object`);
  const out = {};
  for (const [k, v] of Object.entries(o)) {
    if (!names.includes(k)) throw new InvalidArgumentError(`${what}(): unknown option "${k}"; it takes ${names.join(', ')}`);
    if (v !== undefined) out[k] = v;
  }
  return out;
}

const API_NAMES = ['url', 'model', 'queryPrefix', 'documentPrefix', 'allowInsecureHttp'];

/**
 * Where collections live and which model reads them:
 * { dir, embedder: 'ollama' | 'keyword' } or { dir, apiEmbedder: { model, url } }.
 */
function configure(o = {}) {
  const next = options('configure', o, ['dir', 'embedder', 'apiEmbedder', 'requireSemantic']);
  if (next.requireSemantic !== undefined) {
    if (typeof next.requireSemantic !== 'boolean') throw new InvalidArgumentError('requireSemantic must be a boolean');
    next.require_semantic = next.requireSemantic;
    delete next.requireSemantic;
  }
  if (next.dir !== undefined) next.dir = path.resolve(text('dir', next.dir));
  if (next.apiEmbedder !== undefined) {
    if (next.embedder !== undefined) throw new InvalidArgumentError('configure(): give either embedder or apiEmbedder, not both');
    const api = options('configure apiEmbedder', next.apiEmbedder, API_NAMES);
    text('apiEmbedder.model', api.model);
    next.api_embedder = remoteOptions('apiEmbedder', api);
    delete next.apiEmbedder;
  }
  config = next;
}

const SNAKE = { minRelevance: 'min_relevance', maxPerSource: 'max_per_source', topK: 'top_k', contextBudget: 'context_budget', startLine: 'start_line', endLine: 'end_line', maxTokens: 'max_tokens' };

async function collectionCall(method, o, job) {
  const args = { ...config };
  for (const [k, v] of Object.entries(o)) args[SNAKE[k] || k] = v;
  text('collection', args.collection);
  return native.callAsync(method, { options: args, ...(job && { job }) });
}

const isPlainObject = (v) => v !== null && typeof v === 'object' &&
  (Object.getPrototypeOf(v) === null || Object.getPrototypeOf(Object.getPrototypeOf(v)) === null);

/**
 * Metadata as LangChain's splitters and loaders write it: a nested object becomes
 * dotted names (loc.lines.from), and null and undefined values are left out.
 */
function flatten(md, prefix = '', out = {}, depth = 0) {
  if (!isPlainObject(md)) return md;
  if (depth > 8) throw new InvalidArgumentError(`metadata '${prefix.slice(0, -1)}' is nested too deeply`);
  for (const [k, v] of Object.entries(md)) {
    if (v === null || v === undefined) continue;
    if (isPlainObject(v)) flatten(v, `${prefix}${k}.`, out, depth + 1);
    else if (Object.hasOwn(out, prefix + k)) throw new InvalidArgumentError(`metadata '${prefix}${k}' is given twice`);
    else out[prefix + k] = v;
  }
  return out;
}

async function index(o) {
  const { onProgress, signal, ...a } = options('index', o, ['collection', 'path', 'ref', 'documents', 'metadata', 'onProgress', 'signal']);
  if (a.ref !== undefined) text('ref', a.ref);
  if (a.metadata !== undefined) a.metadata = attrs(flatten(a.metadata)) || undefined;
  if (a.documents !== undefined) {
    a.documents = Array.from(a.documents, (d, i) => {
      const doc = options(`index documents[${i}]`, d, ['id', 'text', 'metadata']);
      const out = { id: text(`documents[${i}].id`, doc.id), text: text(`documents[${i}] ('${doc.id}'): text`, doc.text) };
      const md = attrs(flatten(doc.metadata));
      if (md) out.metadata = md;
      return out;
    });
  }
  return withJob({ onProgress, signal }, (job) => collectionCall('collection_index', a, job));
}

async function search(o) {
  const a = options('search', o, ['collection', 'query', 'mode', 'topK', 'filters', 'contextBudget', 'minRelevance', 'maxPerSource']);
  text('query', a.query);
  if (a.topK !== undefined) positiveInt('topK', a.topK);
  if (a.contextBudget !== undefined) positiveInt('contextBudget', a.contextBudget);
  if (a.minRelevance !== undefined && !Number.isFinite(a.minRelevance)) throw new InvalidArgumentError('minRelevance must be a number');
  if (a.maxPerSource !== undefined && !Number.isSafeInteger(a.maxPerSource)) throw new InvalidArgumentError('maxPerSource must be an integer');
  const r = await collectionCall('collection_search', a);
  r.sources = r.sources.map(({ start_line: startLine, end_line: endLine, ...s }) => ({ ...s, startLine, endLine }));
  return r;
}

async function read(o) {
  const { file, ...a } = options('read', o, ['collection', 'file', 'id', 'startLine', 'endLine', 'page', 'maxTokens']);
  if ((file === undefined) === (a.id === undefined)) throw new InvalidArgumentError('read() needs file or id, not both');
  if (file !== undefined) a.id = file;
  const { start_line: startLine, end_line: endLine, ...span } = await collectionCall('collection_read', a);
  return { ...span, startLine, endLine };
}

async function remove(o) {
  const { file, ...a } = options('remove', o, ['collection', 'path', 'file', 'id']);
  if (file !== undefined && a.path !== undefined) throw new InvalidArgumentError('remove() takes path or file, not both');
  if (file !== undefined) a.path = file; // the name read() uses
  return collectionCall('collection_remove', a);
}

/** What a collection holds: {ids, count, semantic, stale, checked}. */
async function status(o) {
  const { prefix, ...a } = options('status', o, ['collection', 'prefix']);
  if (prefix !== undefined) a.id = text('prefix', prefix, true);
  return collectionCall('collection_status', a);
}

// Each running dashboard keeps the process alive until it is closed.
const dashboards = new Set();
// The close() under way, if any: ui() waits for it, so that a dashboard is never started into a shutdown.
let closing = null;

/**
 * Start the dashboard over the collections (as configure() set them) and return {url, close()}.
 * It listens on 127.0.0.1 only and loads nothing from the internet. url holds the
 * secret that signs a browser in.
 */
async function ui(o = {}) {
  const { port } = options('ui', o, ['port']);
  while (closing) await closing.catch(() => {});
  const { handle, url } = native.call('ui_start', { options: { ...config, ...(port !== undefined && { port }) } });
  const dashboard = { alive: setInterval(() => {}, 1 << 30) };
  dashboards.add(dashboard);
  const end = () => { clearInterval(dashboard.alive); dashboards.delete(dashboard); };
  dashboard.end = end;
  return { url, close() { end(); native.call('ui_stop', { options: { handle } }); } };
}

/** Close every collection opened by the functions above, and every dashboard. */
async function close() {
  for (const d of dashboards) d.end();
  const done = native.callAsync('collection_close', {});
  closing = done;
  try {
    return await done;
  } finally {
    if (closing === done) closing = null;
  }
}

/** Merge the segments of an index that is not open: {before, after}. */
function compact(file) { return native.call('compact', { path: path.resolve(text('path', file)) }); }

/** Convert an index of an older release, keeping a backup. */
function migrate(file, embedder = '') {
  return camelKeys(native.call('migrate', { path: path.resolve(text('path', file)), options: { embedder } }));
}

const dirOption = (dir) => (dir === undefined ? {} : { dir: path.resolve(text('dir', dir)) });

/** The embedding models and rerankers that can be run, and which are installed. */
function models(dir) {
  return native.call('models', { options: dirOption(dir) }).map(({ size_mb: sizeMb, ...m }) => ({ ...m, sizeMb }));
}

/** Download a model or reranker into ~/.zenith/models (or dir): {path}. */
async function pullModel(id, dir) {
  return native.callAsync('pull_model', { id: text('id', id), options: dirOption(dir) });
}

/**
 * Downloads what GPU indexing needs (Windows x64, about 280 MB, once). Models
 * opened afterwards index on the graphics card.
 */
async function setupGpu() {
  return native.callAsync('gpu_setup', {});
}

// Written one by one: `import { NotFoundError } from "zenith-search"` only finds
// names that Node can read without running this file.
module.exports = {
  configure, index, search, read, remove, close, open, Database, setupGpu,
};
module.exports.status = status;
module.exports.ui = ui;
module.exports.compact = compact;
module.exports.migrate = migrate;
module.exports.models = models;
module.exports.pullModel = pullModel;
module.exports.libraryInfo = native.libraryInfo;
module.exports.ABI_VERSION = native.ABI_VERSION;
module.exports.ZenithError = errors.ZenithError;
module.exports.InvalidArgumentError = errors.InvalidArgumentError;
module.exports.NotFoundError = errors.NotFoundError;
module.exports.ClosedError = errors.ClosedError;
module.exports.LockedError = errors.LockedError;
module.exports.SemanticUnavailableError = errors.SemanticUnavailableError;
module.exports.EmbedderMismatchError = errors.EmbedderMismatchError;
module.exports.IncompatibleVersionError = errors.IncompatibleVersionError;
module.exports.IndexFullError = errors.IndexFullError;
module.exports.EmbeddingError = errors.EmbeddingError;
module.exports.LibraryError = errors.LibraryError;
module.exports.CancelledError = errors.CancelledError;
module.exports.CorruptIndexError = errors.CorruptIndexError;
module.exports.UnreadableFileError = errors.UnreadableFileError;
module.exports.ReadOnlyError = errors.ReadOnlyError;
