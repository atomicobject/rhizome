"""S3 mailbox transport client for SPEC-0149 confidential AWS readers.

Exchanges bounded JSON frames with the Go relay over a private S3 bucket using
only PutObject and GetObject (never ListBucket or DeleteObject). Large base64
strings equal to a published sealed snapshot are replaced with constrained
SHA-256 object references and restored byte-for-byte in-region by the relay.
"""

from __future__ import annotations

import base64
import hashlib
import json
import re
import secrets
import threading
import time
from collections.abc import Callable
from dataclasses import dataclass
from typing import Any

from botocore.config import Config
from botocore.exceptions import BotoCoreError, ClientError

PROTOCOL_VERSION = 1
MAX_BOOT_BYTES = 4 * 1024
MAX_MAIL_BYTES = 8 * 1024 * 1024
MAX_OBJECT_BYTES = 128 * 1024 * 1024
MAX_REFS_PER_FRAME = 4
MAX_JSON_DEPTH = 32

_VAULT_RE = re.compile(r"^[A-Za-z0-9._-]{1,64}$")
_BUCKET_RE = re.compile(r"^[a-z0-9](?:[a-z0-9-]{1,61}[a-z0-9])$")
_HEX64_RE = re.compile(r"^[0-9a-f]{64}$")
_SAFE_CODE_RE = re.compile(r"^[A-Za-z0-9_-]{1,64}$")
_MISSING_S3_CODES = frozenset({"NoSuchKey", "NotFound", "404", "AccessDenied"})
_HELLO_KEYS = frozenset({"v", "vault", "challenge", "relay_nonce"})
_OUT_REQUIRED_KEYS = frozenset({"v", "vault", "challenge", "relay_nonce", "seq", "frame"})
_OUT_ALLOWED_KEYS = _OUT_REQUIRED_KEYS | frozenset({"metrics"})
_RELAY_METRIC_KEYS = frozenset(
    {
        "object_fetch_ms",
        "object_bytes",
        "object_count",
        "guest_ms",
        "relay_total_ms",
        "in_polls",
    }
)


class MailboxError(RuntimeError):
    """Base error for S3 mailbox transport failures."""


class MailboxValidationError(MailboxError, ValueError):
    """Raised when caller input violates mailbox bounds or schema."""


class MailboxStateError(MailboxError):
    """Raised when a broken mailbox is reused before calling reset()."""


class MailboxTimeoutError(MailboxError, TimeoutError):
    """Raised when binding or waiting for a reply exceeds its deadline."""


class MailboxBudgetError(MailboxError):
    """Raised when the S3 request or poll budget is exhausted."""


class MailboxProtocolError(MailboxError):
    """Raised when an S3 mailbox envelope fails strict validation."""


class MailboxTransportError(MailboxError):
    """Raised when an S3 operation fails with a non-retryable error."""


@dataclass(frozen=True, slots=True)
class PublishedObject:
    """Metadata for a sealed snapshot uploaded once to objects/{vault}/{sha256}."""

    key: str
    sha256: str
    b64_sha256: str
    size: int
    b64_len: int


def _sha256_of_standard_base64(raw: bytes) -> str:
    hasher = hashlib.sha256()
    chunk_size = 65532
    view = memoryview(raw)
    for offset in range(0, len(view), chunk_size):
        hasher.update(base64.b64encode(view[offset : offset + chunk_size]))
    return hasher.hexdigest()


@dataclass(frozen=True, slots=True)
class RelayExchangeMetrics:
    """In-region timings and byte counts reported by the Go relay."""

    object_fetch_ms: float
    object_bytes: int
    object_count: int
    guest_ms: float
    relay_total_ms: float
    in_polls: int


@dataclass(frozen=True, slots=True)
class ExchangeMetrics:
    """Per-exchange transfer timings, byte counts, and S3 call counts."""

    seq: int
    bind_ms: float
    bind_polls: int
    in_put_ms: float
    in_bytes: int
    out_poll_ms: float
    out_polls: int
    out_bytes: int
    total_ms: float
    substituted_refs: int
    substituted_bytes: int
    relay: RelayExchangeMetrics | None


@dataclass(frozen=True, slots=True)
class MailboxMetrics:
    """Cumulative transfer metrics for a Mailbox instance."""

    publish_puts: int = 0
    publish_dedup_hits: int = 0
    publish_bytes: int = 0
    publish_ms: float = 0.0
    resets: int = 0
    boot_put_ms: float = 0.0
    exchanges: int = 0
    s3_puts: int = 0
    s3_gets: int = 0
    bind_ms: float = 0.0
    bind_polls: int = 0
    in_put_ms: float = 0.0
    in_bytes: int = 0
    out_poll_ms: float = 0.0
    out_polls: int = 0
    out_bytes: int = 0
    exchange_total_ms: float = 0.0
    substituted_refs: int = 0
    substituted_bytes: int = 0
    relay_object_fetch_ms: float = 0.0
    relay_object_bytes: int = 0
    relay_guest_ms: float = 0.0
    relay_total_ms: float = 0.0


@dataclass(slots=True)
class _MetricsAccumulator:
    publish_puts: int = 0
    publish_dedup_hits: int = 0
    publish_bytes: int = 0
    publish_ms: float = 0.0
    resets: int = 0
    boot_put_ms: float = 0.0
    exchanges: int = 0
    s3_puts: int = 0
    s3_gets: int = 0
    bind_ms: float = 0.0
    bind_polls: int = 0
    in_put_ms: float = 0.0
    in_bytes: int = 0
    out_poll_ms: float = 0.0
    out_polls: int = 0
    out_bytes: int = 0
    exchange_total_ms: float = 0.0
    substituted_refs: int = 0
    substituted_bytes: int = 0
    relay_object_fetch_ms: float = 0.0
    relay_object_bytes: int = 0
    relay_guest_ms: float = 0.0
    relay_total_ms: float = 0.0

    def snapshot(self) -> MailboxMetrics:
        return MailboxMetrics(
            publish_puts=self.publish_puts,
            publish_dedup_hits=self.publish_dedup_hits,
            publish_bytes=self.publish_bytes,
            publish_ms=self.publish_ms,
            resets=self.resets,
            boot_put_ms=self.boot_put_ms,
            exchanges=self.exchanges,
            s3_puts=self.s3_puts,
            s3_gets=self.s3_gets,
            bind_ms=self.bind_ms,
            bind_polls=self.bind_polls,
            in_put_ms=self.in_put_ms,
            in_bytes=self.in_bytes,
            out_poll_ms=self.out_poll_ms,
            out_polls=self.out_polls,
            out_bytes=self.out_bytes,
            exchange_total_ms=self.exchange_total_ms,
            substituted_refs=self.substituted_refs,
            substituted_bytes=self.substituted_bytes,
            relay_object_fetch_ms=self.relay_object_fetch_ms,
            relay_object_bytes=self.relay_object_bytes,
            relay_guest_ms=self.relay_guest_ms,
            relay_total_ms=self.relay_total_ms,
        )


def _validate_bucket(bucket: str) -> str:
    if not isinstance(bucket, str) or not _BUCKET_RE.fullmatch(bucket):
        raise MailboxValidationError("bucket name must be 3-63 lowercase letters, digits, or hyphens")
    return bucket


def _validate_vault(vault: str) -> str:
    if not isinstance(vault, str) or vault in {".", ".."} or not _VAULT_RE.fullmatch(vault):
        raise MailboxValidationError("vault id must be 1-64 safe label characters")
    return vault


def _is_exact_int(value: Any) -> bool:
    return type(value) is int


def _is_real_number(value: Any) -> bool:
    return type(value) in {int, float}


def _sanitize_s3_code(code: Any) -> str:
    if isinstance(code, str) and _SAFE_CODE_RE.fullmatch(code):
        return code
    return "UnknownError"


def _extract_client_error_code(exc: ClientError) -> tuple[str, int | None]:
    resp = getattr(exc, "response", None) or {}
    err = resp.get("Error") or {}
    meta = resp.get("ResponseMetadata") or {}
    code = _sanitize_s3_code(err.get("Code"))
    status = meta.get("HTTPStatusCode")
    return code, status if isinstance(status, int) else None


def _is_missing_object_error(exc: ClientError) -> bool:
    code, status = _extract_client_error_code(exc)
    if code in _MISSING_S3_CODES:
        return True
    return status == 404 and code == "UnknownError"


def _parse_hello_doc(data: bytes, expected_vault: str, expected_challenge: str) -> str:
    if not data or len(data) > MAX_BOOT_BYTES:
        raise MailboxProtocolError("hello document size out of bounds")
    try:
        doc = json.loads(data.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise MailboxProtocolError("hello document is malformed JSON") from exc
    if not isinstance(doc, dict) or set(doc.keys()) != _HELLO_KEYS:
        raise MailboxProtocolError("hello document has invalid structure")
    if not _is_exact_int(doc["v"]) or doc["v"] != PROTOCOL_VERSION:
        raise MailboxProtocolError("hello document version unsupported")
    if doc["vault"] != expected_vault:
        raise MailboxProtocolError("hello document vault mismatch")
    if doc["challenge"] != expected_challenge:
        raise MailboxProtocolError("hello document challenge mismatch")
    relay_nonce = doc["relay_nonce"]
    if not isinstance(relay_nonce, str) or not _HEX64_RE.fullmatch(relay_nonce):
        raise MailboxProtocolError("hello document relay_nonce invalid")
    return relay_nonce


def _parse_relay_metrics(raw: Any) -> RelayExchangeMetrics:
    if not isinstance(raw, dict) or not set(raw.keys()).issubset(_RELAY_METRIC_KEYS):
        raise MailboxProtocolError("outbound metrics malformed")
    if not set(_RELAY_METRIC_KEYS).issubset(raw.keys()):
        raise MailboxProtocolError("outbound metrics missing required fields")
    for float_key in ("object_fetch_ms", "guest_ms", "relay_total_ms"):
        if not _is_real_number(raw[float_key]) or raw[float_key] < 0:
            raise MailboxProtocolError("outbound timing metric invalid")
    for int_key in ("object_bytes", "object_count", "in_polls"):
        if not _is_exact_int(raw[int_key]) or raw[int_key] < 0:
            raise MailboxProtocolError("outbound counter metric invalid")
    return RelayExchangeMetrics(
        object_fetch_ms=float(raw["object_fetch_ms"]),
        object_bytes=int(raw["object_bytes"]),
        object_count=int(raw["object_count"]),
        guest_ms=float(raw["guest_ms"]),
        relay_total_ms=float(raw["relay_total_ms"]),
        in_polls=int(raw["in_polls"]),
    )


def _parse_outbound_envelope(
    data: bytes,
    *,
    expected_vault: str,
    expected_challenge: str,
    expected_relay_nonce: str,
    expected_seq: int,
    max_mail_bytes: int,
) -> tuple[dict[str, Any], RelayExchangeMetrics | None]:
    if not data or len(data) > max_mail_bytes:
        raise MailboxProtocolError("outbound envelope size out of bounds")
    try:
        doc = json.loads(data.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError) as exc:
        raise MailboxProtocolError("outbound envelope is malformed JSON") from exc
    if not isinstance(doc, dict):
        raise MailboxProtocolError("outbound envelope must be a JSON object")
    keys = set(doc.keys())
    if not _OUT_REQUIRED_KEYS.issubset(keys) or not keys.issubset(_OUT_ALLOWED_KEYS):
        raise MailboxProtocolError("outbound envelope contains unexpected fields")
    if not _is_exact_int(doc["v"]) or doc["v"] != PROTOCOL_VERSION:
        raise MailboxProtocolError("outbound envelope version unsupported")
    if doc["vault"] != expected_vault:
        raise MailboxProtocolError("outbound envelope vault mismatch")
    if doc["challenge"] != expected_challenge:
        raise MailboxProtocolError("outbound envelope challenge mismatch")
    if doc["relay_nonce"] != expected_relay_nonce:
        raise MailboxProtocolError("outbound envelope relay_nonce mismatch")
    if not _is_exact_int(doc["seq"]) or doc["seq"] != expected_seq:
        raise MailboxProtocolError("outbound envelope sequence mismatch")
    frame = doc["frame"]
    if not isinstance(frame, dict):
        raise MailboxProtocolError("outbound reply frame must be a JSON object")
    relay_metrics = None
    if "metrics" in doc and doc["metrics"] is not None:
        relay_metrics = _parse_relay_metrics(doc["metrics"])
    return frame, relay_metrics


class Mailbox:
    """Serial S3 mailbox transport bound to one vault and boto3 Session."""

    def __init__(
        self,
        session: Any,
        bucket: str,
        vault: str,
        *,
        endpoint_url: str | None = None,
        timeout_s: float = 60.0,
        bind_timeout_s: float = 120.0,
        poll_interval_s: float = 0.025,
        max_poll_interval_s: float = 0.25,
        max_requests: int = 20000,
        max_polls_per_exchange: int = 1000,
        max_mail_bytes: int = MAX_MAIL_BYTES,
        max_object_bytes: int = MAX_OBJECT_BYTES,
        min_ref_bytes: int = 1,
        sleep_fn: Callable[[float], None] = time.sleep,
        monotonic_fn: Callable[[], float] = time.monotonic,
    ) -> None:
        if session is None or not hasattr(session, "client"):
            raise MailboxValidationError("session must be a boto3.Session")
        self._bucket = _validate_bucket(bucket)
        self._vault = _validate_vault(vault)

        if timeout_s <= 0 or bind_timeout_s <= 0:
            raise MailboxValidationError("timeouts must be positive")
        if poll_interval_s <= 0 or max_poll_interval_s <= 0 or poll_interval_s > max_poll_interval_s:
            raise MailboxValidationError("poll intervals must be positive with poll_interval_s <= max_poll_interval_s")
        if max_requests <= 0 or max_polls_per_exchange <= 0:
            raise MailboxValidationError("request and poll limits must be positive")
        if max_mail_bytes <= MAX_BOOT_BYTES or max_mail_bytes > MAX_MAIL_BYTES:
            raise MailboxValidationError("max_mail_bytes out of bounds")
        if max_object_bytes <= 0 or max_object_bytes > MAX_OBJECT_BYTES:
            raise MailboxValidationError("max_object_bytes out of bounds")
        if min_ref_bytes < 1 or min_ref_bytes > max_object_bytes:
            raise MailboxValidationError("min_ref_bytes out of bounds")

        self._timeout_s = float(timeout_s)
        self._bind_timeout_s = float(bind_timeout_s)
        self._poll_interval_s = float(poll_interval_s)
        self._max_poll_interval_s = float(max_poll_interval_s)
        self._max_requests = int(max_requests)
        self._max_polls_per_exchange = int(max_polls_per_exchange)
        self._max_mail_bytes = int(max_mail_bytes)
        self._max_object_bytes = int(max_object_bytes)
        self._min_ref_bytes = int(min_ref_bytes)
        self._sleep = sleep_fn
        self._monotonic = monotonic_fn

        s3_cfg_kwargs: dict[str, Any] = {
            "retries": {"max_attempts": 1},
            "connect_timeout": min(10.0, self._timeout_s),
            "read_timeout": max(30.0, self._timeout_s),
            "request_checksum_calculation": "when_required",
            "response_checksum_validation": "when_required",
        }
        if endpoint_url is not None:
            s3_cfg_kwargs["s3"] = {"addressing_style": "path"}
        client_kwargs: dict[str, Any] = {"config": Config(**s3_cfg_kwargs)}
        if endpoint_url is not None:
            client_kwargs["endpoint_url"] = endpoint_url
        self._s3 = session.client("s3", **client_kwargs)

        self._lock = threading.Lock()
        self._publish_lock = threading.Lock()
        self._stats_lock = threading.Lock()
        self._published: dict[str, PublishedObject] = {}
        self._published_by_b64_sha: dict[str, PublishedObject] = {}
        self._published_b64_lens: set[int] = set()

        self._challenge: str | None = None
        self._relay_nonce: str | None = None
        self._seq: int = 0
        self._broken: bool = False
        self._request_count: int = 0

        self._last_exchange_metrics: ExchangeMetrics | None = None
        self._acc = _MetricsAccumulator()

    @property
    def bucket(self) -> str:
        return self._bucket

    @property
    def vault(self) -> str:
        return self._vault

    @property
    def challenge(self) -> str | None:
        with self._lock:
            return self._challenge

    @property
    def relay_nonce(self) -> str | None:
        with self._lock:
            return self._relay_nonce

    @property
    def last_exchange_metrics(self) -> ExchangeMetrics | None:
        with self._stats_lock:
            return self._last_exchange_metrics

    @property
    def metrics(self) -> MailboxMetrics:
        with self._stats_lock:
            return self._acc.snapshot()

    def publish(self, ciphertext: bytes) -> str:
        """Upload sealed snapshot bytes once at objects/{vault}/{sha256hex}."""
        if isinstance(ciphertext, (bytearray, memoryview)):
            raw = bytes(ciphertext)
        elif isinstance(ciphertext, bytes):
            raw = ciphertext
        else:
            raise MailboxValidationError("ciphertext must be bytes")
        if not raw or len(raw) > self._max_object_bytes:
            raise MailboxValidationError("ciphertext size out of bounds")

        digest = hashlib.sha256(raw).hexdigest()
        key = f"objects/{self._vault}/{digest}"

        with self._publish_lock:
            existing = self._published.get(digest)
            if existing is not None:
                with self._stats_lock:
                    self._acc.publish_dedup_hits += 1
                return existing.key

            t0 = self._monotonic()
            self._put_object(key, raw, content_type="application/octet-stream")
            elapsed_ms = (self._monotonic() - t0) * 1000.0

            b64_len = 4 * ((len(raw) + 2) // 3)
            b64_sha = _sha256_of_standard_base64(raw)
            pub = PublishedObject(
                key=key,
                sha256=digest,
                b64_sha256=b64_sha,
                size=len(raw),
                b64_len=b64_len,
            )
            self._published[digest] = pub
            self._published_by_b64_sha[b64_sha] = pub
            self._published_b64_lens.add(b64_len)

            with self._stats_lock:
                self._acc.publish_puts += 1
                self._acc.publish_bytes += len(raw)
                self._acc.publish_ms += elapsed_ms
            return key

    def reset(self) -> str:
        """Bind a new relay launch via a fresh 256-bit random challenge."""
        with self._lock:
            return self._reset_locked()

    def _reset_locked(self) -> str:
        challenge = secrets.token_hex(32)
        boot_doc = {
            "v": PROTOCOL_VERSION,
            "vault": self._vault,
            "challenge": challenge,
        }
        payload = json.dumps(boot_doc, allow_nan=False, separators=(",", ":")).encode("utf-8")
        key = f"mail/{self._vault}/in/boot"

        t0 = self._monotonic()
        self._put_object(key, payload, content_type="application/json")
        elapsed_ms = (self._monotonic() - t0) * 1000.0

        self._challenge = challenge
        self._relay_nonce = None
        self._seq = 0
        self._broken = False
        with self._stats_lock:
            self._acc.resets += 1
            self._acc.boot_put_ms += elapsed_ms
        return challenge

    def exchange(self, frame: dict[str, Any]) -> dict[str, Any]:
        """Send one JSON frame serially and return the guest's exact JSON reply."""
        with self._lock:
            if self._broken:
                raise MailboxStateError("mailbox failed closed; call reset() before reusing")
            if not isinstance(frame, dict):
                raise MailboxValidationError("frame must be a dict")

            substituted_frame, refs = self._substitute_snapshots(frame)
            probe_envelope: dict[str, Any] = {
                "v": PROTOCOL_VERSION,
                "vault": self._vault,
                "challenge": "0" * 64,
                "relay_nonce": "0" * 64,
                "seq": self._seq + 1,
                "frame": substituted_frame,
            }
            if refs:
                probe_envelope["refs"] = refs
            try:
                probe_bytes = json.dumps(probe_envelope, allow_nan=False, separators=(",", ":")).encode("utf-8")
            except (TypeError, ValueError) as exc:
                raise MailboxValidationError("frame is not strict JSON-serializable") from exc
            if len(probe_bytes) > self._max_mail_bytes:
                raise MailboxValidationError("serialized mailbox frame exceeds max_mail_bytes")

            total_start = self._monotonic()
            if self._challenge is None:
                self._reset_locked()
            assert self._challenge is not None

            bind_ms = 0.0
            bind_polls = 0
            if self._relay_nonce is None:
                bind_start = self._monotonic()
                try:
                    self._relay_nonce, bind_polls = self._await_hello_locked(self._challenge)
                except MailboxError:
                    self._broken = True
                    raise
                bind_ms = (self._monotonic() - bind_start) * 1000.0

            next_seq = self._seq + 1
            envelope: dict[str, Any] = {
                "v": PROTOCOL_VERSION,
                "vault": self._vault,
                "challenge": self._challenge,
                "relay_nonce": self._relay_nonce,
                "seq": next_seq,
                "frame": substituted_frame,
            }
            if refs:
                envelope["refs"] = refs
            in_payload = json.dumps(envelope, allow_nan=False, separators=(",", ":")).encode("utf-8")
            if len(in_payload) > self._max_mail_bytes:
                raise MailboxValidationError("serialized mailbox frame exceeds max_mail_bytes")

            in_key = f"mail/{self._vault}/in/{self._challenge}/{self._relay_nonce}/{next_seq}"
            out_key = f"mail/{self._vault}/out/{self._challenge}/{self._relay_nonce}/{next_seq}"

            in_start = self._monotonic()
            try:
                self._put_object(in_key, in_payload, content_type="application/json")
            except MailboxError:
                self._broken = True
                raise
            in_put_ms = (self._monotonic() - in_start) * 1000.0
            self._seq = next_seq

            out_start = self._monotonic()
            try:
                out_bytes, out_polls = self._poll_object(
                    out_key,
                    max_bytes=self._max_mail_bytes,
                    timeout_s=self._timeout_s,
                    label="reply",
                )
                reply_frame, relay_metrics = _parse_outbound_envelope(
                    out_bytes,
                    expected_vault=self._vault,
                    expected_challenge=self._challenge,
                    expected_relay_nonce=self._relay_nonce,
                    expected_seq=next_seq,
                    max_mail_bytes=self._max_mail_bytes,
                )
            except MailboxError:
                self._broken = True
                raise
            out_poll_ms = (self._monotonic() - out_start) * 1000.0
            total_ms = (self._monotonic() - total_start) * 1000.0

            sub_bytes = sum(int(ref["size"]) for ref in refs)
            ex_metrics = ExchangeMetrics(
                seq=next_seq,
                bind_ms=bind_ms,
                bind_polls=bind_polls,
                in_put_ms=in_put_ms,
                in_bytes=len(in_payload),
                out_poll_ms=out_poll_ms,
                out_polls=out_polls,
                out_bytes=len(out_bytes),
                total_ms=total_ms,
                substituted_refs=len(refs),
                substituted_bytes=sub_bytes,
                relay=relay_metrics,
            )
            with self._stats_lock:
                self._last_exchange_metrics = ex_metrics
                self._acc.exchanges += 1
                self._acc.bind_ms += bind_ms
                self._acc.bind_polls += bind_polls
                self._acc.in_put_ms += in_put_ms
                self._acc.in_bytes += len(in_payload)
                self._acc.out_poll_ms += out_poll_ms
                self._acc.out_polls += out_polls
                self._acc.out_bytes += len(out_bytes)
                self._acc.exchange_total_ms += total_ms
                self._acc.substituted_refs += len(refs)
                self._acc.substituted_bytes += sub_bytes
                if relay_metrics is not None:
                    self._acc.relay_object_fetch_ms += relay_metrics.object_fetch_ms
                    self._acc.relay_object_bytes += relay_metrics.object_bytes
                    self._acc.relay_guest_ms += relay_metrics.guest_ms
                    self._acc.relay_total_ms += relay_metrics.relay_total_ms
            return reply_frame

    def _substitute_snapshots(self, frame: dict[str, Any]) -> tuple[dict[str, Any], list[dict[str, Any]]]:
        with self._publish_lock:
            published_by_b64_sha = dict(self._published_by_b64_sha)
            b64_lens = set(self._published_b64_lens)

        refs: list[dict[str, Any]] = []

        def walk(value: Any, path: list[str | int], depth: int) -> Any:
            if depth > MAX_JSON_DEPTH:
                raise MailboxValidationError("frame JSON nesting exceeds depth limit")
            if isinstance(value, dict):
                out_dict: dict[str, Any] = {}
                for k, v in value.items():
                    if not isinstance(k, str):
                        raise MailboxValidationError("frame object keys must be strings")
                    out_dict[k] = walk(v, [*path, k], depth + 1)
                return out_dict
            if isinstance(value, (list, tuple)):
                return [walk(elem, [*path, i], depth + 1) for i, elem in enumerate(value)]
            if isinstance(value, str) and b64_lens and len(value) in b64_lens:
                matched = self._match_published_base64(value, published_by_b64_sha)
                if matched is not None and matched.size >= self._min_ref_bytes:
                    if len(refs) >= MAX_REFS_PER_FRAME:
                        raise MailboxValidationError("frame exceeds maximum object reference count")
                    refs.append(
                        {
                            "path": list(path),
                            "sha256": matched.sha256,
                            "size": matched.size,
                        }
                    )
                    return None
            return value

        substituted = walk(frame, [], 0)
        return substituted, refs

    @staticmethod
    def _match_published_base64(
        value: str,
        published_by_b64_sha: dict[str, PublishedObject],
    ) -> PublishedObject | None:
        hasher = hashlib.sha256()
        chunk_size = 65536
        try:
            for offset in range(0, len(value), chunk_size):
                hasher.update(value[offset : offset + chunk_size].encode("ascii"))
        except UnicodeEncodeError:
            return None
        return published_by_b64_sha.get(hasher.hexdigest())

    def _await_hello_locked(self, challenge: str) -> tuple[str, int]:
        key = f"mail/{self._vault}/out/{challenge}/hello"
        raw, polls = self._poll_object(
            key,
            max_bytes=MAX_BOOT_BYTES,
            timeout_s=self._bind_timeout_s,
            label="hello",
        )
        relay_nonce = _parse_hello_doc(raw, self._vault, challenge)
        return relay_nonce, polls

    def _consume_budget(self, *, is_put: bool) -> None:
        with self._stats_lock:
            if self._request_count >= self._max_requests:
                raise MailboxBudgetError("mailbox S3 request budget exceeded")
            self._request_count += 1
            if is_put:
                self._acc.s3_puts += 1
            else:
                self._acc.s3_gets += 1

    def _put_object(self, key: str, body: bytes, *, content_type: str) -> None:
        self._consume_budget(is_put=True)
        try:
            self._s3.put_object(
                Bucket=self._bucket,
                Key=key,
                Body=body,
                ContentType=content_type,
            )
        except ClientError as exc:
            code, _ = _extract_client_error_code(exc)
            raise MailboxTransportError(f"S3 PutObject failed with code {code}") from None
        except BotoCoreError:
            raise MailboxTransportError("S3 PutObject transport failure") from None

    def _get_object_once(self, key: str, *, max_bytes: int) -> bytes | None:
        self._consume_budget(is_put=False)
        try:
            resp = self._s3.get_object(Bucket=self._bucket, Key=key)
        except ClientError as exc:
            if _is_missing_object_error(exc):
                return None
            code, _ = _extract_client_error_code(exc)
            raise MailboxTransportError(f"S3 GetObject failed with code {code}") from None
        except BotoCoreError:
            raise MailboxTransportError("S3 GetObject transport failure") from None

        content_len = resp.get("ContentLength")
        if isinstance(content_len, int) and content_len > max_bytes:
            body_stream = resp.get("Body")
            if body_stream is not None:
                body_stream.close()
            raise MailboxProtocolError("S3 mailbox object exceeds size limit")

        body_stream = resp.get("Body")
        if body_stream is None:
            raise MailboxProtocolError("S3 GetObject response missing body")
        try:
            data = body_stream.read(max_bytes + 1)
        except BotoCoreError:
            raise MailboxTransportError("S3 GetObject stream read failed") from None
        finally:
            body_stream.close()

        if len(data) > max_bytes:
            raise MailboxProtocolError("S3 mailbox object exceeds size limit")
        return data

    def _poll_object(
        self,
        key: str,
        *,
        max_bytes: int,
        timeout_s: float,
        label: str,
    ) -> tuple[bytes, int]:
        deadline = self._monotonic() + timeout_s
        interval = self._poll_interval_s
        polls = 0
        while True:
            if polls >= self._max_polls_per_exchange:
                raise MailboxBudgetError(f"mailbox {label} poll limit exceeded")
            polls += 1
            data = self._get_object_once(key, max_bytes=max_bytes)
            if data is not None:
                return data, polls

            remaining = deadline - self._monotonic()
            if remaining <= 0:
                raise MailboxTimeoutError(f"mailbox {label} timed out")
            self._sleep(min(interval, remaining))
            interval = min(interval * 2.0, self._max_poll_interval_s)
