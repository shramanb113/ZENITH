import re
import unittest
from pathlib import Path

import zenith


class Package(unittest.TestCase):
    def test_readme_links_work_outside_the_repository(self):
        readme = (Path(__file__).parent.parent / "README.md").read_text(encoding="utf-8")
        self.assertEqual([u for u in re.findall(r"\]\(([^)]+)\)", readme) if not u.startswith(("https://", "#"))], [])

    def test_an_int_that_would_be_rounded_is_refused(self):
        with zenith.open(bm25_only=True) as db:
            db.add("a", "text", n=2**53)
            self.assertEqual(db.get("a")["attrs"]["n"], 2**53)
            for n in (2**53 + 1, -(2**63)):
                with self.assertRaises(zenith.InvalidArgumentError):
                    db.add("b", "text", n=n)
                with self.assertRaises(zenith.InvalidArgumentError):
                    db.add("b", "text", n=[1, n])
