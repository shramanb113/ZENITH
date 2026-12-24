# zenith-search

ZENITH is embedded search for agents: one install, runs on your machine, returns cited passages.

Keyword, typo-tolerant, phonetic and meaning-based search in one call, inside your process: no server. With the
built-in model there is no API key and your text stays on your machine.

```bash
pip install zenith-search
```

```python
import zenith

zenith.index(collection="engineering", path="./docs")
evidence = zenith.search(collection="engineering", query="what to do when logins fail")
print(evidence["context"])                      # numbered passages for a prompt
for s in evidence["sources"]:
    print(s["n"], s["file"], s["start_line"], s["end_line"])
zenith.close()
```

The [full guide](https://github.com/shramanb113/ZENITH/blob/main/reference/SDK.md) covers filters, reading more of a result, removing and errors.

## One index file, managed by you

```python
import zenith

with zenith.open("notes.zdb") as db:
    db.add("a", "Kubernetes operators guide", lang="en")
    db.search("kubernetse")                       # typo-tolerant
    ctx = db.retrieve("how do operators work?")   # numbered, cited, token-budgeted
    print(ctx["context"])
```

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
