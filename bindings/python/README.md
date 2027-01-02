# zenith-search

ZENITH is embedded search for agents: one install, runs on your machine, returns cited passages.

Keyword, typo-tolerant, phonetic and meaning-based search in one call, inside your process: no server. With the
built-in model there is no API key and your text stays on your machine.

```bash
pip install zenith-search
```

Python 3.9 or newer, on Windows x64, macOS (Apple silicon 11+, Intel 10.15+) or Linux x64 with glibc 2.35+
(Ubuntu 22.04+). No compiler is needed. MIT licence.

```python
import zenith

zenith.index(collection="engineering", path="./docs")
evidence = zenith.search(collection="engineering", query="what to do when logins fail")
print(evidence["context"])                      # numbered passages for a prompt
for s in evidence["sources"]:
    print(s["n"], s["file"], s["start_line"], s["end_line"])
zenith.close()
```

```python
zenith.index(collection="engineering", path="https://github.com/owner/repo", ref="main")
zenith.index(collection="engineering", path="s3://your-bucket/docs")
```

`path` can also be an address. It is copied to your machine by a tool you already have, with your own login, and then indexed; running it again brings it up to date, deletions included.

| Address | Needs |
|---|---|
| `https://github.com/owner/repo`, `git@host:owner/repo` | `git` |
| `s3://bucket/folder` | AWS CLI (`aws`) |
| `gs://bucket/folder` | Google Cloud SDK (`gsutil`) |
| `https://account.blob.core.windows.net/container` | `azcopy` |

The [full guide](https://github.com/shramanb113/ZENITH/blob/main/reference/SDK.md) covers filters, reading more of a result, removing and errors.

## LangChain retriever

Install `pip install 'zenith-search[langchain]'` and index your files in the `docs` collection.
Each returned `Document` contains the passage in `page_content` and the available `file`, `start_line` and `end_line` in `metadata`.

```python
from zenith.langchain import ZenithRetriever

retriever = ZenithRetriever(collection="docs")
documents = retriever.invoke("how do refunds work?")
```

## One index file, managed by you

```python
import zenith

with zenith.open("notes.zdb") as db:
    db.add("a", "Kubernetes operators guide", lang="en")
    db.search("kubernetse")                       # typo-tolerant
    ctx = db.retrieve("how do operators work?")   # numbered, cited, token-budgeted
    print(ctx["context"])
```

## Faster indexing on a graphics card

Measured on one laptop (RTX 3050): indexing 902 files took 212 s on the card against 316 s on the CPU.

On Windows (x64) with a graphics card, indexing with the built-in model can
run on the card. Run this once; it downloads about 280 MB, checks each file
against a fixed checksum and puts them in `~/.zenith/gpu`:

```python
zenith.setup_gpu()
```

Searches stay on the CPU. Delete the folder, or set `ZENITH_GPU_DIR=off`, to
turn it off.

## Progress and cancel

`index`, `Database.add_many` and `Database.add_file` take `on_progress(done, total)` (passages
embedded of the documents or the file at hand) and `cancel_event` (a `threading.Event`). Setting
it raises `CancelledError`: a batch of documents is then not stored at all; files of a folder
already finished stay.

## Every call

Collections (`~/.zenith/sdk` unless you `configure` another folder):

```python
import zenith

zenith.configure(dir="./collections")                     # optional, before the first call
zenith.index(collection="docs", path="./docs")            # a file, a folder, an address, or documents=[...]
found = zenith.search(collection="docs", query="can I get my money back?")
for first in found["sources"][:1]:                        # none when nothing matches
    print(zenith.read(collection="docs", file=first["file"], start_line=1, end_line=5)["text"])
print(zenith.status(collection="docs")["count"])
zenith.remove(collection="docs", path="./docs")           # or id="..."
with zenith.ui() as dashboard:                            # 127.0.0.1 only; the URL holds a per-run secret
    print(dashboard.url)
zenith.close()
```

A `zenith.Database` (`zenith.open(path)`, or `zenith.open()` for one in memory):

| To | Call |
|---|---|
| store | `add(id, text, **attrs)`, `add_many(docs)`, `add_file(path, id=...)`, `add_dir(path)`, `add_url(address, ref=...)` |
| search | `search(query, filter=..., sort=..., explain=True)`, `retrieve(query, max_tokens=...)`, `search_facets(query, fields)`, `facets(fields)`, `suggest(prefix)` |
| look | `ids()`, `len(db)`, `get(id)`, `read(id, start_line=...)`, `passages(id)`, `indexed_root(id)`, `status()`, `semantic`, `closed` |
| remove | `delete(id)`, `remove_many(ids)`, `remove_prefix(prefix)`, `close()` |

Module functions for files and models: `compact(path)`, `migrate(path)`, `models()`, `pull_model(id)`,
`library_info()`, `setup_gpu()`.

Runnable examples that use each of them: [collections and folders](https://github.com/shramanb113/ZENITH/blob/main/examples/python/2-folder.py),
[addresses](https://github.com/shramanb113/ZENITH/blob/main/examples/python/5-addresses.py), [every `Database` method](https://github.com/shramanb113/ZENITH/blob/main/examples/python/6-database.py),
[the dashboard](https://github.com/shramanb113/ZENITH/blob/main/examples/python/7-dashboard.py). All options are in the
[SDK reference](https://github.com/shramanb113/ZENITH/blob/main/reference/SDK.md#the-rest-of-the-library).

## Your own embedding model

The bundled model is the default and needs no network or key. A model served by Ollama, or by an OpenAI-compatible `/v1/embeddings` API, can be used instead. With an API, **the text of every document and query is sent to the provider**.

```python
db = zenith.open("notes.zdb", ollama={"model": "nomic-embed-text"})    # url: http://localhost:11434

# The key is read from the ZENITH_EMBED_API_KEY environment variable, and only from there.
db = zenith.open("notes.zdb", api_embedder={"model": "text-embedding-3-small"})    # url: https://api.openai.com
```

Both take `url`, `model`, `query_prefix` and `document_prefix` (`""` for none; left out, the model's own). A key is never sent over plain `http://` to a host other than loopback, unless `api_embedder` has `"allow_insecure_http": True`. A model that fails raises `zenith.EmbeddingError` and stores nothing. The index records the model and refuses to open with another (`EmbedderMismatchError`).

Named collections take the same option, once for the process:

```python
zenith.configure(api_embedder={"model": "text-embedding-3-small"})
zenith.index(collection="docs", path="./docs")
zenith.search(collection="docs", query="how do operators work?")
```

A collection remembers its model: use a new collection to change it.

`db.semantic` tells you whether meaning-based search is active. Pass `require_semantic=True` to fail instead of silently falling back to keyword-only.
