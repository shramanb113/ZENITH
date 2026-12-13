"""Search a PDF with ZENITH, the way a Python user would.

    python demo/pdf_search.py "path/to/book.pdf"            # runs the built-in questions
    python demo/pdf_search.py "path/to/book.pdf" "your question" "another one"

The first run reads the PDF, cuts it into passages and builds an index next to the
script's cache folder. Later runs reuse it and answer in milliseconds.
Needs `pip install pypdf` for reading the PDF; ZENITH itself needs nothing else.
"""
import hashlib
import os
import re
import sys
import time

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "bindings", "python"))
import zenith  # noqa: E402
from pypdf import PdfReader  # noqa: E402

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8")
if os.name == "nt":
    os.system("")

B, DIM, CY, GR, RD, YL, RS = "\033[1m", "\033[2m", "\033[36m", "\033[32m", "\033[31m", "\033[33m", "\033[0m"
WORDS_PER_PASSAGE = 140


def passages(pdf_path):
    """Yield (id, text, page) for every passage of the PDF."""
    for number, page in enumerate(PdfReader(pdf_path).pages, start=1):
        text = re.sub(r"\s+", " ", page.extract_text() or "").strip()
        words = text.split(" ")
        if len(words) < 12:
            continue
        for k, start in enumerate(range(0, len(words), WORDS_PER_PASSAGE)):
            chunk = " ".join(words[start:start + WORDS_PER_PASSAGE])
            if len(chunk.split()) >= 12:
                yield f"p{number:04d}-{k}", chunk, number


def open_index(pdf_path):
    stamp = hashlib.sha1(f"{pdf_path}{os.path.getsize(pdf_path)}".encode()).hexdigest()[:10]
    cache = os.path.join(os.path.dirname(os.path.abspath(__file__)), ".pdf_cache")
    os.makedirs(cache, exist_ok=True)
    db = zenith.open(os.path.join(cache, f"{stamp}.zdb"))
    if len(db) == 0:
        t = time.time()
        print(f"{DIM}reading and indexing {os.path.basename(pdf_path)} (first run only)...{RS}")
        n = db.add_many((i, text, {"page": page}) for i, text, page in passages(pdf_path))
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
