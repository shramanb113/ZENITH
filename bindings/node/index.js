'use strict';
const path = require('node:path');
const os = require('node:os');
const native = require('./native');
const errors = require('./errors');
const { InvalidArgumentError, ClosedError } = errors;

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
      batch.push({ id: text('id', id), text: text('text', body), attrs: attrs(a) });
      i++;
    }
    if (batch.length === 0) return 0;
    return native.call('add_many', { handle: this._handle(), docs: batch });
  }

  /**
   * Read a PDF or text file, cut it into passages and store them all at once. Each passage keeps
   * `source` and (for a PDF) `page` as attributes. Returns how many passages were stored.
   */
  addFile(filePath, { id, attrs: a } = {}) {
    const args = { handle: this._handle(), path: text('path', String(filePath)), attrs: attrs(a) };
    if (id !== undefined) args.id = text('id', id);
    return native.call('add_file', args);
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

module.exports = {
  open, Database, libraryInfo: native.libraryInfo, ABI_VERSION: native.ABI_VERSION,
  ...errors,
};
