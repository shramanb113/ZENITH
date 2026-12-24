import re
import unittest
from pathlib import Path

import zenith


class Package(unittest.TestCase):
    def test_readme_links_work_outside_the_repository(self):
        readme = (Path(__file__).parent.parent / "README.md").read_text(encoding="utf-8")
        self.assertEqual([u for u in re.findall(r"\]\(([^)]+)\)", readme) if not u.startswith(("https://", "#"))], [])
