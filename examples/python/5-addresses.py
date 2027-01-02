"""Index a git repository by its address. Runs offline: it makes a small
repository in a temporary folder and uses its file:// address.

    pip install zenith-search        # and have git installed
    python 5-addresses.py
    python 5-addresses.py https://github.com/owner/repo    # a real one

s3://bucket/folder, gs://bucket/folder and Azure blob addresses work the same
way, through your own aws, gsutil or azcopy and your own login.
"""
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

import zenith

SAMPLE_DOCS = Path(__file__).resolve().parent.parent / "sample-docs"
work = Path(tempfile.mkdtemp())


def demo_repository() -> str:
    repo = work / "handbook"
    shutil.copytree(SAMPLE_DOCS, repo)
    for args in (["init", "-q"], ["add", "-A"],
                 ["-c", "user.name=demo", "-c", "user.email=demo@example.com", "commit", "-qm", "docs"]):
        subprocess.run(["git", "-C", str(repo), *args], check=True)
    return repo.as_uri()


address = sys.argv[1] if len(sys.argv) > 1 else demo_repository()

with zenith.open() as db:  # in memory
    report = db.add_url(address, cache_dir=work / "copies")  # ref="v1.2.0" picks a tag
    print("added", report["added"], "updated", report["updated"], "removed", report["removed"])
    for hit in db.search("can I get my money back?", limit=1):
        print(f"{hit['relevance']:.2f}", hit["attrs"]["source"])

shutil.rmtree(work, ignore_errors=True)
