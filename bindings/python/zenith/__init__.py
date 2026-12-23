"""ZENITH: embedded hybrid search (keyword, typo-tolerant, phonetic and semantic).

    import zenith
    with zenith.open("notes.zdb") as db:
        db.add("a", "Kubernetes operators guide", lang="en")
        db.search("kubernetse")                  # typo-tolerant
        print(db.retrieve("how do operators work?")["context"])

Open a database after forking, not before. One Database may be shared by threads.
"""
from __future__ import annotations

import math
import os
import weakref
from typing import Any, Dict, Iterable, List, Optional

from . import _native
from .errors import (
    ClosedError,
    EmbedderMismatchError,
    EmbeddingError,
    ForkError,
    IncompatibleVersionError,
    IndexFullError,
    InvalidArgumentError,
    LibraryError,
    LockedError,
    NotFoundError,
    SemanticUnavailableError,
    ZenithError,
)

__version__ = "0.1.0"
ABI_VERSION = _native.ABI_VERSION

__all__ = [
    "open", "Database", "library_info", "ABI_VERSION", "__version__",
    "ZenithError", "InvalidArgumentError", "NotFoundError", "ClosedError", "LockedError",
    "SemanticUnavailableError", "EmbedderMismatchError", "IncompatibleVersionError",
    "IndexFullError", "EmbeddingError", "LibraryError", "ForkError",
]


def library_info() -> Dict[str, Any]:
    """The loaded native library's ``{"abi": int, "version": str}``."""
    return _native.info()


def _text(name: str, value: Any, *, allow_empty: bool = False) -> str:
    if not isinstance(value, str):
        raise InvalidArgumentError(f"{name} must be a str, not {type(value).__name__}")
    try:
        value.encode("utf-8")
    except UnicodeEncodeError:
        raise InvalidArgumentError(f"{name} contains an unpaired surrogate and cannot be stored") from None
    if not allow_empty and not value.strip():
        raise InvalidArgumentError(f"{name} must not be empty")
    return value


def _attr_value(key: str, v: Any) -> Any:
    if isinstance(v, (str, bool)):
        return _text(f"attribute {key!r}", v, allow_empty=True) if isinstance(v, str) else v
    if isinstance(v, (int, float)):
        if isinstance(v, float) and not math.isfinite(v):
            raise InvalidArgumentError(f"attribute {key!r} must be a finite number")
        return v
    if isinstance(v, (list, tuple)):
        out = []
        for e in v:
            if isinstance(e, (list, tuple, dict)):
                raise InvalidArgumentError(f"attribute {key!r}: arrays may not be nested")
            out.append(_attr_value(key, e))
        return out
    raise InvalidArgumentError(
        f"attribute {key!r} must be a str, number, bool or a flat list of those, not {type(v).__name__}"
    )


def _attrs(attrs: Dict[str, Any]) -> Optional[Dict[str, Any]]:
    if not attrs:
        return None
    for k in attrs:
        if not isinstance(k, str) or not k:
            raise InvalidArgumentError("attribute names must be non-empty strings")
    return {k: _attr_value(k, v) for k, v in attrs.items()}


def _close_handle(handle: int) -> None:
    try:
        _native.call("close", handle=handle)
    except Exception:  # noqa: BLE001  - finalizers must never raise
        pass


class Database:
    """An open ZENITH index. Thread-safe. Use as a context manager, or call close().

    Dropping the last reference also closes it, so the file lock is never left behind.
    """

    def __init__(self, path: Any = ":memory:", **options: Any):
        self._h: Optional[int] = None
        spath = os.fspath(path)
        if not isinstance(spath, str):
            raise InvalidArgumentError("path must be a str or os.PathLike")
        if not spath.strip():
            raise InvalidArgumentError('path must not be empty (use ":memory:" for an in-memory index)')
        if spath != ":memory:":
            spath = os.path.abspath(os.path.expanduser(spath))
        handle = _native.call("open", path=spath, options=options)["handle"]
        self._h = handle
        self._finalizer = weakref.finalize(self, _close_handle, handle)

    def _handle(self) -> int:
        if self._h is None:
            raise ClosedError("database is closed")
        return self._h

    def add(self, id: str, text: str, **attrs: Any) -> None:
        """Store (or replace) a document. Keyword arguments become filterable attributes."""
        _native.call("add", handle=self._handle(), id=_text("id", id), text=_text("text", text),
                     attrs=_attrs(attrs))

    def add_many(self, docs: Iterable[Any]) -> int:
        """Store many documents at once, all or nothing, and far faster than ``add`` in a loop.

        Each item is ``(id, text)``, ``(id, text, attrs_dict)`` or
        ``{"id": ..., "text": ..., "attrs": {...}}``. Returns how many were stored.
        """
        batch = []
        for i, d in enumerate(docs):
            if isinstance(d, dict):
                unknown = set(d) - {"id", "text", "attrs"}
                if unknown:
                    raise InvalidArgumentError(f"document {i}: unknown keys {sorted(unknown)}")
                did, text, attrs = d.get("id"), d.get("text"), d.get("attrs")
            elif isinstance(d, (list, tuple)) and len(d) in (2, 3):
                did, text = d[0], d[1]
                attrs = d[2] if len(d) == 3 else None
            else:
                raise InvalidArgumentError(
                    f"document {i} must be (id, text), (id, text, attrs) or a dict, not {d!r:.60}")
            if attrs is not None and not isinstance(attrs, dict):
                raise InvalidArgumentError(f"document {i}: attrs must be a dict")
            batch.append({"id": _text("id", did), "text": _text("text", text), "attrs": _attrs(attrs or {})})
        if not batch:
            return 0
        return _native.call("add_many", handle=self._handle(), docs=batch)

    def add_file(self, path: Any, id: Optional[str] = None, **attrs: Any) -> int:
        """Read a PDF or text file, cut it into passages and store them all at once.

        Every passage keeps ``source`` (the file's path) and, for a PDF, ``page`` as
        attributes, plus any ``attrs`` you pass, so a search result tells you where it
        came from. ``id`` names the file in the index (default: its absolute path);
        its passages are stored as ``<id>#p<page>#c<n>``. Adding the same file again
        replaces it. Returns how many passages were stored. Empty, binary and
        unsupported files raise InvalidArgumentError; a missing file, NotFoundError.
        """
        args: Dict[str, Any] = {"handle": self._handle(), "path": _text("path", os.fspath(path)),
                                "attrs": _attrs(attrs)}
        if id is not None:
            args["id"] = _text("id", id)
        return _native.call("add_file", **args)

    def delete(self, id: str) -> None:
        """Remove a document; a missing id is not an error."""
        _native.call("delete", handle=self._handle(), id=_text("id", id))

    def get(self, id: str) -> Dict[str, Any]:
        """Return ``{"id", "text", "attrs"}``; raises NotFoundError if absent."""
        return _native.call("get", handle=self._handle(), id=_text("id", id))

    def search(self, query: str, limit: Optional[int] = None, filter: Optional[dict] = None,
               min_relevance: float = 0.0, sort: Optional[str] = None,
               desc: bool = False) -> List[Dict[str, Any]]:
        """Best matches first: ``[{"id", "score", "relevance", "text", "attrs"}]``.

        ``relevance`` (0-1) is how likely the result truly answers the query, unlike
        ``score``, which only ranks results against each other. ``min_relevance=0.5``
        hides results that do not actually match. ``limit`` defaults to the ``limit`` given to
        ``open`` (10 if none). ``sort="year"`` orders by that attribute instead of by score
        (``desc=True`` for largest first); documents without it come last.
        """
        if limit is not None and (not isinstance(limit, int) or isinstance(limit, bool) or limit < 1):
            raise InvalidArgumentError("limit must be a positive integer")
        if isinstance(min_relevance, bool) or not isinstance(min_relevance, (int, float)) or not 0 <= min_relevance <= 1:
            raise InvalidArgumentError("min_relevance must be a number between 0 and 1")
        opts: Dict[str, Any] = {}
        if limit is not None:
            opts["limit"] = limit
        if sort is not None:
            opts["sort"] = _text("sort", sort)
            opts["desc"] = bool(desc)
        if min_relevance:
            opts["min_relevance"] = min_relevance
        if filter:
            opts["filter"] = filter
        return _native.call("search", handle=self._handle(), query=_text("query", query), options=opts)

    def retrieve(self, query: str, max_tokens: int = 2000, diversity: float = 0.5,
                 filter: Optional[dict] = None, min_relevance: float = 0.0,
                 max_per_source: int = 0) -> Dict[str, Any]:
        """Prompt-ready context: ``{"context", "citations", "tokens", "truncated"}``.

        Passages that do not answer the query are left out. By default (``min_relevance``
        0) those scoring under 0.3 of the best passage are dropped, and nothing is
        returned when the best scores under 0.05. A positive ``min_relevance`` replaces
        that with an absolute bar; a negative number keeps every candidate.
        ``max_per_source`` caps the passages taken from one document (0 = the default,
        1; a negative number is no limit).
        """
        if not isinstance(max_tokens, int) or isinstance(max_tokens, bool) or max_tokens < 1:
            raise InvalidArgumentError("max_tokens must be a positive integer")
        if (isinstance(diversity, bool) or not isinstance(diversity, (int, float))
                or not 0 <= diversity <= 1):
            raise InvalidArgumentError("diversity must be a number between 0 and 1")
        opts: Dict[str, Any] = {"max_tokens": max_tokens, "diversity": float(diversity)}
        if isinstance(min_relevance, bool) or not isinstance(min_relevance, (int, float)) or min_relevance > 1:
            raise InvalidArgumentError("min_relevance must be a number up to 1")
        if min_relevance:
            opts["min_relevance"] = min_relevance
        if not isinstance(max_per_source, int) or isinstance(max_per_source, bool):
            raise InvalidArgumentError("max_per_source must be an integer")
        if max_per_source:
            opts["max_per_source"] = max_per_source
        if filter:
            opts["filter"] = filter
        return _native.call("retrieve", handle=self._handle(), query=_text("query", query), options=opts)

    def __len__(self) -> int:
        return _native.call("count", handle=self._handle())

    @property
    def semantic(self) -> bool:
        """True when meaning-based search is active (an embedding model loaded)."""
        return _native.call("semantic", handle=self._handle())

    @property
    def closed(self) -> bool:
        return self._h is None

    def close(self) -> None:
        """Flush and release the file. Closing twice is harmless."""
        h, self._h = self._h, None
        if h is not None:
            self._finalizer.detach()
            _native.call("close", handle=h)

    def __enter__(self) -> "Database":
        return self

    def __exit__(self, *exc: Any) -> None:
        self.close()

    def __repr__(self) -> str:
        return f"<zenith.Database {'closed' if self._h is None else 'open'}>"


def open(path: Any = ":memory:", **options: Any) -> Database:  # noqa: A001
    """Open (or create) an index. Options: bm25_only, require_semantic, limit, model."""
    return Database(path, **options)
