# zenith-search

Embedded hybrid search for Python. Keyword, typo-tolerant, phonetic and semantic search in one index, no server to run.

```python
import zenith

with zenith.open("notes.zdb") as db:
    db.add("a", "Kubernetes operators guide", lang="en")
    db.search("kubernetse")                       # typo-tolerant
    ctx = db.retrieve("how do operators work?")   # numbered, cited, token-budgeted
    print(ctx["context"])
```

`db.semantic` tells you whether meaning-based search is active. Pass `require_semantic=True` to fail instead of silently falling back to keyword-only.
