"""A guided tour of ZENITH from Python.

    python demo/zenith_tour.py

Every section prints what it does, what it got, and a PASS/FAIL check, so this
doubles as a smoke test of every local feature. Needs the `zenith` package (or
ZENITH_LIB pointing at libzenith). Nothing leaves your machine.
"""
import os
import shutil
import sys
import tempfile
import time

sys.path.insert(0, os.path.join(os.path.dirname(__file__), "..", "bindings", "python"))
import zenith  # noqa: E402

if hasattr(sys.stdout, "reconfigure"):
    sys.stdout.reconfigure(encoding="utf-8")
if os.name == "nt":
    os.system("")  # enables ANSI colours in the Windows console

B, DIM, CY, GR, RD, YL, RS = "\033[1m", "\033[2m", "\033[36m", "\033[32m", "\033[31m", "\033[33m", "\033[0m"
results = []


def section(title):
    print(f"\n{B}{CY}━━ {title}{RS}")


def show(query, hits, n=3):
    print(f"  {DIM}search{RS} {B}\"{query}\"{RS}")
    if not hits:
        print(f"    {DIM}(no results){RS}")
    for h in hits[:n]:
        bar = "█" * round(h["relevance"] * 20)
        print(f"    {h['id']:<22} relevance {h['relevance']:.2f} {GR if h['relevance'] >= .5 else YL}{bar}{RS}")


def check(name, ok, detail=""):
    results.append((name, ok))
    print(f"  {GR + '✓ PASS' if ok else RD + '✗ FAIL'}{RS}  {name} {DIM}{detail}{RS}")


DOCS = {
    "kubernetes": ("Kubernetes orchestrates containers across a cluster of machines. Operators let "
                   "stateful software manage backups, upgrades and failover on its own.",
                   dict(team="platform", year=2024)),
    "postgres": ("PostgreSQL is a relational database with strong transaction guarantees. "
                 "Point-in-time recovery rewinds to the second before a bad deploy.",
                 dict(team="platform", year=2023)),
    "car-care": ("The automobile engine needs fresh oil every few thousand miles. A worn belt or low "
                 "coolant is the usual reason a motor overheats on long trips.",
                 dict(team="facilities", year=2022)),
    "refunds": ("Refund policy: customers may return items within thirty days for a full refund to "
                "the original payment method. Opened software is not refundable.",
                dict(team="support", year=2024)),
    "accounting": ("Contact Smith in accounting about the quarterly invoice. Smith approves every "
                   "purchase order above five thousand dollars.",
                   dict(team="finance", year=2024)),
    "onboarding": ("New hires get a laptop on day one and wiki access by lunch. The buddy programme "
                   "pairs everyone with a teammate for their first month.",
                   dict(team="people", year=2024)),
}

tmp = tempfile.mkdtemp(prefix="zenith-tour-")
path = os.path.join(tmp, "tour.db")
t0 = time.time()

try:
    print(f"{B}ZENITH{RS} {DIM}{zenith.library_info()}{RS}")

    section("1. Open an index and add documents  (no server, no API key)")
    db = zenith.open(path)
    for did, (text, attrs) in DOCS.items():
        db.add(did, text, **attrs)
    print(f"  {len(db)} documents, semantic search: {B}{db.semantic}{RS}")
    check("documents stored", len(db) == len(DOCS))
    check("meaning-based search is active", db.semantic is True,
          "(false means the embedding model did not load)")

    section("2. Typos are fine")
    hits = db.search("kubernetse clustr")
    show("kubernetse clustr", hits)
    check("typo finds kubernetes", hits and hits[0]["id"] == "kubernetes")

    section("3. So are names that sound alike")
    hits = db.search("Smyth invoice")
    show("Smyth invoice", hits)
    check("'Smyth' finds Smith", hits and hits[0]["id"] == "accounting")

    section("4. Meaning, not just words")
    hits = db.search("how do I look after my vehicle")
    show("how do I look after my vehicle", hits)
    check("shares no word with the answer, still found", hits and hits[0]["id"] == "car-care")

    section("5. It knows when it does not know")
    hits = db.search("best pizza recipe")
    show("best pizza recipe", hits)
    good = db.search("best pizza recipe", min_relevance=0.5)
    print(f"  with min_relevance=0.5 → {B}{len(good)} results{RS}")
    check("nothing confidently relevant for an off-topic query", not good)
    check("a real question scores high", db.search("what is the refund window")[0]["relevance"] > 0.8)

    section("6. Filters: search only what you mean")
    f = {"op": "eq", "field": "team", "value": "platform"}
    hits = db.search("recovery and backups", filter=f)
    show("recovery and backups  [team = platform]", hits)
    check("filter keeps only platform docs", hits and all(h["attrs"]["team"] == "platform" for h in hits))
    rng = {"op": "range", "field": "year", "min": 2024, "max": 2024}
    hits = db.search("policy", filter=rng, limit=10)
    check("range filter (year = 2024)", hits and all(h["attrs"]["year"] == 2024 for h in hits),
          f"{len(hits)} hits")

    section("7. Prompt-ready context with citations  (for RAG / agents)")
    r = db.retrieve("what is the refund window?", max_tokens=120)
    print(f"  {DIM}context:{RS} {r['context'][:200].strip()!r}")
    for c in r["citations"]:
        print(f"    [{c['n']}] {c['id']}")
    check("retrieve returns the refund policy with a citation",
          r["citations"] and r["citations"][0]["id"] == "refunds")
    check("and leaves out passages that do not answer the question",
          all(c["id"] == "refunds" for c in r["citations"]), f"({len(r['citations'])} cited)")
    check("respects the token budget", r["tokens"] <= 120, f"({r['tokens']} tokens)")

    section("8. Read, replace and delete")
    got = db.get("refunds")
    check("get returns text and attributes", got["attrs"]["team"] == "support")
    db.add("refunds", "Refunds now take sixty days.", team="support", year=2025)
    check("replacing a document updates it", "sixty" in db.get("refunds")["text"] and len(db) == 6)
    db.delete("postgres")
    check("delete removes it", len(db) == 5 and "postgres" not in [h["id"] for h in db.search("database recovery")])
    db.delete("never-existed")
    check("deleting a missing id is harmless", True)
    try:
        db.get("postgres")
        check("get on a deleted id raises NotFoundError", False)
    except zenith.NotFoundError:
        check("get on a deleted id raises NotFoundError", True)

    section("9. Durable: close, reopen, everything is still there")
    db.close()
    db = zenith.open(path)
    print(f"  reopened: {len(db)} documents")
    check("data survives a restart", len(db) == 5 and db.get("kubernetes")["attrs"]["year"] == 2024)
    check("search works after reopen", db.search("kubernetse")[0]["id"] == "kubernetes")

    section("10. Clear errors, never a crash")
    for label, fn, exc in [
        ("empty id", lambda: db.add("", "x"), zenith.InvalidArgumentError),
        ("bad limit", lambda: db.search("x", limit=0), zenith.InvalidArgumentError),
        ("closed handle", lambda: (db.close(), db.search("x")), zenith.ClosedError),
    ]:
        try:
            fn()
            check(label, False, "no error raised")
        except exc as e:
            check(label, True, f"→ {type(e).__name__}")

    section("11. Scale check: 5,000 documents, loaded in one batch")
    big = zenith.open(":memory:", bm25_only=True)
    t = time.time()
    big.add_many((f"d{i}", f"document number {i} about topic{i % 50} and widget{i % 997}") for i in range(5000))
    add_s = time.time() - t
    t = time.time()
    for _ in range(100):
        big.search("widget42 topic7")
    q_ms = (time.time() - t) * 10
    print(f"  indexed 5,000 docs in {add_s:.2f}s, search averages {q_ms:.1f} ms")
    check("a batch load of 5,000 documents is quick", add_s < 5, f"({add_s:.2f}s)")
    check("a search over 5,000 docs is fast", q_ms < 100, f"({q_ms:.1f} ms)")
    big.close()
finally:
    try:
        db.close()
    except Exception:
        pass
    shutil.rmtree(tmp, ignore_errors=True)

passed = sum(ok for _, ok in results)
colour = GR if passed == len(results) else RD
print(f"\n{B}{colour}{passed}/{len(results)} checks passed{RS} {DIM}in {time.time() - t0:.1f}s{RS}")
sys.exit(0 if passed == len(results) else 1)
