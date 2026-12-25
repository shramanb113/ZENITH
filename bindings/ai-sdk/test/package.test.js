import test from 'node:test';
import assert from 'node:assert';
import fs from 'node:fs';
import path from 'node:path';

// npm packs a LICENSE only if the package folder has one.
test('the package carries the repository licence', () => {
  const read = (...p) => fs.readFileSync(path.join(import.meta.dirname, ...p), 'utf8').replace(/\r\n/g, '\n');
  assert.strictEqual(read('..', 'LICENSE'), read('..', '..', '..', 'LICENSE'));
});
