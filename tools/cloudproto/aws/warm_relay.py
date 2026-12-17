"""Trusted client-side framing and regional snapshot substitution for pooled SPEC-0150 relay.

Wraps the Go ``relay --pooled`` stdin stream with ``ObjectWriter(stream, directory)``.
``publish(ciphertext)`` pre-stages immutable sealed snapshot bytes at ``directory/<sha256>``
and ``write(...)`` intercepts matching u32 big-endian length-prefixed raw ciphertext frames,
replacing only matching raw frames with a 44-byte opaque reference header so the control
stream remains untouched and raw snapshots never traverse the control pipe.
"""

from __future__ import annotations

import hashlib
import os
import re
import secrets
import stat
import struct
import threading
from pathlib import Path
from typing import Any

MAX_CONTROL_FRAME_BYTES = 10 * 1024 * 1024
MAX_OBJECT_BYTES = 128 * 1024 * 1024
MAX_FRAME_BYTES = MAX_OBJECT_BYTES

OBJECT_REF_HEADER = 0xFFFFFFFF
OBJECT_REF_MAGIC = b"RZO\x01"
OBJECT_REF_WIRE_BYTES = 44

_HEADER_STRUCT = struct.Struct(">I")
_REF_PREFIX_STRUCT = struct.Struct(">I4sI")
_HEX64_RE = re.compile(r"^[0-9a-f]{64}$")
_SAFE_PREFIX_SEG_RE = re.compile(r"^[A-Za-z0-9._-]+$")

_STATE_HEADER = 0
_STATE_PASSTHROUGH = 1
_STATE_CANDIDATE = 2

_SMALL_CANDIDATE_BUF_BYTES = 16 * 1024 * 1024
_STREAM_CHUNK_BYTES = 64 * 1024
_O_NOFOLLOW = getattr(os, "O_NOFOLLOW", 0)


class WarmRelayError(RuntimeError):
    """Base error for persistent warm relay framing and object substitution."""


class WarmRelayValidationError(WarmRelayError, ValueError):
    """Raised when inputs, paths, or wire frames violate bounds."""


class WarmRelayIntegrityError(WarmRelayError):
    """Raised when a staged object fails immutability or SHA-256 checks."""


class WarmRelayStateError(WarmRelayError):
    """Raised when a poisoned ObjectWriter is used after a framing or stream error."""


def _as_byte_view(data: Any) -> memoryview:
    if not isinstance(data, (bytes, bytearray, memoryview)):
        raise TypeError("expected bytes-like object")
    view = memoryview(data)
    if view.ndim != 1 or view.format != "B":
        view = view.cast("B")
    return view


def _write_all(stream: Any, data: bytes | bytearray | memoryview) -> None:
    view = _as_byte_view(data)
    while view:
        written = stream.write(view)
        if written is None or written <= 0:
            raise OSError("short write to underlying relay stream")
        view = view[written:]


def _read_exact(stream: Any, count: int) -> bytes:
    buf = bytearray()
    while len(buf) < count:
        chunk = stream.read(count - len(buf))
        if not chunk:
            break
        buf.extend(chunk)
    return bytes(buf)


def encode_frame(
    payload: bytes | bytearray | memoryview,
    *,
    max_bytes: int = MAX_FRAME_BYTES,
) -> bytes:
    """Encode one u32 big-endian length-prefixed payload frame."""
    if not (1 <= max_bytes <= MAX_FRAME_BYTES):
        raise WarmRelayValidationError("max_bytes out of bounds")
    view = _as_byte_view(payload)
    length = len(view)
    if length < 1 or length > max_bytes:
        raise WarmRelayValidationError(
            f"frame payload length {length} outside [1, {max_bytes}]"
        )
    return _HEADER_STRUCT.pack(length) + view.tobytes()


def encode_object_ref(sha256_hex: str, size: int) -> bytes:
    """Encode a 44-byte opaque object reference frame using the reserved header."""
    if not isinstance(sha256_hex, str) or not _HEX64_RE.fullmatch(sha256_hex):
        raise WarmRelayValidationError("sha256 must be 64 lowercase hex characters")
    if isinstance(size, bool) or not isinstance(size, int) or not (1 <= size <= MAX_OBJECT_BYTES):
        raise WarmRelayValidationError(
            f"object size must be an integer in [1, {MAX_OBJECT_BYTES}]"
        )
    return _REF_PREFIX_STRUCT.pack(OBJECT_REF_HEADER, OBJECT_REF_MAGIC, size) + bytes.fromhex(
        sha256_hex
    )


def write_frame(
    stream: Any,
    payload: bytes | bytearray | memoryview,
    *,
    max_bytes: int = MAX_FRAME_BYTES,
) -> None:
    """Write one u32 big-endian framed payload to stream and flush."""
    _write_all(stream, encode_frame(payload, max_bytes=max_bytes))
    if hasattr(stream, "flush"):
        stream.flush()


def read_frame(
    stream: Any,
    *,
    max_bytes: int = MAX_CONTROL_FRAME_BYTES,
) -> bytes | None:
    """Read one u32 big-endian framed payload from stream.

    Returns None on clean EOF at a frame boundary; raises WarmRelayError on
    truncation, zero-length frames, reserved headers, or lengths exceeding max_bytes.
    """
    if not (1 <= max_bytes <= MAX_FRAME_BYTES):
        raise WarmRelayValidationError("max_bytes out of bounds")
    hdr = _read_exact(stream, 4)
    if len(hdr) == 0:
        return None
    if len(hdr) < 4:
        raise WarmRelayError("truncated frame header from relay")
    (length,) = _HEADER_STRUCT.unpack(hdr)
    if length == 0 or length > max_bytes:
        raise WarmRelayError(f"frame length {length} outside [1, {max_bytes}]")
    payload = _read_exact(stream, length)
    if len(payload) < length:
        raise WarmRelayError("truncated frame payload from relay")
    return payload


def _validate_directory(directory: Path | str) -> Path:
    if not isinstance(directory, (Path, str)):
        raise TypeError("directory must be a Path or str")
    raw_str = os.fspath(directory)
    if not raw_str or "\x00" in raw_str:
        raise WarmRelayValidationError("object directory path is invalid")
    path = Path(raw_str)
    if path.is_symlink():
        raise WarmRelayValidationError("object directory must not be a symlink")
    if path.exists():
        if not path.is_dir():
            raise WarmRelayValidationError("object directory path is not a directory")
    else:
        path.mkdir(parents=True, exist_ok=True)
        os.chmod(path, 0o700)
    resolved = path.resolve()
    if not resolved.is_dir():
        raise WarmRelayValidationError("resolved object directory is not a directory")
    return resolved


def _open_regular_nofollow(path: Path) -> Any:
    flags = os.O_RDONLY | _O_NOFOLLOW
    fd = os.open(os.fspath(path), flags)
    try:
        st = os.fstat(fd)
        if not stat.S_ISREG(st.st_mode):
            raise WarmRelayIntegrityError("staged object path is not a regular file")
        return os.fdopen(fd, "rb")
    except Exception:
        os.close(fd)
        raise


def _verify_staged_file(path: Path, expected_digest: str, expected_size: int) -> None:
    try:
        with _open_regular_nofollow(path) as handle:
            st = os.fstat(handle.fileno())
            if st.st_size != expected_size:
                raise WarmRelayIntegrityError("existing staged object size mismatch")
            hasher = hashlib.sha256()
            total = 0
            while True:
                chunk = handle.read(_STREAM_CHUNK_BYTES)
                if not chunk:
                    break
                total += len(chunk)
                hasher.update(chunk)
            if total != expected_size or hasher.hexdigest() != expected_digest:
                raise WarmRelayIntegrityError("existing staged object sha256 mismatch")
    except WarmRelayIntegrityError:
        raise
    except OSError as exc:
        raise WarmRelayIntegrityError(f"existing staged object inaccessible: {exc}") from exc


def _stage_immutable_object(
    directory: Path,
    view: memoryview,
    digest: str,
) -> bool:
    """Stage bytes immutably at directory/<digest>. Returns True if newly written."""
    if not _HEX64_RE.fullmatch(digest):
        raise WarmRelayValidationError("invalid sha256 digest")
    target = directory / digest
    if target.is_symlink():
        raise WarmRelayIntegrityError("staged object target is a symlink")
    if target.exists():
        _verify_staged_file(target, digest, len(view))
        return False

    tmp_name = f".stage-{secrets.token_hex(12)}.tmp"
    tmp_path = directory / tmp_name
    fd = os.open(
        os.fspath(tmp_path),
        os.O_WRONLY | os.O_CREAT | os.O_EXCL | _O_NOFOLLOW,
        0o600,
    )
    try:
        offset = 0
        total = len(view)
        while offset < total:
            end = min(offset + _STREAM_CHUNK_BYTES, total)
            chunk = view[offset:end]
            written = os.write(fd, chunk)
            if written <= 0:
                raise OSError("short write staging object file")
            offset += written
        os.fsync(fd)
    except Exception:
        os.close(fd)
        tmp_path.unlink(missing_ok=True)
        raise
    else:
        os.close(fd)

    try:
        os.replace(tmp_path, target)
    except Exception:
        tmp_path.unlink(missing_ok=True)
        raise
    return True


def build_relay_command(
    relay_bin: Path | str,
    *,
    socket_path: Path | str,
    objects_dir: Path | str | None = None,
    vsock_port: int = 0,
    bucket: str | None = None,
    region: str | None = None,
    object_prefix: str | None = None,
    s3_endpoint: str | None = None,
    idle_timeout: str | None = None,
    max_lifetime: str | None = None,
    max_frames: int | None = None,
) -> list[str]:
    """Build a validated argv list for running the Go relay in --pooled mode."""
    bin_str = os.fspath(relay_bin)
    sock_str = os.fspath(socket_path)
    if not bin_str or "\x00" in bin_str:
        raise WarmRelayValidationError("relay_bin is required")
    if not sock_str or "\x00" in sock_str:
        raise WarmRelayValidationError("socket_path is required")
    if isinstance(vsock_port, bool) or not isinstance(vsock_port, int) or not (0 <= vsock_port <= 0xFFFFFFFF):
        raise WarmRelayValidationError("vsock_port must be in [0, 2^32-1]")
    if objects_dir is not None and (bucket is not None or region is not None or object_prefix is not None or s3_endpoint is not None):
        raise WarmRelayValidationError("objects_dir cannot be combined with S3 flags")

    cmd = [bin_str, "--pooled", "--socket", sock_str]
    if vsock_port > 0:
        cmd.extend(["--vsock-port", str(vsock_port)])
    if objects_dir is not None:
        obj_str = os.fspath(objects_dir)
        if not obj_str or "\x00" in obj_str:
            raise WarmRelayValidationError("objects_dir is invalid")
        cmd.extend(["--objects", obj_str])
    elif bucket is not None or region is not None or object_prefix is not None or s3_endpoint is not None:
        if not bucket or not region:
            raise WarmRelayValidationError("both bucket and region are required for S3 mode")
        cmd.extend(["--bucket", bucket, "--region", region])
        if object_prefix is not None:
            parts = object_prefix.split("/")
            if not object_prefix or any(not p or p in (".", "..") or not _SAFE_PREFIX_SEG_RE.fullmatch(p) for p in parts):
                raise WarmRelayValidationError("object_prefix contains invalid segment")
            cmd.extend(["--object-prefix", object_prefix])
        if s3_endpoint is not None:
            cmd.extend(["--s3-endpoint", s3_endpoint])
    if idle_timeout is not None:
        cmd.extend(["--idle-timeout", idle_timeout])
    if max_lifetime is not None:
        cmd.extend(["--max-lifetime", max_lifetime])
    if max_frames is not None:
        if isinstance(max_frames, bool) or not isinstance(max_frames, int) or max_frames <= 0:
            raise WarmRelayValidationError("max_frames must be a positive integer")
        cmd.extend(["--max-frames", str(max_frames)])
    return cmd


class ObjectWriter:
    """File-like binary writer wrapping relay stdin with transparent raw snapshot substitution.

    Callers write standard u32 big-endian length-prefixed frames via ``write()``, ``flush()``,
    and ``close()``. Any raw payload previously staged via ``publish(ciphertext)`` is detected
    by exact frame length + SHA-256 digest and replaced on the wire to the relay by a 44-byte
    opaque reference frame (reserved header ``0xFFFFFFFF`` + ``RZO\\x01`` + size + sha256).
    All other frames (including JSON control frames and non-matching frames of the same length)
    pass through unmodified.
    """

    def __init__(
        self,
        stream: Any,
        directory: Path | str,
        *,
        max_frame_bytes: int = MAX_OBJECT_BYTES,
        max_object_bytes: int = MAX_OBJECT_BYTES,
    ) -> None:
        if stream is None or not hasattr(stream, "write"):
            raise TypeError("stream must provide a binary write() method")
        if isinstance(max_frame_bytes, bool) or not isinstance(max_frame_bytes, int) or not (1 <= max_frame_bytes <= MAX_FRAME_BYTES):
            raise WarmRelayValidationError(f"max_frame_bytes must be in [1, {MAX_FRAME_BYTES}]")
        if isinstance(max_object_bytes, bool) or not isinstance(max_object_bytes, int) or not (1 <= max_object_bytes <= MAX_OBJECT_BYTES):
            raise WarmRelayValidationError(f"max_object_bytes must be in [1, {MAX_OBJECT_BYTES}]")

        self._stream = stream
        self._directory = _validate_directory(directory)
        self._max_frame_bytes = max_frame_bytes
        self._max_object_bytes = max_object_bytes

        self._lock = threading.RLock()
        self._closed = False
        self._poisoned = False

        # Map byte length -> set of lowercase 64-hex sha256 digests staged via publish().
        self._published_by_len: dict[int, set[str]] = {}

        # Framing state machine.
        self._state = _STATE_HEADER
        self._hdr_buf = bytearray()
        self._remaining = 0

        # Candidate matching state for frames whose length matches a published object.
        self._cand_len = 0
        self._cand_received = 0
        self._cand_hasher: Any = None
        self._cand_digests: set[str] = set()
        self._cand_buf = bytearray()
        self._cand_files: dict[str, Any] = {}

        # Counters for diagnostics and tests.
        self._publish_writes = 0
        self._publish_dedup_hits = 0
        self._substituted_frames = 0
        self._substituted_bytes = 0
        self._passthrough_frames = 0

    @property
    def directory(self) -> Path:
        return self._directory

    @property
    def closed(self) -> bool:
        return self._closed

    @property
    def publish_writes(self) -> int:
        return self._publish_writes

    @property
    def publish_dedup_hits(self) -> int:
        return self._publish_dedup_hits

    @property
    def substituted_frames(self) -> int:
        return self._substituted_frames

    @property
    def substituted_bytes(self) -> int:
        return self._substituted_bytes

    @property
    def passthrough_frames(self) -> int:
        return self._passthrough_frames

    def writable(self) -> bool:
        return not self._closed

    def readable(self) -> bool:
        return False

    def seekable(self) -> bool:
        return False

    def __enter__(self) -> ObjectWriter:
        return self

    def __exit__(self, exc_type, exc, tb) -> None:
        self.close()

    def _require_open(self) -> None:
        if self._closed:
            raise ValueError("I/O operation on closed file")
        if self._poisoned:
            raise WarmRelayStateError("ObjectWriter is poisoned after a framing or stream error")

    def _close_candidate_files(self) -> None:
        for fh in self._cand_files.values():
            try:
                fh.close()
            except OSError:
                pass
        self._cand_files.clear()

    def _reset_candidate_state(self) -> None:
        self._close_candidate_files()
        self._hdr_buf.clear()
        self._cand_len = 0
        self._cand_received = 0
        self._cand_hasher = None
        self._cand_digests.clear()
        self._cand_buf.clear()
        self._state = _STATE_HEADER

    def publish(self, ciphertext: bytes | bytearray | memoryview) -> str:
        """Pre-stage immutable ciphertext at directory/<sha256> and register it for substitution."""
        view = _as_byte_view(ciphertext)
        length = len(view)
        if length < 1 or length > self._max_object_bytes:
            raise WarmRelayValidationError(
                f"ciphertext length {length} outside [1, {self._max_object_bytes}]"
            )
        digest = hashlib.sha256(view).hexdigest()

        with self._lock:
            self._require_open()
            wrote_new = _stage_immutable_object(self._directory, view, digest)
            if wrote_new:
                self._publish_writes += 1
            else:
                self._publish_dedup_hits += 1
            self._published_by_len.setdefault(length, set()).add(digest)
        return digest

    def _emit_to_stream(self, data: bytes | bytearray | memoryview) -> None:
        try:
            _write_all(self._stream, data)
        except Exception:
            self._poisoned = True
            self._close_candidate_files()
            raise

    def _replay_file_prefix(self, digest: str, length: int) -> None:
        path = self._directory / digest
        with _open_regular_nofollow(path) as handle:
            remaining = length
            while remaining > 0:
                chunk = handle.read(min(_STREAM_CHUNK_BYTES, remaining))
                if not chunk:
                    self._poisoned = True
                    raise WarmRelayIntegrityError("staged object truncated during prefix replay")
                self._emit_to_stream(chunk)
                remaining -= len(chunk)

    def write(self, data: bytes | bytearray | memoryview) -> int:
        view = _as_byte_view(data)
        total_len = len(view)

        with self._lock:
            self._require_open()
            if total_len == 0:
                return 0

            pos = 0
            while pos < total_len:
                if self._state == _STATE_HEADER:
                    need = 4 - len(self._hdr_buf)
                    take = min(need, total_len - pos)
                    self._hdr_buf.extend(view[pos : pos + take])
                    pos += take
                    if len(self._hdr_buf) < 4:
                        continue

                    (frame_len,) = _HEADER_STRUCT.unpack(self._hdr_buf)
                    if frame_len == 0 or frame_len > self._max_frame_bytes:
                        self._poisoned = True
                        self._hdr_buf.clear()
                        raise WarmRelayValidationError(
                            f"frame length {frame_len} outside [1, {self._max_frame_bytes}]"
                        )

                    candidates = self._published_by_len.get(frame_len)
                    if not candidates:
                        self._emit_to_stream(self._hdr_buf)
                        self._hdr_buf.clear()
                        self._remaining = frame_len
                        self._passthrough_frames += 1
                        self._state = _STATE_PASSTHROUGH
                        continue

                    if total_len - pos >= frame_len:
                        payload_slice = view[pos : pos + frame_len]
                        digest = hashlib.sha256(payload_slice).hexdigest()
                        if digest in candidates:
                            self._emit_to_stream(encode_object_ref(digest, frame_len))
                            self._substituted_frames += 1
                            self._substituted_bytes += frame_len
                        else:
                            self._emit_to_stream(self._hdr_buf)
                            self._emit_to_stream(payload_slice)
                            self._passthrough_frames += 1
                        pos += frame_len
                        self._hdr_buf.clear()
                        continue

                    # Payload starts in a subsequent slice or write(); keep candidate state.
                    self._cand_len = frame_len
                    self._cand_received = 0
                    self._cand_hasher = hashlib.sha256()
                    self._cand_digests = set(candidates)
                    self._cand_buf.clear()
                    self._close_candidate_files()
                    self._state = _STATE_CANDIDATE
                    continue

                if self._state == _STATE_PASSTHROUGH:
                    take = min(self._remaining, total_len - pos)
                    self._emit_to_stream(view[pos : pos + take])
                    pos += take
                    self._remaining -= take
                    if self._remaining == 0:
                        self._state = _STATE_HEADER
                    continue

                # _STATE_CANDIDATE
                if self._cand_received == 0 and (total_len - pos) >= self._cand_len:
                    payload_slice = view[pos : pos + self._cand_len]
                    digest = hashlib.sha256(payload_slice).hexdigest()
                    if digest in self._cand_digests:
                        self._emit_to_stream(encode_object_ref(digest, self._cand_len))
                        self._substituted_frames += 1
                        self._substituted_bytes += self._cand_len
                    else:
                        self._emit_to_stream(self._hdr_buf)
                        self._emit_to_stream(payload_slice)
                        self._passthrough_frames += 1
                    pos += self._cand_len
                    self._reset_candidate_state()
                    continue

                take = min(self._cand_len - self._cand_received, total_len - pos)
                chunk = view[pos : pos + take]
                pos += take

                if self._cand_len <= _SMALL_CANDIDATE_BUF_BYTES:
                    self._cand_buf.extend(chunk)
                    self._cand_hasher.update(chunk)
                    self._cand_received += take
                    if self._cand_received == self._cand_len:
                        digest = self._cand_hasher.hexdigest()
                        if digest in self._cand_digests:
                            self._emit_to_stream(encode_object_ref(digest, self._cand_len))
                            self._substituted_frames += 1
                            self._substituted_bytes += self._cand_len
                        else:
                            self._emit_to_stream(self._hdr_buf)
                            self._emit_to_stream(self._cand_buf)
                            self._passthrough_frames += 1
                        self._reset_candidate_state()
                    continue

                # Large chunked payload (>16 MiB): stream-compare against staged files in O(1) RAM.
                if not self._cand_files:
                    try:
                        for cand in sorted(self._cand_digests):
                            self._cand_files[cand] = _open_regular_nofollow(self._directory / cand)
                    except Exception:
                        self._poisoned = True
                        self._close_candidate_files()
                        raise

                chunk_bytes = chunk.tobytes()
                self._cand_hasher.update(chunk_bytes)
                last_matching_digest: str | None = None
                next_files: dict[str, Any] = {}
                for cand, fh in self._cand_files.items():
                    last_matching_digest = cand
                    staged_chunk = fh.read(take)
                    if len(staged_chunk) == take and staged_chunk == chunk_bytes:
                        next_files[cand] = fh
                    else:
                        try:
                            fh.close()
                        except OSError:
                            pass
                self._cand_files = next_files

                if not self._cand_files:
                    # All candidates diverged: emit header + matched prefix + current chunk.
                    prefix_len = self._cand_received
                    rem = self._cand_len - (prefix_len + take)
                    self._emit_to_stream(self._hdr_buf)
                    if prefix_len > 0:
                        assert last_matching_digest is not None
                        self._replay_file_prefix(last_matching_digest, prefix_len)
                    self._emit_to_stream(chunk_bytes)
                    self._passthrough_frames += 1
                    self._reset_candidate_state()
                    if rem > 0:
                        self._remaining = rem
                        self._state = _STATE_PASSTHROUGH
                    continue

                self._cand_received += take
                if self._cand_received == self._cand_len:
                    digest = self._cand_hasher.hexdigest()
                    if digest not in self._cand_digests:
                        self._poisoned = True
                        self._reset_candidate_state()
                        raise WarmRelayIntegrityError(
                            "staged candidate object changed during streaming match"
                        )
                    self._emit_to_stream(encode_object_ref(digest, self._cand_len))
                    self._substituted_frames += 1
                    self._substituted_bytes += self._cand_len
                    self._reset_candidate_state()

            return total_len

    def flush(self) -> None:
        with self._lock:
            if self._closed:
                raise ValueError("I/O operation on closed file")
            if hasattr(self._stream, "flush"):
                self._stream.flush()

    def close(self) -> None:
        with self._lock:
            if self._closed:
                return
            self._close_candidate_files()
            self._closed = True
            if hasattr(self._stream, "close"):
                self._stream.close()
