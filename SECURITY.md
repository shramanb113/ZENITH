# Security

## Reporting a vulnerability

Please do not open a public issue. Use **Security → Report a vulnerability** on the
[repository page](https://github.com/shramanb113/ZENITH/security/advisories/new), which reaches the
maintainer privately. Include the version, your platform and the steps that reproduce it.

ZENITH has one maintainer. Expect a first answer within a week.

## Supported versions

Fixes go into the next release. Only the latest release is supported.

## What to know before you expose ZENITH

- The HTTP and gRPC servers listen on `127.0.0.1` by default. Listening anywhere else needs `--key`, or an
  explicit `--allow-unauthenticated`.
- Without `--key`, any program on the same machine can read and write the collections.
- The server speaks plain HTTP. Put a TLS proxy in front of it before it crosses a network.
- With `--embedder api`, document and query text is sent to the provider you name. The API key is sent over
  plain HTTP only to a loopback address, unless you pass `--embed-allow-insecure-http`.
- The MCP server reads folders only if you allow them with `--allow-dir`.
- Indexed text is stored unencrypted on disk.
- Release binaries are not code-signed or notarised.
