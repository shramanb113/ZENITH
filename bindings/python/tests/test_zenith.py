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

    def test_retrieve_leaves_out_passages_that_do_not_answer(self):
        with zenith.open(bm25_only=True) as db:
            db.add("refunds", "Refund policy: items may be returned within thirty days for a full refund.")
            db.add("pg", "PostgreSQL is a relational database with strong transaction guarantees.")
            r = db.retrieve("refund window", max_tokens=200)
            self.assertEqual([c["id"] for c in r["citations"]], ["refunds"])
            self.assertEqual(db.retrieve("refund window", min_relevance=0.9)["citations"], [])
            self.assertEqual(len(db.retrieve("refund window", min_relevance=-1)["citations"]), 1)

    def test_add_many_is_atomic_and_keeps_attributes(self):
        with zenith.open(bm25_only=True) as db:
            db.add_many([
                ("a", "alpha beta"),
                {"id": "b", "text": "gamma delta", "attrs": {"n": 2}},
                ("c", "epsilon", {"n": 3}),
            ])
            self.assertEqual(len(db), 3)
            self.assertEqual(db.get("b")["attrs"]["n"], 2)
            self.assertEqual(db.get("c")["attrs"]["n"], 3)
            with self.assertRaises(zenith.InvalidArgumentError):
                db.add_many([("d", "fine"), ("", "no id")])
            self.assertEqual(len(db), 3, "a failed batch stores nothing")
            with self.assertRaises(zenith.InvalidArgumentError):
                db.add_many([("x",)])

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
