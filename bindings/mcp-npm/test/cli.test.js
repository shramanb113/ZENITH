'use strict';
const test = require('node:test');
const assert = require('node:assert');
const { binaryFor } = require('../cli.js');

const same = (id) => id;

test('each platform resolves to its own package', () => {
  assert.strictEqual(binaryFor('linux', 'x64', same), '@zenith-search/mcp-linux-x64/zenith-mcp');
  assert.strictEqual(binaryFor('win32', 'x64', same), '@zenith-search/mcp-win32-x64/zenith-mcp.exe');
  assert.strictEqual(binaryFor('darwin', 'arm64', same), '@zenith-search/mcp-darwin-arm64/zenith-mcp');
});

test('an unsupported platform names the supported ones', () => {
  assert.throws(() => binaryFor('linux', 'arm64', same), /linux-x64, win32-x64, darwin-arm64, darwin-x64/);
});

test('a missing platform package says how to fix it', () => {
  const missing = () => { throw new Error('MODULE_NOT_FOUND'); };
  assert.throws(() => binaryFor('linux', 'x64', missing), /@zenith-search\/mcp-linux-x64.*--omit=optional/s);
});
