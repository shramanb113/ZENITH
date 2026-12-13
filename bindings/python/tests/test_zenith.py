import os
import tempfile
import unittest

import zenith


class RoundTrip(unittest.TestCase):
    def test_add_search_get_delete(self):
        with zenith.open(bm25_only=True) as db:
            db.add("a", "kubernetes operators guide", lang="en", year=2024)
            db.add("b", "cooking with tomatoes")
            self.assertEqual(len(db), 2)
            hits = db.search("kubernetes")
            self.assertEqual([h["id"] for h in hits], ["a"])
            self.assertEqual(hits[0]["attrs"]["lang"], "en")
            self.assertEqual(db.get("a")["text"], "kubernetes operators guide")
            db.delete("a")
            self.assertEqual(db.search("kubernetes"), [])

    def test_filter(self):
        with zenith.open(bm25_only=True) as db:
            db.add("en", "kubernetes guide", lang="en")
            db.add("fr", "kubernetes guide", lang="fr")
            hits = db.search("kubernetes", filter={"op": "eq", "field": "lang", "value": "fr"})
            self.assertEqual([h["id"] for h in hits], ["fr"])

    def test_retrieve_returns_cited_context(self):
        with zenith.open(bm25_only=True) as db:
            db.add("go", "Go channels let goroutines communicate safely")
            r = db.retrieve("goroutines channels", max_tokens=200)
            self.assertTrue(r["context"].startswith("[1] Go channels"))
            self.assertEqual(r["citations"][0]["id"], "go")

    def test_errors_are_exceptions(self):
        with zenith.open(bm25_only=True) as db:
            with self.assertRaises(zenith.ZenithError):
                db.add("", "text")
        with self.assertRaises(zenith.ZenithError):
            db.search("x")  # closed

    def test_persists_across_reopen(self):
        with tempfile.TemporaryDirectory() as d:
            path = os.path.join(d, "t.zdb")
            with zenith.open(path, bm25_only=True) as db:
                db.add("a", "durable words here")
            with zenith.open(path, bm25_only=True) as db:
                self.assertEqual([h["id"] for h in db.search("durable")], ["a"])


if __name__ == "__main__":
    unittest.main()
