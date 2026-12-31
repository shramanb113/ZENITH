"""Index the sample docs and ask a question. No server, no API key.

    pip install zenith-search
    python 1-quickstart.py
"""
from pathlib import Path

import zenith

SAMPLE_DOCS = Path(__file__).resolve().parent.parent / "sample-docs"

zenith.index(collection="handbook", path=SAMPLE_DOCS)

evidence = zenith.search(collection="handbook", query="can I get my money back?")
for s in evidence["sources"]:
    print(f"{s['relevance']:.2f}  {s['id']}  {s['text']}")

zenith.close()
