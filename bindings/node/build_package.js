'use strict';
// Packs the two npm tarballs for one platform and smoke-tests them together in
// a clean project:  node build_package.js --lib <path> --plat win32-x64
//
//   dist/zenith-search-<plat>-<version>.tgz   the native library (@zenith-search/<plat>)
//   dist/zenith-search-<version>.tgz          the JavaScript (zenith-search)
//
// The library is too big to ship all platforms in one package, so the main
// package lists one optional dependency per platform and npm installs only the
// matching one. The main tarball is the same whichever platform builds it.
// package.json in the repository stays free of optionalDependencies, so a
// checkout never tries to download packages that may not be published yet.
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const PLATFORMS = {
  'linux-x64': { os: 'linux', cpu: 'x64', libc: 'glibc', lib: 'libzenith.so' },
  'win32-x64': { os: 'win32', cpu: 'x64', lib: 'libzenith.dll' },
  'darwin-arm64': { os: 'darwin', cpu: 'arm64', lib: 'libzenith.dylib' },
  'darwin-x64': { os: 'darwin', cpu: 'x64', lib: 'libzenith.dylib' },
};

const arg = (n) => { const i = process.argv.indexOf(`--${n}`); if (i < 0 || !process.argv[i + 1]) throw new Error(`--${n} is required`); return process.argv[i + 1]; };
const lib = path.resolve(arg('lib'));
const plat = arg('plat');
const target = PLATFORMS[plat];
if (!target) throw new Error(`unknown platform ${plat}; expected one of ${Object.keys(PLATFORMS).join(', ')}`);
if (!fs.existsSync(lib)) throw new Error(`no library at ${lib}`);

const shell = process.platform === 'win32';
const quote = (s) => (shell ? `"${s}"` : s);
const root = path.join(__dirname, '..', '..');
const base = require('./package.json');
const dist = path.join(__dirname, 'dist');
const work = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-npm-'));
const json = (file, value) => fs.writeFileSync(file, `${JSON.stringify(value, null, 2)}\n`);

function pack(dir) {
  const out = execFileSync('npm', ['pack', '--json', '--silent', '--pack-destination', quote(dist)], { cwd: dir, shell }).toString();
  const file = path.join(dist, JSON.parse(out)[0].filename.replace('@', '').replace('/', '-'));
  console.log('packed', path.basename(file));
  return file;
}

function platformPackage() {
  const dir = path.join(work, 'platform');
  fs.mkdirSync(dir);
  // The loader looks for this file name, whatever the input was called.
  fs.copyFileSync(lib, path.join(dir, target.lib));
  fs.copyFileSync(path.join(root, 'LICENSE'), path.join(dir, 'LICENSE'));
  // What else is inside the library, and under which licences.
  execFileSync('go', ['run', './scripts/notices', '-o', quote(path.join(dir, 'THIRD_PARTY_NOTICES.txt'))], { cwd: root, shell, stdio: 'inherit' });
  fs.writeFileSync(path.join(dir, 'README.md'), `# @zenith-search/${plat}\n\nThe ZENITH native library for ${plat}. Install \`zenith-search\`, which pulls this in.\n`);
  json(path.join(dir, 'package.json'), {
    name: `@zenith-search/${plat}`,
    version: base.version,
    description: `ZENITH native library for ${plat}.`,
    license: base.license,
    repository: base.repository,
    os: [target.os],
    cpu: [target.cpu],
    ...(target.libc ? { libc: [target.libc] } : {}),
    files: [target.lib, 'THIRD_PARTY_NOTICES.txt'],
    publishConfig: { access: 'public' },
  });
  return pack(dir);
}

function mainPackage() {
  const dir = path.join(work, 'main');
  fs.mkdirSync(dir);
  const files = base.files.filter((f) => f !== 'prebuilds/');
  for (const f of files) fs.copyFileSync(path.join(__dirname, f), path.join(dir, f));
  fs.copyFileSync(path.join(root, 'LICENSE'), path.join(dir, 'LICENSE'));
  const { scripts, devDependencies, ...rest } = base;
  json(path.join(dir, 'package.json'), {
    ...rest,
    files,
    optionalDependencies: Object.fromEntries(Object.keys(PLATFORMS).map((p) => [`@zenith-search/${p}`, base.version])),
  });
  return pack(dir);
}

function smoke(tarballs) {
  const dir = path.join(work, 'smoke');
  fs.mkdirSync(dir);
  json(path.join(dir, 'package.json'), { name: 'smoke', private: true });
  // The other three platform packages are not available before publishing; npm
  // skips optional dependencies it cannot get.
  execFileSync('npm', ['install', '--no-audit', '--no-fund', ...tarballs.map(quote)], { cwd: dir, shell, stdio: 'inherit' });
  const env = { ...process.env };
  delete env.ZENITH_LIB;
  fs.writeFileSync(path.join(dir, 'smoke.js'), [
    "const z = require('zenith-search');",
    // requireSemantic: a package whose model or runtime is missing fails here.
    "const db = z.open(':memory:', { requireSemantic: true });",
    "db.add('a', 'Users cannot sign in after the certificate expired.');",
    "db.add('b', 'The cafeteria menu changes every Monday.');",
    "if (db.search('authentication failure')[0].id !== 'a') process.exit(1);",
    "console.log('smoke ok, semantic,', z.libraryInfo());",
  ].join('\n'));
  execFileSync(process.execPath, ['smoke.js'], { cwd: dir, env, stdio: 'inherit' });
}

fs.mkdirSync(dist, { recursive: true });
try {
  smoke([platformPackage(), mainPackage()]);
} finally {
  // Windows can still hold the loaded library for a moment.
  fs.rmSync(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
