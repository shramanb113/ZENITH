'use strict';
const { test, after } = require('node:test');
const assert = require('node:assert');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { execFileSync } = require('node:child_process');
const { pathToFileURL } = require('node:url');
const zenith = require('..');

let hasGit = true;
try { execFileSync('git', ['--version']); } catch { hasGit = false; }

const home = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-home-'));
const up = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-repo-'));
zenith.configure({ dir: home, embedder: 'keyword' });
after(async () => {
  await zenith.close();
  fs.rmSync(home, { recursive: true, force: true });
  fs.rmSync(up, { recursive: true, force: true });
});

test('index a git address', { skip: !hasGit }, async () => {
  fs.writeFileSync(path.join(up, 'a.md'), 'the kettle boils water');
  for (const args of [['init', '--quiet'], ['add', '-A'], ['commit', '--quiet', '-m', 'one']]) {
    execFileSync('git', ['-c', 'user.name=t', '-c', 'user.email=t@example.invalid', '-c', 'commit.gpgsign=false', ...args], { cwd: up });
  }
  const address = pathToFileURL(up).href;
  const report = await zenith.index({ collection: 'repo', path: address });
  assert.strictEqual(report.added, 1);
  assert.ok(fs.existsSync(path.join(report.path, 'a.md')));
  assert.strictEqual((await zenith.index({ collection: 'repo', path: address })).unchanged, 1);
  await assert.rejects(zenith.index({ collection: 'repo', path: 'https://user:pw@example.invalid/x' }), zenith.InvalidArgumentError);
});
