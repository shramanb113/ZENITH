# Python Examples

Runnable walkthroughs using the `zenith-search` Python package and the shared documents in [`../sample-docs`](../sample-docs).

```bash
pip install zenith-search
```

Run them in order from this directory:

| # | Script | What it shows |
| --- | --- | --- |
| 1 | [`1-quickstart.py`](1-quickstart.py) | Index `sample-docs` and run a basic search with relevance scores. No server or API key needed. |
| 2 | [`2-folder.py`](2-folder.py) | Index a folder (defaults to `sample-docs`), show cited passages with line ranges (or page numbers for PDFs), and read surrounding context with `zenith.read()`. |
| 3 | [`3-filters.py`](3-filters.py) | Index documents with metadata, filter with equals, list, range (`gte`), and negation (`not`), and remove a document with `zenith.remove()`. |
| 4 | [`4-say-no.py`](4-say-no.py) | Use `min_relevance=0.5` so unrelated questions return nothing instead of a weak guess. |
| — | [`support_docs.py`](support_docs.py) | Answer support questions from `sample-docs` with cited file and line ranges. |
