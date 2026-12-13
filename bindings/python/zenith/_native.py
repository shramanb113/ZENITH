"""Loading and calling the native library. Nothing else in the package touches ctypes."""
from __future__ import annotations

import ctypes
import json
import os
import platform
import sys
import threading
from pathlib import Path
from typing import Any, Optional

from .errors import BY_CODE, ForkError, LibraryError, ZenithError

# The wrapper and the library agree on this number; a mismatch means one of
# them is stale.
ABI_VERSION = 1

_lock = threading.Lock()
_lib: Optional[ctypes.CDLL] = None
_loaded_pid: Optional[int] = None
_info: Optional[dict] = None


def _lib_name() -> str:
    if sys.platform == "win32":
        return "libzenith.dll"
    if sys.platform == "darwin":
        return "libzenith.dylib"
    return "libzenith.so"


def _candidates() -> list:
    env = os.environ.get("ZENITH_LIB")
    if env:
        return [Path(env)]
    here = Path(__file__).resolve().parent
    return [here / "_lib" / _lib_name(), here / _lib_name()]


def _platform_tag() -> str:
    return f"{sys.platform}/{platform.machine() or 'unknown'}"


def _load() -> ctypes.CDLL:
    global _lib, _loaded_pid, _info
    if _lib is not None:
        if os.getpid() != _loaded_pid:
            raise ForkError(
                "ZENITH cannot be used in a forked child process (its native runtime does not "
                "survive fork). Open the database after forking, or use multiprocessing's 'spawn' method."
            )
        return _lib
    with _lock:
        if _lib is not None:
            return _load()
        tried = _candidates()
        path = next((p for p in tried if p.is_file()), None)
        if path is None:
            raise LibraryError(
                f"Could not find {_lib_name()} for {_platform_tag()}. Looked in: "
                + ", ".join(str(p) for p in tried)
                + ". Reinstall the package (a prebuilt wheel exists for your platform only if pip "
                "did not fall back to the source distribution), or set ZENITH_LIB to the library path."
            )
        try:
            lib = ctypes.CDLL(str(path))
        except OSError as e:
            raise LibraryError(f"Found {path} but could not load it ({e}). It may be built for a "
                               f"different platform than {_platform_tag()}.") from e
        for sym in ("zenith_call", "zenith_free"):
            if not hasattr(lib, sym):
                raise LibraryError(f"{path} is not a ZENITH library (missing {sym}).")
        lib.zenith_call.argtypes = [ctypes.c_char_p, ctypes.c_char_p]
        lib.zenith_call.restype = ctypes.c_void_p
        lib.zenith_free.argtypes = [ctypes.c_void_p]
        lib.zenith_free.restype = None
        _lib, _loaded_pid = lib, os.getpid()
        info = _raw_call(lib, "version", {})
        if info.get("abi") != ABI_VERSION:
            _lib = None
            raise LibraryError(
                f"{path} speaks ABI {info.get('abi')} but this package needs ABI {ABI_VERSION}; "
                "upgrade or reinstall so the package and the library match."
            )
        _info = info
        return lib


def _raw_call(lib: ctypes.CDLL, method: str, args: dict) -> Any:
    try:
        payload = json.dumps(args, allow_nan=False, ensure_ascii=True).encode("ascii")
    except (TypeError, ValueError) as e:
        from .errors import InvalidArgumentError

        raise InvalidArgumentError(f"argument cannot be sent to ZENITH: {e}") from None
    ptr = lib.zenith_call(method.encode("ascii"), payload)
    if not ptr:
        raise LibraryError("the native library returned no reply")
    try:
        raw = ctypes.string_at(ptr)
    finally:
        lib.zenith_free(ptr)
    reply = json.loads(raw.decode("utf-8"))
    if reply.get("ok"):
        return reply.get("result")
    cls = BY_CODE.get(reply.get("code", ""), ZenithError)
    raise cls(reply.get("error", "unknown error"))


def call(method: str, **args: Any) -> Any:
    """Call a native method; raises a specific ZenithError subclass on failure."""
    return _raw_call(_load(), method, args)


def info() -> dict:
    """{"abi": int, "version": str} of the loaded library."""
    _load()
    return dict(_info or {})
