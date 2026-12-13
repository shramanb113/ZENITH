"""Score ZENITH's relevance on the labelled "Database Internals" question set.

    python demo/eval/run_eval.py database_internals "path/to/Database Internals.pdf" [threshold] [-v]
    python demo/eval/run_eval.py linux_basics "path/to/Linux-Basics-Course-Study-Guide-1-1.pdf"

Reports, at the threshold (default 0.5):
  answered     positive questions where at least one result clears the bar
  top-1 right  positive questions whose best result is on a correct page
  precision    of the first three results shown for each answerable question, how many are on a correct page
  rejected     negative questions where nothing clears the bar (higher is better)
"""
import os
import re
import sys

HERE = os.path.dirname(os.path.abspath(__file__))
sys.path.insert(0, HERE)
sys.path.insert(0, os.path.join(HERE, ".."))
import importlib  # noqa: E402
import pdf_search  # noqa: E402
from pypdf import PdfReader  # noqa: E402


def section_ranges(pdf):
    r = PdfReader(pdf)
    flat = []

    def walk(o, d):
        for x in o:
            if isinstance(x, list):
                walk(x, d + 1)
            else:
                flat.append((d, x.title.strip(), r.get_destination_page_number(x) + 1))

    walk(r.outline, 0)
    ranges = {}
    for i, (d, title, start) in enumerate(flat):
        end = len(r.pages)
        for d2, _, s2 in flat[i + 1:]:
            if d2 <= d:
                end = s2
                break
        ranges.setdefault(title, []).append((start, end))
    return ranges


def pages_for(ranges, titles):
    out = []
    for t in titles:
        if isinstance(t, tuple):
            out.append(t)
            continue
        exact = [rs for name, rs in ranges.items() if name == t or re.fullmatch(r"\d+\. " + re.escape(t), name)]
        hit = exact or [rs for name, rs in ranges.items() if name.startswith(t)]
        if not hit:
            raise SystemExit(f"section not found in the book's outline: {t!r}")
        for rs in hit:
            out += rs
    return out


def main():
    spec = importlib.import_module(sys.argv[1])
    POSITIVE, NEGATIVE = spec.POSITIVE, spec.NEGATIVE
    pdf = sys.argv[2]
    bar = float(sys.argv[3]) if len(sys.argv) > 3 and not sys.argv[3].startswith("-") else 0.5
    ranges = section_ranges(pdf) if any(isinstance(t, str) for _, ts in POSITIVE for t in ts) else {}
    with pdf_search.open_index(pdf) as db:
        answered = top1 = shown = shown_ok = 0
        misses, wrong_top = [], []
        for q, titles in POSITIVE:
            truth = pages_for(ranges, titles)
            ok = lambda p: any(a <= p <= b for a, b in truth)
            hits = db.search(q, limit=10)
            good = [h for h in hits if h["relevance"] >= bar]
            if good:
                answered += 1
            else:
                misses.append((q, hits[0]["relevance"] if hits else 0))
            if hits and ok(hits[0]["attrs"]["page"]) and hits[0]["relevance"] >= bar:
                top1 += 1
            elif good:
                wrong_top.append((q, good[0]["attrs"]["page"], round(good[0]["relevance"], 2)))
            for h in good[:3]:
                shown += 1
                shown_ok += ok(h["attrs"]["page"])
        rejected, leaks = 0, []
        for q in NEGATIVE:
            hits = db.search(q, limit=10)
            top = hits[0]["relevance"] if hits else 0
            if top < bar:
                rejected += 1
            else:
                leaks.append((q, round(top, 2), hits[0]["attrs"]["page"]))
        hard = getattr(spec, "HARD", [])
        h_ans = h_top1 = h_top3 = 0
        for q, titles in hard:
            truth = pages_for(ranges, titles)
            ok = lambda p: any(a <= p <= b for a, b in truth)
            hits = db.search(q, limit=10)
            h_ans += any(h["relevance"] >= bar and ok(h["attrs"]["page"]) for h in hits)
            h_top1 += bool(hits) and ok(hits[0]["attrs"]["page"]) and hits[0]["relevance"] >= bar
            h_top3 += any(ok(h["attrs"]["page"]) and h["relevance"] >= bar for h in hits[:3])
    n, m = len(POSITIVE), len(NEGATIVE)
    print(f"threshold {bar}")
    print(f"  answered     {answered}/{n}   ({answered / n:.0%})")
    print(f"  top-1 right  {top1}/{n}   ({top1 / n:.0%})")
    print(f"  precision@3  {shown_ok}/{shown}   ({shown_ok / max(shown, 1):.0%} of the top three shown are on a correct page)")
    print(f"  rejected     {rejected}/{m}   ({rejected / m:.0%} of unanswerable questions correctly return nothing)")
    if hard:
        print(f"  hard paraphrases ({len(hard)}): right page shown {h_ans}, first {h_top1}, in top three {h_top3}")
    if "-v" in sys.argv:
        print("\nmissed (nothing >= bar):", *[f"\n   {q!r} best={r:.2f}" for q, r in misses])
        print("\nconfident but wrong top:", *[f"\n   {q!r} page {p} rel {r}" for q, p, r in wrong_top])
        print("\nunanswerable but shown:", *[f"\n   {q!r} rel {r} page {p}" for q, r, p in leaks])


if __name__ == "__main__":
    main()
