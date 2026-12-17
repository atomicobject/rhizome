"""Workstation confidential v2 pooled-guest protocol counterpart to Go cloudguest --pooled."""

from __future__ import annotations

import base64
import hashlib
import hmac
import json
import math
import os
import struct
import threading
import time
from collections.abc import Callable
from contextlib import suppress
from dataclasses import dataclass, field
from enum import Enum
from typing import Any, BinaryIO, Self

import protocol
from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives import hashes
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.hkdf import HKDF
from protocol import (
    DEFAULT_GRANT_TTL_SECONDS,
    MAX_CIPHERTEXT_BYTES,
    MAX_DOCUMENT_BYTES,
    MAX_ENVELOPE_BYTES,
    MAX_GRANT_TTL_MS,
    MAX_GRANT_TTL_SECONDS,
    MAX_PUBLIC_KEY_BYTES,
    MAX_REPLY_CIPHERTEXT_BYTES,
    AttestFn,
    AuthenticationError,
    AuthorizeFn,
    GrantExpiredError,
    GuestError,
    ProtocolError,
    ReplayError,
    StaleHandleError,
    StaleReplyError,
    StateError,
    WrapFn,
    issuer_public_key_hex,
)

PROTOCOL_VERSION = 2

MAX_CONCURRENT_REQUESTS = 8
MAX_CONTROL_FRAME_BYTES = 256 * 1024
MAX_REPLY_FRAME_BYTES = 10 * 1024 * 1024

_DIR_C2G_REQ = 0x01
_DIR_G2C_REPLY = 0x02
_DIR_C2G_CANCEL = 0x03

_WRITE_CHUNK_BYTES = 256 * 1024
_MAX_CANCELLED_TRACKED = 64
_MAX_VALID_SEQ = (1 << 62) - 1

_DOMAIN_ASSIGN_V2 = b"rhizome-cloudproto-assign-v2"
_DOMAIN_CHALLENGE_V2 = b"rhizome-cloudproto-challenge-v2"
_DOMAIN_PROOF_V2 = b"rhizome-cloudproto-proof-v2"
_DOMAIN_C2G_V2 = b"rhizome-cloudproto-c2g-v2"
_DOMAIN_G2C_V2 = b"rhizome-cloudproto-g2c-v2"
_DOMAIN_C2G_IV_V2 = b"rhizome-cloudproto-c2g-iv-v2"
_DOMAIN_G2C_IV_V2 = b"rhizome-cloudproto-g2c-iv-v2"
_DOMAIN_OPEN_V2 = b"rhizome-cloudproto-open-v2"
_DOMAIN_OPEN_ACK_V2 = b"rhizome-cloudproto-open-ack-v2"
_DOMAIN_REQ_DIGEST_V2 = b"rhizome-cloudproto-req-digest-v2"
_DOMAIN_GRANT_V2 = b"rhizome-cloudproto-grant-v2"
_DOMAIN_REQ_AAD_V2 = b"rhizome-cloudproto-req-v2"
_DOMAIN_RESP_AAD_V2 = b"rhizome-cloudproto-resp-v2"
_DOMAIN_CANCEL_AAD_V2 = b"rhizome-cloudproto-cancel-v2"

__all__ = [
    "DEFAULT_GRANT_TTL_SECONDS",
    "MAX_CIPHERTEXT_BYTES",
    "MAX_CONCURRENT_REQUESTS",
    "MAX_CONTROL_FRAME_BYTES",
    "MAX_GRANT_TTL_SECONDS",
    "MAX_REPLY_FRAME_BYTES",
    "PROTOCOL_VERSION",
    "AttestFn",
    "AuthenticationError",
    "AuthorizeFn",
    "GrantExpiredError",
    "GuestError",
    "PooledGuest",
    "ProtocolError",
    "ReplayError",
    "RequestCancelledError",
    "StaleHandleError",
    "StaleReplyError",
    "StateError",
    "WrapFn",
    "issuer_public_key_hex",
    "read_frame",
    "read_json_frame",
    "write_frame",
    "write_json_frame",
]


class RequestCancelledError(ProtocolError):
    """Raised when an individual request is cancelled by the caller or guest."""


class _State(Enum):
    BOOTED = "booted"
    STARTING = "starting"
    READY = "ready"
    FAILED = "failed"
    CLOSED = "closed"


@dataclass
class _PendingRequest:
    seq: int
    operation: str
    req_digest: bytes
    req_nonce: bytes
    event: threading.Event = field(default_factory=threading.Event)
    result: list[str] | bytes | None = None
    error: Exception | None = None


def _lp(data: bytes) -> bytes:
    return struct.pack(">I", len(data)) + data


def _lp_str(value: str) -> bytes:
    return _lp(value.encode("utf-8"))


def _be64(value: int) -> bytes:
    return struct.pack(">Q", value)


def _b64e(data: bytes) -> str:
    return base64.b64encode(data).decode("ascii")


def _b64d(value: Any, *, max_bytes: int, exact_len: int | None = None) -> bytes:
    return protocol._b64d(value, max_bytes=max_bytes, exact_len=exact_len)


def _decode_hex32(value: Any, name: str) -> tuple[str, bytes]:
    if not isinstance(value, str) or len(value) != 64:
        raise AuthenticationError(f"{name} must be 64 lowercase hex characters")
    for ch in value:
        if ch not in "0123456789abcdef":
            raise AuthenticationError(f"{name} must be lowercase hex")
    return value, bytes.fromhex(value)


def _is_exact_int(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def _milliseconds(value: Any) -> float | None:
    if value is not None and (type(value) not in (int, float) or not 0 <= value < math.inf):
        raise AuthenticationError("malformed guest timing")
    return value


def _derive_keys_v2(secret: bytes, challenge_transcript_hash: bytes) -> tuple[bytes, bytes, bytes, bytes, bytes]:
    def expand(info: bytes, length: int) -> bytes:
        return HKDF(
            algorithm=hashes.SHA256(),
            length=length,
            salt=challenge_transcript_hash,
            info=info,
        ).derive(secret)

    return (
        expand(_DOMAIN_PROOF_V2, 32),
        expand(_DOMAIN_C2G_V2, 32),
        expand(_DOMAIN_G2C_V2, 32),
        expand(_DOMAIN_C2G_IV_V2, 12),
        expand(_DOMAIN_G2C_IV_V2, 12),
    )


def _compute_proof_v2(proof_key: bytes, challenge_transcript_hash: bytes, handshake_nonce: bytes) -> bytes:
    buf = _lp(_DOMAIN_PROOF_V2) + _lp(challenge_transcript_hash) + _lp(handshake_nonce)
    return hmac.new(proof_key, buf, hashlib.sha256).digest()


def _derive_nonce_v2(iv: bytes, direction: int, seq: int) -> bytes:
    mask = struct.pack(">3xBQ", direction, seq)
    return bytes(a ^ b for a, b in zip(iv, mask, strict=True))


def _request_digest_v2(operation: str, value: str) -> bytes:
    return hashlib.sha256(_lp(_DOMAIN_REQ_DIGEST_V2) + _lp_str(operation) + _lp_str(value)).digest()


def _error_from_code(code: Any) -> ProtocolError:
    if code == "cancelled":
        return RequestCancelledError("guest cancelled request")
    return protocol._error_from_code(code)


def _write_all(writer: BinaryIO, data: bytes | memoryview) -> None:
    view = memoryview(data)
    total = len(view)
    offset = 0
    while offset < total:
        chunk = view[offset : offset + _WRITE_CHUNK_BYTES]
        written = writer.write(chunk)
        if written is None:
            # Some Python file wrappers return None on full write.
            written = len(chunk)
        elif written <= 0:
            raise ProtocolError("short write on guest stream")
        offset += written


def write_frame(writer: BinaryIO, payload: bytes | bytearray | memoryview) -> None:
    """Write a u32 big-endian length-prefixed binary frame and flush."""
    view = memoryview(payload)
    length = len(view)
    if length == 0 or length > 0xFFFFFFFF:
        raise ValueError("frame payload length out of bounds")
    try:
        _write_all(writer, struct.pack(">I", length))
        _write_all(writer, view)
        flush = getattr(writer, "flush", None)
        if callable(flush):
            flush()
    except ProtocolError:
        raise
    except Exception as exc:
        raise ProtocolError(f"write frame failed: {exc}") from exc


def write_json_frame(writer: BinaryIO, obj: dict[str, Any]) -> None:
    """Encode obj as compact UTF-8 JSON and write as a length-prefixed frame."""
    encoded = json.dumps(obj, separators=(",", ":"), ensure_ascii=False).encode("utf-8")
    if len(encoded) > MAX_CONTROL_FRAME_BYTES:
        raise ValueError("control frame exceeds maximum size")
    write_frame(writer, encoded)


def _read_exact(reader: BinaryIO, count: int) -> bytes:
    buf = bytearray()
    remaining = count
    while remaining > 0:
        try:
            chunk = reader.read(remaining)
        except Exception as exc:
            raise ProtocolError(f"read frame failed: {exc}") from exc
        if not chunk:
            raise ProtocolError("unexpected EOF on guest stream")
        buf.extend(chunk)
        remaining -= len(chunk)
    return bytes(buf)


def read_frame(reader: BinaryIO, *, max_bytes: int) -> bytes:
    """Read one bounded u32 big-endian length-prefixed frame."""
    if max_bytes <= 0:
        raise ValueError("max_bytes must be positive")
    header = _read_exact(reader, 4)
    (length,) = struct.unpack(">I", header)
    if length == 0:
        raise ProtocolError("empty frame on guest stream")
    if length > max_bytes:
        raise ProtocolError(f"frame length {length} exceeds maximum {max_bytes}")
    return _read_exact(reader, length)


def read_json_frame(reader: BinaryIO, *, max_bytes: int) -> dict[str, Any]:
    """Read one bounded JSON object frame."""
    raw = read_frame(reader, max_bytes=max_bytes)
    try:
        parsed = json.loads(raw.decode("utf-8"))
    except Exception as exc:
        raise AuthenticationError("malformed JSON frame") from exc
    if not isinstance(parsed, dict):
        raise AuthenticationError("frame payload must be a JSON object")
    return parsed


def _check_outer_v2(resp: dict[str, Any], expected_op: str) -> dict[str, Any]:
    if not _is_exact_int(resp.get("v")) or resp.get("v") != PROTOCOL_VERSION:
        raise StaleReplyError("unexpected protocol version in response")
    if resp.get("op") != expected_op:
        raise StaleReplyError(f"unexpected op in response: expected {expected_op!r}")
    ok = resp.get("ok")
    if ok is False:
        raise _error_from_code(resp.get("code"))
    if ok is not True:
        raise AuthenticationError("missing boolean ok field in response")
    return resp


class PooledGuest:
    """Confidential v2 client for a prebooted pooled cloudguest on binary streams."""

    def __init__(
        self,
        reader: BinaryIO,
        writer: BinaryIO,
        signing_key: Ed25519PrivateKey,
        *,
        grant_ttl: float = DEFAULT_GRANT_TTL_SECONDS,
        clock: Callable[[], float] | None = None,
        max_concurrent: int = MAX_CONCURRENT_REQUESTS,
    ) -> None:
        if not hasattr(reader, "read") or not callable(reader.read):
            raise TypeError("reader must be a binary readable file object")
        if not hasattr(writer, "write") or not callable(writer.write):
            raise TypeError("writer must be a binary writable file object")
        if not isinstance(signing_key, Ed25519PrivateKey):
            raise TypeError("signing_key must be an Ed25519PrivateKey")

        if isinstance(grant_ttl, bool) or not isinstance(grant_ttl, (int, float)):
            raise TypeError("grant_ttl must be numeric")
        if not math.isfinite(grant_ttl) or grant_ttl <= 0 or grant_ttl > MAX_GRANT_TTL_SECONDS:
            raise ValueError(f"grant_ttl must be in (0, {MAX_GRANT_TTL_SECONDS}]")
        if clock is not None and not callable(clock):
            raise TypeError("clock must be callable")
        if not _is_exact_int(max_concurrent) or not (1 <= max_concurrent <= MAX_CONCURRENT_REQUESTS):
            raise ValueError(f"max_concurrent must be in [1, {MAX_CONCURRENT_REQUESTS}]")

        self._reader = reader
        self._writer = writer
        self._signing_key = signing_key
        self._grant_ttl = float(grant_ttl)
        self._clock: Callable[[], float] = clock if clock is not None else time.time
        self._max_concurrent = max_concurrent

        self._write_lock = threading.Lock()
        self._cond = threading.Condition(threading.Lock())
        self._state = _State.BOOTED
        self._fence_error: Exception | None = None
        self._closing = False

        self._run: str | None = None
        self._vault: str | None = None
        self._revision: str | None = None
        self._generation: int | None = None
        self._lease: str | None = None
        self._session_id: str | None = None
        self._binding_cache: bytes = b""

        self._c2g: AESGCM | None = None
        self._g2c: AESGCM | None = None
        self._c2g_iv: bytes = b""
        self._g2c_iv: bytes = b""
        self._session_nonce: bytes | None = None

        self._seq = 0
        self._cancel_seq = 0
        self._active_slots = 0
        self._pending: dict[int, _PendingRequest] = {}
        self._cancelled: dict[int, tuple[bytes, bytes]] = {}
        self._reader_thread: threading.Thread | None = None

        self.peak_rss_kib: int | None = None
        self.open_ms: float | None = None
        self.query_ms: float | None = None

        # Consume and validate the boot hello frame before returning.
        hello = _check_outer_v2(
            read_json_frame(self._reader, max_bytes=MAX_CONTROL_FRAME_BYTES),
            "hello",
        )
        fp_hex, fp_bytes = _decode_hex32(hello.get("fingerprint"), "fingerprint")
        ch_hex, ch_bytes = _decode_hex32(hello.get("challenge"), "challenge")
        self._fingerprint = fp_hex
        self._fingerprint_bytes = fp_bytes
        self._challenge = ch_hex
        self._challenge_bytes = ch_bytes

    def __enter__(self) -> Self:
        return self

    def __exit__(self, exc_type: object, exc: object, tb: object) -> None:
        self.close()

    @property
    def fingerprint(self) -> str:
        return self._fingerprint

    @property
    def challenge(self) -> str:
        return self._challenge

    @property
    def issuer_public_key_hex(self) -> str:
        return issuer_public_key_hex(self._signing_key)

    @property
    def run(self) -> str | None:
        return self._run

    @property
    def vault(self) -> str | None:
        return self._vault

    @property
    def revision(self) -> str | None:
        return self._revision

    @property
    def generation(self) -> int | None:
        return self._generation

    @property
    def lease(self) -> str | None:
        return self._lease

    @property
    def session_id(self) -> str | None:
        return self._session_id

    @property
    def ready(self) -> bool:
        with self._cond:
            return self._state is _State.READY

    @property
    def closed(self) -> bool:
        with self._cond:
            return self._state in (_State.CLOSED, _State.FAILED)

    @property
    def sequence(self) -> int:
        with self._cond:
            return self._seq

    @staticmethod
    def _encode_binding(
        run: str,
        vault: str,
        revision: str,
        lease: str,
        generation: int,
        session_id: str,
    ) -> bytes:
        return (
            _lp_str(run)
            + _lp_str(vault)
            + _lp_str(revision)
            + _lp_str(lease)
            + _be64(generation)
            + _lp_str(session_id)
        )

    def start(
        self,
        run: str,
        vault: str,
        revision: str,
        generation: int,
        lease: str,
        ciphertext: bytes,
        attest: AttestFn,
        wrap: WrapFn,
        authorize: AuthorizeFn,
    ) -> None:
        run = protocol._validate_label(run, "run")
        vault = protocol._validate_label(vault, "vault")
        revision = protocol._validate_label(revision, "revision")
        lease = protocol._validate_label(lease, "lease")
        if not _is_exact_int(generation) or generation < 0 or generation >= (1 << 64):
            raise ValueError("generation must be a uint64 integer")
        if not isinstance(ciphertext, (bytes, bytearray)) or len(ciphertext) == 0:
            raise ValueError("ciphertext must be non-empty bytes")
        if len(ciphertext) > MAX_CIPHERTEXT_BYTES:
            raise ValueError("ciphertext exceeds maximum allowed size")
        if not callable(attest) or not callable(wrap) or not callable(authorize):
            raise TypeError("attest, wrap, and authorize must be callable")
        ciphertext_bytes = bytes(ciphertext)

        with self._cond:
            if self._state is not _State.BOOTED:
                raise StateError("pooled guest start may only be called once")
            self._state = _State.STARTING

        try:
            self._start_handshake(
                run=run,
                vault=vault,
                revision=revision,
                generation=generation,
                lease=lease,
                ciphertext=ciphertext_bytes,
                attest=attest,
                wrap=wrap,
                authorize=authorize,
            )
        except Exception as exc:
            self._fence(exc)
            raise

    def _start_handshake(
        self,
        *,
        run: str,
        vault: str,
        revision: str,
        generation: int,
        lease: str,
        ciphertext: bytes,
        attest: AttestFn,
        wrap: WrapFn,
        authorize: AuthorizeFn,
    ) -> None:
        authorize()

        session_id = os.urandom(32).hex()
        attest_nonce = os.urandom(32)
        binding = self._encode_binding(run, vault, revision, lease, generation, session_id)

        assign_transcript = (
            _lp(_DOMAIN_ASSIGN_V2)
            + binding
            + _lp(self._fingerprint_bytes)
            + _lp(self._challenge_bytes)
            + _lp(attest_nonce)
        )
        assign_sig = self._signing_key.sign(assign_transcript)

        with self._write_lock:
            write_json_frame(
                self._writer,
                {
                    "v": PROTOCOL_VERSION,
                    "op": "assign",
                    "run": run,
                    "vault": vault,
                    "revision": revision,
                    "lease": lease,
                    "generation": generation,
                    "session_id": session_id,
                    "fingerprint": self._fingerprint,
                    "challenge": self._challenge,
                    "attest_nonce": _b64e(attest_nonce),
                    "signature": _b64e(assign_sig),
                },
            )
        assign_resp = _check_outer_v2(
            read_json_frame(self._reader, max_bytes=MAX_CONTROL_FRAME_BYTES),
            "assign",
        )
        document = _b64d(assign_resp.get("document"), max_bytes=MAX_DOCUMENT_BYTES)
        public_key = _b64d(assign_resp.get("public_key"), max_bytes=MAX_PUBLIC_KEY_BYTES)
        protocol._validate_rsa_spki(public_key)
        got_fp = hashlib.sha256(public_key).digest()
        if not hmac.compare_digest(got_fp, self._fingerprint_bytes):
            raise AuthenticationError("attested public key does not match boot hello fingerprint")

        attest(attest_nonce, document, public_key)
        authorize()

        session_secret = os.urandom(32)
        challenge_envelope = wrap(document, session_secret)
        if not isinstance(challenge_envelope, (bytes, bytearray)) or not (
            0 < len(challenge_envelope) <= MAX_ENVELOPE_BYTES
        ):
            raise ProtocolError("wrap(document, secret) returned invalid envelope")
        challenge_envelope_bytes = bytes(challenge_envelope)
        authorize()

        challenge_env_hash = hashlib.sha256(challenge_envelope_bytes).digest()
        challenge_transcript = (
            _lp(_DOMAIN_CHALLENGE_V2)
            + binding
            + _lp(self._fingerprint_bytes)
            + _lp(self._challenge_bytes)
            + _lp(attest_nonce)
            + _lp(challenge_env_hash)
        )
        challenge_trans_hash = hashlib.sha256(challenge_transcript).digest()
        challenge_sig = self._signing_key.sign(challenge_transcript)
        proof_key, c2g_key, g2c_key, c2g_iv, g2c_iv = _derive_keys_v2(
            session_secret,
            challenge_trans_hash,
        )

        with self._write_lock:
            write_json_frame(
                self._writer,
                {
                    "v": PROTOCOL_VERSION,
                    "op": "challenge",
                    "lease": lease,
                    "session_id": session_id,
                    "envelope": _b64e(challenge_envelope_bytes),
                    "signature": _b64e(challenge_sig),
                },
            )
        chal_resp = _check_outer_v2(
            read_json_frame(self._reader, max_bytes=MAX_CONTROL_FRAME_BYTES),
            "challenge",
        )
        got_proof = _b64d(chal_resp.get("proof"), max_bytes=32, exact_len=32)
        handshake_nonce = _b64d(chal_resp.get("guest_challenge"), max_bytes=32, exact_len=32)
        want_proof = _compute_proof_v2(proof_key, challenge_trans_hash, handshake_nonce)
        if not hmac.compare_digest(got_proof, want_proof):
            raise AuthenticationError("guest failed challenge proof of possession")

        authorize()

        vault_envelope = wrap(document, None)
        if not isinstance(vault_envelope, (bytes, bytearray)) or not (
            0 < len(vault_envelope) <= MAX_ENVELOPE_BYTES
        ):
            raise ProtocolError("wrap(document, None) returned invalid envelope")
        vault_envelope_bytes = bytes(vault_envelope)
        authorize()

        vault_env_hash = hashlib.sha256(vault_envelope_bytes).digest()
        ciphertext_hash = hashlib.sha256(ciphertext).digest()
        ciphertext_len = len(ciphertext)
        open_transcript = (
            _lp(_DOMAIN_OPEN_V2)
            + binding
            + _lp(self._fingerprint_bytes)
            + _lp(self._challenge_bytes)
            + _lp(challenge_env_hash)
            + _lp(vault_env_hash)
            + _lp(ciphertext_hash)
            + _be64(ciphertext_len)
            + _lp(handshake_nonce)
        )
        open_sig = self._signing_key.sign(open_transcript)

        open_header = {
            "v": PROTOCOL_VERSION,
            "op": "open",
            "lease": lease,
            "session_id": session_id,
            "envelope": _b64e(vault_envelope_bytes),
            "ciphertext_len": ciphertext_len,
            "ciphertext_sha256": ciphertext_hash.hex(),
            "signature": _b64e(open_sig),
        }

        # Write open JSON + raw ciphertext frame concurrently with reading the
        # open reply so a large ciphertext cannot deadlock if the guest rejects
        # the open header before reading the raw body frame.
        write_err: list[Exception] = []

        def send_open_frames() -> None:
            try:
                with self._write_lock:
                    write_json_frame(self._writer, open_header)
                    write_frame(self._writer, ciphertext)
            except Exception as exc:  # noqa: BLE001
                write_err.append(exc)

        writer_thread = threading.Thread(target=send_open_frames, name="pooled-open-writer", daemon=True)
        writer_thread.start()

        try:
            open_resp = _check_outer_v2(
                read_json_frame(self._reader, max_bytes=MAX_CONTROL_FRAME_BYTES),
                "open",
            )
        except Exception:
            writer_thread.join(timeout=0.5)
            raise

        writer_thread.join(timeout=5.0)
        if write_err:
            raise write_err[0]
        if writer_thread.is_alive():
            raise ProtocolError("open frame writer did not finish")

        if open_resp.get("done") is not True:
            raise StaleReplyError("guest did not finalize open")

        ack_ct = _b64d(open_resp.get("ciphertext"), max_bytes=64 * 1024)
        ack_nonce = _derive_nonce_v2(g2c_iv, _DIR_G2C_REPLY, 0)
        ack_aad = _lp(_DOMAIN_OPEN_ACK_V2) + binding + _lp(ciphertext_hash) + _lp(handshake_nonce)
        g2c = AESGCM(g2c_key)
        try:
            ack_plain = g2c.decrypt(ack_nonce, ack_ct, ack_aad)
        except InvalidTag as exc:
            raise StaleReplyError("open acknowledgment failed authentication") from exc
        try:
            ack = json.loads(ack_plain.decode("utf-8"))
        except Exception as exc:
            raise AuthenticationError("malformed open acknowledgment payload") from exc
        if not isinstance(ack, dict):
            raise AuthenticationError("open acknowledgment payload must be an object")

        session_nonce = _b64d(ack.get("session_nonce"), max_bytes=32, exact_len=32)
        rss = ack.get("peak_rss_kib")
        if rss is not None and (not _is_exact_int(rss) or rss < 1):
            raise AuthenticationError("invalid reader footprint")
        open_ms = _milliseconds(ack.get("open_ms"))

        authorize()

        with self._cond:
            if self._closing or self._state is not _State.STARTING:
                raise StateError("session closed during start")
            self._run = run
            self._vault = vault
            self._revision = revision
            self._generation = generation
            self._lease = lease
            self._session_id = session_id
            self._binding_cache = binding
            self._c2g = AESGCM(c2g_key)
            self._g2c = g2c
            self._c2g_iv = c2g_iv
            self._g2c_iv = g2c_iv
            self._session_nonce = session_nonce
            self.peak_rss_kib = rss
            self.open_ms = open_ms
            self._state = _State.READY
            self._reader_thread = threading.Thread(
                target=self._reader_loop,
                name="pooled-guest-reader",
                daemon=True,
            )
            self._reader_thread.start()

    def request(
        self,
        subject: str,
        operation: str,
        value: str,
        authorize: AuthorizeFn,
        *,
        timeout: float | None = None,
        cancel_event: threading.Event | None = None,
    ) -> list[str] | bytes:
        if not callable(authorize):
            raise TypeError("authorize must be callable")
        subject = protocol._validate_token(subject, "subject")
        value = protocol._validate_operation_value(operation, value)
        if timeout is not None:
            if isinstance(timeout, bool) or not isinstance(timeout, (int, float)):
                raise TypeError("timeout must be numeric")
            if not math.isfinite(timeout) or timeout <= 0:
                raise ValueError("timeout must be positive")
        if cancel_event is not None and cancel_event.is_set():
            raise RequestCancelledError("request cancelled")

        # Fast fail before running policy check if session is not open.
        with self._cond:
            if self._state is not _State.READY:
                raise StateError("pooled guest session is not ready")

        deadline_mono = time.monotonic() + min(self._grant_ttl, timeout or self._grant_ttl)
        slot_acquired = False
        pending: _PendingRequest | None = None

        try:
            with self._cond:
                while self._state is _State.READY and self._active_slots >= self._max_concurrent:
                    if cancel_event is not None and cancel_event.is_set():
                        raise RequestCancelledError("request cancelled")
                    wait_s: float | None = 0.01 if cancel_event is not None else None
                    if deadline_mono is not None:
                        rem = deadline_mono - time.monotonic()
                        if rem <= 0:
                            raise GrantExpiredError("request deadline exceeded while queued")
                        wait_s = rem if wait_s is None else min(wait_s, rem)
                    self._cond.wait(timeout=wait_s)

                if self._state is not _State.READY or self._c2g is None or self._session_nonce is None:
                    raise StateError("pooled guest session is not ready")
                if cancel_event is not None and cancel_event.is_set():
                    raise RequestCancelledError("request cancelled")

                self._active_slots += 1
                slot_acquired = True

            # Queued requests must obtain fresh permission once capacity is available.
            authorize()
            with self._cond:
                if self._state is not _State.READY or self._c2g is None or self._session_nonce is None:
                    raise StateError("pooled guest session is not ready")
                if time.monotonic() >= deadline_mono:
                    raise GrantExpiredError("request expired during authorization")
                if cancel_event is not None and cancel_event.is_set():
                    raise RequestCancelledError("request cancelled")
                now_ms = int(self._clock() * 1000)
                ttl_ms = round(self._grant_ttl * 1000)
                if now_ms <= 0 or ttl_ms <= 0 or ttl_ms > MAX_GRANT_TTL_MS:
                    raise GrantExpiredError("invalid grant deadline window")
                issued_at_ms = now_ms
                expires_at_ms = now_ms + ttl_ms

                self._seq += 1
                seq = self._seq
                if seq > _MAX_VALID_SEQ:
                    raise StateError("sequence space exhausted")

                req_nonce = os.urandom(16)
                req_digest = _request_digest_v2(operation, value)
                binding = self._binding_cache
                c2g = self._c2g
                c2g_iv = self._c2g_iv
                session_nonce = self._session_nonce
                run = self._run
                vault = self._vault
                revision = self._revision
                lease = self._lease
                generation = self._generation
                session_id = self._session_id

                pending = _PendingRequest(
                    seq=seq,
                    operation=operation,
                    req_digest=req_digest,
                    req_nonce=req_nonce,
                )
                self._pending[seq] = pending

            assert run is not None and vault is not None and revision is not None
            assert lease is not None and generation is not None and session_id is not None

            grant_transcript = (
                _lp(_DOMAIN_GRANT_V2)
                + binding
                + _lp(self._fingerprint_bytes)
                + _lp_str(subject)
                + _lp_str(operation)
                + _be64(seq)
                + _lp(req_digest)
                + _lp(session_nonce)
                + _lp(req_nonce)
                + _be64(issued_at_ms)
                + _be64(expires_at_ms)
            )
            grant_sig = self._signing_key.sign(grant_transcript)

            inner_req = {
                "grant": {
                    "run": run,
                    "vault": vault,
                    "revision": revision,
                    "lease": lease,
                    "generation": generation,
                    "session_id": session_id,
                    "recipient_key_hash": self._fingerprint,
                    "subject": subject,
                    "operation": operation,
                    "seq": seq,
                    "request_digest": req_digest.hex(),
                    "session_nonce": _b64e(session_nonce),
                    "request_nonce": _b64e(req_nonce),
                    "issued_at_ms": issued_at_ms,
                    "expires_at_ms": expires_at_ms,
                    "signature": _b64e(grant_sig),
                },
                "value": value,
            }
            inner_bytes = json.dumps(inner_req, separators=(",", ":"), ensure_ascii=False).encode("utf-8")
            aead_nonce = _derive_nonce_v2(c2g_iv, _DIR_C2G_REQ, seq)
            req_aad = _lp(_DOMAIN_REQ_AAD_V2) + binding + _be64(seq)
            sealed = c2g.encrypt(aead_nonce, inner_bytes, req_aad)

            try:
                with self._write_lock:
                    with self._cond:
                        if self._state is not _State.READY:
                            raise StateError("pooled guest session is not ready")
                    write_json_frame(
                        self._writer,
                        {
                            "v": PROTOCOL_VERSION,
                            "op": "request",
                            "lease": lease,
                            "session_id": session_id,
                            "seq": seq,
                            "ciphertext": _b64e(sealed),
                        },
                    )
            except StateError:
                with self._cond:
                    self._pending.pop(seq, None)
                raise
            except Exception as exc:
                self._fence(ProtocolError(f"failed writing request frame: {exc}"))
                raise ProtocolError(f"failed writing request frame: {exc}") from exc

            # Wait for the demultiplexed reply, honoring cancel_event and timeout.
            cancelled = False
            timed_out = False
            while not pending.event.is_set():
                if cancel_event is not None and cancel_event.is_set():
                    cancelled = True
                    break
                wait_s = 0.01 if cancel_event is not None else None
                if deadline_mono is not None:
                    rem = deadline_mono - time.monotonic()
                    if rem <= 0:
                        timed_out = True
                        break
                    wait_s = rem if wait_s is None else min(wait_s, rem)
                pending.event.wait(timeout=wait_s)

            if cancelled or timed_out:
                should_send_cancel = False
                with self._cond:
                    if not pending.event.is_set():
                        removed = self._pending.pop(seq, None)
                        if removed is not None:
                            self._cancelled[seq] = (req_digest, req_nonce)
                            slot_acquired = False  # Release only after the guest replies.
                            should_send_cancel = True
                            if len(self._cancelled) > _MAX_CANCELLED_TRACKED:
                                overflow_err = ProtocolError("too many abandoned in-flight requests")
                                self._fence_locked(overflow_err)
                                should_send_cancel = False
                if should_send_cancel:
                    self._send_cancel_best_effort(seq)
                if cancelled:
                    raise RequestCancelledError("request cancelled")
                raise GrantExpiredError("request deadline exceeded")

            if pending.error is not None:
                raise pending.error

            if int(self._clock() * 1000) > expires_at_ms:
                raise GrantExpiredError("reply received after grant deadline")

            # Authorization can itself outlast the grant or race session retirement.
            authorize()
            with self._cond:
                if self._state is not _State.READY:
                    raise StateError("session retired before delivery")
                if cancel_event is not None and cancel_event.is_set():
                    raise RequestCancelledError("request cancelled")
                if time.monotonic() >= deadline_mono or int(self._clock() * 1000) >= expires_at_ms:
                    raise GrantExpiredError("request expired during delivery authorization")
            assert pending.result is not None
            return pending.result
        finally:
            if slot_acquired:
                with self._cond:
                    self._active_slots -= 1
                    self._cond.notify()

    def _send_cancel_best_effort(self, target_seq: int) -> None:
        with self._write_lock:
            self._write_cancel(target_seq)

    def _write_cancel(self, target_seq: int) -> None:
        with self._cond:
            if self._state is not _State.READY or self._c2g is None:
                return
            self._cancel_seq += 1
            cancel_seq = self._cancel_seq
            if cancel_seq > _MAX_VALID_SEQ:
                return
            c2g = self._c2g
            c2g_iv = self._c2g_iv
            binding = self._binding_cache
            lease = self._lease
            session_id = self._session_id

        assert lease is not None and session_id is not None
        inner = json.dumps({"target_seq": target_seq}, separators=(",", ":")).encode("utf-8")
        nonce = _derive_nonce_v2(c2g_iv, _DIR_C2G_CANCEL, cancel_seq)
        aad = _lp(_DOMAIN_CANCEL_AAD_V2) + binding + _be64(cancel_seq)
        sealed = c2g.encrypt(nonce, inner, aad)
        try:
            with self._cond:
                if self._state is not _State.READY:
                    return
            write_json_frame(
                self._writer,
                {
                    "v": PROTOCOL_VERSION,
                    "op": "cancel",
                    "lease": lease,
                    "session_id": session_id,
                    "cancel_seq": cancel_seq,
                    "ciphertext": _b64e(sealed),
                },
            )
        except Exception as exc:  # noqa: BLE001
            self._fence(ProtocolError(f"failed writing cancel frame: {exc}"))

    def _reader_loop(self) -> None:
        while True:
            try:
                resp = read_json_frame(self._reader, max_bytes=MAX_REPLY_FRAME_BYTES)
            except Exception as exc:  # noqa: BLE001
                with self._cond:
                    closing = self._closing or self._state is _State.CLOSED
                if closing:
                    return
                self._fence(exc if isinstance(exc, ProtocolError) else ProtocolError(str(exc)))
                return

            try:
                self._handle_reply_frame(resp)
            except Exception as exc:  # noqa: BLE001
                self._fence(exc if isinstance(exc, ProtocolError) else ProtocolError(str(exc)))
                return

    def _handle_reply_frame(self, resp: dict[str, Any]) -> None:
        checked = _check_outer_v2(resp, "request")
        seq = checked.get("seq")
        with self._cond:
            if self._state is not _State.READY or self._g2c is None:
                return
            if (
                checked.get("lease") != self._lease
                or checked.get("session_id") != self._session_id
                or not _is_exact_int(seq)
                or seq <= 0
            ):
                raise StaleReplyError("reply sequence or session metadata mismatch")

            pending = self._pending.pop(seq, None)
            cancelled_meta = None if pending is not None else self._cancelled.pop(seq, None)
            if pending is None and cancelled_meta is None:
                raise StaleReplyError("unexpected or duplicate reply sequence")

            g2c = self._g2c
            g2c_iv = self._g2c_iv
            binding = self._binding_cache
            expected_revision = self._revision

        try:
            if pending is not None:
                req_digest = pending.req_digest
                req_nonce = pending.req_nonce
            else:
                assert cancelled_meta is not None
                req_digest, req_nonce = cancelled_meta

            resp_ct = _b64d(checked.get("ciphertext"), max_bytes=MAX_REPLY_CIPHERTEXT_BYTES)
            resp_nonce = _derive_nonce_v2(g2c_iv, _DIR_G2C_REPLY, seq)
            resp_aad = _lp(_DOMAIN_RESP_AAD_V2) + binding + _be64(seq) + _lp(req_digest) + _lp(req_nonce)
            try:
                reply_plain = g2c.decrypt(resp_nonce, resp_ct, resp_aad)
            except InvalidTag as exc:
                raise StaleReplyError("reply failed authentication") from exc
            try:
                inner = json.loads(reply_plain.decode("utf-8"))
            except Exception as exc:
                raise AuthenticationError("malformed encrypted reply payload") from exc
            if not isinstance(inner, dict):
                raise AuthenticationError("encrypted reply payload must be an object")

            if pending is None:
                with self._cond:
                    self._active_slots -= 1
                    self._cond.notify()
                return

            inner_ok = inner.get("ok")
            if inner_ok is False:
                pending.error = _error_from_code(inner.get("code"))
                pending.event.set()
                return
            if inner_ok is not True:
                raise AuthenticationError("missing boolean ok field in encrypted reply")
            if inner.get("revision") != expected_revision:
                raise StaleReplyError("reply revision does not match session revision")

            qms = _milliseconds(inner.get("query_ms"))
            if qms is not None:
                self.query_ms = qms

            if pending.operation == "search":
                ids = inner.get("ids")
                if not isinstance(ids, list) or not all(isinstance(item, str) and item for item in ids):
                    raise AuthenticationError("malformed search ids in reply")
                pending.result = list(ids)
            else:
                body_raw = inner.get("body")
                if body_raw == "":
                    pending.result = b""
                else:
                    pending.result = _b64d(body_raw, max_bytes=4 * 1024 * 1024)
            pending.event.set()
        except Exception as exc:
            err = exc if isinstance(exc, ProtocolError) else ProtocolError(str(exc))
            self._fence(err)
            if pending is not None:
                pending.error = err
                pending.event.set()
            raise err from exc

    def _fence_locked(self, err: Exception) -> None:
        if self._state in (_State.FAILED, _State.CLOSED):
            return
        self._state = _State.FAILED
        self._fence_error = err
        self._c2g = None
        self._g2c = None
        self._c2g_iv = b""
        self._g2c_iv = b""
        self._session_nonce = None
        for pending in self._pending.values():
            pending.error = err
            pending.event.set()
        self._pending.clear()
        self._cancelled.clear()
        self._cond.notify_all()

    def _fence(self, err: Exception) -> None:
        with self._cond:
            self._fence_locked(err)

    def close(self) -> None:
        """Close the client transport and fence all waiting requests.

        Does not terminate external processes; callers own subprocess lifecycle.
        """
        with self._cond:
            self._closing = True
            self._state = _State.CLOSED
            self._c2g = None
            self._g2c = None
            self._c2g_iv = b""
            self._g2c_iv = b""
            self._session_nonce = None
            close_err = StateError("pooled guest session closed")
            for pending in self._pending.values():
                pending.error = close_err
                pending.event.set()
            self._pending.clear()
            self._cancelled.clear()
            reader_thread = self._reader_thread
            self._cond.notify_all()

        with self._write_lock:
            close_w = getattr(self._writer, "close", None)
            if callable(close_w):
                with suppress(OSError, ValueError):
                    close_w()

        if reader_thread is not None and reader_thread is not threading.current_thread():
            reader_thread.join(timeout=2.0)

        if reader_thread is None or not reader_thread.is_alive():
            close_r = getattr(self._reader, "close", None)
            if callable(close_r):
                with suppress(OSError, ValueError):
                    close_r()
