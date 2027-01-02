"""One index file that you manage yourself: every method of zenith.Database.

    pip install zenith-search
    python 6-database.py
"""
import tempfile
import threading
from pathlib import Path

import zenith

SAMPLE_DOCS = Path(__file__).resolve().parent.parent / "sample-docs"

with tempfile.TemporaryDirectory() as tmp:
    path = Path(tmp) / "notes.zdb"
    with zenith.open(path) as db:
        # Store
        db.add("k8s", "Kubernetes operators manage stateful software.", lang="en", year=2026)
        db.add_many([("helm", "Helm charts package an application."),
                     ("wal", "A write-ahead log records a change first.", {"lang": "en", "year": 2025})],
                    on_progress=lambda done, total: None, cancel_event=threading.Event())
        print("file passages:", db.add_file(SAMPLE_DOCS / "refunds.md", id="refunds", team="support"))
        print("folder:", db.add_dir(SAMPLE_DOCS)["added"], "files added")

        # Find
        print("search:", [h["id"] for h in db.search("kubernetse", limit=3)])
        print("sorted:", [h["id"] for h in db.search("log operators", sort="year", desc=True,
                                                     filter={"op": "exists", "field": "year"})])
        top = db.search("kubernetes operators", explain=True, offset=0, vector_weight=2.0)[0]
        print("signals:", top["signals"]["query_terms"])
        answer = db.retrieve("what does a write-ahead log do?", max_tokens=500, max_passages=3)
        print("context:", answer["context"].splitlines()[0])
        print("facets:", db.facets(["lang"]))
        print("search_facets:", db.search_facets("log", ["lang"])["facets"])
        print("suggest:", db.suggest("oper"))

        # Look
        print("ids:", len(db.ids()), "count:", len(db), "semantic:", db.semantic)
        print("get:", db.get("k8s")["attrs"], "passages:", db.passages("k8s"))
        print("read:", db.read("refunds", start_line=1, end_line=1)["text"].strip())
        part = next(i for i in db.ids() if "sample-docs" in i)  # a passage add_dir stored
        print("indexed from:", db.indexed_root(part))
        print("status:", db.status())

        # Remove
        db.delete("k8s")
        db.remove_many(["helm", "wal"])
        print("removed by prefix:", db.remove_prefix("refunds"))

    print("compact:", zenith.compact(path))
    print("models:", [m["id"] for m in zenith.models() if m["installed"]])
    print("library:", zenith.library_info()["version"])

# Also: zenith.migrate(path) converts an index of an older release, zenith.pull_model(id)
# downloads another model, zenith.setup_gpu() downloads GPU support (Windows x64).
