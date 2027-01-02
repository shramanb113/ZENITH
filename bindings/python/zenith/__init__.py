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
import threading
import weakref
from typing import Any, Dict, Iterable, List, Optional

from . import _native
from .errors import (
    CancelledError,
    CorruptIndexError,
    ReadOnlyError,
    UnreadableFileError,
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

__version__ = "0.3.2"
ABI_VERSION = _native.ABI_VERSION

__all__ = [
    "configure", "index", "search", "read", "remove", "close",
    "status", "ui", "Dashboard", "compact", "migrate", "models", "pull_model",
    "open", "Database", "library_info", "setup_gpu", "ABI_VERSION", "__version__",
    "ZenithError", "InvalidArgumentError", "NotFoundError", "ClosedError", "LockedError",
    "SemanticUnavailableError", "EmbedderMismatchError", "IncompatibleVersionError",
    "IndexFullError", "EmbeddingError", "LibraryError", "CancelledError", "ForkError",
    "CorruptIndexError", "UnreadableFileError", "ReadOnlyError",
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
        # Numbers are stored as 64-bit floats, which would round a larger int.
        if isinstance(v, int) and abs(v) > 2**53:
            raise InvalidArgumentError(f"attribute {key!r}: {v} is too large to store exactly; store it as a str")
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


def _flatten(md: Any, prefix: str = "", out: Optional[dict] = None, depth: int = 0) -> Any:
    """Metadata as LangChain's splitters and loaders write it: a nested dict
    becomes dotted names (``loc.lines.from``) and None values are left out."""
    if not isinstance(md, dict):
        return md
    out = {} if out is None else out
    if depth > 8:
        raise InvalidArgumentError(f"metadata {prefix[:-1]!r} is nested too deeply")
    for k, v in md.items():
        if not isinstance(k, str) or not k:
            raise InvalidArgumentError("attribute names must be non-empty strings")
        if v is None:
            continue
        if isinstance(v, dict):
            _flatten(v, f"{prefix}{k}.", out, depth + 1)
        elif prefix + k in out:
            raise InvalidArgumentError(f"metadata {prefix + k!r} is given twice")
        else:
            out[prefix + k] = v
    return out


def _run_job(call: Any, on_progress: Any, cancel_event: Any) -> Any:
    """Run a long native call with progress reports and cancellation. call is
    given the extra arguments to send with it. It runs on another thread, so
    that this one can report (and take Ctrl+C)."""
    if on_progress is None and cancel_event is None:
        return call({})
    if on_progress is not None and not callable(on_progress):
        raise InvalidArgumentError("on_progress must be callable")
    if cancel_event is not None and cancel_event.is_set():
        raise CancelledError("cancelled before it started")
    job = _native.call("job_start")["job"]
    outcome: List[Any] = []

    def run() -> None:
        try:
            outcome.append((True, call({"job": job})))
        except BaseException as e:  # noqa: BLE001  - raised again by the caller's thread
            outcome.append((False, e))

    seen = 0

    def report() -> None:
        nonlocal seen
        if on_progress is None:
            return
        status = _native.call("job_status", job=job)
        if status["seq"] != seen:
            seen = status["seq"]
            on_progress(status["done"], status["total"])

    worker = threading.Thread(target=run, name="zenith-job")
    try:
        worker.start()
        while worker.is_alive():
            if cancel_event is not None and cancel_event.is_set():
                _native.call("job_cancel", job=job)
            worker.join(0.05)
            report()
        ok, value = outcome[0]
        if not ok:
            raise value
        report()
        return value
    finally:
        if worker.is_alive():  # on_progress raised, or Ctrl+C
            _native.call("job_cancel", job=job)
            worker.join()
        _native.call("job_end", job=job)


# Passed to the library as they are; it checks the values.
_RANKING = ("vector_weight", "phonetic_weight", "rrf_k", "ident_boost", "fuse_by_document", "group_files",
            "min_max_alpha")
_SEARCH_EXTRA = ("offset", "explain", "without_relevance") + _RANKING
_RETRIEVE_EXTRA = ("max_passages", "candidates", "duplicate_threshold", "passage_words", "relative_floor",
                   "empty_below", "floor_from", "sentence_trim", "sentence_rank", "max_sentences",
                   "file_terms", "tail_words") + _RANKING


def _extra(what: str, given: Dict[str, Any], names: Iterable[str]) -> Dict[str, Any]:
    unknown = set(given) - set(names)
    if unknown:
        raise TypeError(f"{what}() got unknown arguments {sorted(unknown)}")
    return {k: v for k, v in given.items() if v is not None}


def _strings(name: str, values: Iterable[str]) -> List[str]:
    if isinstance(values, str):
        raise InvalidArgumentError(f"{name} must be a list of strings, not one string")
    return [_text(name, v) for v in values]


def _folder_options(attrs: Dict[str, Any], **more: Any) -> Dict[str, Any]:
    opts = {k: v for k, v in more.items() if v is not None}
    if attrs:
        opts["attrs"] = _attrs(attrs)
    return opts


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

    def add_many(self, docs: Iterable[Any], on_progress: Any = None,
                 cancel_event: Optional[threading.Event] = None) -> int:
        """Store many documents at once, all or nothing, and far faster than ``add`` in a loop.

        Each item is ``(id, text)``, ``(id, text, attrs_dict)`` or
        ``{"id": ..., "text": ..., "attrs": {...}}``. Returns how many were stored.

        ``on_progress(done, total)`` is told how many passages are embedded so far.
        Setting ``cancel_event`` from another thread (or from ``on_progress``) raises
        CancelledError and stores nothing.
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
            batch.append({"id": _text(f"document {i}: id", did),
                          "text": _text(f"document {i} ({did!r}): text", text), "attrs": _attrs(attrs or {})})
        if not batch:
            return 0
        handle = self._handle()
        return _run_job(lambda job: _native.call("add_many", handle=handle, docs=batch, **job),
                        on_progress, cancel_event)

    def add_file(self, path: Any, id: Optional[str] = None, *, on_progress: Any = None,
                 cancel_event: Optional[threading.Event] = None, source: Optional[str] = None,
                 root: Any = None, replace_document: bool = False, max_new: Optional[int] = None,
                 **attrs: Any) -> int:
        """Read a PDF or text file, cut it into passages and store them all at once.

        Every passage keeps ``source`` (the file's path) and, for a PDF, ``page`` as
        attributes, plus any ``attrs`` you pass, so a search result tells you where it
        came from. ``id`` names the file in the index (default: its absolute path);
        its passages are stored as ``<id>#p<page>#c<n>``. Adding the same file again
        replaces it. Returns how many passages were stored. Empty, binary and
        unsupported files raise InvalidArgumentError; a missing file, NotFoundError.
        ``on_progress`` and ``cancel_event`` work as in ``add_many``.
        """
        args: Dict[str, Any] = {"handle": self._handle(), "path": _text("path", os.fspath(path)),
                                "attrs": _attrs(attrs)}
        if id is not None:
            args["id"] = _text("id", id)
        args["options"] = _folder_options({}, source=source, max_new=max_new,
                                          root=None if root is None else os.path.abspath(os.fspath(root)),
                                          replace_document=replace_document or None)
        return _run_job(lambda job: _native.call("add_file", **args, **job), on_progress, cancel_event)

    def delete(self, id: str) -> None:
        """Remove a document, or the file add_file stored under id; a missing id is not an error."""
        _native.call("delete", handle=self._handle(), id=_text("id", id))

    def get(self, id: str) -> Dict[str, Any]:
        """Return ``{"id", "text", "attrs"}``; raises NotFoundError if absent."""
        return _native.call("get", handle=self._handle(), id=_text("id", id))

    def _call(self, method: str, **args: Any) -> Any:
        return _native.call(method, handle=self._handle(), **args)

    def add_dir(self, path: Any, *, max_new: Optional[int] = None, on_progress: Any = None,
                cancel_event: Optional[threading.Event] = None, **attrs: Any) -> Dict[str, Any]:
        """Index every text file and PDF of a folder; running it again picks up changes.
        Returns ``{"added", "updated", "unchanged", "removed", "failed", "skipped", "path"}``."""
        handle, spath = self._handle(), _text("path", os.fspath(path))
        options = _folder_options(attrs, max_new=max_new)
        return _run_job(lambda job: _native.call("add_dir", handle=handle, path=spath, options=options, **job),
                        on_progress, cancel_event)

    def add_url(self, address: str, *, ref: Optional[str] = None, cache_dir: Any = None,
                max_new: Optional[int] = None, on_progress: Any = None,
                cancel_event: Optional[threading.Event] = None, **attrs: Any) -> Dict[str, Any]:
        """``add_dir`` for a git repository or a bucket. Your installed git, aws, gsutil or
        azcopy copies it with your own login: never pass an address taken from untrusted text."""
        handle, address = self._handle(), _text("address", address)
        options = _folder_options(attrs, max_new=max_new, ref=ref,
                                  cache_dir=None if cache_dir is None else os.path.abspath(os.fspath(cache_dir)))
        return _run_job(lambda job: _native.call("add_url", handle=handle, path=address, options=options, **job),
                        on_progress, cancel_event)

    def remove_many(self, ids: Iterable[str]) -> None:
        """Remove every document in ``ids``, all in one step."""
        self._call("remove_many", ids=_strings("ids", ids))

    def remove_prefix(self, prefix: str) -> int:
        """Remove every document whose id starts with ``prefix``; returns how many."""
        return self._call("remove_prefix", prefix=_text("prefix", prefix))

    def ids(self, prefix: str = "") -> List[str]:
        """Stored ids that start with ``prefix``."""
        return self._call("ids", prefix=_text("prefix", prefix, allow_empty=True))

    def passages(self, id: str) -> int:
        """How many passages a document is stored as."""
        return self._call("passages", id=_text("id", id))

    def indexed_root(self, id: str) -> str:
        """The folder or file that was asked to be indexed when this id was stored."""
        return self._call("indexed_root", id=_text("id", id))

    def read(self, id: str, *, start_line: Optional[int] = None, end_line: Optional[int] = None,
             page: Optional[int] = None, max_tokens: Optional[int] = None) -> Dict[str, Any]:
        """Lines of a stored document or file."""
        options = _folder_options({}, start_line=start_line, end_line=end_line, page=page, max_tokens=max_tokens)
        return self._call("read", id=_text("id", id), options=options)

    def status(self, sample: int = 0) -> Dict[str, Any]:
        """``{"count", "semantic", "stale", "checked"}``: ``stale`` of ``checked`` long
        documents were stored before passages."""
        status = self._call("status", top_k=sample)
        status.pop("lacks_sentence_vectors", None)
        return status

    def suggest(self, prefix: str, n: int = 10) -> List[str]:
        """Words of the index that start with ``prefix``."""
        return self._call("suggest", prefix=_text("prefix", prefix), top_k=n)

    def facets(self, fields: Iterable[str], top_k: int = 10) -> Dict[str, Any]:
        """Value counts of attributes over every document: ``{field: [{"value", "count"}]}``."""
        return self._call("facets", fields=_strings("fields", fields), top_k=top_k)

    def search_facets(self, query: str, fields: Iterable[str], top_k: int = 10,
                      limit: Optional[int] = None, filter: Optional[dict] = None) -> Dict[str, Any]:
        """``search`` plus value counts over all the matching documents: ``{"results", "facets"}``."""
        options = _folder_options({}, limit=limit, filter=filter)
        return self._call("search_facets", query=_text("query", query), fields=_strings("fields", fields),
                          top_k=top_k, options=options)

    def search(self, query: str, limit: Optional[int] = None, filter: Optional[dict] = None,
               min_relevance: float = 0.0, sort: Optional[str] = None,
               desc: bool = False, **more: Any) -> List[Dict[str, Any]]:
        """Best matches first: ``[{"id", "score", "relevance", "text", "attrs"}]``.

        ``relevance`` (0-1) is how likely the result truly answers the query, unlike
        ``score``, which only ranks results against each other. ``min_relevance=0.5``
        hides results that do not actually match. ``limit`` defaults to the ``limit`` given to
        ``open`` (10 if none). ``sort="year"`` orders by that attribute instead of by score
        (``desc=True`` for largest first); documents without it come last.

        Also: ``offset`` (skip that many), ``explain=True`` (each hit gets ``signals``),
        ``without_relevance``, ``vector_weight``, ``phonetic_weight``, ``rrf_k``,
        ``ident_boost``, and the experimental ``fuse_by_document`` ("best" or "sum"),
        ``group_files`` and ``min_max_alpha``.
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
        opts.update(_extra("search", more, _SEARCH_EXTRA))
        return _native.call("search", handle=self._handle(), query=_text("query", query), options=opts)

    def retrieve(self, query: str, max_tokens: int = 2000, diversity: float = 0.5,
                 filter: Optional[dict] = None, min_relevance: float = 0.0,
                 max_per_source: int = 0, **more: Any) -> Dict[str, Any]:
        """Prompt-ready context: ``{"context", "citations", "tokens", "truncated"}``.

        Passages that do not answer the query are left out. By default (``min_relevance``
        0) those scoring under 0.3 of the best passage are dropped, and nothing is
        returned when the best scores under 0.05. A positive ``min_relevance`` replaces
        that with an absolute bar; a negative number keeps every candidate.
        ``max_per_source`` caps the passages taken from one document (0 = the default,
        1; a negative number is no limit).

        Also the other fields of Go's ``RetrieveOptions``, in snake case (``max_passages``,
        ``candidates``, ``passage_words``, ``tail_words``, ``file_terms``, ...), and the
        ranking options of ``search``.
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
        opts.update(_extra("retrieve", more, _RETRIEVE_EXTRA))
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


# ---- Named collections: index(), search(), read(), remove() ----

_config: Dict[str, Any] = {}


def configure(dir: Any = None, embedder: Optional[str] = None,  # noqa: A002
              api_embedder: Optional[dict] = None, require_semantic: bool = False) -> None:
    """Where collections live (default ``~/.zenith/sdk``) and which model reads
    them: ``"ollama"``, ``"keyword"`` or, left out, the bundled one.

    ``api_embedder={"model": ..., "url": ...}`` uses an OpenAI-compatible API
    instead; the key is read from ``ZENITH_EMBED_API_KEY``, and the text of
    every document and query is sent to the provider.

    With ``require_semantic=True`` a call fails instead of searching by keywords
    only when no model is available.
    """
    config: Dict[str, Any] = {}
    if require_semantic:
        config["require_semantic"] = True
    if dir is not None:
        config["dir"] = os.path.abspath(os.path.expanduser(os.fspath(dir)))
    if embedder is not None:
        config["embedder"] = _text("embedder", embedder)
    if api_embedder is not None:
        if embedder is not None:
            raise InvalidArgumentError("give either embedder or api_embedder, not both")
        if not isinstance(api_embedder, dict) or not api_embedder.get("model"):
            raise InvalidArgumentError('api_embedder must be a dict with at least "model"')
        config["api_embedder"] = dict(api_embedder)
    _config.clear()
    _config.update(config)


def setup_gpu() -> Dict[str, str]:
    """Download what GPU indexing needs (Windows x64, about 280 MB, once) and
    return ``{"dir": ..., "adapter": ...}``. Models opened afterwards index on
    the graphics card; delete the folder, or set ``ZENITH_GPU_DIR=off``, to go
    back to the CPU."""
    return _native.call("gpu_setup")


def _collection(method: str, collection: str, job: Optional[dict] = None, **args: Any) -> Any:
    options = dict(_config, collection=_text("collection", collection))
    options.update({k: v for k, v in args.items() if v is not None})
    return _native.call(method, options=options, **(job or {}))


def index(*, collection: str, path: Any = None, documents: Optional[Iterable[Any]] = None,
          metadata: Optional[dict] = None, on_progress: Any = None,
          cancel_event: Optional[threading.Event] = None, ref: Optional[str] = None) -> Dict[str, Any]:
    """Index a file, a folder, an address, or ``documents=[{"id", "text", "metadata"}]``.

    Running it again on a folder updates changed files and drops deleted ones.
    Returns ``{"added", "updated", "unchanged", "removed", "failed"}``.

    ``path`` may be a git repository (``https://``, ``ssh://``, ``user@host:path``;
    ``ref`` picks a branch or tag), ``s3://``, ``gs://`` or an Azure blob address.
    Your installed git, aws, gsutil or azcopy copies it with your own login; the
    result's ``"path"`` is the local copy. Never pass an address taken from
    untrusted text.

    ``on_progress(done, total)`` counts the passages embedded of the documents or
    of the file at hand. Setting ``cancel_event`` raises CancelledError: a batch of
    documents is then not stored; files of a folder already finished stay.
    """
    if documents is not None:
        docs = []
        for i, d in enumerate(documents):
            if not isinstance(d, dict) or set(d) - {"id", "text", "metadata"}:
                raise InvalidArgumentError(f"documents[{i}] must be a dict with id, text and optionally metadata")
            docs.append({"id": _text(f"documents[{i}].id", d.get("id")),
                         "text": _text(f"documents[{i}] ({d.get('id')!r}): text", d.get("text")),
                         "metadata": _attrs(_flatten(d.get("metadata") or {}))})
        documents = docs
    args = dict(path=None if path is None else _text("path", os.fspath(path)),
                documents=documents, metadata=_attrs(_flatten(metadata or {})),
                ref=None if ref is None else _text("ref", ref))
    return _run_job(lambda job: _collection("collection_index", collection, job, **args),
                    on_progress, cancel_event)


def search(*, collection: str, query: str, mode: Optional[str] = None, top_k: Optional[int] = None,
           filters: Optional[dict] = None, context_budget: Optional[int] = None,
           min_relevance: Optional[float] = None, max_per_source: Optional[int] = None) -> Dict[str, Any]:
    """Evidence for a question: ``{"context", "sources", "tokens", "truncated"}``.

    Each source has ``n`` (its number in ``context``), ``text``, ``id``, ``file``,
    ``start_line``, ``end_line``, ``page`` and ``metadata``. In ``filters`` a
    value means equals, a list any of, ``{"gte", "lte"}`` a range.
    """
    for name, value in (("top_k", top_k), ("context_budget", context_budget)):
        if value is not None and (not isinstance(value, int) or isinstance(value, bool) or value < 1):
            raise InvalidArgumentError(f"{name} must be a positive integer")
    if min_relevance is not None and (not isinstance(min_relevance, (int, float)) or not math.isfinite(min_relevance)
                                      or min_relevance > 1):
        raise InvalidArgumentError("min_relevance must be a number up to 1")
    if max_per_source is not None and (not isinstance(max_per_source, int) or isinstance(max_per_source, bool)):
        raise InvalidArgumentError("max_per_source must be an integer")
    return _collection("collection_search", collection, query=_text("query", query), mode=mode,
                       top_k=top_k, filters=filters, context_budget=context_budget,
                       min_relevance=min_relevance, max_per_source=max_per_source)


def read(*, collection: str, file: Optional[str] = None, id: Optional[str] = None,  # noqa: A002
         start_line: Optional[int] = None, end_line: Optional[int] = None,
         page: Optional[int] = None, max_tokens: Optional[int] = None) -> Dict[str, Any]:
    """Read lines of an indexed file or document, by ``file`` or ``id``."""
    if (file is None) == (id is None):
        raise InvalidArgumentError("read() needs file or id, not both")
    return _collection("collection_read", collection, id=_text("id", file if id is None else id),
                       start_line=start_line, end_line=end_line, page=page, max_tokens=max_tokens)


def remove(*, collection: str, path: Any = None, id: Optional[str] = None) -> bool:  # noqa: A002
    """Remove a document by ``id``, or a file or folder by ``path``. False: there was nothing to remove."""
    return _collection("collection_remove", collection,
                path=None if path is None else _text("path", os.fspath(path)), id=id)


def status(*, collection: str, prefix: Optional[str] = None) -> Dict[str, Any]:
    """What a collection holds: ``{"ids", "count", "semantic", "stale", "checked"}``."""
    return _collection("collection_status", collection, id=prefix)


class Dashboard:
    """A running dashboard; ``url`` is the page. Use as a context manager, or call close().

    ``url`` ends in ``?token=`` and a secret made for this run; without it every request is refused."""

    def __init__(self, handle: int, url: str):
        self._handle, self.url = handle, url

    def close(self) -> None:
        _native.call("ui_stop", options={"handle": self._handle})

    def __enter__(self) -> "Dashboard":
        return self

    def __exit__(self, *exc: Any) -> None:
        self.close()


def ui(port: int = 0) -> Dashboard:
    """Start the dashboard over the collections (as ``configure`` set them), on 127.0.0.1
    only; ``port=0`` takes a free one. It serves while your program runs."""
    reply = _native.call("ui_start", options=dict(_config, port=port))
    return Dashboard(reply["handle"], reply["url"])


def compact(path: Any) -> Dict[str, int]:
    """Merge the segments of an index that is not open: ``{"before", "after"}``."""
    return _native.call("compact", path=os.path.abspath(os.fspath(path)))


def migrate(path: Any, embedder: str = "") -> Dict[str, Any]:
    """Convert an index of an older release, keeping a backup."""
    return _native.call("migrate", path=os.path.abspath(os.fspath(path)), options={"embedder": embedder})


def models(dir: Any = None) -> List[Dict[str, Any]]:  # noqa: A002
    """The embedding models and rerankers that can be run, and which are installed."""
    return _native.call("models", options={} if dir is None else {"dir": os.path.abspath(os.fspath(dir))})


def pull_model(id: str, dir: Any = None) -> Dict[str, str]:  # noqa: A002
    """Download a model or reranker into ``~/.zenith/models`` (or ``dir``): ``{"path"}``."""
    return _native.call("pull_model", id=_text("id", id),
                        options={} if dir is None else {"dir": os.path.abspath(os.fspath(dir))})


def close() -> None:
    """Close every collection opened by the functions above, and every dashboard."""
    _native.call("collection_close")


def open(path: Any = ":memory:", **options: Any) -> Database:  # noqa: A001
    """Open (or create) an index. Options: bm25_only, require_semantic, limit, model, ollama,
    api_embedder, rerank, rerank_model, rerank_depth, rerank_blend, models_dir, read_only,
    recover_from_log, without_word_vectors, without_sentence_vectors, fuzzy_distance,
    cache_size, memory_limit, checkpoint_interval, ann_threshold, ann_threshold_band,
    chunking={"max_tokens", "window", "disabled"} and
    query_cache={"size", "ttl", "redis_addr", "namespace", "semantic_threshold"}."""
    return Database(path, **options)
