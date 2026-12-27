# Publishing the Python and Node packages

The Node packages are on npm; the Python package is not on PyPI yet. Publishing is done by hand, signed in as the
package owner. A published version can never be re-uploaded, on either registry.

## Once

1. Create an account on [npmjs.com](https://www.npmjs.com), then a free
   organisation named `zenith-search` (the `@zenith-search/...` packages need it).
2. Create an account on [pypi.org](https://pypi.org) and an API token.

## Each release

1. Set the same new version in `bindings/node/package.json` and
   `bindings/python/pyproject.toml`, and merge it.
2. On GitHub, run the **bindings** workflow (a `v*` tag runs it too).
3. When all four platforms are green, download the four `libzenith-<platform>`
   artifacts into one folder, unzipped. It now holds four wheels, four platform
   tarballs and the main tarball `zenith-search-<version>.tgz`.
4. Publish to npm from that folder, the platform packages first. Replace
   `0.3.0` with the version:

```powershell
npm login
```

```powershell
Get-ChildItem -Recurse -Filter zenith-search-*-x64-0.3.0.tgz | ForEach-Object { npm publish $_.FullName --access public }
```

```powershell
Get-ChildItem -Recurse -Filter zenith-search-*-arm64-0.3.0.tgz | ForEach-Object { npm publish $_.FullName --access public }
```

```powershell
npm publish (Get-ChildItem -Recurse -Filter zenith-search-0.3.0.tgz | Select-Object -First 1).FullName --access public
```

   Then the LangChain package, which needs `zenith-search` to be there first. CI does not build it: publish it
   from a clone, at the same version (set it in `bindings/langchain/package.json`).

```powershell
npm publish ./bindings/langchain --access public
```

   The Vercel AI SDK and Mastra packages go the same way, from the same clone:

```powershell
npm publish ./bindings/ai-sdk --access public
```

```powershell
npm publish ./bindings/mastra --access public
```

5. Publish to PyPI: run the **pypi** workflow on GitHub with the release tag. PyPI needs a trusted publisher for it
   (owner `shramanb113`, repository `ZENITH`, workflow `pypi.yml`, environment `pypi`). Or upload by hand, which
   asks for a token:

```powershell
py -m pip install twine
```

```powershell
py -m twine upload (Get-ChildItem -Recurse -Filter *.whl).FullName
```

6. Check both in an empty folder: `npm install zenith-search` and
   `pip install zenith-search`. After the first PyPI release, remove the "not on
   PyPI yet" notes in `README.md`, `reference/SDK.md`, `reference/REFERENCE.md`
   and `llms.txt`.

## Not covered

Linux on ARM, Windows on ARM, musl Linux (Alpine), and glibc older than 2.35
(Ubuntu 22.04).

## The MCP server, `@zenith-search/mcp`

Its version is in `bindings/mcp-npm/package.json`, and the release tag must be that version with a `v` in front.

1. Run the **release** workflow by hand first: a dry run that publishes nothing.
2. Push the tag. The workflow attaches `zenith-mcp_*` downloads to the GitHub release.
3. Download the four `npm-mcp-<platform>` artifacts into one folder, unzipped, and publish from there, the platform
   packages first. Replace `0.3.0` with the version:

```powershell
Get-ChildItem -Recurse -Filter zenith-search-mcp-*-*-0.3.0.tgz | ForEach-Object { npm publish $_.FullName --access public }
```

```powershell
npm publish (Get-ChildItem -Recurse -Filter zenith-search-mcp-0.3.0.tgz | Select-Object -First 1).FullName --access public
```
