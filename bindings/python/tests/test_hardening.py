import gc
import os
import sys
import tempfile
import threading
import unittest
from pathlib import Path

import zenith


class Errors(unittest.TestCase):
    def test_typed_exceptions(self):
        with zenith.open(bm25_only=True) as db:
            with self.assertRaises(zenith.InvalidArgumentError):
                db.add("", "text")
            with self.assertRaises(zenith.InvalidArgumentError):
                db.add("a||b", "text")
            with self.assertRaises(zenith.NotFoundError):
                db.get("missing")
        with self.assertRaises(zenith.ClosedError):
            db.search("x")
        # the specific classes are also the builtin ones people already catch
        self.assertTrue(issubclass(zenith.NotFoundError, KeyError))
        self.assertTrue(issubclass(zenith.InvalidArgumentError, ValueError))
        self.assertTrue(issubclass(zenith.ClosedError, zenith.ZenithError))

    def test_misspelt_option_is_an_error_not_silently_ignored(self):
        with self.assertRaises(zenith.InvalidArgumentError):
            zenith.open(bm25only=True)

    def test_double_close_is_harmless(self):
        db = zenith.open(bm25_only=True)
        db.close()
        db.close()

    def test_bad_values_are_rejected_before_reaching_the_library(self):
        with zenith.open(bm25_only=True) as db:
            for bad in ({"x": object()}, {"x": float("nan")}, {"": "empty key"}, {"x": {"nested": 1}}):
                with self.assertRaises(zenith.InvalidArgumentError, msg=str(bad)):
                    db.add("a", "text", **bad)
            with self.assertRaises(zenith.InvalidArgumentError):
                db.add("a", "lone surrogate \ud800")
            with self.assertRaises(zenith.InvalidArgumentError):
                db.add(123, "text")  # type: ignore[arg-type]
            with self.assertRaises(zenith.InvalidArgumentError):
                db.search("q", limit=0)


class Data(unittest.TestCase):
    def test_unicode_roundtrip(self):
        text = "naïve café 東京 😀 Привет"
        with zenith.open(bm25_only=True) as db:
            db.add("é-1", text, tag="日本語")
            self.assertEqual(db.get("é-1")["text"], text)
            self.assertEqual(db.get("é-1")["attrs"]["tag"], "日本語")

    def test_large_document(self):
        text = "word " * 400_000  # ~2 MB
        with zenith.open(bm25_only=True) as db:
            db.add("big", text)
            self.assertTrue(db.get("big")["text"].startswith("word word"))
            self.assertEqual(len(db), 1)

    def test_pathlike_and_relative_paths(self):
        with tempfile.TemporaryDirectory() as d:
            old = os.getcwd()
            os.chdir(d)
            try:
                with zenith.open(Path("rel.zdb"), bm25_only=True) as db:
                    db.add("a", "relative path works")
                self.assertTrue(any(n.startswith("rel.zdb") for n in os.listdir(d)))
            finally:
                os.chdir(old)

    def test_attr_types_roundtrip(self):
        with zenith.open(bm25_only=True) as db:
            db.add("a", "typed attributes", s="x", n=3, f=1.5, b=True, tags=["p", "q"])
            a = db.get("a")["attrs"]
            self.assertEqual((a["s"], a["n"], a["f"], a["b"], a["tags"]), ("x", 3, 1.5, True, ["p", "q"]))


class Lifecycle(unittest.TestCase):
    def test_second_open_of_same_file_is_a_locked_error(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "l.zdb")
            with zenith.open(p, bm25_only=True):
                with self.assertRaises(zenith.LockedError):
                    zenith.open(p, bm25_only=True)

    def test_garbage_collection_releases_the_file(self):
        with tempfile.TemporaryDirectory() as d:
            p = os.path.join(d, "g.zdb")
            db = zenith.open(p, bm25_only=True)
            db.add("a", "kept")
            del db
            gc.collect()
            with zenith.open(p, bm25_only=True) as again:
                self.assertEqual(len(again), 1)

    def test_require_semantic_failure_is_typed(self):
        # bm25-only can never be semantic
        with self.assertRaises(zenith.SemanticUnavailableError):
            zenith.open(bm25_only=True, require_semantic=True)

    def test_version_handshake(self):
        info = zenith.library_info()
        self.assertEqual(info["abi"], zenith.ABI_VERSION)
        self.assertTrue(info["version"])


class Concurrency(unittest.TestCase):
    def test_threads_share_one_database(self):
        with zenith.open(bm25_only=True) as db:
            errors = []

            def work(n):
                try:
                    for i in range(50):
                        db.add(f"{n}-{i}", f"thread {n} document {i} shared words")
                        db.search("shared", limit=5)
                except Exception as e:  # noqa: BLE001
                    errors.append(e)

            ts = [threading.Thread(target=work, args=(n,)) for n in range(8)]
            [t.start() for t in ts]
            [t.join() for t in ts]
            self.assertEqual(errors, [])
            self.assertEqual(len(db), 400)

    def test_close_while_searching_raises_cleanly(self):
        db = zenith.open(bm25_only=True)
        for i in range(200):
            db.add(f"d{i}", f"document number {i} common")
        outcome = []

        def search_loop():
            try:
                while True:
                    db.search("common")
            except zenith.ZenithError as e:
                outcome.append(type(e).__name__)

        t = threading.Thread(target=search_loop)
        t.start()
        db.close()
        t.join(timeout=20)
        self.assertFalse(t.is_alive())
        self.assertEqual(outcome, ["ClosedError"])


@unittest.skipIf(sys.platform == "win32", "fork does not exist on Windows")
class Fork(unittest.TestCase):
    def test_use_after_fork_is_refused_not_a_hang(self):
        db = zenith.open(bm25_only=True)
        db.add("a", "parent data")
        pid = os.fork()
        if pid == 0:
            code = 1
            try:
                db.search("parent")
            except zenith.ForkError:
                code = 0
            os._exit(code)
        _, status = os.waitpid(pid, 0)
        self.assertEqual(os.WEXITSTATUS(status), 0)
        db.close()


if __name__ == "__main__":
    unittest.main()
