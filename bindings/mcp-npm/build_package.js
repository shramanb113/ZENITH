'use strict';
// Packs the two npm tarballs of the MCP server for one platform and tries them
// together in a clean global prefix:
//   node build_package.js --bin <path> --plat win32-x64 [--notices <path>]
//
//   dist/zenith-search-mcp-<plat>-<version>.tgz   the program (@zenith-search/mcp-<plat>)
//   dist/zenith-search-mcp-<version>.tgz          the launcher (@zenith-search/mcp)
//
// The same shape as ../node/build_package.js: the main package lists one
// optional dependency per platform and npm installs only the matching one.
const { execFileSync } = require('node:child_process');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');

const PLATFORMS = {
  'linux-x64': { os: 'linux', cpu: 'x64', libc: 'glibc' },
  'win32-x64': { os: 'win32', cpu: 'x64' },
  'darwin-arm64': { os: 'darwin', cpu: 'arm64' },
  'darwin-x64': { os: 'darwin', cpu: 'x64' },
};

const optional = (n) => { const i = process.argv.indexOf(`--${n}`); return i < 0 ? undefined : process.argv[i + 1]; };
const arg = (n) => { const v = optional(n); if (!v) throw new Error(`--${n} is required`); return v; };
const bin = path.resolve(arg('bin'));
const plat = arg('plat');
const target = PLATFORMS[plat];
if (!target) throw new Error(`unknown platform ${plat}; expected one of ${Object.keys(PLATFORMS).join(', ')}`);
if (!fs.existsSync(bin)) throw new Error(`no program at ${bin}`);

const shell = process.platform === 'win32';
const quote = (s) => (shell ? `"${s}"` : s);
const root = path.join(__dirname, '..', '..');
const base = require('./package.json');
const dist = path.join(__dirname, 'dist');
const work = fs.mkdtempSync(path.join(os.tmpdir(), 'zen-mcp-'));
const json = (file, value) => fs.writeFileSync(file, `${JSON.stringify(value, null, 2)}\n`);
const exe = target.os === 'win32' ? 'zenith-mcp.exe' : 'zenith-mcp';

function pack(dir) {
  const out = execFileSync('npm', ['pack', '--json', '--silent', '--pack-destination', quote(dist)], { cwd: dir, shell }).toString();
  const file = path.join(dist, JSON.parse(out)[0].filename.replace('@', '').replace('/', '-'));
  console.log('packed', path.basename(file));
  return file;
}

function platformPackage() {
  const dir = path.join(work, 'platform');
  fs.mkdirSync(dir);
  fs.copyFileSync(bin, path.join(dir, exe));
  fs.chmodSync(path.join(dir, exe), 0o755);
  fs.copyFileSync(path.join(root, 'LICENSE'), path.join(dir, 'LICENSE'));
  const notices = path.join(dir, 'THIRD_PARTY_NOTICES.txt');
  if (optional('notices')) {
    fs.copyFileSync(path.resolve(optional('notices')), notices);
  } else {
    execFileSync('go', ['run', './scripts/notices', '-pkg', './cmd/zenith-mcp', '-o', quote(notices)], { cwd: root, shell, stdio: 'inherit' });
  }
  fs.writeFileSync(path.join(dir, 'README.md'), `# @zenith-search/mcp-${plat}\n\nThe ZENITH MCP server for ${plat}. Install \`@zenith-search/mcp\`, which pulls this in.\n`);
  json(path.join(dir, 'package.json'), {
    name: `@zenith-search/mcp-${plat}`,
    version: base.version,
    description: `ZENITH MCP server for ${plat}.`,
    license: base.license,
    repository: base.repository,
    os: [target.os],
    cpu: [target.cpu],
    ...(target.libc ? { libc: [target.libc] } : {}),
    files: [exe, 'THIRD_PARTY_NOTICES.txt'],
    publishConfig: { access: 'public' },
  });
  return pack(dir);
}

function mainPackage() {
  const dir = path.join(work, 'main');
  fs.mkdirSync(dir);
  for (const f of base.files) fs.copyFileSync(path.join(__dirname, f), path.join(dir, f));
  fs.copyFileSync(path.join(root, 'LICENSE'), path.join(dir, 'LICENSE'));
  const { scripts, ...rest } = base;
  json(path.join(dir, 'package.json'), {
    ...rest,
    optionalDependencies: Object.fromEntries(Object.keys(PLATFORMS).map((p) => [`@zenith-search/mcp-${p}`, base.version])),
  });
  return pack(dir);
}

function smoke(tarballs) {
  const prefix = path.join(work, 'prefix');
  // The other platform packages may not be published; npm skips optional
  // dependencies it cannot get.
  execFileSync('npm', ['install', '-g', '--prefix', quote(prefix), '--no-audit', '--no-fund', ...tarballs.map(quote)], { shell, stdio: 'inherit' });
  const shim = shell ? path.join(prefix, 'zenith-mcp.cmd') : path.join(prefix, 'bin', 'zenith-mcp');
  const said = execFileSync(quote(shim), ['--version'], { shell }).toString().trim();
  if (said !== `zenith-mcp ${base.version}`) throw new Error(`installed program says "${said}", want version ${base.version}`);
  console.log('smoke ok:', said);
}

fs.mkdirSync(dist, { recursive: true });
try {
  smoke([platformPackage(), mainPackage()]);
} finally {
  fs.rmSync(work, { recursive: true, force: true, maxRetries: 5, retryDelay: 200 });
}
