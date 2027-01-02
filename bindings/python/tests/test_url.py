import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

import zenith


@unittest.skipUnless(shutil.which("git"), "git is not installed")
class Addresses(unittest.TestCase):
    def test_index_a_git_address(self):
        with tempfile.TemporaryDirectory() as home, tempfile.TemporaryDirectory() as up:
            Path(up, "a.md").write_text("the kettle boils water", encoding="utf-8")
            for args in (["init", "--quiet"], ["add", "-A"], ["commit", "--quiet", "-m", "one"]):
                subprocess.run(["git", "-c", "user.name=t", "-c", "user.email=t@example.invalid",
                                "-c", "commit.gpgsign=false", *args], cwd=up, check=True)
            zenith.configure(dir=home, embedder="keyword")
            try:
                report = zenith.index(collection="repo", path=Path(up).as_uri())
                self.assertEqual(report["added"], 1)
                self.assertTrue(os.path.isfile(os.path.join(report["path"], "a.md")))
                self.assertEqual(zenith.index(collection="repo", path=Path(up).as_uri())["unchanged"], 1)
                with self.assertRaises(zenith.InvalidArgumentError):
                    zenith.index(collection="repo", path="https://user:pw@example.invalid/x")
            finally:
                zenith.close()
                zenith.configure()
                # git marks its object files read-only, which Windows will not delete.
                for f in Path(home).rglob("*"):
                    if f.is_file():
                        os.chmod(f, 0o600)
