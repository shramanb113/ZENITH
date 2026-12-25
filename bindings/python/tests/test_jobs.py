import os
import tempfile
import threading
import unittest

import zenith


def many(n):
    return [(f"d{i}", f"note number {i} about indexing") for i in range(n)]


class Jobs(unittest.TestCase):
    def test_add_many_reports_progress(self):
        seen = []
        with zenith.open(bm25_only=True) as db:
            self.assertEqual(db.add_many(many(300), on_progress=lambda d, t: seen.append((d, t))), 300)
        self.assertEqual(seen[-1], (300, 300))

    def test_cancel_event_stores_nothing(self):
        stop = threading.Event()
        stop.set()
        with zenith.open(bm25_only=True) as db:
            with self.assertRaises(zenith.CancelledError):
                db.add_many(many(10), cancel_event=stop)
            # Set once the call is running.
            class SetOnceRunning(threading.Event):
                asked = 0

                def is_set(self):
                    self.asked += 1
                    return self.asked > 1

            with self.assertRaises(zenith.CancelledError):
                db.add_many(many(20000), cancel_event=SetOnceRunning())
            self.assertEqual(len(db), 0)

    def test_an_error_in_on_progress_stops_the_call(self):
        def fail(done, total):
            raise RuntimeError("stop here")

        with zenith.open(bm25_only=True) as db:
            with self.assertRaisesRegex(RuntimeError, "stop here"):
                db.add_many(many(300), on_progress=fail)

    def test_the_bad_document_is_named(self):
        with zenith.open(bm25_only=True) as db:
            with self.assertRaisesRegex(zenith.InvalidArgumentError, r"document 1 \('blank'\): text"):
                db.add_many([("a", "b"), ("blank", " ")])

    def test_index_takes_on_progress_and_cancel_event(self):
        with tempfile.TemporaryDirectory() as dir:
            with open(os.path.join(dir, "a.txt"), "w") as f:
                f.write("alpha beta gamma")
            zenith.configure(dir=os.path.join(dir, ".collections"), embedder="keyword")
            try:
                seen = []
                r = zenith.index(collection="jobs", path=dir, on_progress=lambda d, t: seen.append((d, t)))
                self.assertEqual(r["added"], 1)
                self.assertEqual(seen[-1][0], seen[-1][1])
                stop = threading.Event()
                stop.set()
                with self.assertRaises(zenith.CancelledError):
                    zenith.index(collection="jobs", path=dir, cancel_event=stop)
            finally:
                zenith.close()
                zenith.configure()


if __name__ == "__main__":
    unittest.main()
