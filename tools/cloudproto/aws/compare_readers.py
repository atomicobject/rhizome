"""Local/Docker benchmark harness comparing SPEC-0150 warm readers vs V1 baseline.

Builds 16-note and 4000-note synthetic fixtures once via cloudpublish, then
alternates V1 baseline runs (fresh Docker guest + loopback S3 mailbox + Go
relay) with an injected candidate reader across matched verified workloads.
No real AWS calls, credentials, hardware attestation, or customer data.
"""

from __future__ import annotations

import base64
import hashlib
import json
import math
import os
import platform
import re
import secrets
import socket
import statistics
import subprocess
import sys
import tempfile
import threading
import time
from collections.abc import Callable, Mapping, Sequence
from concurrent.futures import FIRST_COMPLETED, Future, ThreadPoolExecutor, wait
from contextlib import AbstractContextManager
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Self, TextIO
from unittest.mock import patch

import boto3
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import padding, rsa
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

_THIS_DIR = str(Path(__file__).resolve().parent)
if _THIS_DIR not in sys.path:
    sys.path.insert(0, _THIS_DIR)

import driver
import protocol
import test_mailbox_transport
from mailbox_transport import Mailbox, MailboxMetrics
from trials import Probe, decode_probes

SCHEMA_VERSION = 1
SPEC_ID = "SPEC-0150"

DEFAULT_SIZES: tuple[int, ...] = (16, 4000)
DEFAULT_CLIENTS: tuple[int, ...] = (1, 4)
DEFAULT_WARMUP: int = 8
DEFAULT_TIMEOUT_S: float = 1800.0
DEFAULT_TRIAL_TIMEOUT_S: float = 180.0

BROAD_TERMS: tuple[str, ...] = ("revision", "synthetic", "topic", "note")
TEST_ENVELOPE_LABEL: bytes = b"rhizome-cloudproto-test-envelope-v1"

V1_POLL_INITIAL_MS: int = 10
V1_POLL_MAX_MS: int = 25
V1_MAILBOX_POLL_INTERVAL_S: float = 0.01
V1_MAILBOX_MAX_POLL_INTERVAL_S: float = 0.05

_MAX_SERIES_ERRORS = 5
_MAX_RECORDED_ERRORS = 10
_MAX_CAPTURE_BYTES = 8192
_MAX_JSON_DEPTH = 8
_MAX_STR_LEN = 1024
_SENTINEL_RE = re.compile(r"rzms[0-9a-f]{20}9")

ReaderFactory = Callable[[str, str, bytes, bytes], AbstractContextManager[Any]]
FixtureBuilder = Callable[[Path, int, float], "Fixture"]


class VerificationError(RuntimeError):
    """Raised when a reader violates result correctness or authorization invariants."""


class DeadlineExceededError(TimeoutError):
    """Raised when a trial or overall benchmark runtime bound is exceeded."""


@dataclass(frozen=True)
class Fixture:
    """Synthetic vault fixture built once and shared identically across arms."""

    vault: str
    revision: str
    note_count: int
    key: bytes
    ciphertext: bytes
    probes: tuple[Probe, ...]
    build_ms: float


@dataclass(frozen=True)
class WorkloadItem:
    """Single deterministic search or note read shared across arms."""

    index: int
    subject: str
    operation: str
    kind: str
    note_index: int | None
    term: str | None


@dataclass(frozen=True)
class WorkloadPlan:
    """Matched setup, warmup, and measured workload for one fixture."""

    sample_indices: tuple[int, ...]
    broad_terms: tuple[str, ...]
    warmup_items: tuple[WorkloadItem, ...]
    measured_items: tuple[WorkloadItem, ...]


class _ProgressPrinter:
    """Thread-safe, failure-tolerant operational progress emitter for stderr."""

    def __init__(self, stream: TextIO | None) -> None:
        self._stream = sys.stderr if stream is None else stream
        self._lock = threading.Lock()

    def emit(self, message: str) -> None:
        clean = " ".join(message.splitlines()).strip()
        if not clean:
            return
        with self._lock:
            try:
                self._stream.write(f"[compare_readers] {clean}\n")
                self._stream.flush()
            except OSError:
                pass


def _is_exact_int(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def _elapsed_ms(start_ns: int, end_ns: int | None = None) -> float:
    stop = time.monotonic_ns() if end_ns is None else end_ns
    return round(max(0, stop - start_ns) / 1_000_000.0, 3)


def _percentile(sorted_vals: Sequence[float], pct: float) -> float:
    idx = max(0, min(len(sorted_vals) - 1, math.ceil(len(sorted_vals) * pct) - 1))
    return sorted_vals[idx]


def _summarize_numbers(values: Sequence[float], *, suffix: str = "_ms") -> dict[str, Any]:
    finite = sorted(float(v) for v in values if not isinstance(v, bool) and math.isfinite(float(v)))
    if not finite:
        return {
            "n": 0,
            f"min{suffix}": None,
            f"p50{suffix}": None,
            f"p95{suffix}": None,
            f"max{suffix}": None,
            f"range{suffix}": None,
        }
    lo = round(finite[0], 3)
    hi = round(finite[-1], 3)
    p50 = round(statistics.median(finite), 3)
    p95 = round(_percentile(finite, 0.95), 3)
    return {
        "n": len(finite),
        f"min{suffix}": lo,
        f"p50{suffix}": p50,
        f"p95{suffix}": p95,
        f"max{suffix}": hi,
        f"range{suffix}": [lo, hi],
    }


def _sanitize_json(value: Any, *, depth: int = 0) -> Any:
    if depth >= _MAX_JSON_DEPTH:
        return "<depth-limit>"
    if value is None or isinstance(value, bool):
        return value
    if isinstance(value, int):
        return value
    if isinstance(value, float):
        return round(value, 6) if math.isfinite(value) else None
    if isinstance(value, str):
        return value if len(value) <= _MAX_STR_LEN else value[:_MAX_STR_LEN] + "..."
    if isinstance(value, (bytes, bytearray, memoryview)):
        return f"<bytes:{len(value)}>"
    if isinstance(value, Mapping):
        out: dict[str, Any] = {}
        for k, v in value.items():
            key = str(k)
            if len(key) > 128:
                key = key[:128]
            out[key] = _sanitize_json(v, depth=depth + 1)
        return out
    if isinstance(value, (list, tuple)):
        return [_sanitize_json(item, depth=depth + 1) for item in value[:256]]
    return type(value).__name__


def _flatten_metrics(mapping: Mapping[str, Any], prefix: str = "") -> dict[str, Any]:
    flat: dict[str, Any] = {}
    for key, val in mapping.items():
        full = f"{prefix}.{key}" if prefix else str(key)
        if isinstance(val, Mapping):
            flat.update(_flatten_metrics(val, full))
        else:
            flat[full] = val
    return flat


def _aggregate_stage_metrics(snapshots: Sequence[Mapping[str, Any]]) -> dict[str, Any]:
    numeric: dict[str, list[float]] = {}
    booleans: dict[str, list[bool]] = {}
    for snap in snapshots:
        for key, val in _flatten_metrics(snap).items():
            if isinstance(val, bool):
                booleans.setdefault(key, []).append(val)
            elif isinstance(val, (int, float)) and math.isfinite(float(val)):
                numeric.setdefault(key, []).append(float(val))
    summary: dict[str, Any] = {}
    for key in sorted(numeric):
        summary[key] = _summarize_numbers(numeric[key], suffix="")
    for key in sorted(booleans):
        vals = booleans[key]
        true_count = sum(1 for item in vals if item)
        summary[key] = {
            "n": len(vals),
            "true": true_count,
            "false": len(vals) - true_count,
        }
    return summary


def _safe_error_record(stage: str, exc: BaseException, fixture: Fixture | None = None) -> dict[str, str]:
    exc_type = type(exc).__name__
    if isinstance(exc, (VerificationError, DeadlineExceededError)):
        msg = str(exc)
    else:
        raw = " ".join(str(exc).splitlines()).strip()
        raw = _SENTINEL_RE.sub("<redacted>", raw)
        if fixture is not None:
            for token in (
                fixture.key.hex(),
                base64.b64encode(fixture.key).decode("ascii"),
                fixture.probes[0].query if fixture.probes else "",
            ):
                if token and token in raw:
                    raw = raw.replace(token, "<redacted>")
        msg = raw[:200] if raw else exc_type
    return {"stage": stage, "type": exc_type, "message": msg}


def _check_deadline(deadline: float, label: str) -> float:
    remaining = deadline - time.monotonic()
    if remaining <= 0:
        raise DeadlineExceededError(f"{label} deadline exceeded")
    return remaining


def _validate_artifacts(artifacts: Path) -> None:
    if not artifacts.is_dir():
        raise FileNotFoundError(f"artifacts directory does not exist: {artifacts}")
    for name in ("rzm-cli", "cloudpublish", "relay"):
        binary = artifacts / name
        if not binary.is_file() or binary.stat().st_size == 0:
            raise FileNotFoundError(f"missing or empty artifact binary: {name}")
        if not os.access(binary, os.X_OK):
            raise PermissionError(f"artifact binary is not executable: {name}")
    if sys.platform == "darwin":
        with (artifacts / "relay").open("rb") as fh:
            magic = fh.read(4)
        if magic == b"\x7fELF":
            raise ValueError(
                "artifacts/relay is a Linux ELF binary; local baseline on macOS requires a host-executable relay binary"
            )


def _validate_inputs(
    artifacts: Path,
    image: str,
    candidate: Any,
    *,
    runs: int,
    count: int,
    sizes: Sequence[int],
    clients: Sequence[int],
    warmup: int,
    timeout_s: float,
    trial_timeout_s: float,
    require_real_artifacts: bool,
) -> tuple[tuple[int, ...], tuple[int, ...]]:
    if not callable(candidate):
        raise TypeError("candidate must be callable")
    if not isinstance(image, str) or not image.strip() or image.startswith("-"):
        raise ValueError("image must be a non-empty Docker image reference")
    if not _is_exact_int(runs) or runs < 1:
        raise ValueError("runs must be an integer >= 1")
    if not _is_exact_int(count) or count < 1:
        raise ValueError("count must be an integer >= 1")
    if not _is_exact_int(warmup) or warmup < 0:
        raise ValueError("warmup must be an integer >= 0")
    if isinstance(timeout_s, bool) or not isinstance(timeout_s, (int, float)) or not math.isfinite(timeout_s) or timeout_s <= 0:
        raise ValueError("timeout_s must be a positive finite number")
    if isinstance(trial_timeout_s, bool) or not isinstance(trial_timeout_s, (int, float)) or not math.isfinite(trial_timeout_s) or trial_timeout_s <= 0:
        raise ValueError("trial_timeout_s must be a positive finite number")

    size_tuple = tuple(sizes)
    if not size_tuple or any(not _is_exact_int(n) or n < 1 for n in size_tuple):
        raise ValueError("sizes must be a non-empty sequence of integers >= 1")
    if len(set(size_tuple)) != len(size_tuple):
        raise ValueError("sizes must contain distinct note counts")

    client_tuple = tuple(clients)
    if not client_tuple or any(not _is_exact_int(c) or c < 1 for c in client_tuple):
        raise ValueError("clients must be a non-empty sequence of integers >= 1")
    if len(set(client_tuple)) != len(client_tuple):
        raise ValueError("clients must contain distinct concurrency values")

    if require_real_artifacts:
        _validate_artifacts(artifacts)
    return size_tuple, client_tuple


def build_fixture(artifacts: Path, note_count: int, timeout_s: float = 180.0) -> Fixture:
    """Build one synthetic fixture via cloudpublish and load it into memory."""
    vault = f"bench-{note_count}-{secrets.token_hex(4)}"
    revision = f"r1-{secrets.token_hex(6)}"
    start_ns = time.monotonic_ns()
    with tempfile.TemporaryDirectory(prefix="rzm-cmp-pub-") as tmp:
        out_dir = Path(tmp) / "out"
        proc = subprocess.run(
            [
                str(artifacts / "cloudpublish"),
                "--cli",
                str(artifacts / "rzm-cli"),
                "--vault",
                vault,
                "--revision",
                revision,
                "--count",
                str(note_count),
                "--out",
                str(out_dir),
            ],
            check=False,
            timeout=max(1.0, float(timeout_s)),
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
        )
        if proc.returncode != 0:
            err_tail = proc.stderr[:256].decode("utf-8", errors="replace").strip()
            raise RuntimeError(f"cloudpublish exited with code {proc.returncode}: {err_tail}")
        key = (out_dir / "key.bin").read_bytes()
        ciphertext = (out_dir / "ciphertext.bin").read_bytes()
        probes = tuple(decode_probes(json.loads((out_dir / "probes.json").read_bytes())))
    if not key or not ciphertext:
        raise RuntimeError("cloudpublish produced empty key or ciphertext")
    if len(probes) != note_count:
        raise RuntimeError(f"cloudpublish probe count mismatch: got {len(probes)}, want {note_count}")
    return Fixture(
        vault=vault,
        revision=revision,
        note_count=note_count,
        key=key,
        ciphertext=ciphertext,
        probes=probes,
        build_ms=_elapsed_ms(start_ns),
    )


def build_workload_plan(probes: Sequence[Probe], count: int, warmup: int) -> WorkloadPlan:
    """Create a deterministic mixed search/read workload matched across arms."""
    total = len(probes)
    if total == 0:
        raise ValueError("fixture has no probes")
    if total <= 12:
        sample_indices = tuple(range(total))
    else:
        sample_indices = tuple(n * (total - 1) // 11 for n in range(12))

    broad_terms: list[str] = []
    if total >= 2:
        lower_bodies = [p.body.lower() for p in probes]
        for term in BROAD_TERMS:
            needle = term.encode("utf-8")
            hits = sum(1 for body in lower_bodies if needle in body)
            if hits >= 2:
                broad_terms.append(term)
    broad_tuple = tuple(broad_terms)

    def make_items(n_items: int, offset: int) -> tuple[WorkloadItem, ...]:
        items: list[WorkloadItem] = []
        sample_n = len(sample_indices)
        broad_n = len(broad_tuple)
        for i in range(n_items):
            slot = (i + offset) // 4
            phase = i % 4
            subject = f"u{(i % 4) + 1}"
            if phase == 0:
                items.append(
                    WorkloadItem(
                        index=i,
                        subject=subject,
                        operation="search",
                        kind="unique_search",
                        note_index=sample_indices[slot % sample_n],
                        term=None,
                    )
                )
            elif phase == 1:
                items.append(
                    WorkloadItem(
                        index=i,
                        subject=subject,
                        operation="read",
                        kind="read",
                        note_index=sample_indices[(slot * 5 + 1) % sample_n],
                        term=None,
                    )
                )
            elif phase == 2 and broad_n > 0:
                items.append(
                    WorkloadItem(
                        index=i,
                        subject=subject,
                        operation="search",
                        kind="broad_search",
                        note_index=None,
                        term=broad_tuple[slot % broad_n],
                    )
                )
            elif phase == 2:
                items.append(
                    WorkloadItem(
                        index=i,
                        subject=subject,
                        operation="search",
                        kind="unique_search",
                        note_index=sample_indices[(slot * 5 + 2) % sample_n],
                        term=None,
                    )
                )
            else:
                items.append(
                    WorkloadItem(
                        index=i,
                        subject=subject,
                        operation="read",
                        kind="read",
                        note_index=sample_indices[(slot * 7 + 3) % sample_n],
                        term=None,
                    )
                )
        return tuple(items)

    return WorkloadPlan(
        sample_indices=sample_indices,
        broad_terms=broad_tuple,
        warmup_items=make_items(warmup, offset=7),
        measured_items=make_items(count, offset=0),
    )


def _wrap_test_oaep(public_key_der: bytes, secret: bytes) -> bytes:
    pub = serialization.load_der_public_key(public_key_der)
    if not isinstance(pub, rsa.RSAPublicKey):
        raise protocol.AuthenticationError("test recipient key is not RSA")
    return pub.encrypt(
        secret,
        padding.OAEP(
            mgf=padding.MGF1(algorithm=hashes.SHA256()),
            algorithm=hashes.SHA256(),
            label=TEST_ENVELOPE_LABEL,
        ),
    )


def _extract_pub_from_test_doc(document: bytes) -> bytes:
    parsed = json.loads(document.decode("utf-8"))
    if parsed.get("test_only") is not True:
        raise ValueError("expected synthetic test_only attestation document")
    return base64.b64decode(parsed["public_key"], validate=True)


def _verify_test_attest(seen_pub_hashes: set[bytes]) -> protocol.AttestFn:
    def verify(nonce: bytes, document: bytes, public_key: bytes) -> None:
        parsed = json.loads(document.decode("utf-8"))
        if parsed.get("test_only") is not True:
            raise protocol.AuthenticationError("not a test_only document")
        if base64.b64decode(parsed["nonce"], validate=True) != nonce:
            raise protocol.AuthenticationError("attestation nonce mismatch")
        if base64.b64decode(parsed["public_key"], validate=True) != public_key:
            raise protocol.AuthenticationError("attestation public_key mismatch")
        digest = hashlib.sha256(public_key).digest()
        if digest in seen_pub_hashes:
            raise protocol.AuthenticationError("repeated recipient public key")
        seen_pub_hashes.add(digest)

    return verify


class _TestKeyWrapper:
    """Mock KMS OAEP wrapper bound to a synthetic vault key for test recipient."""

    def __init__(self, vault_key: bytes) -> None:
        self._vault_key = vault_key

    def wrap(self, document: bytes, secret: bytes | None) -> bytes:
        pub_der = _extract_pub_from_test_doc(document)
        payload = self._vault_key if secret is None else secret
        return _wrap_test_oaep(pub_der, payload)


def _drain_pipe(pipe: Any, sink: bytearray, lock: threading.Lock) -> None:
    try:
        while True:
            chunk = pipe.read(4096)
            if not chunk:
                break
            with lock:
                remaining = _MAX_CAPTURE_BYTES - len(sink)
                if remaining > 0:
                    sink.extend(chunk[:remaining])
    except OSError:
        pass


class _V1BaselineReader:
    """V1 baseline: loopback S3 mailbox + Go relay + fresh Docker cloudguest."""

    def __init__(
        self,
        *,
        artifacts: Path,
        image: str,
        vault: str,
        revision: str,
        key: bytes,
        ciphertext: bytes,
        probes: Sequence[Probe],
        trial_timeout_s: float,
        max_exchanges: int,
    ) -> None:
        self._artifacts = artifacts
        self._image = image
        self._vault = vault
        self._revision = revision
        self._key = key
        self._ciphertext = ciphertext
        self._probes = list(probes)
        self._trial_timeout_s = max(5.0, float(trial_timeout_s))
        self._max_exchanges = max(100, int(max_exchanges))

        self._lock = threading.Lock()
        self._mock_s3: test_mailbox_transport.StrictMockS3 | None = None
        self._box: Mailbox | None = None
        self._signer: Ed25519PrivateKey | None = None
        self._sock_dir: tempfile.TemporaryDirectory[str] | None = None
        self._sock_path: str | None = None
        self._server: socket.socket | None = None
        self._conn: socket.socket | None = None
        self._guest: subprocess.Popen[bytes] | None = None
        self._relay: subprocess.Popen[bytes] | None = None
        self._container_name: str | None = None
        self._bridge_thread: threading.Thread | None = None
        self._drain_threads: list[threading.Thread] = []
        self._watchdog: threading.Timer | None = None
        self._watchdog_fired = False
        self._guest_stderr = bytearray()
        self._relay_stderr = bytearray()
        self._stderr_lock = threading.Lock()
        self._channel: driver.Channel | None = None

        self._events_lock = threading.Lock()
        self._connected_event: dict[str, Any] = {}
        self._guest_query_ms: list[float] = []
        self._open_mailbox_metrics: MailboxMetrics | None = None
        self._prepare_metrics: dict[str, Any] = {}
        self._claim_metrics: dict[str, Any] = {}
        self._claim_auth_calls = 0
        self._closed = False

    def __enter__(self) -> Self:
        prep_start = time.monotonic_ns()
        try:
            self._mock_s3 = test_mailbox_transport.StrictMockS3(
                test_mailbox_transport.BUCKET,
                self._vault,
            )
            session = boto3.Session(
                aws_access_key_id=test_mailbox_transport.DRIVER_KEY,
                aws_secret_access_key=test_mailbox_transport.DRIVER_SECRET,
                region_name=test_mailbox_transport.REGION,
            )
            call_timeout = min(60.0, self._trial_timeout_s)
            self._box = Mailbox(
                session,
                test_mailbox_transport.BUCKET,
                self._vault,
                endpoint_url=self._mock_s3.endpoint_url,
                timeout_s=call_timeout,
                bind_timeout_s=call_timeout,
                poll_interval_s=V1_MAILBOX_POLL_INTERVAL_S,
                max_poll_interval_s=V1_MAILBOX_MAX_POLL_INTERVAL_S,
                max_requests=max(20_000, self._max_exchanges * 40),
                max_polls_per_exchange=2500,
                sleep_fn=self._bounded_sleep,
            )
            driver.publish_chunks(self._box, self._ciphertext)
            self._signer = Ed25519PrivateKey.generate()
            self._sock_dir = tempfile.TemporaryDirectory(prefix="rzm-cmp-", dir="/tmp")
            self._sock_path = str(Path(self._sock_dir.name) / "reader.sock")
            self._server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            self._server.bind(self._sock_path)
            self._server.settimeout(min(30.0, self._trial_timeout_s))
            self._server.listen(1)
            self._prepare_metrics = {
                "prepare_ms": _elapsed_ms(prep_start),
                "publish_puts": self._box.metrics.publish_puts,
                "publish_bytes": self._box.metrics.publish_bytes,
            }
            return self
        except Exception:
            self._cleanup()
            raise

    def __exit__(self, exc_type: object, exc: object, tb: object) -> None:
        self._cleanup()

    def _bounded_sleep(self, seconds: float) -> None:
        with self._lock:
            aborted = self._watchdog_fired
            relay = self._relay
            guest = self._guest
        if aborted:
            raise DeadlineExceededError("V1 baseline trial deadline exceeded")
        if relay is not None and relay.poll() is not None:
            raise RuntimeError(f"V1 relay exited unexpectedly with code {relay.returncode}")
        if guest is not None and guest.poll() is not None:
            raise RuntimeError(f"V1 Docker guest exited unexpectedly with code {guest.returncode}")
        time.sleep(seconds)

    def _force_abort(self) -> None:
        with self._lock:
            self._watchdog_fired = True
            relay = self._relay
            guest = self._guest
            container_name = self._container_name
            server = self._server
            conn = self._conn
        if relay is not None and relay.poll() is None:
            try:
                relay.kill()
            except OSError:
                pass
        if conn is not None:
            try:
                conn.close()
            except OSError:
                pass
        if server is not None:
            try:
                server.close()
            except OSError:
                pass
        if container_name is not None:
            try:
                subprocess.run(
                    ["docker", "rm", "-f", container_name],
                    check=False,
                    timeout=10,
                    stdout=subprocess.DEVNULL,
                    stderr=subprocess.DEVNULL,
                )
            except (OSError, subprocess.SubprocessError):
                pass
        if guest is not None and guest.poll() is None:
            try:
                guest.kill()
            except OSError:
                pass

    def _bridge_loop(self, server: socket.socket, guest: subprocess.Popen[bytes]) -> None:
        assert guest.stdin is not None and guest.stdout is not None
        conn: socket.socket | None = None
        try:
            conn, _ = server.accept()
            conn.settimeout(min(60.0, self._trial_timeout_s))
            with self._lock:
                self._conn = conn
            with conn, conn.makefile("rb") as stream:
                for req_line in stream:
                    guest.stdin.write(req_line)
                    guest.stdin.flush()
                    reply_line = guest.stdout.readline()
                    if not reply_line:
                        return
                    conn.sendall(reply_line)
        except OSError:
            return
        finally:
            if conn is not None:
                with self._lock:
                    if self._conn is conn:
                        self._conn = None

    def claim(self) -> None:
        assert self._mock_s3 is not None
        assert self._box is not None
        assert self._signer is not None
        assert self._server is not None
        assert self._sock_path is not None

        if self._channel is not None:
            raise RuntimeError("V1 baseline reader already claimed")

        self._watchdog = threading.Timer(self._trial_timeout_s, self._force_abort)
        self._watchdog.daemon = True
        self._watchdog.start()

        deadline = time.monotonic() + self._trial_timeout_s
        run_id = "rzm-" + secrets.token_hex(6)
        issuer_hex = protocol.issuer_public_key_hex(self._signer)
        container_name = f"rzm-cmp-{secrets.token_hex(6)}"

        reset_start = time.monotonic_ns()
        self._box.reset()
        boot_reset_ms = _elapsed_ms(reset_start)

        spawn_start = time.monotonic_ns()
        guest = subprocess.Popen(
            [
                "docker",
                "run",
                "--rm",
                "-i",
                "--platform",
                "linux/arm64",
                "--name",
                container_name,
                "--read-only",
                "--network=none",
                "--cap-drop=ALL",
                "--log-driver=none",
                "--security-opt=no-new-privileges:true",
                "--pids-limit=96",
                "--user=65532:65532",
                "--memory=1g",
                "--memory-swap=1g",
                "-e",
                "GOMEMLIMIT=640MiB",
                "--tmpfs",
                "/tmp:rw,noexec,nosuid,size=128m",
                "-e",
                "TMPDIR=/tmp",
                self._image,
                "--vault",
                self._vault,
                "--issuer",
                issuer_hex,
            ],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        with self._lock:
            self._guest = guest
            self._container_name = container_name

        assert guest.stderr is not None
        t_guest_err = threading.Thread(
            target=_drain_pipe,
            args=(guest.stderr, self._guest_stderr, self._stderr_lock),
            daemon=True,
        )
        t_guest_err.start()
        self._drain_threads.append(t_guest_err)

        bridge = threading.Thread(
            target=self._bridge_loop,
            args=(self._server, guest),
            daemon=True,
        )
        bridge.start()
        self._bridge_thread = bridge

        timeout_int = max(10, math.ceil(self._trial_timeout_s))
        call_timeout_int = min(60, timeout_int)
        relay_cmd = [
            str(self._artifacts / "relay"),
            "--vault",
            self._vault,
            "--issuer",
            issuer_hex,
            "--bucket",
            test_mailbox_transport.BUCKET,
            "--region",
            test_mailbox_transport.REGION,
            "--s3-endpoint",
            self._mock_s3.endpoint_url,
            "--socket",
            self._sock_path,
            "--poll-initial",
            f"{V1_POLL_INITIAL_MS}ms",
            "--poll-max",
            f"{V1_POLL_MAX_MS}ms",
            "--bind-timeout",
            f"{call_timeout_int}s",
            "--idle-timeout",
            f"{timeout_int}s",
            "--exchange-timeout",
            f"{call_timeout_int}s",
            "--max-lifetime",
            f"{timeout_int}s",
            "--max-requests",
            str(max(12_000, self._max_exchanges * 20)),
            "--max-frames",
            str(max(10_000, self._max_exchanges * 2)),
            "--socket-dial-timeout",
            f"{min(30, call_timeout_int)}s",
        ]
        relay_env = {
            "AWS_ACCESS_KEY_ID": test_mailbox_transport.RELAY_KEY,
            "AWS_SECRET_ACCESS_KEY": test_mailbox_transport.RELAY_SECRET,
            "AWS_EC2_METADATA_DISABLED": "true",
        }
        relay = subprocess.Popen(
            relay_cmd,
            env=relay_env,
            stdout=subprocess.DEVNULL,
            stderr=subprocess.PIPE,
        )
        with self._lock:
            self._relay = relay

        assert relay.stderr is not None
        t_relay_err = threading.Thread(
            target=_drain_pipe,
            args=(relay.stderr, self._relay_stderr, self._stderr_lock),
            daemon=True,
        )
        t_relay_err.start()
        self._drain_threads.append(t_relay_err)
        guest_spawn_ms = _elapsed_ms(spawn_start)

        def check_limits() -> None:
            if self._watchdog_fired or time.monotonic() >= deadline:
                raise DeadlineExceededError("V1 baseline trial deadline exceeded")

        def emit(event: str, **fields: Any) -> None:
            with self._events_lock:
                if event == "connected":
                    self._connected_event = dict(fields)
                elif event == "guest_query":
                    ms_val = fields.get("ms")
                    if isinstance(ms_val, (int, float)) and not isinstance(ms_val, bool):
                        self._guest_query_ms.append(float(ms_val))

        def claim_authorize() -> None:
            check_limits()
            self._claim_auth_calls += 1

        rev = driver.Revision(
            self._vault,
            self._revision,
            self._key,
            self._ciphertext,
            self._probes if self._probes else [Probe("", b"")],
        )
        connector = driver.Connector(run_id, self._signer, check_limits, emit)
        connector.targets[self._vault] = (
            rev,
            self._box,
            {},
            _TestKeyWrapper(self._key),
        )
        verify = _verify_test_attest(set())
        with patch("attest.verify", lambda n, d, k, _m: verify(n, d, k)):
            channel = connector(self._vault, 1, claim_authorize)

        self._channel = channel
        self._open_mailbox_metrics = self._box.metrics
        self._claim_metrics = {
            "ready_vm_hit": False,
            "boot_reset_ms": boot_reset_ms,
            "guest_spawn_ms": guest_spawn_ms,
            "claim_auth_calls": self._claim_auth_calls,
        }

    def request(
        self,
        subject: str,
        operation: str,
        value: str,
        authorize: Callable[[], None],
    ) -> list[str] | bytes:
        if self._channel is None:
            raise RuntimeError("V1 baseline reader has not been claimed")
        return self._channel.request(subject, operation, value, authorize)

    def metrics(self) -> dict[str, Any]:
        out: dict[str, Any] = {}
        out.update(self._prepare_metrics)
        out.update(self._claim_metrics)
        with self._events_lock:
            connected = dict(self._connected_event)
            guest_queries = list(self._guest_query_ms)
        for key in (
            "session_ms",
            "relay_ms",
            "guest_open_ms",
            "reader_peak_rss_at_open_kib",
            "attestation_ms",
            "challenge_ms",
            "release_ms",
        ):
            if key in connected:
                out[key] = connected[key]
        for key in (
            "exchanges",
            "s3_gets",
            "s3_puts",
            "bind_ms",
            "in_put_ms",
            "out_poll_ms",
            "substituted_bytes",
            "relay_guest_ms",
            "relay_object_fetch_ms",
            "relay_object_bytes",
            "relay_total_ms",
        ):
            if key in connected:
                out[f"open_{key}"] = connected[key]

        if self._box is not None and self._open_mailbox_metrics is not None:
            now = self._box.metrics
            before = self._open_mailbox_metrics
            for field in (
                "exchanges",
                "s3_gets",
                "s3_puts",
                "in_put_ms",
                "out_poll_ms",
                "relay_guest_ms",
                "relay_object_bytes",
                "relay_total_ms",
            ):
                delta = getattr(now, field) - getattr(before, field)
                out[f"warm_{field}"] = round(delta, 3) if isinstance(delta, float) else delta
        if self._mock_s3 is not None:
            with self._mock_s3.lock:
                out["forbidden_s3_ops"] = len(self._mock_s3.forbidden_ops)
        if guest_queries:
            out["guest_query_count"] = len(guest_queries)
            out["guest_query_p50_ms"] = round(statistics.median(guest_queries), 3)
        with self._stderr_lock:
            out["guest_stderr_bytes"] = len(self._guest_stderr)
        return out

    def _cleanup(self) -> None:
        with self._lock:
            if self._closed:
                return
            self._closed = True
            watchdog = self._watchdog
            relay = self._relay
            guest = self._guest
            container_name = self._container_name
            server = self._server
            conn = self._conn
            bridge = self._bridge_thread
            drain_threads = list(self._drain_threads)
            mock_s3 = self._mock_s3
            sock_dir = self._sock_dir

        if watchdog is not None:
            watchdog.cancel()

        if relay is not None:
            if relay.poll() is None:
                try:
                    relay.terminate()
                    relay.wait(timeout=5)
                except (OSError, subprocess.TimeoutExpired):
                    try:
                        relay.kill()
                        relay.wait(timeout=5)
                    except (OSError, subprocess.TimeoutExpired):
                        pass
            if relay.stderr is not None:
                try:
                    relay.stderr.close()
                except OSError:
                    pass

        if conn is not None:
            try:
                conn.close()
            except OSError:
                pass
        if server is not None:
            try:
                server.close()
            except OSError:
                pass

        if guest is not None:
            if guest.stdin is not None:
                try:
                    guest.stdin.close()
                except OSError:
                    pass
            exited_cleanly = False
            try:
                guest.wait(timeout=10)
                exited_cleanly = True
            except subprocess.TimeoutExpired:
                pass
            if not exited_cleanly or self._watchdog_fired:
                if container_name is not None:
                    try:
                        subprocess.run(
                            ["docker", "rm", "-f", container_name],
                            check=False,
                            timeout=10,
                            stdout=subprocess.DEVNULL,
                            stderr=subprocess.DEVNULL,
                        )
                    except (OSError, subprocess.SubprocessError):
                        pass
                if guest.poll() is None:
                    try:
                        guest.kill()
                        guest.wait(timeout=5)
                    except (OSError, subprocess.TimeoutExpired):
                        pass
            for pipe in (guest.stdout, guest.stderr):
                if pipe is not None:
                    try:
                        pipe.close()
                    except OSError:
                        pass

        if bridge is not None:
            bridge.join(timeout=5)
        for thread in drain_threads:
            thread.join(timeout=2)
        if mock_s3 is not None:
            mock_s3.close()
        if sock_dir is not None:
            sock_dir.cleanup()


def _make_v1_baseline_factory(
    artifacts: Path,
    image: str,
    *,
    probes_by_vault: Mapping[str, Sequence[Probe]],
    trial_timeout_s: float,
    max_exchanges: int,
) -> ReaderFactory:
    def factory(vault: str, revision: str, key: bytes, ciphertext: bytes) -> AbstractContextManager[Any]:
        return _V1BaselineReader(
            artifacts=artifacts,
            image=image,
            vault=vault,
            revision=revision,
            key=key,
            ciphertext=ciphertext,
            probes=probes_by_vault.get(vault, ()),
            trial_timeout_s=trial_timeout_s,
            max_exchanges=max_exchanges,
        )

    return factory


def _checked_request(
    reader: Any,
    subject: str,
    operation: str,
    value: str,
    *,
    deadline: float,
    label: str,
) -> tuple[list[str] | bytes, float, int, float]:
    _check_deadline(deadline, label)
    auth_calls = 0
    admission_ms = 0.0

    def authorize() -> None:
        nonlocal auth_calls, admission_ms
        # Both protocols call this after acquiring their transport slot.
        if auth_calls == 0:
            admission_ms = _elapsed_ms(start_ns)
        _check_deadline(deadline, label)
        auth_calls += 1

    start_ns = time.monotonic_ns()
    result = reader.request(subject, operation, value, authorize)
    elapsed = _elapsed_ms(start_ns)
    if auth_calls < 1:
        raise VerificationError("authorization callback was not invoked")
    return result, elapsed, auth_calls, admission_ms


def _collect_metrics(reader: Any, claim_ret: Any = None) -> dict[str, Any]:
    merged: dict[str, Any] = {}
    if isinstance(claim_ret, Mapping):
        merged.update(_sanitize_json(claim_ret))
    raw = reader.metrics()
    if not isinstance(raw, Mapping):
        raise VerificationError("reader.metrics() must return a dict/mapping")
    merged.update(_sanitize_json(raw))
    return merged


def _execute_warm_batch(
    reader: Any,
    items: Sequence[WorkloadItem],
    *,
    clients: int,
    fixture: Fixture,
    handle_by_index: Mapping[int, str],
    expected_broad: Mapping[str, list[str]],
    deadline: float,
    label: str,
) -> dict[str, Any]:
    expected = len(items)
    if expected == 0:
        return {
            "expected": 0,
            "succeeded": 0,
            "failures": 0,
            "auth_calls": 0,
            "elapsed_ms": 0.0,
            "all_ms": [],
            "admission_ms": [],
            "search_ms": [],
            "unique_search_ms": [],
            "broad_search_ms": [],
            "read_ms": [],
            "errors": [],
            "timed_out": False,
        }

    records_lock = threading.Lock()
    all_ms: list[float] = []
    admission_ms: list[float] = []
    search_ms: list[float] = []
    unique_search_ms: list[float] = []
    broad_search_ms: list[float] = []
    read_ms: list[float] = []
    errors: list[dict[str, str]] = []
    succeeded = 0
    error_count = 0
    auth_calls_total = 0
    timed_out = False
    abort = threading.Event()

    def run_one(item: WorkloadItem) -> None:
        nonlocal succeeded, error_count, auth_calls_total, timed_out
        if abort.is_set():
            return
        try:
            if item.kind == "unique_search":
                assert item.note_index is not None
                query = fixture.probes[item.note_index].query
                want_ids = [handle_by_index[item.note_index]]
                res, ms, calls, admission = _checked_request(
                    reader, item.subject, "search", query, deadline=deadline, label=label
                )
                if not isinstance(res, list) or res != want_ids:
                    raise VerificationError("unique search result mismatch")
            elif item.kind == "broad_search":
                assert item.term is not None
                want_ids = expected_broad[item.term]
                res, ms, calls, admission = _checked_request(
                    reader, item.subject, "search", item.term, deadline=deadline, label=label
                )
                if not isinstance(res, list) or res != want_ids:
                    raise VerificationError("broad search result mismatch")
            else:
                assert item.note_index is not None
                handle = handle_by_index[item.note_index]
                want_body = fixture.probes[item.note_index].body
                res, ms, calls, admission = _checked_request(
                    reader, item.subject, "read", handle, deadline=deadline, label=label
                )
                if not isinstance(res, (bytes, bytearray)) or bytes(res) != want_body:
                    raise VerificationError("note read body mismatch")
        except Exception as exc:  # noqa: BLE001
            with records_lock:
                error_count += 1
                if isinstance(exc, DeadlineExceededError):
                    timed_out = True
                    abort.set()
                if len(errors) < _MAX_RECORDED_ERRORS:
                    errors.append(_safe_error_record(label, exc, fixture))
                if error_count >= _MAX_SERIES_ERRORS:
                    abort.set()
            return

        with records_lock:
            succeeded += 1
            auth_calls_total += calls
            all_ms.append(ms)
            admission_ms.append(admission)
            if item.operation == "search":
                search_ms.append(ms)
                if item.kind == "unique_search":
                    unique_search_ms.append(ms)
                else:
                    broad_search_ms.append(ms)
            else:
                read_ms.append(ms)

    batch_start_ns = time.monotonic_ns()
    if clients == 1:
        for item in items:
            if abort.is_set():
                break
            run_one(item)
    else:
        worker_count = min(clients, expected)
        barrier = threading.Barrier(worker_count)

        def worker(worker_id: int) -> None:
            try:
                remaining = _check_deadline(deadline, label)
                barrier.wait(timeout=remaining)
            except Exception as exc:  # noqa: BLE001
                barrier.abort()
                with records_lock:
                    nonlocal timed_out
                    if isinstance(exc, (DeadlineExceededError, threading.BrokenBarrierError)):
                        timed_out = True
                    abort.set()
                    if len(errors) < _MAX_RECORDED_ERRORS:
                        errors.append(_safe_error_record(label, exc, fixture))
                return
            for idx in range(worker_id, expected, worker_count):
                if abort.is_set():
                    break
                run_one(items[idx])

        pool = ThreadPoolExecutor(max_workers=worker_count)
        futures: set[Future[None]] = {pool.submit(worker, wid) for wid in range(worker_count)}
        shut_down = False
        try:
            pending = set(futures)
            while pending:
                remaining = deadline - time.monotonic()
                if remaining <= 0:
                    timed_out = True
                    abort.set()
                    barrier.abort()
                    with records_lock:
                        if len(errors) < _MAX_RECORDED_ERRORS:
                            errors.append(
                                _safe_error_record(label, DeadlineExceededError(f"{label} deadline exceeded"))
                            )
                    break
                done, pending = wait(pending, timeout=min(0.25, remaining), return_when=FIRST_COMPLETED)
                for fut in done:
                    try:
                        fut.result()
                    except Exception as exc:  # noqa: BLE001
                        with records_lock:
                            if len(errors) < _MAX_RECORDED_ERRORS:
                                errors.append(_safe_error_record(label, exc, fixture))
                        abort.set()
        finally:
            if timed_out:
                pool.shutdown(wait=False, cancel_futures=True)
                shut_down = True
            if not shut_down:
                pool.shutdown(wait=True, cancel_futures=False)

    elapsed = _elapsed_ms(batch_start_ns)
    failures = max(error_count, expected - succeeded)
    return {
        "expected": expected,
        "succeeded": succeeded,
        "failures": failures,
        "auth_calls": auth_calls_total,
        "elapsed_ms": elapsed,
        "all_ms": all_ms,
        "admission_ms": admission_ms,
        "search_ms": search_ms,
        "unique_search_ms": unique_search_ms,
        "broad_search_ms": broad_search_ms,
        "read_ms": read_ms,
        "errors": errors,
        "timed_out": timed_out,
    }


def _run_trial(
    *,
    arm: str,
    factory: ReaderFactory,
    fixture: Fixture,
    plan: WorkloadPlan,
    run_index: int,
    order_index: int,
    clients: Sequence[int],
    trial_timeout_s: float,
    overall_deadline: float,
    progress: _ProgressPrinter,
) -> tuple[dict[str, Any], dict[int, dict[str, list[float]]], bool]:
    trial_deadline = min(overall_deadline, time.monotonic() + trial_timeout_s)
    first_probe_index = run_index % len(fixture.probes)
    first_probe = fixture.probes[first_probe_index]

    errors: list[dict[str, str]] = []
    trial_failures = 0
    timed_out = False
    cold: dict[str, Any] = {
        "claim_ms": None,
        "first_search_ms": None,
        "first_read_ms": None,
        "first_verified_pair_ms": None,
        "auth_calls": 0,
    }
    open_metrics: dict[str, Any] = {}
    final_metrics: dict[str, Any] = {}
    warm_report: dict[str, Any] = {}
    warm_raw_latencies: dict[int, dict[str, list[float]]] = {}
    broad_hit_counts: dict[str, int] = {}

    def record_failure(stage_name: str, exc: BaseException) -> None:
        nonlocal trial_failures, timed_out
        trial_failures += 1
        if isinstance(exc, DeadlineExceededError):
            timed_out = True
        if len(errors) < _MAX_RECORDED_ERRORS:
            errors.append(_safe_error_record(stage_name, exc, fixture))

    progress.emit(
        f"notes={fixture.note_count} run={run_index + 1} order={order_index + 1} arm={arm} starting"
    )

    stage = "prepare"
    try:
        _check_deadline(trial_deadline, "trial")
        with factory(fixture.vault, fixture.revision, fixture.key, fixture.ciphertext) as reader:
            try:
                stage = "claim"
                _check_deadline(trial_deadline, "claim")
                t0 = time.monotonic_ns()
                claim_ret = reader.claim()
                t_claim = time.monotonic_ns()

                stage = "first_search"
                hits, _, search_auth, _ = _checked_request(
                    reader,
                    "u1",
                    "search",
                    first_probe.query,
                    deadline=trial_deadline,
                    label="first_search",
                )
                t_search = time.monotonic_ns()
                if not isinstance(hits, list) or len(hits) != 1 or not isinstance(hits[0], str) or not hits[0]:
                    raise VerificationError("first search did not return a single note handle")

                stage = "first_read"
                body, _, read_auth, _ = _checked_request(
                    reader,
                    "u1",
                    "read",
                    hits[0],
                    deadline=trial_deadline,
                    label="first_read",
                )
                t_read = time.monotonic_ns()
                if not isinstance(body, (bytes, bytearray)) or bytes(body) != first_probe.body:
                    raise VerificationError("first read body mismatch")

                cold = {
                    "claim_ms": _elapsed_ms(t0, t_claim),
                    "first_search_ms": _elapsed_ms(t_claim, t_search),
                    "first_read_ms": _elapsed_ms(t_search, t_read),
                    "first_verified_pair_ms": _elapsed_ms(t0, t_read),
                    "auth_calls": search_auth + read_auth,
                }

                stage = "open_metrics"
                open_metrics = _collect_metrics(reader, claim_ret)

                stage = "setup_handles"
                handle_by_index: dict[int, str] = {}
                verified_bodies: dict[str, bytes] = {}
                if first_probe_index in plan.sample_indices:
                    handle_by_index[first_probe_index] = hits[0]
                    verified_bodies[hits[0]] = first_probe.body

                for idx in plan.sample_indices:
                    if idx in handle_by_index:
                        continue
                    probe = fixture.probes[idx]
                    s_hits, _, _, _ = _checked_request(
                        reader, "u1", "search", probe.query, deadline=trial_deadline, label="setup_handles"
                    )
                    if not isinstance(s_hits, list) or len(s_hits) != 1 or not isinstance(s_hits[0], str) or not s_hits[0]:
                        raise VerificationError("setup unique search did not return a single handle")
                    s_body, _, _, _ = _checked_request(
                        reader, "u1", "read", s_hits[0], deadline=trial_deadline, label="setup_handles"
                    )
                    if not isinstance(s_body, (bytes, bytearray)) or bytes(s_body) != probe.body:
                        raise VerificationError("setup note body mismatch")
                    handle_by_index[idx] = s_hits[0]
                    verified_bodies[s_hits[0]] = probe.body

                oracle_bodies = {p.body for p in fixture.probes}
                expected_broad: dict[str, list[str]] = {}
                for term in plan.broad_terms:
                    b_hits, _, _, _ = _checked_request(
                        reader, "u1", "search", term, deadline=trial_deadline, label="setup_broad"
                    )
                    if (
                        not isinstance(b_hits, list)
                        or len(b_hits) < 2
                        or len(set(b_hits)) != len(b_hits)
                        or not all(isinstance(h, str) and h for h in b_hits)
                    ):
                        raise VerificationError("setup broad search did not return multiple distinct handles")
                    term_bytes = term.encode("utf-8")
                    for handle in b_hits:
                        if handle not in verified_bodies:
                            raw, _, _, _ = _checked_request(
                                reader, "u1", "read", handle, deadline=trial_deadline, label="setup_broad"
                            )
                            if not isinstance(raw, (bytes, bytearray)):
                                raise VerificationError("setup broad read returned non-bytes")
                            raw_bytes = bytes(raw)
                            if raw_bytes not in oracle_bodies:
                                raise VerificationError("setup broad read returned unknown note body")
                            verified_bodies[handle] = raw_bytes
                        if term_bytes not in verified_bodies[handle].lower():
                            raise VerificationError("setup broad match does not contain query term")
                    expected_broad[term] = list(b_hits)
                    broad_hit_counts[term] = len(b_hits)

                for c in clients:
                    stage = f"warmup_c{c}"
                    _check_deadline(trial_deadline, stage)
                    warmup_res = _execute_warm_batch(
                        reader,
                        plan.warmup_items,
                        clients=c,
                        fixture=fixture,
                        handle_by_index=handle_by_index,
                        expected_broad=expected_broad,
                        deadline=trial_deadline,
                        label=stage,
                    )
                    if warmup_res["timed_out"]:
                        timed_out = True
                    if warmup_res["failures"] > 0:
                        trial_failures += warmup_res["failures"]
                        for err in warmup_res["errors"]:
                            if len(errors) < _MAX_RECORDED_ERRORS:
                                errors.append(err)

                    stage = f"warm_c{c}"
                    _check_deadline(trial_deadline, stage)
                    measured_res = _execute_warm_batch(
                        reader,
                        plan.measured_items,
                        clients=c,
                        fixture=fixture,
                        handle_by_index=handle_by_index,
                        expected_broad=expected_broad,
                        deadline=trial_deadline,
                        label=stage,
                    )
                    if measured_res["timed_out"]:
                        timed_out = True
                    if measured_res["failures"] > 0:
                        trial_failures += measured_res["failures"]
                        for err in measured_res["errors"]:
                            if len(errors) < _MAX_RECORDED_ERRORS:
                                errors.append(err)

                    series_ok = warmup_res["failures"] == 0 and measured_res["failures"] == 0
                    warm_report[str(c)] = {
                        "clients": c,
                        "ok": series_ok,
                        "warmup_discarded": len(plan.warmup_items),
                        "warmup_failures": warmup_res["failures"],
                        "expected": measured_res["expected"],
                        "succeeded": measured_res["succeeded"],
                        "failures": measured_res["failures"],
                        "auth_calls": measured_res["auth_calls"],
                        "elapsed_ms": measured_res["elapsed_ms"],
                        "all": _summarize_numbers(measured_res["all_ms"]),
                        "admission": _summarize_numbers(measured_res["admission_ms"]),
                        "search": _summarize_numbers(measured_res["search_ms"]),
                        "unique_search": _summarize_numbers(measured_res["unique_search_ms"]),
                        "broad_search": _summarize_numbers(measured_res["broad_search_ms"]),
                        "read": _summarize_numbers(measured_res["read_ms"]),
                    }
                    warm_raw_latencies[c] = {
                        "all": measured_res["all_ms"],
                        "admission": measured_res["admission_ms"],
                        "search": measured_res["search_ms"],
                        "unique_search": measured_res["unique_search_ms"],
                        "broad_search": measured_res["broad_search_ms"],
                        "read": measured_res["read_ms"],
                        "batch_elapsed": [measured_res["elapsed_ms"]] if series_ok else [],
                    }

                stage = "final_metrics"
                final_metrics = _collect_metrics(reader, None)
                if final_metrics.get("forbidden_s3_ops", 0):
                    raise VerificationError("mock S3 observed forbidden operations")
                if arm == "baseline" and final_metrics.get("warm_relay_object_bytes", 0):
                    raise VerificationError("baseline refetched snapshot object during warm reads")
            except Exception as exc:  # noqa: BLE001
                record_failure(stage, exc)
            stage = "cleanup"
    except Exception as exc:  # noqa: BLE001
        record_failure(stage, exc)

    ok = (
        trial_failures == 0
        and not timed_out
        and cold["first_verified_pair_ms"] is not None
        and len(warm_report) == len(clients)
        and all(warm_report[str(c)]["ok"] for c in clients)
    )
    record = {
        "run": run_index,
        "order_index": order_index,
        "arm": arm,
        "notes": fixture.note_count,
        "ok": ok,
        "failures": trial_failures,
        "timed_out": timed_out,
        "errors": errors,
        "first_probe_index": first_probe_index,
        "broad_hit_counts": broad_hit_counts,
        "cold": cold,
        "open_metrics": open_metrics,
        "warm": warm_report,
        "final_metrics": final_metrics,
    }
    if ok:
        c1_p50 = warm_report.get("1", {}).get("all", {}).get("p50_ms")
        c4_p50 = warm_report.get("4", {}).get("all", {}).get("p50_ms")
        progress.emit(
            f"notes={fixture.note_count} run={run_index + 1} arm={arm} ok "
            f"first_pair_ms={cold['first_verified_pair_ms']} c1_p50_ms={c1_p50} c4_p50_ms={c4_p50}"
        )
    else:
        err_types = ",".join(e["type"] for e in errors[:3]) or "unknown"
        progress.emit(
            f"notes={fixture.note_count} run={run_index + 1} arm={arm} FAILED "
            f"failures={trial_failures} timed_out={timed_out} errors={err_types}"
        )
    return record, warm_raw_latencies, timed_out


def _summarize_arm(
    *,
    trials: Sequence[dict[str, Any]],
    raw_by_client: Mapping[int, Mapping[str, list[float]]],
    clients: Sequence[int],
    warmup: int,
    count: int,
) -> dict[str, Any]:
    ok_trials = [t for t in trials if t["ok"]]
    cold_fields = ("claim_ms", "first_search_ms", "first_read_ms", "first_verified_pair_ms")
    cold_summary = {
        field: _summarize_numbers(
            [t["cold"][field] for t in ok_trials if t["cold"][field] is not None]
        )
        for field in cold_fields
    }

    warm_summary: dict[str, Any] = {}
    for c in clients:
        c_key = str(c)
        series_list = [t["warm"][c_key] for t in trials if c_key in t["warm"]]
        raw = raw_by_client.get(c, {})
        warm_summary[c_key] = {
            "clients": c,
            "warmup_discarded_per_run": warmup,
            "expected_total": len(trials) * count,
            "succeeded_total": sum(s["succeeded"] for s in series_list),
            "failures_total": sum(s["failures"] + s["warmup_failures"] for s in series_list),
            "auth_calls_total": sum(s["auth_calls"] for s in series_list),
            "all": _summarize_numbers(raw.get("all", [])),
            "admission": _summarize_numbers(raw.get("admission", [])),
            "search": _summarize_numbers(raw.get("search", [])),
            "unique_search": _summarize_numbers(raw.get("unique_search", [])),
            "broad_search": _summarize_numbers(raw.get("broad_search", [])),
            "read": _summarize_numbers(raw.get("read", [])),
            "batch_elapsed_ms": _summarize_numbers(raw.get("batch_elapsed", [])),
        }

    open_snaps = [t["open_metrics"] for t in ok_trials if t["open_metrics"]]
    final_snaps = [t["final_metrics"] for t in ok_trials if t["final_metrics"]]
    return {
        "runs_attempted": len(trials),
        "runs_succeeded": len(ok_trials),
        "runs_failed": len(trials) - len(ok_trials),
        "total_failures": sum(t["failures"] for t in trials),
        "cold": cold_summary,
        "warm": warm_summary,
        "stage_metrics": {
            "open": _aggregate_stage_metrics(open_snaps),
            "final": _aggregate_stage_metrics(final_snaps),
        },
    }


def _ratio_block(baseline_val: float | None, candidate_val: float | None) -> dict[str, Any]:
    if baseline_val is None or candidate_val is None:
        return {
            "baseline_ms": baseline_val,
            "candidate_ms": candidate_val,
            "delta_ms": None,
            "speedup": None,
        }
    speedup = round(baseline_val / candidate_val, 3) if candidate_val > 0 else None
    return {
        "baseline_ms": baseline_val,
        "candidate_ms": candidate_val,
        "delta_ms": round(candidate_val - baseline_val, 3),
        "speedup": speedup,
    }


def _build_comparison(
    baseline_summary: Mapping[str, Any],
    candidate_summary: Mapping[str, Any],
    clients: Sequence[int],
) -> dict[str, Any]:
    comp: dict[str, Any] = {
        "claim_p50": _ratio_block(
            baseline_summary["cold"]["claim_ms"]["p50_ms"],
            candidate_summary["cold"]["claim_ms"]["p50_ms"],
        ),
        "first_verified_pair_p50": _ratio_block(
            baseline_summary["cold"]["first_verified_pair_ms"]["p50_ms"],
            candidate_summary["cold"]["first_verified_pair_ms"]["p50_ms"],
        ),
        "warm": {},
    }
    for c in clients:
        key = str(c)
        comp["warm"][key] = {
            "all_p50": _ratio_block(
                baseline_summary["warm"][key]["all"]["p50_ms"],
                candidate_summary["warm"][key]["all"]["p50_ms"],
            ),
            "all_p95": _ratio_block(
                baseline_summary["warm"][key]["all"]["p95_ms"],
                candidate_summary["warm"][key]["all"]["p95_ms"],
            ),
            "batch_elapsed_p50": _ratio_block(
                baseline_summary["warm"][key]["batch_elapsed_ms"]["p50_ms"],
                candidate_summary["warm"][key]["batch_elapsed_ms"]["p50_ms"],
            ),
        }
    return comp


def compare(
    artifacts: Path | str,
    image: str,
    candidate: ReaderFactory,
    *,
    runs: int = 5,
    count: int = 100,
    sizes: Sequence[int] = DEFAULT_SIZES,
    clients: Sequence[int] = DEFAULT_CLIENTS,
    warmup: int = DEFAULT_WARMUP,
    timeout_s: float = DEFAULT_TIMEOUT_S,
    trial_timeout_s: float = DEFAULT_TRIAL_TIMEOUT_S,
    progress: TextIO | None = None,
    baseline: ReaderFactory | None = None,
    fixture_builder: FixtureBuilder | None = None,
) -> dict[str, Any]:
    """Compare V1 baseline against candidate across 16 and 4000 note synthetic vaults.

    Returns a JSON-serializable evidence dictionary and prints safe operational
    progress lines to stderr.
    """
    artifacts_path = Path(artifacts)
    size_tuple, client_tuple = _validate_inputs(
        artifacts_path,
        image,
        candidate,
        runs=runs,
        count=count,
        sizes=sizes,
        clients=clients,
        warmup=warmup,
        timeout_s=timeout_s,
        trial_timeout_s=trial_timeout_s,
        require_real_artifacts=(baseline is None or fixture_builder is None),
    )

    printer = _ProgressPrinter(progress)
    overall_start_ns = time.monotonic_ns()
    overall_deadline = time.monotonic() + float(timeout_s)
    timed_out = False
    total_failures = 0

    builder = build_fixture if fixture_builder is None else fixture_builder
    fixtures: dict[int, Fixture] = {}
    plans: dict[int, WorkloadPlan] = {}
    fixtures_report: dict[str, Any] = {}

    for size in size_tuple:
        remaining = overall_deadline - time.monotonic()
        if remaining <= 0:
            timed_out = True
            total_failures += 1
            break
        printer.emit(f"building synthetic fixture notes={size}")
        fix = builder(artifacts_path, size, min(float(trial_timeout_s), remaining))
        plan = build_workload_plan(fix.probes, count, warmup)
        fixtures[size] = fix
        plans[size] = plan
        fixtures_report[str(size)] = {
            "notes": fix.note_count,
            "vault": fix.vault,
            "revision": fix.revision,
            "ciphertext_bytes": len(fix.ciphertext),
            "ciphertext_sha256": hashlib.sha256(fix.ciphertext).hexdigest(),
            "build_ms": fix.build_ms,
            "sample_note_count": len(plan.sample_indices),
            "broad_terms": list(plan.broad_terms),
        }
        printer.emit(
            f"built fixture notes={size} ciphertext_bytes={len(fix.ciphertext)} build_ms={fix.build_ms}"
        )

    probes_by_vault = {fix.vault: fix.probes for fix in fixtures.values()}
    max_exchanges = 128 + len(client_tuple) * (warmup + count)
    baseline_factory = (
        _make_v1_baseline_factory(
            artifacts_path,
            image,
            probes_by_vault=probes_by_vault,
            trial_timeout_s=float(trial_timeout_s),
            max_exchanges=max_exchanges,
        )
        if baseline is None
        else baseline
    )
    arm_factories: dict[str, ReaderFactory] = {
        "baseline": baseline_factory,
        "candidate": candidate,
    }

    results_report: dict[str, Any] = {}
    for size in size_tuple:
        if size not in fixtures:
            continue
        fix = fixtures[size]
        plan = plans[size]
        arm_trials: dict[str, list[dict[str, Any]]] = {"baseline": [], "candidate": []}
        arm_raw: dict[str, dict[int, dict[str, list[float]]]] = {
            arm_name: {
                c: {"all": [], "admission": [], "search": [], "unique_search": [], "broad_search": [], "read": [], "batch_elapsed": []}
                for c in client_tuple
            }
            for arm_name in ("baseline", "candidate")
        }
        schedule: list[list[str]] = []

        for run_index in range(runs):
            order = ("baseline", "candidate") if run_index % 2 == 0 else ("candidate", "baseline")
            schedule.append(list(order))
            for order_index, arm_name in enumerate(order):
                if time.monotonic() >= overall_deadline:
                    timed_out = True
                    skipped_record = {
                        "run": run_index,
                        "order_index": order_index,
                        "arm": arm_name,
                        "notes": fix.note_count,
                        "ok": False,
                        "failures": 1,
                        "timed_out": True,
                        "errors": [_safe_error_record("schedule", DeadlineExceededError("overall benchmark deadline exceeded"))],
                        "first_probe_index": run_index % len(fix.probes),
                        "broad_hit_counts": {},
                        "cold": {
                            "claim_ms": None,
                            "first_search_ms": None,
                            "first_read_ms": None,
                            "first_verified_pair_ms": None,
                            "auth_calls": 0,
                        },
                        "open_metrics": {},
                        "warm": {},
                        "final_metrics": {},
                    }
                    arm_trials[arm_name].append(skipped_record)
                    total_failures += 1
                    continue

                record, raw_latencies, trial_timed_out = _run_trial(
                    arm=arm_name,
                    factory=arm_factories[arm_name],
                    fixture=fix,
                    plan=plan,
                    run_index=run_index,
                    order_index=order_index,
                    clients=client_tuple,
                    trial_timeout_s=float(trial_timeout_s),
                    overall_deadline=overall_deadline,
                    progress=printer,
                )
                arm_trials[arm_name].append(record)
                total_failures += record["failures"]
                if trial_timed_out and time.monotonic() >= overall_deadline:
                    timed_out = True
                if record["ok"]:
                    for c, bucket in raw_latencies.items():
                        for metric_key, values in bucket.items():
                            arm_raw[arm_name][c][metric_key].extend(values)

        baseline_summary = _summarize_arm(
            trials=arm_trials["baseline"],
            raw_by_client=arm_raw["baseline"],
            clients=client_tuple,
            warmup=warmup,
            count=count,
        )
        candidate_summary = _summarize_arm(
            trials=arm_trials["candidate"],
            raw_by_client=arm_raw["candidate"],
            clients=client_tuple,
            warmup=warmup,
            count=count,
        )
        results_report[str(size)] = {
            "notes": size,
            "schedule": schedule,
            "arms": {
                "baseline": {
                    "summary": baseline_summary,
                    "runs": arm_trials["baseline"],
                },
                "candidate": {
                    "summary": candidate_summary,
                    "runs": arm_trials["candidate"],
                },
            },
            "comparison": _build_comparison(baseline_summary, candidate_summary, client_tuple),
        }

    all_sizes_done = len(results_report) == len(size_tuple)
    all_runs_ok = all_sizes_done and all(
        results_report[str(s)]["arms"][a]["summary"]["runs_succeeded"] == runs
        for s in size_tuple
        for a in ("baseline", "candidate")
    )
    overall_ok = total_failures == 0 and not timed_out and all_runs_ok
    elapsed_ms = _elapsed_ms(overall_start_ns)
    printer.emit(f"finished ok={overall_ok} failures={total_failures} timed_out={timed_out} elapsed_ms={elapsed_ms}")

    return {
        "schema_version": SCHEMA_VERSION,
        "spec": SPEC_ID,
        "ok": overall_ok,
        "failures": total_failures,
        "timed_out": timed_out,
        "elapsed_ms": elapsed_ms,
        "environment": {
            "mode": "local_docker_loopback",
            "hardware_attestation": False,
            "authorization": "mock",
            "data": "synthetic",
            "platform": sys.platform,
            "machine": platform.machine(),
            "python_version": platform.python_version(),
            "image": image,
            "v1_poll_initial_ms": V1_POLL_INITIAL_MS,
            "v1_poll_max_ms": V1_POLL_MAX_MS,
            "limitations": [
                "Local Docker + loopback S3 mock only; does not measure AWS network, S3, KMS, or Firecracker latency.",
                "Uses synthetic test recipient without Nitro hardware PCR enforcement.",
                "Uses mock authorization callbacks without Cognito, Verified Permissions, or GitHub API checks.",
            ],
        },
        "config": {
            "runs": runs,
            "count": count,
            "warmup": warmup,
            "sizes": list(size_tuple),
            "clients": list(client_tuple),
            "timeout_s": float(timeout_s),
            "trial_timeout_s": float(trial_timeout_s),
        },
        "fixtures": fixtures_report,
        "results": results_report,
    }
