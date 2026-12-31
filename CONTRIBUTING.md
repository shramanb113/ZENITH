# Contributing to ZENITH

Thanks for looking. ZENITH is a small, single-maintainer project, so the goal of
this file is to make it cheap to get productive and cheap to get a change merged.

## Get running

You need Go 1.26 or newer and git. This much needs no C compiler:

```bash
git clone https://github.com/shramanb113/ZENITH && cd ZENITH
CGO_ENABLED=0 go build ./...
CGO_ENABLED=0 go test ./...        # keyword search only
```

Semantic search needs a C compiler (gcc or clang; on Windows, gcc from [MSYS2](https://www.msys2.org/)'s
UCRT64 environment) and the model and ONNX Runtime, which are downloaded once and not committed:

```bash
go run scripts/download_assets.go  # model + onnxruntime for your OS
CGO_ENABLED=1 go test ./...
CGO_ENABLED=1 go test -race ./internal/core/index/ ./internal/core/ann/ ./internal/core/segment/
```

In PowerShell, set the variable first: `$env:CGO_ENABLED=0; go test ./...`

Both modes run in CI. **The keyword-only build is a supported mode**, not a fallback that may break.

### Node, Python and the JavaScript adapters

They load `libzenith`, built from this checkout (needs the C compiler and the assets above):

```bash
# name it libzenith.so on Linux, libzenith.dylib on macOS, libzenith.dll on Windows
CGO_ENABLED=1 go build -buildmode=c-shared -o libzenith.so ./cmd/libzenith
export ZENITH_LIB="$PWD/libzenith.so"
```

To run the [LangChain retriever](bindings/python/README.md#langchain-retriever) tests,
install the optional extra in editable mode from the repository root. Without `langchain-core`,
these tests are skipped.

```bash
ZENITH_PLAT="$(python -c "import sysconfig; print(sysconfig.get_platform().replace('-', '_').replace('.', '_'))")" \
  python -m pip install -e './bindings/python[langchain]'
```

```bash
(cd bindings/python && python -m unittest discover -s tests -t .)
(cd bindings/node && npm install && npm test)
(cd bindings/langchain && npm install && npm test)   # same for ai-sdk and mastra
```

## Finding something to do

Issues labelled [good first issue](https://github.com/shramanb113/ZENITH/labels/good%20first%20issue)
are self-contained; [help wanted](https://github.com/shramanb113/ZENITH/labels/help%20wanted) ones are
larger. Comment on an issue before you start so two people do not do the same work. For a new feature or
a change to the public API or the on-disk format, open an issue or a
[discussion](https://github.com/shramanb113/ZENITH/discussions) first.

To send a change: fork, make a branch from `main`, and open a pull request against `main`. Keep it to
one thing. Fill in the pull request template: CI fails the request until both sections are written and
every checklist line is ticked or ends with `n/a: <reason>`. ZENITH is released under the [MIT license](LICENSE). Before your first pull request is merged,
a bot asks you to sign the [Contributor License Agreement](CLA.md) with one click: you keep your copyright,
and you let the maintainer use and relicense your work.
There is one maintainer; expect a first answer within a week.

## Where things live

Read `CLAUDE.md` (architecture in one page) and `design/DECISIONS.md` (why). Briefly:

| Path | What |
|------|------|
| `pkg/zenith` | the public embedded API |
| `internal/core/index` | the search engine: lexical + vector passes, rank fusion, persistence |
| `internal/core/segment` | the immutable memory-mapped segment file format |
| `internal/core/ann` | HNSW vector index |
| `internal/core/analysis`, `internal/core/ranking` | tokenising, fuzzy/phonetic, BM25, RRF |
| `internal/ai/localembedder`, `internal/ai/modelspec` | in-process ONNX embedder and the model registry |
| `internal/ai/embedding`, `internal/ai/gpu` | Ollama and API embedders, request sharing; the graphics card download |
| `cmd/zenith`, `cmd/server` | CLI and gRPC server |
| `design/FORMAT.md` | the on-disk format and compatibility policy |

## Before you open a PR

1. `gofmt` your changes and run `go vet ./...`.
2. Add a test. Bug fixes need a test that fails without the fix. Prefer
   behaviour tests over tests that mirror the implementation.
3. Run the suite in both modes (`CGO_ENABLED=0` and `=1`).
4. If you touch the on-disk format, read `design/FORMAT.md` first: format changes
   need a migration from the previous version and a golden-file test.
5. If you touch ranking or the lexical pass, say what happened to Recall@10 and
   latency. `ZENITH_MSMARCO_LEX=1 go test ./internal/core/index -run TestMSMARCOLexicalLatency -v`
   measures both on real MS MARCO (`cd bench && go run ./cmd/fetch` downloads it
   once). "Faster" without a recall number is not an accepted claim here.

## Ground rules

- No telemetry, no phoning home, no license-gated core features. Diagnostics are opt-in
  (`zenith doctor --json`) and contain no index contents.
- The embedded library stays zero-config: operational features (auth, quotas,
  metrics) belong in `cmd/`, not `pkg/zenith`.
- Data safety beats speed. A change that could overwrite or misread a user's
  index must fail loudly instead.
