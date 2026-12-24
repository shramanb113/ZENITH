// `import { search, NotFoundError } from 'zenith-search'` must work, not only require().
import { test } from 'node:test';
import assert from 'node:assert';
import * as zenith from '../index.js';

test('every export can be imported by name', () => {
  const missing = Object.keys(zenith.default).filter((name) => zenith[name] !== zenith.default[name]);
  assert.deepStrictEqual(missing, []);
});
