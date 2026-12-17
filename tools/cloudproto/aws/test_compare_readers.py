"""Offline contract tests and real local Docker baseline smoke test for compare_readers.py."""

from __future__ import annotations

import hashlib
import io
import json
import os
import secrets
import shutil
import stat
import struct
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from collections.abc import Callable
from contextlib import contextmanager
from pathlib import Path
from typing import Any
from unittest.mock import patch

from cryptography.hazmat.primitives.ciphers.aead import AESGCM

_THIS_DIR = str(Path(__file__).resolve().parent)
if _THIS_DIR not in sys.path:
    sys.path.insert(0, _THIS_DIR)

import compare_readers
from trials import Probe

REPO_ROOT = Path(__file__).resolve().parents[3]
RELAY_DIR = Path(__file__).resolve().parent / "relay"


def _make_fake_fixture(note_count: int) -> compare_readers.Fixture:
    vault = f"fake-{note_count}-{secrets.token_hex(4)}"
    revision = f"r1-{secrets.token_hex(4)}"
    key = hashlib.sha256(f"key:{vault}:{revision}".encode()).digest()
    probes: list[Probe] = []
    for i in range(note_count):
        token = f"rzms{hashlib.sha256(f'{vault}:{revision}:{i}'.encode()).hexdigest()[:20]}9"
        body = (
            f"# Synthetic Note {i:05d}\n\n"
            f"Sentinel {token} identifies note {i} in vault {vault} "
            f"revision {revision} for topic architecture and indexing.\n"
            f"{'extra ' * ((i % 4) + 1)}\n"
        ).encode()
        probes.append(Probe(token, body))
    ciphertext = b"RCSP\x01" + hashlib.sha256(vault.encode()).digest() * 16
    return compare_readers.Fixture(
        vault=vault,
        revision=revision,
        note_count=note_count,
        key=key,
        ciphertext=ciphertext,
        probes=tuple(probes),
        build_ms=1.25,
    )


def _decrypt_rcsp_notes(vault: str, revision: str, key: bytes, ciphertext: bytes) -> list[tuple[str, bytes]]:
    """Decrypt real cloudpublish RCSP/RCPL snapshot bytes into (path, body) pairs."""
    if len(ciphertext) < 5 + 12 + 16 or ciphertext[:5] != b"RCSP\x01":
        raise ValueError("invalid RCSP envelope")
    nonce = ciphertext[5:17]
    aad = (
        b"RCSP\x01"
        + struct.pack(">I", len(vault))
        + vault.encode("utf-8")
        + struct.pack(">I", len(revision))
        + revision.encode("utf-8")
    )
    plain = AESGCM(key).decrypt(nonce, ciphertext[17:], aad)

    offset = 0

    def take(n: int) -> bytes:
        nonlocal offset
        chunk = plain[offset : offset + n]
        if len(chunk) != n:
            raise ValueError("truncated RCPL payload")
        offset += n
        return chunk

    def take_u32() -> int:
        return struct.unpack(">I", take(4))[0]

    if take(5) != b"RCPL\x01":
        raise ValueError("invalid RCPL header")
    got_vault = take(take_u32()).decode("utf-8")
    got_rev = take(take_u32()).decode("utf-8")
    if got_vault != vault or got_rev != revision:
        raise ValueError("vault/revision mismatch in RCPL")
    db_len = take_u32()
    _db_sha = take(32)
    _db_bytes = take(db_len)
    note_count = take_u32()
    notes: list[tuple[str, bytes]] = []
    for _ in range(note_count):
        path = take(take_u32()).decode("utf-8")
        body_len = take_u32()
        body_sha = take(32)
        body = take(body_len)
        if hashlib.sha256(body).digest() != body_sha:
            raise ValueError("note digest mismatch in RCPL")
        notes.append((path, body))
    return notes


class _FakeReader:
    """In-memory reader implementing the compare_readers candidate contract."""

    def __init__(
        self,
        *,
        arm_label: str,
        notes: list[tuple[str, bytes]],
        ready_vm_hit: bool = True,
        claim_delay_s: float = 0.0,
        request_delay_s: float = 0.0,
        skip_authorize: bool = False,
        corrupt_first_read: bool = False,
        corrupt_read_on_call: int | None = None,
        corrupt_search_on_call: int | None = None,
        fail_claim: bool = False,
        extra_metrics: dict[str, Any] | None = None,
        trace_out: list[tuple[str, str, str]] | None = None,
        concurrency_tracker: dict[str, int] | None = None,
    ) -> None:
        self._arm_label = arm_label
        self._notes = notes
        self._ready_vm_hit = ready_vm_hit
        self._claim_delay_s = claim_delay_s
        self._request_delay_s = request_delay_s
        self._skip_authorize = skip_authorize
        self._corrupt_first_read = corrupt_first_read
        self._corrupt_read_on_call = corrupt_read_on_call
        self._corrupt_search_on_call = corrupt_search_on_call
        self._fail_claim = fail_claim
        self._extra_metrics = dict(extra_metrics or {})
        self._trace_out = trace_out
        self._concurrency_tracker = concurrency_tracker

        self._lock = threading.Lock()
        self._claimed = False
        self._salt = secrets.token_hex(8)
        self._handle_to_body: dict[str, bytes] = {}
        self._ordered_handles: list[tuple[str, bytes]] = []
        self._search_calls = 0
        self._read_calls = 0
        self._inflight = 0

    def claim(self) -> None:
        if self._fail_claim:
            raise RuntimeError("injected claim failure")
        if self._claim_delay_s > 0:
            time.sleep(self._claim_delay_s)
        for i, (_path, body) in enumerate(self._notes):
            handle = f"n_{self._salt}_{i:05d}"
            self._handle_to_body[handle] = body
            self._ordered_handles.append((handle, body))
        self._claimed = True

    def request(
        self,
        subject: str,
        operation: str,
        value: str,
        authorize: Callable[[], None],
    ) -> list[str] | bytes:
        if not self._claimed:
            raise RuntimeError("reader not claimed")
        if not self._skip_authorize:
            authorize()

        with self._lock:
            self._inflight += 1
            if self._concurrency_tracker is not None:
                self._concurrency_tracker["max"] = max(
                    self._concurrency_tracker.get("max", 0),
                    self._inflight,
                )
        try:
            if self._request_delay_s > 0:
                time.sleep(self._request_delay_s)
            if operation == "search":
                with self._lock:
                    self._search_calls += 1
                    call_num = self._search_calls
                    if self._trace_out is not None:
                        self._trace_out.append((subject, operation, value))
                if self._corrupt_search_on_call is not None and call_num == self._corrupt_search_on_call:
                    return ["n_wrong_handle"]
                needle = value.lower().encode("utf-8")
                hits = [h for h, body in self._ordered_handles if needle in body.lower()]
                if not self._skip_authorize:
                    authorize()
                return hits[:25]
            if operation == "read":
                with self._lock:
                    self._read_calls += 1
                    read_num = self._read_calls
                    if self._trace_out is not None:
                        self._trace_out.append((subject, operation, "handle"))
                if value not in self._handle_to_body:
                    raise LookupError("unknown handle")
                if not self._skip_authorize:
                    authorize()
                if self._corrupt_first_read and read_num == 1:
                    return b"corrupted note bytes"
                if self._corrupt_read_on_call is not None and read_num == self._corrupt_read_on_call:
                    return b"corrupted warm note bytes"
                return self._handle_to_body[value]
            raise ValueError(f"unsupported operation: {operation}")
        finally:
            with self._lock:
                self._inflight -= 1

    def metrics(self) -> dict[str, Any]:
        with self._lock:
            base: dict[str, Any] = {
                "ready_vm_hit": self._ready_vm_hit,
                "guest_open_ms": 1.5 if self._ready_vm_hit else 12.0,
                "reader_peak_rss_at_open_kib": 16384,
                "stages": {
                    "assign_ms": 0.4 if self._ready_vm_hit else 5.2,
                },
                "request_count": self._search_calls + self._read_calls,
            }
            base.update(self._extra_metrics)
            return base


class CompareReadersOfflineTests(unittest.TestCase):
    def test_alternating_matched_workload_warmup_discard_concurrency_and_stats(self) -> None:
        fixtures_built: list[int] = []
        fixtures_by_vault: dict[str, compare_readers.Fixture] = {}

        def fake_builder(_artifacts: Path, note_count: int, _timeout: float) -> compare_readers.Fixture:
            fixtures_built.append(note_count)
            fix = _make_fake_fixture(note_count)
            fixtures_by_vault[fix.vault] = fix
            return fix

        call_order: list[tuple[str, str]] = []
        entered_exited: dict[str, list[int]] = {"baseline": [0, 0], "candidate": [0, 0]}
        traces: dict[str, list[list[tuple[str, str, str]]]] = {"baseline": [], "candidate": []}
        received_args: dict[str, list[tuple[str, str, bytes, bytes]]] = {"baseline": [], "candidate": []}
        cand_concurrency: dict[str, int] = {"max": 0}

        def make_factory(arm: str, *, delay_s: float, ready_hit: bool) -> compare_readers.ReaderFactory:
            @contextmanager
            def factory(vault: str, revision: str, key: bytes, ciphertext: bytes):
                fix = fixtures_by_vault[vault]
                received_args[arm].append((vault, revision, key, ciphertext))
                call_order.append((vault, arm))
                entered_exited[arm][0] += 1
                trace: list[tuple[str, str, str]] = []
                traces[arm].append(trace)
                reader = _FakeReader(
                    arm_label=arm,
                    notes=[(f"n{i}.md", p.body) for i, p in enumerate(fix.probes)],
                    ready_vm_hit=ready_hit,
                    claim_delay_s=delay_s,
                    request_delay_s=0.002 if arm == "candidate" else 0.0,
                    trace_out=trace,
                    concurrency_tracker=cand_concurrency if arm == "candidate" else None,
                )
                try:
                    yield reader
                finally:
                    entered_exited[arm][1] += 1

            return factory

        stderr_buf = io.StringIO()
        evidence = compare_readers.compare(
            Path("/nonexistent-unused"),
            "test-cloudguest:local",
            make_factory("candidate", delay_s=0.001, ready_hit=True),
            runs=5,
            count=12,
            sizes=(16, 24),
            clients=(1, 4),
            warmup=4,
            progress=stderr_buf,
            baseline=make_factory("baseline", delay_s=0.005, ready_hit=False),
            fixture_builder=fake_builder,
        )

        # Strict JSON serializability (no NaN/Inf/bytes).
        encoded = json.dumps(evidence, allow_nan=False)
        self.assertTrue(evidence["ok"])
        self.assertEqual(evidence["failures"], 0)
        self.assertFalse(evidence["timed_out"])

        # Fixtures built exactly once per size.
        self.assertEqual(fixtures_built, [16, 24])

        # Context managers entered & exited symmetrically across all runs (2 sizes * 5 runs = 10).
        self.assertEqual(entered_exited["baseline"], [10, 10])
        self.assertEqual(entered_exited["candidate"], [10, 10])

        # Identical (vault, revision, key, ciphertext) passed to both arms.
        self.assertEqual(received_args["baseline"], received_args["candidate"])

        # Alternation verified for both fixture sizes.
        want_schedule = [
            ["baseline", "candidate"],
            ["candidate", "baseline"],
            ["baseline", "candidate"],
            ["candidate", "baseline"],
            ["baseline", "candidate"],
        ]
        for size_key in ("16", "24"):
            size_res = evidence["results"][size_key]
            self.assertEqual(size_res["schedule"], want_schedule)
            vault = evidence["fixtures"][size_key]["vault"]
            observed = [arm for v, arm in call_order if v == vault]
            self.assertEqual(observed, [a for pair in want_schedule for a in pair])

            for arm_name, expected_hit in (("baseline", False), ("candidate", True)):
                summary = size_res["arms"][arm_name]["summary"]
                self.assertEqual(summary["runs_attempted"], 5)
                self.assertEqual(summary["runs_succeeded"], 5)
                self.assertEqual(summary["runs_failed"], 0)
                self.assertEqual(summary["total_failures"], 0)
                self.assertEqual(summary["cold"]["first_verified_pair_ms"]["n"], 5)
                self.assertIsNotNone(summary["cold"]["first_verified_pair_ms"]["p50_ms"])
                self.assertIsNotNone(summary["cold"]["first_verified_pair_ms"]["p95_ms"])
                self.assertEqual(len(summary["cold"]["first_verified_pair_ms"]["range_ms"]), 2)

                # Warmup (4) discarded; measured count (12/run * 5 = 60) reported.
                for c_key in ("1", "4"):
                    warm = summary["warm"][c_key]
                    self.assertEqual(warm["warmup_discarded_per_run"], 4)
                    self.assertEqual(warm["expected_total"], 60)
                    self.assertEqual(warm["succeeded_total"], 60)
                    self.assertEqual(warm["failures_total"], 0)
                    self.assertEqual(warm["all"]["n"], 60)
                    self.assertEqual(warm["admission"]["n"], 60)
                    self.assertGreaterEqual(warm["admission"]["min_ms"], 0)
                    self.assertLessEqual(warm["admission"]["p95_ms"], warm["all"]["p95_ms"])
                    self.assertEqual(warm["search"]["n"], 30)
                    self.assertEqual(warm["unique_search"]["n"], 15)
                    self.assertEqual(warm["broad_search"]["n"], 15)
                    self.assertEqual(warm["read"]["n"], 30)
                    self.assertEqual(warm["auth_calls_total"], 120)
                    self.assertEqual(warm["batch_elapsed_ms"]["n"], 5)

                # Stage metrics distinguish bool ready_vm_hit from numeric stage timings.
                open_stages = summary["stage_metrics"]["open"]
                self.assertEqual(
                    open_stages["ready_vm_hit"],
                    {"n": 5, "true": 5 if expected_hit else 0, "false": 0 if expected_hit else 5},
                )
                self.assertEqual(open_stages["stages.assign_ms"]["n"], 5)
                self.assertIn("p50", open_stages["guest_open_ms"])
                self.assertIn("p95", open_stages["guest_open_ms"])
                self.assertIn("range", open_stages["guest_open_ms"])

        # Workload matched identically across baseline and candidate per run (same multiset of calls).
        for idx in range(10):
            self.assertEqual(sorted(traces["baseline"][idx]), sorted(traces["candidate"][idx]))

        # Concurrent c=4 actually ran >1 request in flight simultaneously on candidate.
        self.assertGreater(cand_concurrency["max"], 1)

        # Neither JSON output nor stderr contains vault keys or note bodies.
        progress_text = stderr_buf.getvalue()
        self.assertIn("[compare_readers]", progress_text)
        for fix in fixtures_by_vault.values():
            self.assertNotIn(fix.key.hex(), encoded)
            self.assertNotIn(fix.key.hex(), progress_text)
            self.assertNotIn(fix.probes[0].query, encoded)
            self.assertNotIn(fix.probes[0].query, progress_text)
            self.assertNotIn("Synthetic Note 00000", encoded)
            self.assertNotIn("Synthetic Note 00000", progress_text)

    def test_result_assertions_missing_auth_and_lifecycle_failures(self) -> None:
        fix = _make_fake_fixture(16)

        def builder(_artifacts: Path, _count: int, _timeout: float) -> compare_readers.Fixture:
            return fix

        @contextmanager
        def good_baseline(vault: str, revision: str, key: bytes, ciphertext: bytes):
            yield _FakeReader(
                arm_label="baseline",
                notes=[(f"n{i}.md", p.body) for i, p in enumerate(fix.probes)],
                ready_vm_hit=False,
            )

        scenarios: list[tuple[str, Callable[[], compare_readers.ReaderFactory], str]] = [
            (
                "corrupt_first_read",
                lambda: self._cm_factory(fix, corrupt_first_read=True),
                "first_read",
            ),
            (
                "skip_authorize",
                lambda: self._cm_factory(fix, skip_authorize=True),
                "first_search",
            ),
            (
                "corrupt_warm_search",
                # 1 first_search + 11 remaining sample setups + 4 broad setups + 1 warmup search + 1st warm search = 18
                lambda: self._cm_factory(fix, corrupt_search_on_call=18),
                "warm_c1",
            ),
            (
                "corrupt_warm_read",
                # 1 first_read + 11 remaining sample setups + 4 remaining broad reads (16 total notes) + 1 warmup read + 1st warm read = 18
                lambda: self._cm_factory(fix, corrupt_read_on_call=18),
                "warm_c1",
            ),
            (
                "claim_error",
                lambda: self._cm_factory(fix, fail_claim=True),
                "claim",
            ),
            (
                "prepare_error",
                lambda: self._error_cm_factory(on_enter=True),
                "prepare",
            ),
            (
                "cleanup_error",
                lambda: self._error_cm_factory(on_exit=True, fix=fix),
                "cleanup",
            ),
        ]

        for name, make_cand, expected_stage in scenarios:
            with self.subTest(scenario=name):
                cleanup_count = [0]
                raw_factory = make_cand()

                @contextmanager
                def tracked_candidate(
                    vault: str, revision: str, key: bytes, ciphertext: bytes,
                    *, raw_factory=raw_factory, cleanup_count=cleanup_count,
                ):
                    with raw_factory(vault, revision, key, ciphertext) as reader:
                        try:
                            yield reader
                        finally:
                            cleanup_count[0] += 1

                res = compare_readers.compare(
                    Path("/unused"),
                    "img:local",
                    tracked_candidate,
                    runs=1,
                    count=4,
                    sizes=(16,),
                    clients=(1,),
                    warmup=2,
                    progress=io.StringIO(),
                    baseline=good_baseline,
                    fixture_builder=builder,
                )
                json.dumps(res, allow_nan=False)
                self.assertFalse(res["ok"])
                self.assertGreaterEqual(res["failures"], 1)
                cand_arm = res["results"]["16"]["arms"]["candidate"]
                self.assertEqual(cand_arm["summary"]["runs_succeeded"], 0)
                self.assertEqual(cand_arm["summary"]["runs_failed"], 1)
                self.assertFalse(cand_arm["runs"][0]["ok"])
                stages = [e["stage"] for e in cand_arm["runs"][0]["errors"]]
                self.assertIn(expected_stage, stages)
                # Failed candidate trials must not pollute verified summary percentiles.
                self.assertEqual(cand_arm["summary"]["warm"]["1"]["all"]["n"], 0)
                # Baseline arm still succeeded cleanly.
                base_arm = res["results"]["16"]["arms"]["baseline"]
                self.assertEqual(base_arm["summary"]["runs_succeeded"], 1)
                if name != "prepare_error":
                    self.assertEqual(cleanup_count[0], 1)

    def _cm_factory(self, fix: compare_readers.Fixture, **kwargs: Any) -> compare_readers.ReaderFactory:
        @contextmanager
        def factory(vault: str, revision: str, key: bytes, ciphertext: bytes):
            yield _FakeReader(
                arm_label="candidate",
                notes=[(f"n{i}.md", p.body) for i, p in enumerate(fix.probes)],
                **kwargs,
            )

        return factory

    def _error_cm_factory(
        self,
        *,
        on_enter: bool = False,
        on_exit: bool = False,
        fix: compare_readers.Fixture | None = None,
    ) -> compare_readers.ReaderFactory:
        @contextmanager
        def factory(vault: str, revision: str, key: bytes, ciphertext: bytes):
            if on_enter:
                raise RuntimeError("prepare boom")
            assert fix is not None
            try:
                yield _FakeReader(
                    arm_label="candidate",
                    notes=[(f"n{i}.md", p.body) for i, p in enumerate(fix.probes)],
                )
            finally:
                if on_exit:
                    raise RuntimeError("cleanup boom")

        return factory

    def test_runtime_bound_stops_cleanly_and_runs_cleanup(self) -> None:
        fix = _make_fake_fixture(16)
        exited = [0]

        @contextmanager
        def slow_reader(vault: str, revision: str, key: bytes, ciphertext: bytes):
            try:
                yield _FakeReader(
                    arm_label="slow",
                    notes=[(f"n{i}.md", p.body) for i, p in enumerate(fix.probes)],
                    claim_delay_s=0.05,
                    request_delay_s=0.05,
                )
            finally:
                exited[0] += 1

        res = compare_readers.compare(
            Path("/unused"),
            "img:local",
            slow_reader,
            runs=3,
            count=20,
            sizes=(16,),
            clients=(1, 4),
            warmup=2,
            timeout_s=0.2,
            trial_timeout_s=0.15,
            progress=io.StringIO(),
            baseline=slow_reader,
            fixture_builder=lambda _a, _n, _t: fix,
        )
        json.dumps(res, allow_nan=False)
        self.assertFalse(res["ok"])
        self.assertTrue(res["timed_out"])
        self.assertGreater(res["failures"], 0)
        self.assertGreaterEqual(exited[0], 1)

    def test_broken_stderr_and_non_json_metrics_are_handled_safely(self) -> None:
        fix = _make_fake_fixture(16)

        class BrokenStream(io.StringIO):
            def write(self, _s: str) -> int:
                raise BrokenPipeError("closed stderr")

        @contextmanager
        def weird_metrics_candidate(vault: str, revision: str, key: bytes, ciphertext: bytes):
            yield _FakeReader(
                arm_label="candidate",
                notes=[(f"n{i}.md", p.body) for i, p in enumerate(fix.probes)],
                extra_metrics={
                    "bad_nan": float("nan"),
                    "bad_inf": float("inf"),
                    "secret_bytes": b"RAW_SECRET_PAYLOAD_DO_NOT_EMIT",
                    "custom_obj": object(),
                    "valid_ms": 2.5,
                },
            )

        res = compare_readers.compare(
            Path("/unused"),
            "img:local",
            weird_metrics_candidate,
            runs=1,
            count=4,
            sizes=(16,),
            clients=(1,),
            warmup=1,
            progress=BrokenStream(),
            baseline=self._cm_factory(fix),
            fixture_builder=lambda _a, _n, _t: fix,
        )
        encoded = json.dumps(res, allow_nan=False)
        self.assertTrue(res["ok"])
        self.assertNotIn("RAW_SECRET_PAYLOAD_DO_NOT_EMIT", encoded)
        open_m = res["results"]["16"]["arms"]["candidate"]["runs"][0]["open_metrics"]
        self.assertIsNone(open_m["bad_nan"])
        self.assertIsNone(open_m["bad_inf"])
        self.assertEqual(open_m["secret_bytes"], "<bytes:30>")
        self.assertEqual(open_m["valid_ms"], 2.5)

    def test_input_and_artifact_validation(self) -> None:
        def noop(v, r, k, c):
            return None

        with tempfile.TemporaryDirectory(prefix="rzm-art-test-") as tmp:
            art = Path(tmp)
            with self.assertRaises(TypeError):
                compare_readers.compare(art, "img:1", "not-callable")  # type: ignore[arg-type]
            with self.assertRaises(ValueError):
                compare_readers.compare(art, "-bad", noop)
            with self.assertRaises(ValueError):
                compare_readers.compare(art, "img:1", noop, runs=0)
            with self.assertRaises(ValueError):
                compare_readers.compare(art, "img:1", noop, runs=True)  # type: ignore[arg-type]
            with self.assertRaises(ValueError):
                compare_readers.compare(art, "img:1", noop, count=0)
            with self.assertRaises(FileNotFoundError):
                compare_readers.compare(art, "img:1", noop)

            for name in ("rzm-cli", "cloudpublish", "relay"):
                p = art / name
                p.write_bytes(b"#!/bin/sh\nexit 0\n")
                p.chmod(0o644)
            with self.assertRaises(PermissionError):
                compare_readers.compare(art, "img:1", noop)

            for name in ("rzm-cli", "cloudpublish", "relay"):
                (art / name).chmod(stat.S_IRWXU)
            (art / "relay").write_bytes(b"\x7fELF" + b"\x00" * 32)
            with (
                patch.object(compare_readers.sys, "platform", "darwin"),
                self.assertRaisesRegex(ValueError, "Linux ELF"),
            ):
                compare_readers._validate_artifacts(art)


class RealBaselineSmokeTests(unittest.TestCase):
    """Real local Docker + loopback S3 + Go relay + cloudpublish smoke test."""

    tmp_dir: tempfile.TemporaryDirectory[str]
    artifacts: Path
    image_tag: str

    @classmethod
    def setUpClass(cls) -> None:
        if shutil.which("docker") is None:
            raise unittest.SkipTest("docker unavailable")
        if (
            subprocess.run(
                ["docker", "info"],
                check=False,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            ).returncode
            != 0
        ):
            raise unittest.SkipTest("docker daemon unavailable")

        cls.tmp_dir = tempfile.TemporaryDirectory(prefix="rzm-cmp-smoke-")
        root = Path(cls.tmp_dir.name)
        cls.artifacts = root / "artifacts"
        cls.artifacts.mkdir(mode=0o700)

        subprocess.run(
            ["go", "build", "-mod=vendor", "-tags", "fts5", "-o", str(cls.artifacts / "rzm-cli"), "."],
            cwd=REPO_ROOT,
            check=True,
        )
        subprocess.run(
            [
                "go",
                "build",
                "-mod=vendor",
                "-tags",
                "fts5",
                "-o",
                str(cls.artifacts / "cloudpublish"),
                "./tools/cloudproto/cmd/cloudpublish",
            ],
            cwd=REPO_ROOT,
            check=True,
        )
        relay_env = dict(os.environ)
        relay_env["GOPROXY"] = "off"
        subprocess.run(
            ["go", "build", "-o", str(cls.artifacts / "relay"), "."],
            cwd=RELAY_DIR,
            env=relay_env,
            check=True,
        )

        guest_bin = root / "cloudguest"
        rec_bin = root / "testrecipient"
        subprocess.run(
            [
                str(REPO_ROOT / "tools/cloudproto/cmd/cloudguest/build.sh"),
                "--test-recipient",
                str(rec_bin),
                str(guest_bin),
            ],
            cwd=REPO_ROOT,
            check=True,
        )

        docker_ctx = root / "docker-ctx"
        docker_ctx.mkdir()
        shutil.copy2(guest_bin, docker_ctx / "cloudguest")
        shutil.copy2(rec_bin, docker_ctx / "recipient")
        (docker_ctx / "Dockerfile").write_text(
            "FROM scratch\n"
            "COPY --chmod=0555 cloudguest /cloudguest\n"
            "COPY --chmod=0555 recipient /recipient\n"
            "USER 65532:65532\n"
            'ENTRYPOINT ["/cloudguest"]\n',
            encoding="utf-8",
        )
        cls.image_tag = f"rhizome-cloudproto-cmp-smoke:{time.time_ns()}"
        subprocess.run(
            ["docker", "build", "--platform", "linux/arm64", "-q", "-t", cls.image_tag, str(docker_ctx)],
            check=True,
            stdout=subprocess.DEVNULL,
        )

    @classmethod
    def tearDownClass(cls) -> None:
        if hasattr(cls, "image_tag"):
            subprocess.run(
                ["docker", "image", "rm", "-f", cls.image_tag],
                check=False,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
        if hasattr(cls, "tmp_dir"):
            cls.tmp_dir.cleanup()

    def test_real_small_local_baseline_smoke_against_decrypting_fake_candidate(self) -> None:
        @contextmanager
        def fake_warm_candidate(vault: str, revision: str, key: bytes, ciphertext: bytes):
            notes = _decrypt_rcsp_notes(vault, revision, key, ciphertext)
            yield _FakeReader(
                arm_label="candidate",
                notes=notes,
                ready_vm_hit=True,
                extra_metrics={"ciphertext_bytes": len(ciphertext)},
            )

        stderr_buf = io.StringIO()
        result = compare_readers.compare(
            self.artifacts,
            self.image_tag,
            fake_warm_candidate,
            runs=2,
            count=8,
            sizes=(16,),
            clients=(1, 4),
            warmup=2,
            timeout_s=180.0,
            trial_timeout_s=90.0,
            progress=stderr_buf,
        )

        encoded = json.dumps(result, allow_nan=False)
        self.assertTrue(result["ok"], f"smoke failed: {result}")
        self.assertEqual(result["failures"], 0)
        self.assertFalse(result["timed_out"])

        fix_info = result["fixtures"]["16"]
        self.assertEqual(fix_info["notes"], 16)
        self.assertGreater(fix_info["ciphertext_bytes"], 0)

        size16 = result["results"]["16"]
        self.assertEqual(size16["schedule"], [["baseline", "candidate"], ["candidate", "baseline"]])

        base = size16["arms"]["baseline"]
        self.assertEqual(base["summary"]["runs_succeeded"], 2)
        self.assertEqual(base["summary"]["total_failures"], 0)
        self.assertGreater(base["summary"]["cold"]["first_verified_pair_ms"]["p50_ms"], 0)

        for run_rec in base["runs"]:
            self.assertTrue(run_rec["ok"])
            self.assertFalse(run_rec["open_metrics"]["ready_vm_hit"])
            self.assertGreater(run_rec["open_metrics"]["guest_open_ms"], 0)
            self.assertGreater(run_rec["open_metrics"]["reader_peak_rss_at_open_kib"], 0)
            self.assertEqual(
                run_rec["open_metrics"]["open_relay_object_bytes"],
                fix_info["ciphertext_bytes"],
            )
            self.assertEqual(run_rec["final_metrics"]["warm_relay_object_bytes"], 0)
            self.assertEqual(run_rec["final_metrics"]["forbidden_s3_ops"], 0)

        for c_key in ("1", "4"):
            self.assertEqual(base["summary"]["warm"][c_key]["succeeded_total"], 16)
            self.assertEqual(base["summary"]["warm"][c_key]["failures_total"], 0)
            self.assertEqual(size16["arms"]["candidate"]["summary"]["warm"][c_key]["succeeded_total"], 16)

        self.assertIn("first_pair_ms=", stderr_buf.getvalue())
        self.assertNotIn("Synthetic Note 00000", encoded)
        self.assertNotIn("Synthetic Note 00000", stderr_buf.getvalue())

        ps = subprocess.run(
            ["docker", "ps", "-a", "--filter", "name=rzm-cmp-", "--format", "{{.Names}}"],
            check=True,
            capture_output=True,
            text=True,
        )
        self.assertEqual(ps.stdout.strip(), "")


if __name__ == "__main__":
    unittest.main()
