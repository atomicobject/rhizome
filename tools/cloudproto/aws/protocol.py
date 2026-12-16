"""Workstation confidential session protocol counterpart to Go cloudguest."""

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
from enum import Enum
from typing import Any

from cryptography.exceptions import InvalidTag
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.hazmat.primitives.asymmetric.rsa import RSAPublicKey
from cryptography.hazmat.primitives.ciphers.aead import AESGCM
from cryptography.hazmat.primitives.kdf.hkdf import HKDF

PROTOCOL_VERSION = 1

MAX_CIPHERTEXT_BYTES = 128 * 1024 * 1024
DEFAULT_CHUNK_BYTES = 4 * 1024 * 1024
MAX_CHUNK_BYTES = 4 * 1024 * 1024
MAX_ENVELOPE_BYTES = 64 * 1024
MAX_DOCUMENT_BYTES = 64 * 1024
MAX_PUBLIC_KEY_BYTES = 16 * 1024
MAX_REPLY_CIPHERTEXT_BYTES = 10 * 1024 * 1024

MAX_LABEL_BYTES = 64
MAX_TOKEN_BYTES = 128
MAX_QUERY_BYTES = 1024
MAX_HANDLE_BYTES = 128
MIN_RSA_BITS = 2048

DEFAULT_GRANT_TTL_SECONDS = 30.0
MAX_GRANT_TTL_SECONDS = 300.0
MAX_GRANT_TTL_MS = int(MAX_GRANT_TTL_SECONDS * 1000)

_DOMAIN_CHALLENGE = b"rhizome-cloudproto-challenge-v1"
_DOMAIN_PROOF = b"rhizome-cloudproto-proof-v1"
_DOMAIN_C2G = b"rhizome-cloudproto-c2g-v1"
_DOMAIN_G2C = b"rhizome-cloudproto-g2c-v1"
_DOMAIN_OPEN = b"rhizome-cloudproto-open-v1"
_DOMAIN_OPEN_ACK = b"rhizome-cloudproto-open-ack-v1"
_DOMAIN_NONCE_REQ = b"rhizome-cloudproto-nonce-req-v1"
_DOMAIN_NONCE_RESP = b"rhizome-cloudproto-nonce-resp-v1"
_DOMAIN_REQ_DIGEST = b"rhizome-cloudproto-req-digest-v1"
_DOMAIN_GRANT = b"rhizome-cloudproto-grant-v1"
_DOMAIN_REQ_AAD = b"rhizome-cloudproto-req-v1"
_DOMAIN_RESP_AAD = b"rhizome-cloudproto-resp-v1"

ExchangeFn = Callable[[dict[str, Any]], dict[str, Any]]
AttestFn = Callable[[bytes, bytes, bytes], None]
WrapFn = Callable[[bytes, bytes | None], bytes]
AuthorizeFn = Callable[[], None]


class ProtocolError(Exception):
    """Base error for confidential session protocol failures."""


class StateError(ProtocolError):
    """Raised when an operation is invalid for the current session state."""


class AuthenticationError(ProtocolError):
    """Raised when cryptographic proof, signature, or AEAD verification fails."""


class StaleReplyError(AuthenticationError):
    """Raised when a reply does not match the active session, sequence, or request."""


class ReplayError(ProtocolError):
    """Raised when the guest rejects a replayed sequence or challenge."""


class GrantExpiredError(ProtocolError):
    """Raised when a grant or reply violates its deadline."""


class StaleHandleError(ProtocolError):
    """Raised when a read handle does not belong to the active guest reader."""


class GuestError(ProtocolError):
    """Raised when the guest returns a non-OK protocol code."""

    def __init__(self, code: str, message: str | None = None) -> None:
        self.code = code
        super().__init__(message or f"guest rejected request: {code}")


class _State(Enum):
    NEW = "new"
    STARTING = "starting"
    READY = "ready"
    FAILED = "failed"


def issuer_public_key_hex(signing_key: Ed25519PrivateKey) -> str:
    """Return the raw 32-byte Ed25519 public key as 64 lowercase hex characters."""
    if not isinstance(signing_key, Ed25519PrivateKey):
        raise TypeError("signing_key must be an Ed25519PrivateKey")
    raw = signing_key.public_key().public_bytes(
        encoding=serialization.Encoding.Raw,
        format=serialization.PublicFormat.Raw,
    )
    return raw.hex()


def _lp(data: bytes) -> bytes:
    return struct.pack(">I", len(data)) + data


def _lp_str(value: str) -> bytes:
    return _lp(value.encode("utf-8"))


def _be64(value: int) -> bytes:
    return struct.pack(">Q", value)


def _b64e(data: bytes) -> str:
    return base64.b64encode(data).decode("ascii")


def _b64d(value: Any, *, max_bytes: int, exact_len: int | None = None) -> bytes:
    if not isinstance(value, str) or not value:
        raise AuthenticationError("missing or non-string base64 field")
    if "\r" in value or "\n" in value:
        raise AuthenticationError("base64 field contains line break")
    try:
        raw = base64.b64decode(value.encode("ascii"), validate=True)
    except Exception as exc:
        raise AuthenticationError("malformed base64 field") from exc
    if exact_len is not None:
        if len(raw) != exact_len:
            raise AuthenticationError("base64 field has unexpected length")
        return raw
    if len(raw) == 0 or len(raw) > max_bytes:
        raise AuthenticationError("base64 field length out of bounds")
    return raw


def _is_exact_int(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def _validate_label(value: Any, name: str) -> str:
    if not isinstance(value, str):
        raise TypeError(f"{name} must be a string")
    raw = value.encode("utf-8")
    if not raw or len(raw) > MAX_LABEL_BYTES or value in (".", ".."):
        raise ValueError(f"invalid {name}")
    for b in raw:
        is_alpha = (65 <= b <= 90) or (97 <= b <= 122)
        is_digit = 48 <= b <= 57
        if not (is_alpha or is_digit or b in (45, 46, 95)):
            raise ValueError(f"invalid {name}")
    return value


def _validate_token(value: Any, name: str) -> str:
    if not isinstance(value, str):
        raise TypeError(f"{name} must be a string")
    raw = value.encode("utf-8")
    if not raw or len(raw) > MAX_TOKEN_BYTES or value in (".", "..") or ".." in value:
        raise ValueError(f"invalid {name}")
    for b in raw:
        is_alpha = (65 <= b <= 90) or (97 <= b <= 122)
        is_digit = 48 <= b <= 57
        if not (is_alpha or is_digit or b in (45, 46, 58, 64, 95)):
            raise ValueError(f"invalid {name}")
    return value


def _validate_operation_value(operation: str, value: Any) -> str:
    if not isinstance(value, str):
        raise TypeError("value must be a string")
    if operation == "search":
        trimmed = value.strip()
        if not trimmed or len(trimmed.encode("utf-8")) > MAX_QUERY_BYTES:
            raise ValueError("invalid search query")
        return value
    if operation == "read":
        if not value or len(value.encode("utf-8")) > MAX_HANDLE_BYTES:
            raise ValueError("invalid read handle")
        return value
    raise ValueError("operation must be 'search' or 'read'")


def _validate_rsa_spki(der: bytes) -> None:
    if not der or len(der) > MAX_PUBLIC_KEY_BYTES:
        raise AuthenticationError("recipient public key length out of bounds")
    try:
        pub = serialization.load_der_public_key(der)
    except Exception as exc:
        raise AuthenticationError("recipient public key is not valid SPKI DER") from exc
    if not isinstance(pub, RSAPublicKey) or pub.key_size < MIN_RSA_BITS:
        raise AuthenticationError("recipient public key must be RSA-2048 or larger")


def _derive_keys(secret: bytes, challenge_transcript_hash: bytes) -> tuple[bytes, bytes, bytes]:
    def expand(info: bytes) -> bytes:
        return HKDF(
            algorithm=hashes.SHA256(),
            length=32,
            salt=challenge_transcript_hash,
            info=info,
        ).derive(secret)

    return expand(_DOMAIN_PROOF), expand(_DOMAIN_C2G), expand(_DOMAIN_G2C)


def _compute_proof(proof_key: bytes, challenge_transcript_hash: bytes, guest_challenge: bytes) -> bytes:
    buf = _lp(_DOMAIN_PROOF) + _lp(challenge_transcript_hash) + _lp(guest_challenge)
    return hmac.new(proof_key, buf, hashlib.sha256).digest()


def _request_digest(operation: str, value: str) -> bytes:
    return hashlib.sha256(_lp(_DOMAIN_REQ_DIGEST) + _lp_str(operation) + _lp_str(value)).digest()


def _error_from_code(code: Any) -> ProtocolError:
    if not isinstance(code, str) or not code:
        return AuthenticationError("guest returned malformed error code")
    if code == "replay":
        return ReplayError("guest rejected replayed request")
    if code == "grant_expired":
        return GrantExpiredError("guest rejected expired grant")
    if code == "stale_handle":
        return StaleHandleError("note handle is stale or unknown")
    if code == "unauthorized":
        return AuthenticationError("guest rejected authorization")
    if code == "invalid_state":
        return StateError("guest rejected request for current state")
    return GuestError(code)


def _check_outer_response(resp: Any, expected_op: str) -> dict[str, Any]:
    if not isinstance(resp, dict):
        raise AuthenticationError("exchange returned non-dict response")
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


def snapshot_chunks(ciphertext: bytes, size: int = DEFAULT_CHUNK_BYTES):
    for offset in range(0, len(ciphertext), size):
        yield ciphertext[offset:offset + size]


def _milliseconds(value):
    if value is not None and (type(value) not in (int, float) or not 0 <= value < math.inf):
        raise AuthenticationError("malformed guest timing")
    return value


class Session:
    """Confidential client session binding one guest lease, sequence, and key set."""

    def __init__(
        self,
        vault: str,
        revision: str,
        run: str,
        generation: int,
        signing_key: Ed25519PrivateKey,
        *,
        grant_ttl: float = DEFAULT_GRANT_TTL_SECONDS,
        clock: Callable[[], float] | None = None,
        chunk_size: int = DEFAULT_CHUNK_BYTES,
    ) -> None:
        self._vault = _validate_label(vault, "vault")
        self._revision = _validate_label(revision, "revision")
        self._run = _validate_label(run, "run")
        if not _is_exact_int(generation) or generation < 0 or generation >= (1 << 64):
            raise ValueError("generation must be a uint64 integer")
        self._generation = generation
        if not isinstance(signing_key, Ed25519PrivateKey):
            raise TypeError("signing_key must be an Ed25519PrivateKey")
        self._signing_key = signing_key

        if isinstance(grant_ttl, bool) or not isinstance(grant_ttl, (int, float)):
            raise TypeError("grant_ttl must be numeric")
        if not math.isfinite(grant_ttl) or grant_ttl <= 0 or grant_ttl > MAX_GRANT_TTL_SECONDS:
            raise ValueError(f"grant_ttl must be in (0, {MAX_GRANT_TTL_SECONDS}]")
        self._grant_ttl = float(grant_ttl)

        if not _is_exact_int(chunk_size) or chunk_size <= 0 or chunk_size > MAX_CHUNK_BYTES:
            raise ValueError(f"chunk_size must be in [1, {MAX_CHUNK_BYTES}]")
        self._chunk_size = chunk_size
        self.peak_rss_kib = None
        self.open_ms = None
        self.query_ms = None

        if clock is not None and not callable(clock):
            raise TypeError("clock must be callable")
        self._clock: Callable[[], float] = clock if clock is not None else time.time

        self._lease = os.urandom(16).hex()
        self._session_id = os.urandom(32).hex()

        self._lock = threading.Lock()
        self._state = _State.NEW
        self._recipient_key_hash: bytes | None = None
        self._c2g: AESGCM | None = None
        self._g2c: AESGCM | None = None
        self._guest_challenge: bytes | None = None
        self._seq = 0
        self._ctrl_seq = 0

    @property
    def vault(self) -> str:
        return self._vault

    @property
    def revision(self) -> str:
        return self._revision

    @property
    def run(self) -> str:
        return self._run

    @property
    def generation(self) -> int:
        return self._generation

    @property
    def lease(self) -> str:
        return self._lease

    @property
    def session_id(self) -> str:
        return self._session_id

    @property
    def recipient_key_hash(self) -> str | None:
        return self._recipient_key_hash.hex() if self._recipient_key_hash is not None else None

    @property
    def issuer_public_key_hex(self) -> str:
        return issuer_public_key_hex(self._signing_key)

    @property
    def sequence(self) -> int:
        return self._seq

    @property
    def ready(self) -> bool:
        return self._state is _State.READY

    def _binding_bytes(self) -> bytes:
        return (
            _lp_str(self._run)
            + _lp_str(self._vault)
            + _lp_str(self._revision)
            + _lp_str(self._lease)
            + _be64(self._generation)
            + _lp_str(self._session_id)
        )

    def _challenge_transcript(
        self,
        recipient_key_hash: bytes,
        challenge_env_hash: bytes,
        attest_nonce: bytes,
    ) -> bytes:
        return (
            _lp(_DOMAIN_CHALLENGE)
            + self._binding_bytes()
            + _lp(recipient_key_hash)
            + _lp(challenge_env_hash)
            + _lp(attest_nonce)
        )

    def _open_transcript(
        self,
        recipient_key_hash: bytes,
        challenge_env_hash: bytes,
        vault_env_hash: bytes,
        ciphertext_hash: bytes,
        ciphertext_len: int,
        guest_challenge: bytes,
    ) -> bytes:
        return (
            _lp(_DOMAIN_OPEN)
            + self._binding_bytes()
            + _lp(recipient_key_hash)
            + _lp(challenge_env_hash)
            + _lp(vault_env_hash)
            + _lp(ciphertext_hash)
            + _be64(ciphertext_len)
            + _lp(guest_challenge)
        )

    def _grant_transcript(
        self,
        *,
        recipient_key_hash: bytes,
        subject: str,
        operation: str,
        seq: int,
        request_digest: bytes,
        guest_challenge: bytes,
        request_nonce: bytes,
        issued_at_ms: int,
        expires_at_ms: int,
    ) -> bytes:
        return (
            _lp(_DOMAIN_GRANT)
            + self._binding_bytes()
            + _lp(recipient_key_hash)
            + _lp_str(subject)
            + _lp_str(operation)
            + _be64(seq)
            + _lp(request_digest)
            + _lp(guest_challenge)
            + _lp(request_nonce)
            + _be64(issued_at_ms)
            + _be64(expires_at_ms)
        )

    def start(
        self,
        exchange: ExchangeFn,
        attest: AttestFn,
        wrap: WrapFn,
        ciphertext: bytes,
        authorize: AuthorizeFn,
    ) -> None:
        if not callable(exchange) or not callable(attest) or not callable(wrap) or not callable(authorize):
            raise TypeError("exchange, attest, wrap, and authorize must be callable")
        if not isinstance(ciphertext, (bytes, bytearray)) or len(ciphertext) == 0:
            raise ValueError("ciphertext must be non-empty bytes")
        if len(ciphertext) > MAX_CIPHERTEXT_BYTES:
            raise ValueError("ciphertext exceeds maximum allowed size")
        ciphertext_bytes = bytes(ciphertext)

        with self._lock:
            if self._state is not _State.NEW:
                raise StateError("session start may only be called once")
            self._state = _State.STARTING
            try:
                self._start_locked(exchange, attest, wrap, ciphertext_bytes, authorize)
                self._state = _State.READY
            except Exception:
                self._state = _State.FAILED
                self._c2g = None
                self._g2c = None
                self._guest_challenge = None
                raise

    def _start_locked(
        self,
        exchange: ExchangeFn,
        attest: AttestFn,
        wrap: WrapFn,
        ciphertext: bytes,
        authorize: AuthorizeFn,
    ) -> None:
        authorize()

        attest_nonce = os.urandom(32)
        attest_resp = _check_outer_response(
            exchange({
                "v": PROTOCOL_VERSION,
                "op": "attest",
                "nonce": _b64e(attest_nonce),
            }),
            "attest",
        )
        document = _b64d(attest_resp.get("document"), max_bytes=MAX_DOCUMENT_BYTES)
        public_key = _b64d(attest_resp.get("public_key"), max_bytes=MAX_PUBLIC_KEY_BYTES)
        _validate_rsa_spki(public_key)
        recipient_key_hash = hashlib.sha256(public_key).digest()

        attest(attest_nonce, document, public_key)
        authorize()

        session_secret = os.urandom(32)
        challenge_envelope = wrap(document, session_secret)
        if not isinstance(challenge_envelope, (bytes, bytearray)) or not (0 < len(challenge_envelope) <= MAX_ENVELOPE_BYTES):
            raise ProtocolError("wrap(document, secret) returned invalid envelope")
        challenge_envelope_bytes = bytes(challenge_envelope)
        authorize()

        challenge_env_hash = hashlib.sha256(challenge_envelope_bytes).digest()
        challenge_transcript = self._challenge_transcript(
            recipient_key_hash,
            challenge_env_hash,
            attest_nonce,
        )
        challenge_transcript_hash = hashlib.sha256(challenge_transcript).digest()
        challenge_sig = self._signing_key.sign(challenge_transcript)
        proof_key, c2g_key, g2c_key = _derive_keys(session_secret, challenge_transcript_hash)

        challenge_resp = _check_outer_response(
            exchange({
                "v": PROTOCOL_VERSION,
                "op": "challenge",
                "run": self._run,
                "vault": self._vault,
                "revision": self._revision,
                "lease": self._lease,
                "generation": self._generation,
                "session_id": self._session_id,
                "envelope": _b64e(challenge_envelope_bytes),
                "signature": _b64e(challenge_sig),
            }),
            "challenge",
        )
        got_proof = _b64d(challenge_resp.get("proof"), max_bytes=32, exact_len=32)
        guest_challenge = _b64d(challenge_resp.get("guest_challenge"), max_bytes=32, exact_len=32)
        want_proof = _compute_proof(proof_key, challenge_transcript_hash, guest_challenge)
        if not hmac.compare_digest(got_proof, want_proof):
            raise AuthenticationError("guest failed challenge proof of possession")

        authorize()

        vault_envelope = wrap(document, None)
        if not isinstance(vault_envelope, (bytes, bytearray)) or not (0 < len(vault_envelope) <= MAX_ENVELOPE_BYTES):
            raise ProtocolError("wrap(document, None) returned invalid envelope")
        vault_envelope_bytes = bytes(vault_envelope)
        authorize()

        vault_env_hash = hashlib.sha256(vault_envelope_bytes).digest()
        ciphertext_hash = hashlib.sha256(ciphertext).digest()
        ciphertext_len = len(ciphertext)
        open_transcript = self._open_transcript(
            recipient_key_hash,
            challenge_env_hash,
            vault_env_hash,
            ciphertext_hash,
            ciphertext_len,
            guest_challenge,
        )
        open_sig = self._signing_key.sign(open_transcript)

        chunks = snapshot_chunks(ciphertext, self._chunk_size)
        first_chunk = next(chunks)
        resp = _check_outer_response(
            exchange({
                "v": PROTOCOL_VERSION,
                "op": "open",
                "lease": self._lease,
                "session_id": self._session_id,
                "envelope": _b64e(vault_envelope_bytes),
                "ciphertext_len": ciphertext_len,
                "ciphertext_sha256": ciphertext_hash.hex(),
                "chunk": _b64e(first_chunk),
                "signature": _b64e(open_sig),
            }),
            "open",
        )

        offset = len(first_chunk)
        for chunk in chunks:
            if resp.get("done") is not False:
                raise StaleReplyError("guest reported premature open completion")
            if not _is_exact_int(resp.get("received")) or resp.get("received") != offset:
                raise StaleReplyError("guest reported mismatched chunk offset")
            resp = _check_outer_response(
                exchange({
                    "v": PROTOCOL_VERSION,
                    "op": "open_chunk",
                    "lease": self._lease,
                    "session_id": self._session_id,
                    "offset": offset,
                    "chunk": _b64e(chunk),
                }),
                "open_chunk",
            )
            offset += len(chunk)

        if resp.get("done") is not True:
            raise StaleReplyError("guest did not finalize open after full ciphertext")

        ack_nonce = _b64d(resp.get("nonce"), max_bytes=12, exact_len=12)
        ack_ct = _b64d(resp.get("ciphertext"), max_bytes=64 * 1024)
        open_ack_aad = _lp(_DOMAIN_OPEN_ACK) + self._binding_bytes() + _lp(ciphertext_hash)
        g2c = AESGCM(g2c_key)
        try:
            ack_plain = g2c.decrypt(ack_nonce, ack_ct, open_ack_aad)
        except InvalidTag as exc:
            raise StaleReplyError("open acknowledgment failed authentication") from exc
        try:
            ack = json.loads(ack_plain.decode("utf-8"))
        except Exception as exc:
            raise AuthenticationError("malformed open acknowledgment payload") from exc
        if not isinstance(ack, dict):
            raise AuthenticationError("open acknowledgment payload must be an object")
        next_challenge = _b64d(ack.get("next_challenge"), max_bytes=32, exact_len=32)

        authorize()

        rss = ack.get("peak_rss_kib")
        if rss is not None and (not _is_exact_int(rss) or rss < 1):
            raise AuthenticationError("invalid reader footprint")
        self.peak_rss_kib = rss
        self.open_ms = _milliseconds(ack.get("open_ms"))
        self._recipient_key_hash = recipient_key_hash
        self._c2g = AESGCM(c2g_key)
        self._g2c = g2c
        self._guest_challenge = next_challenge

    def _refresh_challenge_locked(self, exchange: ExchangeFn) -> bytes:
        assert self._c2g is not None and self._g2c is not None
        self._ctrl_seq += 1
        ctrl_seq = self._ctrl_seq
        client_nonce = os.urandom(16)
        aead_nonce = os.urandom(12)

        req_aad = _lp(_DOMAIN_NONCE_REQ) + self._binding_bytes() + _be64(ctrl_seq)
        req_plain = json.dumps(
            {"client_nonce": _b64e(client_nonce)},
            separators=(",", ":"),
        ).encode("utf-8")
        sealed = self._c2g.encrypt(aead_nonce, req_plain, req_aad)

        resp = _check_outer_response(
            exchange({
                "v": PROTOCOL_VERSION,
                "op": "nonce",
                "lease": self._lease,
                "session_id": self._session_id,
                "ctrl_seq": ctrl_seq,
                "nonce": _b64e(aead_nonce),
                "ciphertext": _b64e(sealed),
            }),
            "nonce",
        )
        if (
            resp.get("lease") != self._lease
            or resp.get("session_id") != self._session_id
            or not _is_exact_int(resp.get("ctrl_seq"))
            or resp.get("ctrl_seq") != ctrl_seq
        ):
            raise StaleReplyError("nonce reply binding mismatch")

        resp_nonce = _b64d(resp.get("nonce"), max_bytes=12, exact_len=12)
        resp_ct = _b64d(resp.get("ciphertext"), max_bytes=4096)
        resp_aad = _lp(_DOMAIN_NONCE_RESP) + self._binding_bytes() + _be64(ctrl_seq) + _lp(client_nonce)
        try:
            plain = self._g2c.decrypt(resp_nonce, resp_ct, resp_aad)
        except InvalidTag as exc:
            raise StaleReplyError("nonce reply failed authentication") from exc
        try:
            inner = json.loads(plain.decode("utf-8"))
        except Exception as exc:
            raise AuthenticationError("malformed nonce reply payload") from exc
        if not isinstance(inner, dict):
            raise AuthenticationError("nonce reply payload must be an object")
        return _b64d(inner.get("next_challenge"), max_bytes=32, exact_len=32)

    def request(
        self,
        exchange: ExchangeFn,
        subject: str,
        operation: str,
        value: str,
        authorize: AuthorizeFn,
    ) -> list[str] | bytes:
        if not callable(exchange) or not callable(authorize):
            raise TypeError("exchange and authorize must be callable")
        subject = _validate_token(subject, "subject")
        value = _validate_operation_value(operation, value)

        with self._lock:
            if self._state is not _State.READY or self._c2g is None or self._g2c is None or self._recipient_key_hash is None:
                raise StateError("session is not ready")

            authorize()

            if self._guest_challenge is None:
                self._guest_challenge = self._refresh_challenge_locked(exchange)
                authorize()

            now_ms = int(self._clock() * 1000)
            ttl_ms = round(self._grant_ttl * 1000)
            if now_ms <= 0 or ttl_ms <= 0 or ttl_ms > MAX_GRANT_TTL_MS:
                raise GrantExpiredError("invalid grant deadline window")
            issued_at_ms = now_ms
            expires_at_ms = now_ms + ttl_ms

            self._seq += 1
            seq = self._seq
            guest_challenge = self._guest_challenge
            self._guest_challenge = None

            request_nonce = os.urandom(16)
            aead_nonce = os.urandom(12)
            req_digest = _request_digest(operation, value)
            grant_transcript = self._grant_transcript(
                recipient_key_hash=self._recipient_key_hash,
                subject=subject,
                operation=operation,
                seq=seq,
                request_digest=req_digest,
                guest_challenge=guest_challenge,
                request_nonce=request_nonce,
                issued_at_ms=issued_at_ms,
                expires_at_ms=expires_at_ms,
            )
            grant_sig = self._signing_key.sign(grant_transcript)

            inner_req = {
                "grant": {
                    "run": self._run,
                    "vault": self._vault,
                    "revision": self._revision,
                    "lease": self._lease,
                    "generation": self._generation,
                    "session_id": self._session_id,
                    "recipient_key_hash": self._recipient_key_hash.hex(),
                    "subject": subject,
                    "operation": operation,
                    "seq": seq,
                    "request_digest": req_digest.hex(),
                    "guest_challenge": _b64e(guest_challenge),
                    "request_nonce": _b64e(request_nonce),
                    "issued_at_ms": issued_at_ms,
                    "expires_at_ms": expires_at_ms,
                    "signature": _b64e(grant_sig),
                },
                "value": value,
            }
            inner_bytes = json.dumps(inner_req, separators=(",", ":"), ensure_ascii=False).encode("utf-8")
            req_aad = _lp(_DOMAIN_REQ_AAD) + self._binding_bytes() + _be64(seq)
            sealed_req = self._c2g.encrypt(aead_nonce, inner_bytes, req_aad)

            resp = _check_outer_response(
                exchange({
                    "v": PROTOCOL_VERSION,
                    "op": "request",
                    "lease": self._lease,
                    "session_id": self._session_id,
                    "seq": seq,
                    "nonce": _b64e(aead_nonce),
                    "ciphertext": _b64e(sealed_req),
                }),
                "request",
            )
            if (
                resp.get("lease") != self._lease
                or resp.get("session_id") != self._session_id
                or not _is_exact_int(resp.get("seq"))
                or resp.get("seq") != seq
            ):
                raise StaleReplyError("reply sequence or session metadata mismatch")

            resp_nonce = _b64d(resp.get("nonce"), max_bytes=12, exact_len=12)
            resp_ct = _b64d(resp.get("ciphertext"), max_bytes=MAX_REPLY_CIPHERTEXT_BYTES)
            resp_aad = (
                _lp(_DOMAIN_RESP_AAD)
                + self._binding_bytes()
                + _be64(seq)
                + _lp(req_digest)
                + _lp(request_nonce)
            )
            try:
                reply_plain = self._g2c.decrypt(resp_nonce, resp_ct, resp_aad)
            except InvalidTag as exc:
                raise StaleReplyError("reply failed authentication") from exc
            try:
                inner = json.loads(reply_plain.decode("utf-8"))
            except Exception as exc:
                raise AuthenticationError("malformed encrypted reply payload") from exc
            if not isinstance(inner, dict):
                raise AuthenticationError("encrypted reply payload must be an object")

            next_challenge = _b64d(inner.get("next_challenge"), max_bytes=32, exact_len=32)
            self._guest_challenge = next_challenge

            if int(self._clock() * 1000) > expires_at_ms:
                raise GrantExpiredError("reply received after grant deadline")

            authorize()

            inner_ok = inner.get("ok")
            if inner_ok is False:
                raise _error_from_code(inner.get("code"))
            if inner_ok is not True:
                raise AuthenticationError("missing boolean ok field in encrypted reply")
            if inner.get("revision") != self._revision:
                raise StaleReplyError("reply revision does not match session revision")

            self.query_ms = _milliseconds(inner.get("query_ms"))
            if operation == "search":
                ids = inner.get("ids")
                if not isinstance(ids, list) or not all(isinstance(item, str) and item for item in ids):
                    raise AuthenticationError("malformed search ids in reply")
                return list(ids)

            body_raw = inner.get("body")
            if body_raw == "":
                return b""
            return _b64d(body_raw, max_bytes=4 * 1024 * 1024)
