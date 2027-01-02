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

const OPEN_KEYS = { bm25Only: 'bm25_only', requireSemantic: 'require_semantic', apiEmbedder: 'api_embedder' };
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
    if (k === 'ollama' || k === 'apiEmbedder') {
      if (v !== undefined) out[OPEN_KEYS[k] || k] = remoteOptions(k, v);
    } else out[OPEN_KEYS[k] || k] = v;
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

  _fileArgs(filePath, { id, attrs: a } = {}) {
    const args = { handle: this._handle(), path: text('path', String(filePath)), attrs: attrs(a) };
    if (id !== undefined) args.id = text('id', id);
    return args;
  }

  delete(id) { native.call('delete', { handle: this._handle(), id: text('id', id) }); }

  get(id) { return native.call('get', { handle: this._handle(), id: text('id', id) }); }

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
    return { handle: this._handle(), query: text('query', query), options };
  }

  search(query, o) { return native.call('search', this._searchArgs(query, o)); }

  searchAsync(query, o) { return native.callAsync('search', this._searchArgs(query, o)); }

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

/** Close every collection opened by the functions above. */
async function close() {
  return native.callAsync('collection_close', {});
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
