"""Open the dashboard over your collections. It listens on 127.0.0.1 only.

    pip install zenith-search
    python 7-dashboard.py            # Enter stops it
"""
from pathlib import Path

import zenith

zenith.index(collection="handbook", path=Path(__file__).resolve().parent.parent / "sample-docs")

with zenith.ui() as dashboard:  # or zenith.ui(port=7710)
    # The address holds a secret made for this run: do not log or share it.
    print("open", dashboard.url)
    input("press Enter to stop ")
zenith.close()
