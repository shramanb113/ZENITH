# Changelog

Every release is also on the [releases page](https://github.com/shramanb113/ZENITH/releases), with downloads.

## Unreleased

- Docs: runnable examples for indexing addresses, the dashboard, server collections, the Go client, MCP and every
  package method; the website, reference and READMEs cover the same.
- Fix: the Go client's search hits now carry `Relevance`, `Attrs` and `Text`, which the server already sent.
- New: the Python and Node packages now have what the library and CLI had: folders and addresses on a `Database`,
  explain, paging, ranking weights and every `Retrieve` option, facets, suggestions, listing and bulk removal, reading
  lines, the index options (reranker, chunking, read-only, caches), compact, migrate and listing or downloading models.
- New: the dashboard starts from code: `zenithui.Start` (Go), `zenith.ui()` (Python and Node). 127.0.0.1 only, and only with the link it returns.
- New in the MCP server: `list_documents`; `offset`, `sort` and `facets` on `search_collection`; and `index_address`,
  offered only with `--allow-remote`.
- New: index a git repository or a bucket by address: `zenith index https://github.com/owner/repo`
  (`--ref` picks a branch or tag), `s3://`, `gs://` or Azure blob storage. In Go it is `db.AddURL`; the Python and
  Node packages take the address as `path`. Your own git, aws, gsutil or azcopy copies it with your login; ZENITH
  never reads or stores a key. The MCP server fetches addresses only when started with
  `--allow-remote` (`zenith-mcp install --allow-remote` writes it into the client's settings).
- Fix: two downloads of the same model at once could spoil each other's file.
- Faster: `Retrieve` runs the model less, keyword and vector search do less work, and folders are embedded several
  files at once with the built-in model. The MCP server, `zenith serve` and the Python and Node packages now use the
  same on-disk vector cache as the CLI.
- Behaviour change: when a context is full, `Retrieve` now cuts passages after the third to 60 words, so more sources
  fit in the same budget. In Go, a negative `TailWords` turns it off. Code files also keep the passage the search
  ranked. An experimental `FileTerms` option (Go, off by default) ranks files by the rare words of a query.
- Fix: a crash on a background goroutine or in a server request is now returned as an error instead of ending the
  process.
- Fix: `zenith search` failed while an old journal was waiting to be imported.
- New: `zenith ui` opens a dashboard in your browser: ask a question of a collection, read the numbered
  passages with their file and lines, see the size of the answer beside the size of the cited files, and add
  folders. It listens on 127.0.0.1 only, and only the link it prints, holding a secret made for that run,
  lets a browser in. Built with [Gothic](https://github.com/metruzanca/gothic).
- Fix: a pasted error message or bug report with double quotes in it often found nothing. Quoted words are
  now a required phrase only in a one-line search with at most eight words outside the quotes; in a longer
  or multi-line query they are ordinary words.
- Fix: some malformed PDF files could hang or crash indexing. They are now refused or end with an error.
- Fix: 40-bit encrypted PDFs were read as noise, and pages using the `"` text operator lost their text.
- Fix: an empty filter condition (`{"year": {}}`) is now an error. It used to match every document with a
  number in that field. In JavaScript, `{ year: { gte: undefined } }` is such a condition. So is a range
  whose bounds are all `null`.
- Fix: a search with `Explain()` left out results that matched only by the beginning or sound of a word.
- Fix (Windows): while a file was being indexed, deleting or renaming it could fail with "used by another
  process". A program that saves by moving a new file over the old one can still be refused for that moment.
- Fixed: on Windows, two programs sharing an index (two agents, or an agent beside the dashboard) could fail a
  call with "Access is denied" while the other was closing it or saving a collection's details. They now wait.

## 0.3.2

- Faster: folders are indexed several files at once with Ollama or your own API key, and texts from
  different files share requests. A rate limit (429) now pauses every request, not only the one that hit it.
- New (Windows x64): indexing with the built-in model can run on a graphics card. `zenith gpu setup`,
  `npx zenith-mcp gpu-setup`, `setupGpu()` (Node) or `zenith.setup_gpu()` (Python) downloads about 280 MB once.
  Searches stay on the CPU. `ZENITH_GPU_DIR=off` turns it off.
- Faster (MCP): `index_folder` answers as soon as the files can be searched; sentence vectors follow in the
  background. In Go: `zenith.ContextWithoutSentenceVectors`.
- Better: `Retrieve` with one passage per source (the default) ranks each file once, so a long file no
  longer pushes other files out. On our code test set it found more of the right files
  ([measurements](design/EVAL.md)). It also returns more sources, so more text, within the same budget.
  `Search` is unchanged. Set `MaxPerSource` above 1, or negative, for the old candidate selection.
- Fix: on a newly built index, relevance scores could differ from one run to the next.
- Fix: a graphics card library that will not load now falls back to the CPU instead of failing.
- New (Python): `zenith.langchain.ZenithRetriever`, a LangChain retriever that returns passages with their file,
  line or page. Install it with `pip install "zenith-search[langchain]"`. Thanks to @Phoenix0531-sudo.

## 0.3.1

- New: Word (`.docx`) files are read when indexing files and folders.
- New: `zenith search --json` prints the results as JSON.
- Fix: `zenith search --rerank` uses the default reranker model.
- Examples: four runnable Python scripts in `examples/python`.
- Fix: a filter with a key its operator does not read is now an error on every surface. It used to be
  ignored, so `{"op":"range","field":"price","lte":100}` returned every item (the bounds are `min` and `max`).
  A filter that carried extra keys and worked before is now refused.
- Fix: a keyword-only index no longer logs "semantic signal unavailable" on every search; it says so once, at open.
- Behaviour change (`@zenith-search/langchain`): searching a collection that nothing was added to now throws
  `NotFoundError`, as `zenith-search` does, instead of returning no documents.
- Docs: what ZENITH is for, a comparison with other tools (`reference/COMPARISON.md`), an agent example and
  Python and Go examples.

## 0.3.0

- New: `@zenith-search/ai-sdk` and `@zenith-search/mastra`, search tools for Vercel AI SDK and Mastra agents.
- Docs: a guide to using Ollama or your own API key (`reference/EMBEDDERS.md`) and a `.env.example`.
- Fix (`@zenith-search/langchain`): `zenithTool()` now type-checks when passed to `ToolNode`,
  `createReactAgent` or `createAgent`; a retriever without a collection is refused when it is made.

### Behaviour changes

- Building from source and using the Go module needs Go 1.26 or newer. Dependencies with known
  vulnerabilities were upgraded (`grpc`, `x/net`, `go-redis`, `compress`).
- `zenith compact` and `migrate` (and `zenith.Compact`) refuse an index that is open for writing.
  They and `doctor` also take the file as an argument.
- Commands that take no arguments now reject them.
- `status`, `ls`, `prune`, `rm`, `suggest` and `txn remove` fail on a missing index instead of creating one.
- `--embedder local` fails when the model cannot load instead of searching by keywords only.
- An index built without a model opens keyword-only, with a warning, where a model is now available.
  `WithRequireSemantic` refuses it.
- With `WithRequireSemantic` and your own embedder, a failed embedding is an error matching
  `ErrEmbedding`; the document is not stored without a vector.
- `Retrieve` scores relevance with a negative `MinRelevance` too, and rejects NaN.
- Opening a directory as an index is `ErrInvalidOption`.
- Node and Python: new error classes for damaged, unreadable and read-only, a `semantic` flag on
  collection results, `require_semantic`, one slow call no longer blocks other collections, names
  differing only in case are refused, a failed first `index` leaves no files, and
  `min_relevance` above 1 is rejected.
- HTTP: errors are JSON everywhere, including unknown routes (404), wrong methods (405) and refused
  requests (403). Rejected with 400 instead of accepted: data after the JSON body, negative or
  too-large `limit`, `min_semantic` outside -1..1, negative `max_tokens`, `min_relevance` above 1,
  `query` together with `queries`, Chroma `embeddings` of the wrong length. A damaged collection is
  500 `corrupt`; a disk error creating one is no longer 400. Collection results carry `semantic`.
- HTTP: `--metrics-addr` off loopback asks for the key, and a port already in use stops the start.
- gRPC: negative `limit` or `offset`, and part ids in `DeleteBatch`, are `INVALID_ARGUMENT`;
  `DeleteBatch` counts only documents that existed; a failing embedding server is `UNAVAILABLE`;
  `IndexPDF` answers `NOT_FOUND` or `PERMISSION_DENIED` without server paths.
- MCP: unknown arguments are rejected by every tool, a failed write leaves no empty collection, and
  keyword-only results say so.

### Fixes and additions

- Relevance with an embedding model that treats queries and documents differently (Ollama's
  `nomic-embed-text`, API models with prefixes) is now calibrated on query against document. Right
  answers no longer score near 0 or get dropped by `Retrieve`.
- `zenith recover` opens a damaged index from its write-ahead log.
- `zenith serve` finishes requests in progress before closing on shutdown, and large uploads are no
  longer cut off by the server's write timeout.
- Embedding API errors include the provider's own message (never the key or your text).

## 0.2.2

- Chroma: the Python client now connects (it did not in 0.2.1), and `update` works.
- Chroma: vector queries are answered from the embeddings sent with documents, so your own embedding
  function works.
- Relevance: naming the product in a question no longer lifts unrelated passages in larger collections.
- MCP: the tool descriptions name every filter operator.

## 0.2.1

- `go install` works, with `zenith-assets` to fetch the model.
- Indexing: copies of a file stored under another spelling of its path are removed; `.gitignore` handling fixed.
- Durability: an index whose manifest is missing is reported as damaged instead of opening empty; a damaged
  log record no longer hides the ones after it; indexes are locked by the operating system.
- Security: a server without a key answers no web page; downloaded models are checked against a SHA-256.
- Index rebuilds no longer block searches.
- Node and Python: indexing progress and cancel.
- New: `@zenith-search/langchain`, a LangChain.js retriever and LangGraph tool.

**Upgrading:** read the notes on the
[0.2.1 release](https://github.com/shramanb113/ZENITH/releases/tag/v0.2.1) first.

## 0.2.0 and 0.1.0

See the [releases page](https://github.com/shramanb113/ZENITH/releases).
