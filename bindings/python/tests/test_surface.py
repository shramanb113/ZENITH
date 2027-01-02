import shutil
import tempfile
import unittest
import urllib.error
import urllib.parse
import urllib.request
from pathlib import Path

import zenith


class SurfaceTest(unittest.TestCase):
    def setUp(self):
        # Not TemporaryDirectory(ignore_cleanup_errors=True): Python 3.9 has no such option.
        tmp = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, tmp, ignore_errors=True)
        self.tmp = Path(tmp)

    def test_database(self):
        with zenith.open(":memory:", bm25_only=True, fuzzy_distance=1, chunking={"max_tokens": 100},
                         query_cache={"size": 4, "ttl": 60}) as db:
            db.add("a", "raft elects a leader", team="x")
            db.add("b", "raft keeps a leader log", team="y")
            self.assertEqual(db.ids(), ["a", "b"])
            self.assertEqual([c["value"] for c in db.facets(["team"])["team"]], ["x", "y"])
            self.assertEqual(len(db.search_facets("leader", ["team"], limit=1)["facets"]["team"]), 2)
            self.assertIn("leader", db.suggest("lea"))
            self.assertTrue(db.search("leader", explain=True, vector_weight=2)[0]["signals"]["query_terms"])
            self.assertEqual(db.search("leader", offset=1, limit=1)[0]["id"], db.search("leader")[1]["id"])
            got = db.retrieve("leader", max_passages=1, tail_words=-1, file_terms=0.5)
            self.assertEqual(len(got["citations"]), 1)
            self.assertEqual(db.read("a")["start_line"], 1)
            self.assertEqual(db.status()["count"], 2)
            self.assertEqual(db.passages("a"), 1)
            with self.assertRaises(TypeError):
                db.search("leader", no_such_option=1)
            db.remove_many(["a"])
            self.assertEqual(db.remove_prefix("b"), 1)
            self.assertEqual(len(db), 0)

    def test_folders_maintenance_and_models(self):
        (self.tmp / "src").mkdir()
        (self.tmp / "src" / "a.md").write_text("zebra crossing")
        path = self.tmp / "i.db"
        with zenith.open(path, bm25_only=True) as db:
            self.assertEqual(db.add_dir(self.tmp / "src")["added"], 1)
            self.assertEqual(db.add_dir(self.tmp / "src")["unchanged"], 1)
            with self.assertRaises(zenith.InvalidArgumentError):
                db.add_url("not-an-address")
        self.assertGreaterEqual(zenith.compact(path)["after"], 1)
        self.assertIn("gte-small", [m["id"] for m in zenith.models(self.tmp)])
        with self.assertRaises(zenith.ZenithError):
            zenith.pull_model("no-such-model", self.tmp)

    def test_status_and_dashboard(self):
        zenith.configure(dir=self.tmp, embedder="keyword")
        self.addCleanup(zenith.configure)
        self.addCleanup(zenith.close)
        zenith.index(collection="notes", documents=[{"id": "a", "text": "raft elects a leader"}])
        self.assertEqual(zenith.status(collection="notes")["ids"], ["a"])
        with zenith.ui() as dashboard:
            self.assertTrue(dashboard.url.startswith("http://127.0.0.1:"))
            link = urllib.parse.urlsplit(dashboard.url)
            target = f"{link.scheme}://{link.netloc}/?c=notes&q=leader"
            with self.assertRaises(urllib.error.HTTPError) as refused:
                urllib.request.urlopen(target)
            self.assertEqual(refused.exception.code, 401)
            token = urllib.parse.parse_qs(link.query)["token"][0]
            signed = urllib.request.Request(target, headers={"Authorization": f"Bearer {token}"})
            with urllib.request.urlopen(signed) as res:
                self.assertIn("elects", res.read().decode())
        with self.assertRaises(urllib.error.URLError):
            urllib.request.urlopen(dashboard.url, timeout=5)


if __name__ == "__main__":
    unittest.main()
