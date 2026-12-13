"""ZENITH: embedded hybrid search (keyword + typo-tolerant + phonetic + semantic).

    import zenith
    db = zenith.open("notes.zdb")
    db.add("a", "Kubernetes operators guide", lang="en")
    db.search("kubernetes")
    db.retrieve("how do operators work?", max_tokens=1500)["context"]
"""
from __future__ import annotations

import ctypes
import json
import os
import sys
from pathlib import Path
from typing import Any, Optional

__all__ = ["open", "Database", "ZenithError", "__version__"]
__version__ = "0.1.0"


class ZenithError(Exception):
    """Raised when the library reports an error."""


def _find_library() -> str:
    env = os.environ.get("ZENITH_LIB")
    if env:
        return env
    name = {"win32": "libzenith.dll", "darwin": "libzenith.dylib"}.get(sys.platform, "libzenith.so")
    here = Path(__file__).resolve().parent
    for cand in (here / "_lib" / name, here / name):
        if cand.exists():
            return str(cand)
    raise ZenithError(
        f"{name} not found. Set ZENITH_LIB to its path or install a wheel that bundles it."
    )


_lib: Optional[ctypes.CDLL] = None


def _load() -> ctypes.CDLL:
    global _lib
    if _lib is None:
        lib = ctypes.CDLL(_find_library())
        lib.zenith_call.argtypes = [ctypes.c_char_p, ctypes.c_char_p]
        lib.zenith_call.restype = ctypes.c_void_p
        lib.zenith_free.argtypes = [ctypes.c_void_p]
        lib.zenith_free.restype = None
        _lib = lib
    return _lib


def _call(method: str, **args: Any) -> Any:
    lib = _load()
    ptr = lib.zenith_call(method.encode(), json.dumps(args).encode())
    try:
        reply = json.loads(ctypes.string_at(ptr).decode())
    finally:
        lib.zenith_free(ptr)
    if not reply.get("ok"):
        raise ZenithError(reply.get("error", "unknown error"))
    return reply.get("result")


class Database:
    """An open ZENITH index. Use as a context manager or call close()."""

    def __init__(self, path: str = ":memory:", **options: Any):
        self._h: Optional[int] = _call("open", path=path, options=options)["handle"]

    def _handle(self) -> int:
        if self._h is None:
            raise ZenithError("database is closed")
        return self._h

    def add(self, id: str, text: str, **attrs: Any) -> None:
        _call("add", handle=self._handle(), id=id, text=text, attrs=attrs or None)

    def delete(self, id: str) -> None:
        _call("delete", handle=self._handle(), id=id)

    def get(self, id: str) -> dict:
        return _call("get", handle=self._handle(), id=id)

    def search(self, query: str, limit: int = 10, filter: Optional[dict] = None) -> list:
        opts: dict = {"limit": limit}
        if filter:
            opts["filter"] = filter
        return _call("search", handle=self._handle(), query=query, options=opts)

    def retrieve(self, query: str, max_tokens: int = 2000, diversity: float = 0.5,
                 filter: Optional[dict] = None) -> dict:
        opts: dict = {"max_tokens": max_tokens, "diversity": diversity}
        if filter:
            opts["filter"] = filter
        return _call("retrieve", handle=self._handle(), query=query, options=opts)

    def __len__(self) -> int:
        return _call("count", handle=self._handle())

    @property
    def semantic(self) -> bool:
        """True when meaning-based search is active (an embedding model loaded)."""
        return _call("semantic", handle=self._handle())

    def close(self) -> None:
        if self._h is not None:
            _call("close", handle=self._h)
            self._h = None

    def __enter__(self) -> "Database":
        return self

    def __exit__(self, *exc: Any) -> None:
        self.close()


def open(path: str = ":memory:", **options: Any) -> Database:  # noqa: A001
    """Open (or create) an index. Options: bm25_only, require_semantic, limit, model."""
    return Database(path, **options)
