"""python -m unittest discover -s demo"""
import os
import sys
import tempfile
import types
import unittest
from unittest import mock

sys.path.insert(0, os.path.dirname(os.path.abspath(__file__)))
import pdf_search  # noqa: E402


class CacheName(unittest.TestCase):
    def test_a_rebuilt_library_does_not_reuse_the_old_index(self):
        with tempfile.TemporaryDirectory() as tmp:
            pdf, lib = os.path.join(tmp, "book.pdf"), os.path.join(tmp, "libzenith")
            with open(pdf, "wb") as f:
                f.write(b"%PDF")

            def index_path(library):
                with open(lib, "wb") as f:
                    f.write(library)
                opened = []
                fake_db = mock.MagicMock()
                fake_db.__len__.return_value = 1  # already indexed
                with mock.patch.object(pdf_search.zenith, "open", lambda p, **_: opened.append(p) or fake_db), \
                        mock.patch.object(pdf_search.zenith._native, "_load", lambda: types.SimpleNamespace(_name=lib)), \
                        mock.patch.object(pdf_search.os, "makedirs"):
                    pdf_search.open_index(pdf)
                return opened[0]

            old = index_path(b"chunks of 150 words")
            self.assertEqual(index_path(b"chunks of 150 words"), old)
            self.assertNotEqual(index_path(b"chunks of 400 tokens"), old)


if __name__ == "__main__":
    unittest.main()
