"""Search a PDF with ZENITH, the way a Python user would.

    python demo/pdf_search.py "path/to/book.pdf"            # runs the built-in questions
    python demo/pdf_search.py "path/to/book.pdf" "your question" "another one"

The first run reads the PDF, cuts it into passages and builds an index in a cache
folder next to this script. Later runs reuse it and answer in milliseconds.
Nothing to install besides ZENITH: it reads the PDF itself.
"""
import hashlib
import os
import sys
import time

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "bindings", "python"))
import zenith  # noqa: E402

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8")
if os.name == "nt":
    os.system("")

B, DIM, CY, GR, RD, YL, RS = "\033[1m", "\033[2m", "\033[36m", "\033[32m", "\033[31m", "\033[33m", "\033[0m"


def open_index(pdf_path):
    model = os.environ.get("ZENITH_MODEL", "")  # e.g. bge-small-en-v1.5; empty = the bundled model
    # The library decides how a file is cut into passages, so a rebuilt library
    # must not reuse an index made by the old one.
    with open(zenith._native._load()._name, "rb") as f:
        build = hashlib.sha1(f.read()).hexdigest()
    stamp = hashlib.sha1(f"{pdf_path}{os.path.getsize(pdf_path)}{model}{os.environ.get("ZENITH_BM25", "")}{build}".encode()).hexdigest()[:10]
    cache = os.path.join(os.path.dirname(os.path.abspath(__file__)), ".pdf_cache")
    os.makedirs(cache, exist_ok=True)
    db = zenith.open(os.path.join(cache, f"{stamp}.zdb"), **({"model": model} if model else {}),
                    **({"bm25_only": True} if os.environ.get("ZENITH_BM25") else {}))
    if len(db) == 0:
        t = time.time()
        print(f"{DIM}reading and indexing {os.path.basename(pdf_path)} (first run only)...{RS}")
        n = db.add_file(pdf_path)  # ZENITH reads the PDF and cuts it into pages and passages
        print(f"{DIM}indexed {n} passages in {time.time() - t:.1f}s{RS}")
    return db


def bar(rel):
    colour = GR if rel >= 0.5 else YL if rel >= 0.2 else RD
    return f"{colour}{'█' * round(rel * 10):<10}{RS} {rel:.2f}"


def ask(db, question, show=3):
    t = time.time()
    hits = db.search(question, limit=show)
    ms = (time.time() - t) * 1000
    print(f"\n{B}{CY}? {question}{RS}  {DIM}({ms:.0f} ms){RS}")
    good = [h for h in hits if h["relevance"] >= 0.5]
    if not good:
        best = hits[0]["relevance"] if hits else 0
        print(f"  {YL}nothing in this document answers that{RS} {DIM}(best match only {best:.2f}){RS}")
        return hits
    for h in hits:
        snippet = h["text"][:170] + ("…" if len(h["text"]) > 170 else "")
        print(f"  {bar(h['relevance'])}  {B}page {h['attrs']['page']}{RS}  {DIM}{snippet}{RS}")
    return hits


QUESTIONS = [
    # plain questions the book answers
    "how does a B-tree split a node when it is full",
    "what is a write-ahead log used for",
    "difference between row-oriented and column-oriented storage",
    # typos and a name spelled wrong
    "bloom filtr false positives",
    "Lamport clocks and vector clocks",
    "Paxoss consensus algorithm",
    # no word shared with the answer
    "how do databases survive a power cut",
    "keeping copies of data on several machines in sync",
    # things the book does not cover
    "best pasta recipe",
    "how to train a neural network",
]


def main():
    args = sys.argv[1:]
    if not args:
        print(__doc__)
        return 1
    pdf, questions = args[0], args[1:] or QUESTIONS
    if not os.path.exists(pdf):
        print(f"{RD}no such file: {pdf}{RS}")
        return 1
    with open_index(pdf) as db:
        print(f"{B}ZENITH{RS} {DIM}semantic search: {db.semantic}, {len(db)} passages{RS}")
        for q in questions:
            ask(db, q)

        print(f"\n{B}{CY}━━ Context for an LLM prompt (retrieve){RS}")
        q = "why do LSM trees need compaction"
        r = db.retrieve(q, max_tokens=300)
        print(f"{B}? {q}{RS}  {DIM}{r['tokens']} tokens{RS}")
        print(f"{DIM}{r['context'][:600]}{RS}")
        print("  sources:", ", ".join(f"[{c['n']}] page {db.get(c['id'])['attrs']['page']}" for c in r["citations"]))
    return 0


if __name__ == "__main__":
    sys.exit(main())
