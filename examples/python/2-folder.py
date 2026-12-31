"""Index a folder, get cited passages, then read more around the best one.

    pip install zenith-search
    python 2-folder.py ../sample-docs "how long do I have for a refund?"
"""
import sys
from pathlib import Path

import zenith

DEFAULT_FOLDER = Path(__file__).resolve().parent.parent / "sample-docs"
folder = Path(sys.argv[1]) if len(sys.argv) > 1 else DEFAULT_FOLDER
query = sys.argv[2] if len(sys.argv) > 2 else "how long do I have for a refund?"

print(zenith.index(collection="project", path=folder))

evidence = zenith.search(collection="project", query=query, top_k=5, context_budget=4000)
for s in evidence["sources"]:
    if s.get("page") is not None:
        loc = f"{s['file']} (page {s['page']})"
    elif s.get("start_line") is not None and s.get("end_line") is not None:
        loc = f"{s['file']}:{s['start_line']}-{s['end_line']}"
    else:
        loc = s["file"] or s["id"]
    print(f"[{s['n']}] {loc}  {s['relevance']:.2f}")

if evidence["sources"]:
    best = evidence["sources"][0]
    if best.get("file"):
        if best.get("start_line") is not None and best.get("end_line") is not None:
            around = zenith.read(
                collection="project",
                file=best["file"],
                start_line=max(1, best["start_line"] - 10),
                end_line=best["end_line"] + 10,
            )
            print(around["text"])
        elif best.get("page") is not None:
            around = zenith.read(
                collection="project",
                file=best["file"],
                page=best["page"],
            )
            print(around["text"])

zenith.close()
