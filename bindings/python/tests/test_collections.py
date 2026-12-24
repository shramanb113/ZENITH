import os
import tempfile
import unittest

import zenith


class Collections(unittest.TestCase):
    def setUp(self):
        self.home = tempfile.TemporaryDirectory()
        self.src = tempfile.TemporaryDirectory()
        zenith.configure(dir=self.home.name, embedder="keyword")

    def tearDown(self):
        zenith.close()
        zenith.configure()
        self.home.cleanup()
        self.src.cleanup()

    def test_nested_metadata_is_flattened(self):
        zenith.index(collection="nested", documents=[
            {"id": "a", "text": "refunds take thirty days", "metadata": {"loc": {"lines": {"from": 1, "to": 9}}, "page": None}}])
        r = zenith.search(collection="nested", query="refunds", filters={"loc.lines.from": 1})
        self.assertEqual(r["sources"][0]["metadata"], {"loc.lines.from": 1, "loc.lines.to": 9})

    def test_index_search_read_remove(self):
        with open(os.path.join(self.src.name, "token.py"), "w", newline="\n") as f:
            f.write("# nothing here\n" * 100 + "def refresh_token(): return 401\n")
        report = zenith.index(collection="engineering", path=self.src.name,
                              metadata={"service": "authentication"})
        self.assertEqual(report["added"], 1)
        zenith.index(collection="engineering",
                     documents=[{"id": "n1", "text": "billing refresh token notes"}])

        evidence = zenith.search(
            query="Why does token refresh intermittently return 401?",
            collection="engineering", mode="hybrid", top_k=10,
            filters={"service": "authentication"}, context_budget=4000)
        self.assertIn("refresh_token", evidence["context"])
        hit, = evidence["sources"]
        self.assertEqual((os.path.basename(hit["file"]), hit["end_line"]), ("token.py", 101))
        self.assertEqual(hit["metadata"], {"service": "authentication"})

        span = zenith.read(collection="engineering", file=hit["file"], start_line=101, end_line=101)
        self.assertEqual(span["text"], "def refresh_token(): return 401")

        zenith.remove(collection="engineering", path=self.src.name)
        rest = zenith.search(collection="engineering", query="refresh token")
        self.assertEqual([s["id"] for s in rest["sources"]], ["n1"])

    def test_mistakes_are_named(self):
        with self.assertRaises(TypeError):
            zenith.search(collection="engineering", query="x", topk=3)
        with self.assertRaises(zenith.NotFoundError):
            zenith.search(collection="never", query="x")
        with self.assertRaises(zenith.InvalidArgumentError):
            zenith.read(collection="never")


if __name__ == "__main__":
    unittest.main()
