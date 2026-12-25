'use strict';
const { test } = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const path = require('node:path');

// npm packs a LICENSE only if the package folder has one.
test('the package carries the repository licence', () => {
  const read = (...p) => fs.readFileSync(path.join(__dirname, ...p), 'utf8').replace(/\r\n/g, '\n');
  assert.strictEqual(read('..', 'LICENSE'), read('..', '..', '..', 'LICENSE'));
});
