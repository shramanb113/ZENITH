#!/usr/bin/env node
'use strict';
// Runs the zenith-mcp program that ships in the package for this platform.
const { spawn } = require('node:child_process');

const PLATFORMS = ['linux-x64', 'win32-x64', 'darwin-arm64', 'darwin-x64'];

function binaryFor(platform, arch, resolve = require.resolve) {
  const plat = `${platform}-${arch}`;
  if (!PLATFORMS.includes(plat)) {
    throw new Error(`zenith-mcp has no build for ${plat}; supported: ${PLATFORMS.join(', ')}`);
  }
  const pkg = `@zenith-search/mcp-${plat}`;
  try {
    return resolve(`${pkg}/zenith-mcp${platform === 'win32' ? '.exe' : ''}`);
  } catch {
    throw new Error(`${pkg} is not installed; reinstall @zenith-search/mcp without --omit=optional`);
  }
}

function main() {
  let bin;
  try {
    bin = binaryFor(process.platform, process.arch);
  } catch (err) {
    console.error(err.message);
    process.exit(1);
  }
  const child = spawn(bin, process.argv.slice(2), { stdio: 'inherit' });
  const signals = ['SIGINT', 'SIGTERM', 'SIGHUP'];
  for (const s of signals) process.on(s, () => child.kill(s));
  child.on('error', (err) => {
    console.error(`cannot run ${bin}: ${err.message}`);
    process.exit(1);
  });
  child.on('exit', (code, signal) => {
    if (signal) {
      for (const s of signals) process.removeAllListeners(s);
      process.kill(process.pid, signal);
    } else {
      process.exit(code);
    }
  });
}

module.exports = { binaryFor };
if (require.main === module) main();
