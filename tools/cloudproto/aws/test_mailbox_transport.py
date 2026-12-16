"""Local mock and cross-language integration tests for S3 mailbox transport."""

from __future__ import annotations

import base64
import hashlib
import http.server
import json
import os
import shutil
import socket
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from pathlib import Path
from typing import Any
from urllib.parse import parse_qs, urlsplit

import boto3

sys.path.insert(0, str(Path(__file__).resolve().parent))
from mailbox_transport import (  # noqa: E402
    Mailbox,
    MailboxBudgetError,
    MailboxProtocolError,
    MailboxStateError,
    MailboxTimeoutError,
    MailboxTransportError,
    MailboxValidationError,
)

VAULT = "vault-spec0149_1"
BUCKET = "rhizome-mailbox-mock"
REGION = "us-east-1"
ISSUER_HEX = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
DRIVER_KEY = "DRIVERACCESSKEY00001"
DRIVER_SECRET = "driver-secret-key-not-real-00001"
RELAY_KEY = "RELAYACCESSKEY000002"
RELAY_SECRET = "relay-secret-key-not-real-000002"
RELAY_DIR = Path(__file__).resolve().parent / "relay"


def _xml_error(code: str) -> bytes:
    return (
        f'<?xml version="1.0" encoding="UTF-8"?>'
        f"<Error><Code>{code}</Code><Message>{code}</Message></Error>"
    ).encode("utf-8")


class StrictMockS3:
    """Loopback HTTP S3 mock enforcing distinct driver and relay IAM policies."""

    def __init__(self, bucket: str, vault: str) -> None:
        self.bucket = bucket
        self.vault = vault
        self.lock = threading.Lock()
        self.objects: dict[str, bytes] = {}
        self.put_counts: dict[str, int] = {}
        self.get_counts: dict[str, int] = {}
        self.forbidden_ops: list[tuple[str, str, str]] = []
        self.force_error_code: str | None = None
        self._server = http.server.ThreadingHTTPServer(("127.0.0.1", 0), self._make_handler())
        self._server.daemon_threads = True
        self.port = self._server.server_address[1]
        self.endpoint_url = f"http://127.0.0.1:{self.port}"
        self._thread = threading.Thread(target=self._server.serve_forever, daemon=True)
        self._thread.start()

    def close(self) -> None:
        self._server.shutdown()
        self._server.server_close()
        self._thread.join(timeout=5)

    def put_direct(self, key: str, data: bytes) -> None:
        with self.lock:
            self.objects[key] = bytes(data)

    def get_direct(self, key: str) -> bytes | None:
        with self.lock:
            return self.objects.get(key)

    def snapshot_keys(self) -> list[str]:
        with self.lock:
            return sorted(self.objects.keys())

    def _make_handler(self) -> type[http.server.BaseHTTPRequestHandler]:
        mock = self

        class Handler(http.server.BaseHTTPRequestHandler):
            protocol_version = "HTTP/1.1"

            def log_message(self, fmt: str, *args: Any) -> None:
                return

            def _send(self, status: int, body: bytes = b"", content_type: str = "application/octet-stream") -> None:
                self.send_response(status)
                self.send_header("Content-Type", content_type)
                self.send_header("Content-Length", str(len(body)))
                if status == 200 and self.command == "PUT":
                    self.send_header("ETag", '"mock-etag"')
                self.end_headers()
                if body:
                    self.wfile.write(body)

            def _caller_role(self) -> str:
                auth = self.headers.get("Authorization", "")
                if f"Credential={RELAY_KEY}/" in auth:
                    return "relay"
                if f"Credential={DRIVER_KEY}/" in auth:
                    return "driver"
                return "unknown"

            def _parse_bucket_key(self) -> tuple[str | None, str | None, dict[str, list[str]]]:
                parts = urlsplit(self.path)
                query = parse_qs(parts.query, keep_blank_values=True)
                trimmed = parts.path.lstrip("/")
                if "/" not in trimmed:
                    return trimmed or None, None, query
                bkt, key = trimmed.split("/", 1)
                return bkt, key, query

            def _reject(self, role: str, key: str, status: int = 403, code: str = "AccessDenied") -> None:
                with mock.lock:
                    mock.forbidden_ops.append((role, self.command, key))
                self._send(status, _xml_error(code), "application/xml")

            def _check_query_allowed(self, query: dict[str, list[str]], allowed_xid: str) -> bool:
                if not query:
                    return True
                return set(query.keys()) == {"x-id"} and query["x-id"] == [allowed_xid]

            def do_GET(self) -> None:
                role = self._caller_role()
                bkt, key, query = self._parse_bucket_key()
                with mock.lock:
                    forced = mock.force_error_code
                if forced is not None:
                    self._send(403, _xml_error(forced), "application/xml")
                    return
                if role == "unknown":
                    self._reject(role, key or "", 403, "InvalidAccessKeyId")
                    return
                if bkt != mock.bucket or not key or not self._check_query_allowed(query, "GetObject"):
                    self._reject(role, key or self.path)
                    return

                if role == "relay":
                    allowed = key.startswith(f"objects/{mock.vault}/") or key.startswith(f"mail/{mock.vault}/in/")
                    if not allowed:
                        self._reject(role, key)
                        return
                else:
                    if not key.startswith(f"mail/{mock.vault}/out/"):
                        self._reject(role, key)
                        return

                with mock.lock:
                    mock.get_counts[key] = mock.get_counts.get(key, 0) + 1
                    data = mock.objects.get(key)

                if data is None:
                    # Relay role lacks s3:ListBucket, so S3 returns 403 AccessDenied.
                    if role == "relay":
                        self._send(403, _xml_error("AccessDenied"), "application/xml")
                    else:
                        self._send(404, _xml_error("NoSuchKey"), "application/xml")
                    return
                self._send(200, data, "application/octet-stream")

            def do_PUT(self) -> None:
                role = self._caller_role()
                bkt, key, query = self._parse_bucket_key()
                length = int(self.headers.get("Content-Length", "0"))
                body = self.rfile.read(length) if length > 0 else b""
                with mock.lock:
                    forced = mock.force_error_code
                if forced is not None:
                    self._send(403, _xml_error(forced), "application/xml")
                    return
                if role == "unknown":
                    self._reject(role, key or "", 403, "InvalidAccessKeyId")
                    return
                if bkt != mock.bucket or not key or not self._check_query_allowed(query, "PutObject"):
                    self._reject(role, key or self.path)
                    return

                if role == "relay":
                    if not key.startswith(f"mail/{mock.vault}/out/"):
                        self._reject(role, key)
                        return
                else:
                    allowed = key.startswith(f"objects/{mock.vault}/") or key.startswith(f"mail/{mock.vault}/in/")
                    if not allowed:
                        self._reject(role, key)
                        return

                with mock.lock:
                    mock.put_counts[key] = mock.put_counts.get(key, 0) + 1
                    mock.objects[key] = body
                self._send(200, b"")

            def do_DELETE(self) -> None:
                self._reject(self._caller_role(), self.path)

            def do_POST(self) -> None:
                self._reject(self._caller_role(), self.path)

            def do_HEAD(self) -> None:
                self._reject(self._caller_role(), self.path)

        return Handler


def _make_driver_session() -> boto3.Session:
    return boto3.Session(
        aws_access_key_id=DRIVER_KEY,
        aws_secret_access_key=DRIVER_SECRET,
        region_name=REGION,
    )


def _build_fake_cloudguest(directory: Path) -> Path:
    src = directory / "fake_guest.go"
    src.write_text(
        """package main

import (
	"bufio"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func main() {
	fmt.Fprintln(os.Stderr, "STDERR_LEAK_CANARY_MUST_BE_DISCARDED")
	envMap := make(map[string]string)
	for _, entry := range os.Environ() {
		if k, v, ok := strings.Cut(entry, "="); ok {
			envMap[k] = v
		}
	}
	reader := bufio.NewReaderSize(os.Stdin, 64<<10)
	for {
		line, err := reader.ReadBytes('\\n')
		if len(line) == 0 && err != nil {
			return
		}
		if err != nil {
			os.Exit(3)
		}
		trimmed := strings.TrimRight(string(line), "\\r\\n")
		var frame map[string]any
		if err := json.Unmarshal([]byte(trimmed), &frame); err != nil {
			os.Exit(4)
		}
		rawSum := sha256.Sum256([]byte(trimmed))
		reply := map[string]any{
			"ok":         true,
			"op":         frame["op"],
			"args":       os.Args[1:],
			"env":        envMap,
			"raw_sha256": hex.EncodeToString(rawSum[:]),
			"raw_len":    len(trimmed),
			"echo_meta":  frame["meta"],
		}
		if snap, ok := frame["snapshot"].(string); ok {
			sum := sha256.Sum256([]byte(snap))
			reply["snap_b64_sha256"] = hex.EncodeToString(sum[:])
			reply["snap_b64_len"] = len(snap)
		}
		if nested, ok := frame["nested"].(map[string]any); ok {
			if items, ok := nested["items"].([]any); ok && len(items) > 1 {
				if obj, ok := items[1].(map[string]any); ok {
					if blob, ok := obj["blob"].(string); ok {
						sum := sha256.Sum256([]byte(blob))
						reply["nested_blob_sha256"] = hex.EncodeToString(sum[:])
					}
				}
			}
		}
		enc, _ := json.Marshal(reply)
		_, _ = os.Stdout.Write(append(enc, '\\n'))
	}
}
""",
        encoding="utf-8",
    )
    bin_path = directory / "cloudguest"
    proc = subprocess.run(
        ["go", "build", "-o", str(bin_path), str(src)],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        raise RuntimeError(f"failed to build fake cloudguest: {proc.stderr}")
    return bin_path


class MailboxTransportIntegrationTests(unittest.TestCase):
    relay_bin: Path
    guest_bin: Path
    build_dir: Path

    @classmethod
    def setUpClass(cls) -> None:
        cls.build_dir = Path(tempfile.mkdtemp(prefix="rzm-relay-bin-"))
        cls.relay_bin = cls.build_dir / "relay"
        env = dict(os.environ)
        env["GOPROXY"] = "off"
        proc = subprocess.run(
            ["go", "build", "-o", str(cls.relay_bin), "."],
            cwd=str(RELAY_DIR),
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
        if proc.returncode != 0:
            raise RuntimeError(f"failed to build Go relay: {proc.stderr}")
        cls.guest_bin = _build_fake_cloudguest(cls.build_dir)

    @classmethod
    def tearDownClass(cls) -> None:
        shutil.rmtree(cls.build_dir, ignore_errors=True)

    def setUp(self) -> None:
        self.mock_s3 = StrictMockS3(BUCKET, VAULT)
        self.work_dir = Path(tempfile.mkdtemp(prefix="rzm-mb-test-"))
        self.procs: list[subprocess.Popen[bytes]] = []

    def tearDown(self) -> None:
        for proc in self.procs:
            if proc.poll() is None:
                proc.terminate()
                try:
                    proc.wait(timeout=3)
                except subprocess.TimeoutExpired:
                    proc.kill()
                    proc.wait(timeout=3)
            if proc.stdout is not None:
                proc.stdout.close()
            if proc.stderr is not None:
                proc.stderr.close()
        self.mock_s3.close()
        shutil.rmtree(self.work_dir, ignore_errors=True)

    def _start_relay(
        self,
        *,
        guest_bin: Path | None = None,
        tmp_dir: Path | None = None,
        socket_path: str | None = None,
        mmap_cap: int = 16777216,
        extra_env: dict[str, str] | None = None,
    ) -> subprocess.Popen[bytes]:
        cmd = [
            str(self.relay_bin),
            "--vault",
            VAULT,
            "--issuer",
            ISSUER_HEX,
            "--bucket",
            BUCKET,
            "--region",
            REGION,
            "--s3-endpoint",
            self.mock_s3.endpoint_url,
            "--poll-initial",
            "10ms",
            "--poll-max",
            "25ms",
            "--bind-timeout",
            "10s",
            "--idle-timeout",
            "10s",
        ]
        if socket_path is not None:
            cmd.extend(["--socket", socket_path])
        else:
            assert guest_bin is not None and tmp_dir is not None
            cmd.extend(["--guest-bin", str(guest_bin), "--tmp-dir", str(tmp_dir), "--mmap-cap", str(mmap_cap)])

        env = {
            "AWS_ACCESS_KEY_ID": RELAY_KEY,
            "AWS_SECRET_ACCESS_KEY": RELAY_SECRET,
            "PARENT_SECRET_CANARY": "MUST_NOT_ENTER_CLOUDGUEST",
        }
        if extra_env:
            env.update(extra_env)

        proc = subprocess.Popen(
            cmd,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        self.procs.append(proc)
        return proc

    def _new_mailbox(self, **kwargs: Any) -> Mailbox:
        defaults: dict[str, Any] = {
            "endpoint_url": self.mock_s3.endpoint_url,
            "timeout_s": 10.0,
            "bind_timeout_s": 10.0,
            "poll_interval_s": 0.01,
            "max_poll_interval_s": 0.05,
        }
        defaults.update(kwargs)
        return Mailbox(_make_driver_session(), BUCKET, VAULT, **defaults)

    def test_publish_uploads_once_and_rejects_invalid_inputs(self) -> None:
        mb = self._new_mailbox()
        ciphertext = b"RCSP\x01" + os.urandom(4096)
        want_sha = hashlib.sha256(ciphertext).hexdigest()
        want_key = f"objects/{VAULT}/{want_sha}"

        key1 = mb.publish(ciphertext)
        key2 = mb.publish(ciphertext)
        self.assertEqual(key1, want_key)
        self.assertEqual(key2, want_key)
        self.assertEqual(self.mock_s3.put_counts[want_key], 1)
        self.assertEqual(mb.metrics.publish_puts, 1)
        self.assertEqual(mb.metrics.publish_dedup_hits, 1)
        self.assertEqual(mb.metrics.publish_bytes, len(ciphertext))

        with self.assertRaises(MailboxValidationError):
            mb.publish(b"")
        with self.assertRaises(MailboxValidationError):
            mb.publish("not-bytes")  # type: ignore[arg-type]

    def test_end_to_end_child_mode_snapshot_substitution_isolation_and_metrics(self) -> None:
        scratch_dir = self.work_dir / "scratch"
        scratch_dir.mkdir()
        proc = self._start_relay(guest_bin=self.guest_bin, tmp_dir=scratch_dir, mmap_cap=8388608)

        mb = self._new_mailbox()
        snapshot = b"RCSP\x01sealed-snapshot-body-" * 100_000
        snap_b64 = base64.b64encode(snapshot).decode("ascii")
        snap_sha = hashlib.sha256(snapshot).hexdigest()
        published_key = mb.publish(snapshot)
        self.assertEqual(published_key, f"objects/{VAULT}/{snap_sha}")

        challenge = mb.reset()
        self.assertEqual(len(challenge), 64)

        other_b64 = base64.b64encode(b"small-grant-not-published").decode("ascii")
        canary_str = "FRAME_CONFIDENTIAL_CANARY_424242"
        original_frame = {
            "op": "open",
            "meta": {"grant": other_b64, "canary": canary_str, "keep_null": None},
            "snapshot": snap_b64,
            "nested": {"items": [1, {"blob": snap_b64}]},
        }
        frame_before = json.dumps(original_frame, sort_keys=True)

        reply = mb.exchange(original_frame)
        self.assertEqual(json.dumps(original_frame, sort_keys=True), frame_before)
        self.assertTrue(reply["ok"])
        self.assertEqual(reply["op"], "open")
        self.assertEqual(reply["args"], ["--vault", VAULT, "--issuer", ISSUER_HEX])
        self.assertEqual(
            reply["env"],
            {
                "RHIZOME_SQLITE_MMAP_SIZE": "8388608",
                "SQLITE_TMPDIR": str(scratch_dir),
                "TMPDIR": str(scratch_dir),
            },
        )
        want_b64_sha = hashlib.sha256(snap_b64.encode("ascii")).hexdigest()
        self.assertEqual(reply["snap_b64_sha256"], want_b64_sha)
        self.assertEqual(reply["snap_b64_len"], len(snap_b64))
        self.assertEqual(reply["nested_blob_sha256"], want_b64_sha)

        in_key = f"mail/{VAULT}/in/{challenge}/{mb.relay_nonce}/1"
        raw_in = self.mock_s3.get_direct(in_key)
        assert raw_in is not None
        self.assertLess(len(raw_in), 4096)
        in_doc = json.loads(raw_in.decode("utf-8"))
        self.assertIsNone(in_doc["frame"]["snapshot"])
        self.assertIsNone(in_doc["frame"]["nested"]["items"][1]["blob"])
        self.assertEqual(in_doc["frame"]["meta"]["grant"], other_b64)
        self.assertEqual(len(in_doc["refs"]), 2)
        for ref in in_doc["refs"]:
            self.assertEqual(set(ref.keys()), {"path", "sha256", "size"})
            self.assertEqual(ref["sha256"], snap_sha)
            self.assertEqual(ref["size"], len(snapshot))

        ex_metrics = mb.last_exchange_metrics
        assert ex_metrics is not None
        self.assertEqual(ex_metrics.seq, 1)
        self.assertEqual(ex_metrics.substituted_refs, 2)
        self.assertEqual(ex_metrics.substituted_bytes, 2 * len(snapshot))
        assert ex_metrics.relay is not None
        self.assertEqual(ex_metrics.relay.object_count, 2)
        self.assertEqual(ex_metrics.relay.object_bytes, 2 * len(snapshot))
        self.assertGreaterEqual(ex_metrics.relay.guest_ms, 0.0)
        self.assertGreaterEqual(ex_metrics.relay.object_fetch_ms, 0.0)

        reply2 = mb.exchange({"op": "search", "meta": {"q": "alpha"}})
        self.assertTrue(reply2["ok"])
        self.assertEqual(reply2["op"], "search")
        self.assertEqual(mb.metrics.exchanges, 2)
        self.assertEqual(self.mock_s3.forbidden_ops, [])

        proc.terminate()
        stdout_bytes, stderr_bytes = proc.communicate(timeout=5)
        self.assertEqual(proc.returncode, 0)
        combined_logs = (stdout_bytes + stderr_bytes).decode("utf-8", errors="replace")
        for forbidden in (
            canary_str,
            "STDERR_LEAK_CANARY_MUST_BE_DISCARDED",
            RELAY_KEY,
            RELAY_SECRET,
            "MUST_NOT_ENTER_CLOUDGUEST",
            "sealed-snapshot-body-",
        ):
            self.assertNotIn(forbidden, combined_logs)

    def test_end_to_end_direct_unix_socket_mode(self) -> None:
        sock_dir = Path(tempfile.mkdtemp(prefix="rzm-s-", dir="/tmp"))
        self.addCleanup(lambda: shutil.rmtree(sock_dir, ignore_errors=True))
        sock_path = str(sock_dir / "g.sock")

        srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        srv.bind(sock_path)
        srv.listen(1)
        self.addCleanup(srv.close)

        received_frames: list[dict[str, Any]] = []

        def serve_socket() -> None:
            conn, _ = srv.accept()
            with conn:
                rfile = conn.makefile("r", encoding="utf-8")
                wfile = conn.makefile("w", encoding="utf-8")
                for line in rfile:
                    frame = json.loads(line)
                    received_frames.append(frame)
                    wfile.write(json.dumps({"via": "unix-socket", "op": frame["op"], "len": len(frame.get("snap", ""))}) + "\n")
                    wfile.flush()

        t = threading.Thread(target=serve_socket, daemon=True)
        t.start()

        proc = self._start_relay(socket_path=sock_path)
        mb = self._new_mailbox()
        snap = b"direct-mode-snapshot-" * 5000
        snap_b64 = base64.b64encode(snap).decode("ascii")
        mb.publish(snap)
        mb.reset()

        reply = mb.exchange({"op": "open-direct", "snap": snap_b64})
        self.assertEqual(reply, {"via": "unix-socket", "op": "open-direct", "len": len(snap_b64)})
        self.assertEqual(len(received_frames), 1)
        self.assertEqual(received_frames[0]["snap"], snap_b64)
        self.assertEqual(self.mock_s3.forbidden_ops, [])

        proc.terminate()
        proc.communicate(timeout=5)
        t.join(timeout=5)

    def test_restart_avoids_stale_replay_before_and_after_reset(self) -> None:
        scratch1 = self.work_dir / "s1"
        scratch2 = self.work_dir / "s2"
        scratch1.mkdir()
        scratch2.mkdir()

        mb = self._new_mailbox()
        c1 = mb.reset()
        p1 = self._start_relay(guest_bin=self.guest_bin, tmp_dir=scratch1)
        r1 = mb.exchange({"op": "launch1-req1"})
        self.assertEqual(r1["op"], "launch1-req1")
        relay1_nonce = mb.relay_nonce
        assert relay1_nonce is not None

        p1.terminate()
        p1.communicate(timeout=5)

        p2 = self._start_relay(guest_bin=self.guest_bin, tmp_dir=scratch2)
        deadline = time.monotonic() + 5.0
        while time.monotonic() < deadline:
            hello_raw = self.mock_s3.get_direct(f"mail/{VAULT}/out/{c1}/hello")
            if hello_raw is not None and json.loads(hello_raw)["relay_nonce"] != relay1_nonce:
                break
            time.sleep(0.01)

        out_before = self.mock_s3.get_direct(f"mail/{VAULT}/out/{c1}/{relay1_nonce}/1")
        time.sleep(0.08)
        self.assertEqual(self.mock_s3.get_direct(f"mail/{VAULT}/out/{c1}/{relay1_nonce}/1"), out_before)

        c2 = mb.reset()
        self.assertNotEqual(c2, c1)
        r2 = mb.exchange({"op": "launch2-req1"})
        self.assertEqual(r2["op"], "launch2-req1")
        self.assertNotEqual(mb.relay_nonce, relay1_nonce)
        assert mb.last_exchange_metrics is not None
        self.assertEqual(mb.last_exchange_metrics.seq, 1)

        p2.terminate()
        p2.communicate(timeout=5)

    def test_serial_exchange_under_concurrent_callers(self) -> None:
        scratch = self.work_dir / "serial"
        scratch.mkdir()
        p = self._start_relay(guest_bin=self.guest_bin, tmp_dir=scratch)

        mb = self._new_mailbox()
        mb.reset()
        results: list[dict[str, Any]] = []
        errors: list[Exception] = []

        def worker(op_name: str) -> None:
            try:
                results.append(mb.exchange({"op": op_name}))
            except Exception as exc:  # pragma: no cover
                errors.append(exc)

        t1 = threading.Thread(target=worker, args=("op-a",))
        t2 = threading.Thread(target=worker, args=("op-b",))
        t1.start()
        t2.start()
        t1.join(timeout=10)
        t2.join(timeout=10)

        self.assertEqual(errors, [])
        self.assertEqual(sorted(r["op"] for r in results), ["op-a", "op-b"])
        self.assertEqual(mb.metrics.exchanges, 2)

        p.terminate()
        p.communicate(timeout=5)

    def test_fail_closed_on_tampered_reply_timeout_budget_and_auth_error(self) -> None:
        mb = self._new_mailbox(timeout_s=0.15, bind_timeout_s=0.15)
        mb.reset()
        with self.assertRaises(MailboxTimeoutError):
            mb.exchange({"op": "hello"})
        with self.assertRaises(MailboxStateError):
            mb.exchange({"op": "after-poison"})

        c2 = mb.reset()
        rn = "a" * 64
        self.mock_s3.put_direct(
            f"mail/{VAULT}/out/{c2}/hello",
            json.dumps({"v": 1, "vault": VAULT, "challenge": c2, "relay_nonce": rn}).encode("utf-8"),
        )
        self.mock_s3.put_direct(
            f"mail/{VAULT}/out/{c2}/{rn}/1",
            json.dumps({"v": 1, "vault": VAULT, "challenge": c2, "relay_nonce": rn, "seq": 99, "frame": {}}).encode("utf-8"),
        )
        with self.assertRaises(MailboxProtocolError):
            mb.exchange({"op": "tampered-seq"})
        with self.assertRaises(MailboxStateError):
            mb.exchange({"op": "still-poisoned"})

        mb2 = self._new_mailbox()
        mb2.reset()
        with self.assertRaises(MailboxValidationError):
            mb2.exchange({"bad": float("nan")})
        with self.assertRaises(MailboxValidationError):
            mb2.exchange("not-a-dict")  # type: ignore[arg-type]

        mb_budget = self._new_mailbox(max_requests=3, bind_timeout_s=5.0)
        mb_budget.reset()
        with self.assertRaises(MailboxBudgetError):
            mb_budget.exchange({"op": "budget"})

        mb_auth = self._new_mailbox(bind_timeout_s=5.0)
        mb_auth.reset()
        self.mock_s3.force_error_code = "InvalidAccessKeyId"
        t0 = time.monotonic()
        with self.assertRaises(MailboxTransportError):
            mb_auth.exchange({"op": "auth-fail"})
        self.assertLess(time.monotonic() - t0, 1.0)
        self.mock_s3.force_error_code = None

    def test_corrupted_s3_object_aborts_relay_fail_closed(self) -> None:
        scratch = self.work_dir / "corrupt"
        scratch.mkdir()
        proc = self._start_relay(guest_bin=self.guest_bin, tmp_dir=scratch)

        mb = self._new_mailbox(timeout_s=1.0, bind_timeout_s=5.0)
        snap = b"good-snapshot-bytes" * 100
        snap_b64 = base64.b64encode(snap).decode("ascii")
        key = mb.publish(snap)
        self.mock_s3.put_direct(key, b"evil-snapshot-bytes" * 100)
        mb.reset()

        with self.assertRaises(MailboxTimeoutError):
            mb.exchange({"op": "open", "snapshot": snap_b64})

        proc.communicate(timeout=5)
        self.assertNotEqual(proc.returncode, 0)

    def test_unpublished_large_base64_is_not_substituted_and_respects_mail_limit(self) -> None:
        mb = self._new_mailbox(max_mail_bytes=64 * 1024)
        mb.publish(b"published-snapshot" * 1000)
        unpublished_b64 = base64.b64encode(b"unpublished-blob" * 5000).decode("ascii")
        with self.assertRaises(MailboxValidationError):
            mb.exchange({"op": "open", "snapshot": unpublished_b64})


if __name__ == "__main__":
    unittest.main()
