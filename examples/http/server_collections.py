"""Server collections over HTTP, with the Python standard library only.

Start a server, then run this with the same key in ZENITH_KEY:

    zenith serve --http 127.0.0.1:7700 --key change-me
    python server_collections.py

It creates the collection "example-http", uses it and deletes it. The admin key
manages collections; each collection also gets a key of its own, returned once.
"""
import json
import os
import urllib.request

BASE = os.environ.get("ZENITH_URL", "http://127.0.0.1:7700")
ADMIN = os.environ.get("ZENITH_KEY", "")


def call(method, path, body=None, key=ADMIN):
    request = urllib.request.Request(
        BASE + path, method=method, data=None if body is None else json.dumps(body).encode(),
        headers={"Content-Type": "application/json", "X-Zenith-Key": key})
    with urllib.request.urlopen(request, timeout=60) as response:
        raw = response.read()
    return json.loads(raw) if raw else None


col = "/v1/collections/example-http"
key = call("POST", "/v1/collections", {"id": "example-http"})["key"]
try:
    call("PUT", col + "/docs", {"docs": [
        {"id": "refunds", "text": "Refunds are accepted within 30 days of delivery.", "attrs": {"team": "support"}},
        {"id": "shipping", "text": "Orders ship on weekdays.", "attrs": {"team": "logistics"}},
    ]}, key)
    found = call("POST", col + "/search", {"queries": [{"id": "q", "text": "refnds"}], "limit": 3}, key)
    print("search:", [h["id"] for h in found["results"]["q"]["hits"]])
    prompt = call("POST", col + "/retrieve", {"query": "can I get my money back?", "max_tokens": 500}, key)
    print("retrieve:", json.dumps(prompt)[:200])
    print("suggest:", call("GET", col + "/suggest?q=ref&n=5", key=key)["terms"])
    print("facets:", call("GET", col + "/facets?fields=team", key=key)["facets"])
    print("get:", call("GET", col + "/docs/refunds", key=key)["text"])
    print("stats:", call("GET", col + "/stats", key=key)["doc_count"], "documents")
    call("DELETE", col + "/docs/shipping", key=key)
    print("collections:", [c["id"] for c in call("GET", "/v1/collections")["collections"]])
    key = call("POST", col + "/rotate-key")["key"]
finally:
    call("DELETE", col)
