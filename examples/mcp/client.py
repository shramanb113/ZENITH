"""Talk to zenith-mcp the way an agent does: index a folder, then ask.

    python client.py ../sample-docs

Set ZENITH_MCP to the server if "zenith-mcp" is not on your PATH. The index
goes into a temporary folder and is removed at the end.
"""
import json
import os
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path

folder = str(Path(sys.argv[1] if len(sys.argv) > 1 else ".").resolve())
server = os.environ.get("ZENITH_MCP") or shutil.which("zenith-mcp")
if not server:
    sys.exit("zenith-mcp not found: npm install -g @zenith-search/mcp")

with tempfile.TemporaryDirectory() as store:
    process = subprocess.Popen([server, "--allow-dir", folder, "--collections-dir", store],
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE, encoding="utf-8")
    ids = iter(range(1, 100))

    def send(message):
        process.stdin.write(json.dumps({"jsonrpc": "2.0", **message}) + "\n")
        process.stdin.flush()

    def request(method, params):
        number = next(ids)
        send({"id": number, "method": method, "params": params})
        while True:  # skip notifications, such as progress
            reply = json.loads(process.stdout.readline())
            if reply.get("id") == number:
                if "error" in reply:
                    raise RuntimeError(reply["error"]["message"])
                return reply["result"]

    def tool(name, **arguments):
        print(f"\n== {name}")
        for part in request("tools/call", {"name": name, "arguments": arguments})["content"]:
            print(part["text"][:600])

    try:
        request("initialize", {"protocolVersion": "2025-06-18", "capabilities": {},
                               "clientInfo": {"name": "example", "version": "1"}})
        send({"method": "notifications/initialized"})
        print("tools:", ", ".join(t["name"] for t in request("tools/list", {})["tools"]))
        tool("index_folder", collection="handbook", path=folder)
        tool("list_documents", collection="handbook")
        tool("search_collection", collection="handbook", query="refunds", limit=2)
        tool("retrieve", collection="handbook", query="can I get my money back?", max_tokens=500)
    finally:
        process.stdin.close()
        process.wait(30)
