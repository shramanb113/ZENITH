# Open core: wide use now, a paid platform later

## Principle
Everything a developer needs to build with ZENITH on their own machine or servers stays MIT and free: the engine, `pkg/zenith`, the servers, `zenith-mcp`, `libzenith` and the language bindings. Nothing already released is ever moved behind a paywall.

## Where the paid layer fits (seams already in the code)
| Paid product | Seam it plugs into |
|---|---|
| Hosted ZENITH (managed collections, per-collection keys, quotas, billing) | `internal/serve/collections` and the HTTP API already have collections, keys and quotas; the hosted service is these plus tenancy and metering |
| Sync and backup of a local index to the cloud | the write-ahead log is a clean replication source |
| Team features: shared collections, SSO, audit, roles | auth interceptors in `internal/serve/server`, activity log |
| Premium models (multilingual, rerankers) served from the cloud | `embedding.Embedder` and `reranker` interfaces |
| Support and SLA for self-hosters | none needed |

## Rules that keep this honest
1. New enterprise-only code lives in a separate module (`zenith-cloud`) that imports the open one; the open repository never imports it.
2. The open core keeps a stable surface: `pkg/zenith`, the C ABI (`zenith_call` methods) and the HTTP routes. Cloud features add methods and routes, not breaking changes.
3. A feature moves to the paid tier only if it is operational (running it for someone) rather than capability (what search can do).

## Still to decide
MIT lets a large cloud vendor host ZENITH. If that becomes a risk before the hosted product exists, relicense only new versions (for example to a source-available licence for the server binaries) while keeping the library and bindings MIT.
