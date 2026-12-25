"""Exceptions raised by ZENITH. Each has a stable meaning; catch the specific one."""
from __future__ import annotations


class ZenithError(Exception):
    """Base class for every error this package raises."""

    code = "internal"


class InvalidArgumentError(ZenithError, ValueError):
    """A value was rejected: empty or reserved id, empty text, bad attribute, bad filter."""

    code = "invalid_argument"


class NotFoundError(ZenithError, KeyError):
    """The document does not exist."""

    code = "not_found"

    def __str__(self) -> str:  # KeyError would repr() the message
        return Exception.__str__(self)


class ClosedError(ZenithError):
    """The database was closed."""

    code = "closed"


class LockedError(ZenithError):
    """Another database object or process already has this file open."""

    code = "locked"


class SemanticUnavailableError(ZenithError):
    """Semantic search was required but no embedding model could be loaded."""

    code = "semantic_unavailable"


class EmbedderMismatchError(ZenithError):
    """The index was built with a different embedding model."""

    code = "embedder_mismatch"


class IncompatibleVersionError(ZenithError):
    """The index file uses an older on-disk format and must be migrated."""

    code = "incompatible_version"


class IndexFullError(ZenithError):
    """The configured memory limit was reached."""

    code = "index_full"


class EmbeddingError(ZenithError):
    """A remote embedding model failed or refused the request. Nothing was stored."""

    code = "embedding"


class CorruptIndexError(ZenithError):
    """The index files are damaged and could not be opened."""

    code = "corrupt"


class UnreadableFileError(ZenithError):
    """The file is corrupt, encrypted or not what its name says."""

    code = "unreadable_file"


class ReadOnlyError(ZenithError):
    """The database is open read-only."""

    code = "read_only"


class CancelledError(ZenithError):
    """The call was stopped by its cancel_event before anything more was stored."""

    code = "cancelled"


class LibraryError(ZenithError):
    """The native library is missing, unloadable, or the wrong version."""

    code = "library"


class ForkError(ZenithError):
    """ZENITH was used in a forked child process, which the native runtime cannot survive.

    Open the database after forking (or use the "spawn" start method).
    """

    code = "fork"


BY_CODE = {
    c.code: c
    for c in (
        InvalidArgumentError, NotFoundError, ClosedError, LockedError, SemanticUnavailableError,
        EmbedderMismatchError, IncompatibleVersionError, IndexFullError, EmbeddingError, CancelledError,
        CorruptIndexError, UnreadableFileError, ReadOnlyError,
    )
}
