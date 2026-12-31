"""Show nothing instead of the least-bad guess using min_relevance.

    pip install zenith-search
    python 4-say-no.py
"""
from pathlib import Path

import zenith

SAMPLE_DOCS = Path(__file__).resolve().parent.parent / "sample-docs"

zenith.index(collection="handbook-strict", path=SAMPLE_DOCS)

for query in [
    "how long do I have to return an order?",
    "how do I make pizza dough?",
]:
    sources = zenith.search(
        collection="handbook-strict",
        query=query,
        min_relevance=0.5,
    )["sources"]
    answer = sources[0]["text"].strip() if sources else "I could not find that in the documents."
    print(f"{query} -> {answer}")

zenith.close()
