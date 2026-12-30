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

    def test_filter_key_the_operator_does_not_read_is_refused(self):
        with zenith.open(bm25_only=True) as db:
            db.add("cheap", "kubernetes guide", price=50)
            db.add("dear", "kubernetes guide", price=500)
            bad = {"op": "range", "field": "price", "lte": 100}
            with self.assertRaisesRegex(zenith.InvalidArgumentError, 'unknown key "lte"'):
                db.search("kubernetes", filter=bad)
            with self.assertRaisesRegex(zenith.InvalidArgumentError, 'unknown key "lte"'):
                db.retrieve("kubernetes", filter=bad)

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

    def test_retrieve_max_per_source(self):
        with zenith.open(bm25_only=True) as db:
            db.add("long#c0", "needle alpha bravo", source="long")
            db.add("long#c1", "needle delta echo", source="long")
            self.assertEqual(len(db.retrieve("needle", min_relevance=-1)["citations"]), 1)
            self.assertEqual(len(db.retrieve("needle", min_relevance=-1, max_per_source=-1)["citations"]), 2)
            self.assertEqual(len(db.retrieve("needle", min_relevance=-1, max_per_source=1)["citations"]), 1)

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

    def test_open_limit_applies_when_search_gives_none(self):
        with zenith.open(bm25_only=True, limit=2) as db:
            for i in range(5):
                db.add(f"d{i}", "shared word")
            self.assertEqual(len(db.search("shared")), 2)
            self.assertEqual(len(db.search("shared", limit=4)), 4)

    def test_empty_path_is_refused(self):
        with self.assertRaises(zenith.InvalidArgumentError):
            zenith.open("")

    def test_diversity_is_validated(self):
        with zenith.open(bm25_only=True) as db:
            db.add("a", "alpha")
            for bad in ("abc", -1, 2, float("nan")):
                with self.assertRaises(zenith.InvalidArgumentError):
                    db.retrieve("alpha", diversity=bad)

    def test_search_can_sort_by_an_attribute(self):
        with zenith.open(bm25_only=True) as db:
            db.add("a", "shared word", year=2020)
            db.add("b", "shared word", year=2024)
            db.add("c", "shared word", year=2022)
            self.assertEqual([h["id"] for h in db.search("shared", sort="year", desc=True)], ["b", "c", "a"])
            self.assertEqual([h["id"] for h in db.search("shared", sort="year")], ["a", "c", "b"])

    def test_add_file_indexes_a_pdf_with_pages_and_a_text_file(self):
        pdf = os.path.join(os.path.dirname(__file__), "..", "..", "..", "internal", "ingest", "pdf",
                           "testdata", "multipage.pdf")
        with zenith.open(bm25_only=True) as db:
            n = db.add_file(pdf, id="manual", team="docs")
            self.assertGreaterEqual(n, 2)
            self.assertEqual(len(db), n)
            hit = db.search(db.get(f"manual#p1#c0")["text"].split()[0], limit=1)[0]
            self.assertEqual(hit["attrs"]["team"], "docs")
            self.assertEqual(hit["attrs"]["page"], 1)
            self.assertEqual(db.add_file(pdf, id="manual"), n)  # same file again replaces it
            self.assertEqual(len(db), n)
            with tempfile.TemporaryDirectory() as d:
                path = os.path.join(d, "notes.txt")
                with open(path, "w", encoding="utf-8") as f:
                    f.write("the zeppelin hangar opens at dawn")
                self.assertEqual(db.add_file(path), 1)
                self.assertTrue(db.search("zeppelin")[0]["id"].startswith(os.path.abspath(path)))
                empty = os.path.join(d, "empty.txt")
                open(empty, "w").close()
                with self.assertRaises(zenith.InvalidArgumentError):
                    db.add_file(empty)
            with self.assertRaises(zenith.NotFoundError):
                db.add_file("/no/such/file.pdf")

    def test_add_many_counts_distinct_documents(self):
        with zenith.open(bm25_only=True) as db:
            self.assertEqual(db.add_many([("a", "x one"), ("a", "x two")]), 1)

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
