'use strict';
// Packs the npm package with a prebuilt library and smoke-tests the tarball in
// a clean project:  node build_package.js --lib <path> --plat win32-x64
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const arg = (n) => { const i = process.argv.indexOf(`--${n}`); if (i < 0) throw new Error(`--${n} is required`); return process.argv[i + 1]; };
const lib = path.resolve(arg('lib'));
const plat = arg('plat');
const run = (cmd, args, opts = {}) => execFileSync(cmd, args, { stdio: 'inherit', shell: process.platform === 'win32', ...opts });

const dest = path.join(__dirname, 'prebuilds', plat);
fs.rmSync(path.join(__dirname, 'prebuilds'), { recursive: true, force: true });
fs.mkdirSync(dest, { recursive: true });
fs.copyFileSync(lib, path.join(dest, path.basename(lib)));
let tarball;
try {
  const out = execFileSync('npm', ['pack', '--json', '--silent'], { cwd: __dirname, shell: process.platform === 'win32' }).toString();
  tarball = path.join(__dirname, JSON.parse(out)[0].filename);
} finally {
  fs.rmSync(path.join(__dirname, 'prebuilds'), { recursive: true, force: true });
}
console.log('packed', path.basename(tarball));

const tmp = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-npm-'));
fs.writeFileSync(path.join(tmp, 'package.json'), '{"name":"smoke","private":true}');
run('npm', ['install', '--no-audit', '--no-fund', tarball], { cwd: tmp });
const env = { ...process.env };
delete env.ZENITH_LIB;
fs.writeFileSync(path.join(tmp, 'smoke.js'), [
  "const z = require('zenith-search');",
  "const db = z.open(':memory:', { bm25Only: true });",
  "db.add('a', 'installed package works');",
  "if (db.search('installed')[0].id !== 'a') process.exit(1);",
  "console.log('smoke ok', z.libraryInfo());",
].join('\n'));
run('node', ['smoke.js'], { cwd: tmp, env });
fs.rmSync(tarball);
