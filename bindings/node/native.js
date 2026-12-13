'use strict';
// Loading and calling the native library. Nothing else touches the FFI.
const fs = require('node:fs');
const path = require('node:path');
const koffi = require('koffi');
const { BY_CODE, ZenithError, LibraryError, InvalidArgumentError } = require('./errors');

const ABI_VERSION = 1;

function libName() {
  if (process.platform === 'win32') return 'libzenith.dll';
  if (process.platform === 'darwin') return 'libzenith.dylib';
  return 'libzenith.so';
}

function candidates() {
  if (process.env.ZENITH_LIB) return [process.env.ZENITH_LIB];
  const plat = `${process.platform}-${process.arch}`;
  const list = [path.join(__dirname, 'prebuilds', plat, libName())];
  try {
    // optional per-platform package, e.g. @zenith-search/win32-x64
    list.push(path.join(path.dirname(require.resolve(`@zenith-search/${plat}/package.json`)), libName()));
  } catch (_) { /* not installed */ }
  return list;
}

let zcall = null;
let info = null;

function load() {
  if (zcall) return zcall;
  const tried = candidates();
  const found = tried.find((p) => fs.existsSync(p));
  if (!found) {
    throw new LibraryError(
      `Could not find ${libName()} for ${process.platform}-${process.arch}. Looked in: ${tried.join(', ')}. ` +
      'Reinstall the package, or set ZENITH_LIB to the library path.');
  }
  let lib;
  try {
    lib = koffi.load(found);
  } catch (e) {
    throw new LibraryError(`Found ${found} but could not load it (${e.message}). It may be built for a different platform than ${process.platform}-${process.arch}.`);
  }
  let free;
  try {
    free = lib.func('void zenith_free(void *p)');
    const reply = koffi.disposable('zenith_reply', 'str', free);
    zcall = lib.func('zenith_call', reply, ['str', 'str']);
  } catch (e) {
    throw new LibraryError(`${found} is not a ZENITH library (${e.message}).`);
  }
  const v = parse(zcall('version', '{}'));
  if (v.abi !== ABI_VERSION) {
    zcall = null;
    throw new LibraryError(`${found} speaks ABI ${v.abi} but this package needs ABI ${ABI_VERSION}; upgrade or reinstall so they match.`);
  }
  info = v;
  return zcall;
}

function encode(args) {
  try {
    return JSON.stringify(args, (k, v) => {
      if (typeof v === 'number' && !Number.isFinite(v)) throw new Error(`${k || 'value'} must be a finite number`);
      if (v === undefined || typeof v === 'function' || typeof v === 'symbol' || typeof v === 'bigint') {
        throw new Error(`${k || 'value'} has an unsupported type (${typeof v})`);
      }
      return v;
    });
  } catch (e) {
    throw new InvalidArgumentError(`argument cannot be sent to ZENITH: ${e.message}`);
  }
}

function parse(raw) {
  if (raw === null || raw === undefined) throw new LibraryError('the native library returned no reply');
  const reply = JSON.parse(raw);
  if (reply.ok) return reply.result;
  const Cls = BY_CODE[reply.code] || ZenithError;
  throw new Cls(reply.error || 'unknown error');
}

function call(method, args) {
  return parse(load()(method, encode(args)));
}

function callAsync(method, args) {
  const fn = load();
  const payload = encode(args);
  return new Promise((resolve, reject) => {
    fn.async(method, payload, (err, raw) => {
      if (err) return reject(new LibraryError(String(err)));
      try { resolve(parse(raw)); } catch (e) { reject(e); }
    });
  });
}

function libraryInfo() {
  load();
  return { ...info };
}

module.exports = { call, callAsync, libraryInfo, ABI_VERSION };
