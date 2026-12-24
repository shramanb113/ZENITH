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

    def test_nested_metadata_and_search_controls(self):
        text = ("refund window is thirty days. " * 200) + "\n\n" + ("refund window for digital goods is fourteen days. " * 200)
        zenith.index(collection="splitter", documents=[
            {"id": "a", "text": text, "metadata": {"loc": {"lines": {"from": 1, "to": 9}}, "page": None}}])
        one = zenith.search(collection="splitter", query="refund window", filters={"loc.lines.from": 1})
        self.assertEqual(one["sources"][0]["metadata"], {"loc.lines.from": 1, "loc.lines.to": 9})
        self.assertIn("refund window", one["sources"][0]["text"])
        book = os.path.join(self.src.name, "handbook.md")
        with open(book, "w", newline="\n") as f:
            f.write("\n".join(f"# {s}\n\n" + " ".join(f"refund window rule {i}-{n} for {s} case{i}x{n}." for n in range(80)) + "\n"
                              for i, s in enumerate(["retail goods", "digital downloads", "gift cards"])))
        zenith.index(collection="splitter", path=book)
        zenith.remove(collection="splitter", id="a")
        self.assertEqual(len(zenith.search(collection="splitter", query="refund window")["sources"]), 1)
        more = zenith.search(collection="splitter", query="refund window", max_per_source=-1, min_relevance=-1)
        self.assertGreater(len(more["sources"]), 1)
        self.assertEqual(zenith.search(collection="splitter", query="refund window", min_relevance=1.1)["sources"], [])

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
