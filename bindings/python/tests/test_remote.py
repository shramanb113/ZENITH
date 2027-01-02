"""Remote embedding models, against a local fake server (no real provider)."""
import json
import os
import shutil
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

import zenith

KEY = "sk-python-test-51"


class _Model(BaseHTTPRequestHandler):
    """Answers both the Ollama and the OpenAI-compatible endpoint."""

    def do_POST(self):
        body = json.loads(self.rfile.read(int(self.headers["Content-Length"])))
        self.server.auth.append(self.headers.get("Authorization"))
        self.server.inputs.extend(body["input"])
        if self.server.broken:
            self.send_response(401)
            self.end_headers()
            return
        vecs = [[1, 2, 3] for _ in body["input"]]
        out = json.dumps({"embeddings": vecs,
                          "data": [{"index": i, "embedding": v} for i, v in enumerate(vecs)]}).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(out)))
        self.end_headers()
        self.wfile.write(out)

    def log_message(self, *args):
        pass


class RemoteModels(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), _Model)
        self.server.auth, self.server.inputs, self.server.broken = [], [], False
        threading.Thread(target=self.server.serve_forever, daemon=True).start()
        self.url = "http://127.0.0.1:%d" % self.server.server_address[1]
        self.old_key = os.environ.get("ZENITH_EMBED_API_KEY")
        os.environ["ZENITH_EMBED_API_KEY"] = KEY

    def tearDown(self):
        self.server.shutdown()
        self.server.server_close()
        if self.old_key is None:
            os.environ.pop("ZENITH_EMBED_API_KEY", None)
        else:
            os.environ["ZENITH_EMBED_API_KEY"] = self.old_key

    def test_ollama(self):
        with zenith.open(ollama={"url": self.url, "model": "my-model", "document_prefix": "doc! "}) as db:
            db.add("a", "alpha")
            self.assertEqual(self.server.inputs[-1], "doc! alpha")
            self.assertEqual([h["id"] for h in db.search("alpha")], ["a"])
            self.assertTrue(db.semantic)
        self.assertEqual(set(self.server.auth), {None}, "Ollama gets no key")

    def test_api_key_comes_from_the_environment_and_is_not_stored(self):
        with tempfile.TemporaryDirectory() as d:
            with zenith.open(os.path.join(d, "z.db"), api_embedder={"url": self.url, "model": "m"}) as db:
                db.add("a", "alpha")
                db.search("alpha")
            for root, _, names in os.walk(d):
                for name in names:
                    with open(os.path.join(root, name), "rb") as f:
                        self.assertNotIn(KEY.encode(), f.read(), name)
            with self.assertRaises(zenith.EmbedderMismatchError):
                zenith.open(os.path.join(d, "z.db"))
        self.assertEqual(set(self.server.auth), {"Bearer " + KEY})

    def test_a_failing_model_raises_and_stores_nothing(self):
        self.server.broken = True
        with zenith.open(api_embedder={"url": self.url, "model": "m"}) as db:
            with self.assertRaises(zenith.EmbeddingError) as ctx:
                db.add("a", "alpha")
            self.assertNotIn(KEY, str(ctx.exception))
            self.assertEqual(len(db), 0)

    def test_configure_takes_the_api_embedder_for_collections(self):
        self.addCleanup(zenith.configure)
        d = tempfile.mkdtemp()
        self.addCleanup(shutil.rmtree, d, ignore_errors=True)
        # Collections stay open until closed: close before the folder goes (cleanups run last first).
        self.addCleanup(zenith.close)
        zenith.configure(dir=d, api_embedder={"url": self.url, "model": "m"})
        zenith.index(collection="c", documents=[{"id": "a", "text": "alpha"}])
        zenith.search(collection="c", query="alpha")
        self.assertIn("alpha", " ".join(self.server.inputs))
        self.assertEqual(set(self.server.auth), {"Bearer " + KEY})
        with self.assertRaises(zenith.InvalidArgumentError):
            zenith.configure(embedder="ollama", api_embedder={"model": "m"})
        with self.assertRaises(zenith.InvalidArgumentError):
            zenith.configure(api_embedder={"url": self.url})

    def test_the_key_is_not_an_option(self):
        with self.assertRaises(zenith.InvalidArgumentError) as ctx:
            zenith.open(api_embedder={"url": self.url, "model": "m", "api_key": "sk-inline"})
        self.assertNotIn("sk-inline", str(ctx.exception))

    def test_plain_http_to_another_host_needs_the_opt_in(self):
        remote = {"url": "http://example.test", "model": "m"}
        with self.assertRaises(zenith.InvalidArgumentError):
            zenith.open(api_embedder=remote)
        zenith.open(api_embedder=dict(remote, allow_insecure_http=True)).close()


if __name__ == "__main__":
    unittest.main()
