"""Unit and real-guest cross-language tests for tools/cloudproto/aws/protocol.py."""

from __future__ import annotations

import base64
import hashlib
import hmac
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from pathlib import Path
from typing import Any

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import padding, rsa
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.hazmat.primitives.ciphers.aead import AESGCM

_THIS_DIR = str(Path(__file__).resolve().parent)
if _THIS_DIR not in sys.path:
    sys.path.insert(0, _THIS_DIR)

import protocol

TEST_ENVELOPE_LABEL = b"rhizome-cloudproto-test-envelope-v1"
REPO_ROOT = Path(__file__).resolve().parents[3]


def _wrap_test_oaep(public_key_der: bytes, secret: bytes) -> bytes:
    pub = serialization.load_der_public_key(public_key_der)
    assert isinstance(pub, rsa.RSAPublicKey)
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
        raise ValueError("expected synthetic test_only document")
    return base64.b64decode(parsed["public_key"])


def _verify_test_attest(
    seen_pub_hashes: set[bytes] | None = None,
) -> protocol.AttestFn:
    def attest(nonce: bytes, document: bytes, public_key: bytes) -> None:
        parsed = json.loads(document.decode("utf-8"))
        if parsed.get("test_only") is not True:
            raise protocol.AuthenticationError("not a test_only document")
        if base64.b64decode(parsed["nonce"]) != nonce:
            raise protocol.AuthenticationError("attestation nonce mismatch")
        if base64.b64decode(parsed["public_key"]) != public_key:
            raise protocol.AuthenticationError("attestation public_key mismatch")
        if seen_pub_hashes is not None:
            digest = hashlib.sha256(public_key).digest()
            if digest in seen_pub_hashes:
                raise protocol.AuthenticationError("repeated recipient public key")
            seen_pub_hashes.add(digest)

    return attest


class FakeGuest:
    """In-process Python counterpart for fast unit testing of Session edge cases."""

    def __init__(self, vault: str, issuer_pub_key: Any, vault_key: bytes, notes: dict[str, bytes]) -> None:
        self.vault = vault
        self.issuer_pub_key = issuer_pub_key
        self.vault_key = vault_key
        self.notes = dict(notes)
        self.handles = {f"n_{i:04d}": body for i, body in enumerate(notes.values())}
        self.query_to_handles = {q: [f"n_{i:04d}"] for i, q in enumerate(notes.keys())}

        self.rsa_priv = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        self.pub_der = self.rsa_priv.public_key().public_bytes(
            encoding=serialization.Encoding.DER,
            format=serialization.PublicFormat.SubjectPublicKeyInfo,
        )
        self.pub_hash = hashlib.sha256(self.pub_der).digest()

        self.state = "init"
        self.attest_nonce = b""
        self.binding = b""
        self.lease = ""
        self.session_id = ""
        self.revision = ""
        self.chal_env_hash = b""
        self.c2g: AESGCM | None = None
        self.g2c: AESGCM | None = None
        self.active_challenge = b""
        self.last_seq = 0
        self.last_ctrl_seq = 0
        self.expected_ct_len = 0
        self.expected_ct_hash = b""
        self.pending_ct = bytearray()
        self.vault_env = b""

    def exchange(self, msg: dict[str, Any]) -> dict[str, Any]:
        op = msg.get("op")
        if op == "attest":
            if self.state != "init":
                return {"v": 1, "op": "attest", "ok": False, "code": "invalid_state"}
            self.attest_nonce = base64.b64decode(msg["nonce"])
            doc = json.dumps({
                "test_only": True,
                "nonce": msg["nonce"],
                "public_key": base64.b64encode(self.pub_der).decode("ascii"),
            }).encode("utf-8")
            self.state = "attested"
            return {
                "v": 1,
                "op": "attest",
                "ok": True,
                "document": base64.b64encode(doc).decode("ascii"),
                "public_key": base64.b64encode(self.pub_der).decode("ascii"),
            }

        if op == "challenge":
            if self.state != "attested":
                return {"v": 1, "op": "challenge", "ok": False, "code": "invalid_state"}
            env = base64.b64decode(msg["envelope"])
            sig = base64.b64decode(msg["signature"])
            self.lease = msg["lease"]
            self.session_id = msg["session_id"]
            self.revision = msg["revision"]
            self.binding = (
                protocol._lp_str(msg["run"])
                + protocol._lp_str(msg["vault"])
                + protocol._lp_str(msg["revision"])
                + protocol._lp_str(msg["lease"])
                + protocol._be64(msg["generation"])
                + protocol._lp_str(msg["session_id"])
            )
            self.chal_env_hash = hashlib.sha256(env).digest()
            transcript = (
                protocol._lp(protocol._DOMAIN_CHALLENGE)
                + self.binding
                + protocol._lp(self.pub_hash)
                + protocol._lp(self.chal_env_hash)
                + protocol._lp(self.attest_nonce)
            )
            self.issuer_pub_key.verify(sig, transcript)
            secret = self.rsa_priv.decrypt(
                env,
                padding.OAEP(
                    mgf=padding.MGF1(algorithm=hashes.SHA256()),
                    algorithm=hashes.SHA256(),
                    label=TEST_ENVELOPE_LABEL,
                ),
            )
            trans_hash = hashlib.sha256(transcript).digest()
            proof_key, c2g_key, g2c_key = protocol._derive_keys(secret, trans_hash)
            self.c2g = AESGCM(c2g_key)
            self.g2c = AESGCM(g2c_key)
            self.active_challenge = os.urandom(32)
            proof = protocol._compute_proof(proof_key, trans_hash, self.active_challenge)
            self.state = "challenged"
            return {
                "v": 1,
                "op": "challenge",
                "ok": True,
                "proof": base64.b64encode(proof).decode("ascii"),
                "guest_challenge": base64.b64encode(self.active_challenge).decode("ascii"),
            }

        if op == "open":
            if self.state != "challenged":
                return {"v": 1, "op": "open", "ok": False, "code": "invalid_state"}
            self.vault_env = base64.b64decode(msg["envelope"])
            self.expected_ct_len = msg["ciphertext_len"]
            self.expected_ct_hash = bytes.fromhex(msg["ciphertext_sha256"])
            chunk = base64.b64decode(msg["chunk"])
            self.pending_ct = bytearray(chunk)
            if len(self.pending_ct) < self.expected_ct_len:
                self.state = "loading"
                return {"v": 1, "op": "open", "ok": True, "done": False, "received": len(self.pending_ct)}
            return self._finish_open("open")

        if op == "open_chunk":
            if self.state != "loading":
                return {"v": 1, "op": "open_chunk", "ok": False, "code": "invalid_state"}
            chunk = base64.b64decode(msg["chunk"])
            if msg["offset"] != len(self.pending_ct):
                return {"v": 1, "op": "open_chunk", "ok": False, "code": "invalid_request"}
            self.pending_ct.extend(chunk)
            if len(self.pending_ct) < self.expected_ct_len:
                return {"v": 1, "op": "open_chunk", "ok": True, "done": False, "received": len(self.pending_ct)}
            return self._finish_open("open_chunk")

        if op == "nonce":
            assert self.c2g is not None and self.g2c is not None
            ctrl_seq = msg["ctrl_seq"]
            if ctrl_seq <= self.last_ctrl_seq:
                return {"v": 1, "op": "nonce", "ok": False, "code": "replay"}
            aad = protocol._lp(protocol._DOMAIN_NONCE_REQ) + self.binding + protocol._be64(ctrl_seq)
            plain = self.c2g.decrypt(base64.b64decode(msg["nonce"]), base64.b64decode(msg["ciphertext"]), aad)
            inner = json.loads(plain.decode("utf-8"))
            client_nonce = base64.b64decode(inner["client_nonce"])
            self.last_ctrl_seq = ctrl_seq
            self.active_challenge = os.urandom(32)
            rn = os.urandom(12)
            resp_aad = (
                protocol._lp(protocol._DOMAIN_NONCE_RESP)
                + self.binding
                + protocol._be64(ctrl_seq)
                + protocol._lp(client_nonce)
            )
            sealed = self.g2c.encrypt(
                rn,
                json.dumps({"next_challenge": base64.b64encode(self.active_challenge).decode("ascii")}).encode("utf-8"),
                resp_aad,
            )
            return {
                "v": 1,
                "op": "nonce",
                "ok": True,
                "lease": self.lease,
                "session_id": self.session_id,
                "ctrl_seq": ctrl_seq,
                "nonce": base64.b64encode(rn).decode("ascii"),
                "ciphertext": base64.b64encode(sealed).decode("ascii"),
            }

        if op == "request":
            assert self.c2g is not None and self.g2c is not None
            seq = msg["seq"]
            if seq <= self.last_seq:
                return {"v": 1, "op": "request", "ok": False, "code": "replay"}
            req_aad = protocol._lp(protocol._DOMAIN_REQ_AAD) + self.binding + protocol._be64(seq)
            plain = self.c2g.decrypt(base64.b64decode(msg["nonce"]), base64.b64decode(msg["ciphertext"]), req_aad)
            inner = json.loads(plain.decode("utf-8"))
            grant = inner["grant"]
            gc = base64.b64decode(grant["guest_challenge"])
            if not hmac.compare_digest(gc, self.active_challenge):
                return {"v": 1, "op": "request", "ok": False, "code": "replay"}
            self.last_seq = seq
            self.active_challenge = os.urandom(32)

            action = grant["operation"]
            value = inner["value"]
            reply: dict[str, Any] = {
                "next_challenge": base64.b64encode(self.active_challenge).decode("ascii"),
            }
            if action == "search":
                reply["ok"] = True
                reply["revision"] = self.revision
                reply["ids"] = self.query_to_handles.get(value, [])
            elif action == "read":
                if value in self.handles:
                    reply["ok"] = True
                    reply["revision"] = self.revision
                    reply["body"] = base64.b64encode(self.handles[value]).decode("ascii")
                else:
                    reply["ok"] = False
                    reply["code"] = "stale_handle"
            else:
                reply["ok"] = False
                reply["code"] = "invalid_request"

            rn = os.urandom(12)
            resp_aad = (
                protocol._lp(protocol._DOMAIN_RESP_AAD)
                + self.binding
                + protocol._be64(seq)
                + protocol._lp(bytes.fromhex(grant["request_digest"]))
                + protocol._lp(base64.b64decode(grant["request_nonce"]))
            )
            sealed = self.g2c.encrypt(rn, json.dumps(reply).encode("utf-8"), resp_aad)
            return {
                "v": 1,
                "op": "request",
                "ok": True,
                "lease": self.lease,
                "session_id": self.session_id,
                "seq": seq,
                "nonce": base64.b64encode(rn).decode("ascii"),
                "ciphertext": base64.b64encode(sealed).decode("ascii"),
            }

        return {"v": 1, "op": str(op), "ok": False, "code": "invalid_request"}

    def _finish_open(self, op: str) -> dict[str, Any]:
        assert self.g2c is not None
        if hashlib.sha256(bytes(self.pending_ct)).digest() != self.expected_ct_hash:
            return {"v": 1, "op": op, "ok": False, "code": "snapshot_error"}
        self.active_challenge = os.urandom(32)
        rn = os.urandom(12)
        ack_aad = protocol._lp(protocol._DOMAIN_OPEN_ACK) + self.binding + protocol._lp(self.expected_ct_hash)
        sealed = self.g2c.encrypt(
            rn,
            json.dumps({"next_challenge": base64.b64encode(self.active_challenge).decode("ascii")}).encode("utf-8"),
            ack_aad,
        )
        self.state = "ready"
        return {
            "v": 1,
            "op": op,
            "ok": True,
            "done": True,
            "nonce": base64.b64encode(rn).decode("ascii"),
            "ciphertext": base64.b64encode(sealed).decode("ascii"),
        }


class SessionUnitTests(unittest.TestCase):
    def setUp(self) -> None:
        self.signing_key = Ed25519PrivateKey.generate()
        self.vault_key = os.urandom(32)
        self.ciphertext = b"synthetic-sealed-ciphertext-" * 500
        self.notes = {"q_alpha": b"# Alpha Note\n\nsecret body\n"}

    def _make_wrap(self, calls: list[bytes | None] | None = None) -> protocol.WrapFn:
        def wrap(document: bytes, secret: bytes | None) -> bytes:
            if calls is not None:
                calls.append(secret)
            pub_der = _extract_pub_from_test_doc(document)
            payload = self.vault_key if secret is None else secret
            return _wrap_test_oaep(pub_der, payload)

        return wrap

    def test_validation_and_state_guards(self) -> None:
        with self.assertRaises(ValueError):
            protocol.Session("../bad", "r1", "run1", 1, self.signing_key)
        with self.assertRaises(ValueError):
            protocol.Session("alpha", "r1", "run1", True, self.signing_key)  # type: ignore[arg-type]
        with self.assertRaises(ValueError):
            protocol.Session("alpha", "r1", "run1", -1, self.signing_key)
        with self.assertRaises(TypeError):
            protocol.Session("alpha", "r1", "run1", 1, "not-a-key")  # type: ignore[arg-type]

        sess = protocol.Session("alpha", "r1", "run1", 1, self.signing_key)
        with self.assertRaises(protocol.StateError):
            sess.request(lambda m: m, "u1", "search", "q", lambda: None)

    def test_authorization_enforced_at_every_start_and_request_checkpoint(self) -> None:
        for fail_on_call in range(1, 6):
            with self.subTest(start_fail_checkpoint=fail_on_call):
                guest = FakeGuest("alpha", self.signing_key.public_key(), self.vault_key, self.notes)
                sess = protocol.Session("alpha", "r1", "run1", 1, self.signing_key)
                wrap_calls: list[bytes | None] = []
                exchange_calls = 0
                auth_calls = 0

                def exchange(msg: dict[str, Any], guest=guest) -> dict[str, Any]:
                    nonlocal exchange_calls
                    exchange_calls += 1
                    return guest.exchange(msg)

                def authorize(fail_on_call=fail_on_call) -> None:
                    nonlocal auth_calls
                    auth_calls += 1
                    if auth_calls == fail_on_call:
                        raise PermissionError("revoked")

                with self.assertRaises(PermissionError):
                    sess.start(exchange, _verify_test_attest(), self._make_wrap(wrap_calls), self.ciphertext, authorize)
                self.assertFalse(sess.ready)
                if fail_on_call == 1:
                    self.assertEqual(exchange_calls, 0)
                if fail_on_call <= 3:
                    self.assertNotIn(None, wrap_calls)

        guest = FakeGuest("alpha", self.signing_key.public_key(), self.vault_key, self.notes)
        sess = protocol.Session("alpha", "r1", "run1", 1, self.signing_key)
        sess.start(guest.exchange, _verify_test_attest(), self._make_wrap(), self.ciphertext, lambda: None)

        req_auth_calls = 0

        def revoke_after_send() -> None:
            nonlocal req_auth_calls
            req_auth_calls += 1
            if req_auth_calls == 2:
                raise PermissionError("revoked in flight")

        with self.assertRaises(PermissionError):
            sess.request(guest.exchange, "u1", "search", "q_alpha", revoke_after_send)
        self.assertEqual(req_auth_calls, 2)

    def test_tampered_proof_blocks_vault_key_wrap(self) -> None:
        guest = FakeGuest("alpha", self.signing_key.public_key(), self.vault_key, self.notes)
        sess = protocol.Session("alpha", "r1", "run1", 1, self.signing_key)
        wrap_calls: list[bytes | None] = []

        def tamper_proof_exchange(msg: dict[str, Any]) -> dict[str, Any]:
            resp = guest.exchange(msg)
            if msg.get("op") == "challenge" and resp.get("ok") is True:
                bad = bytearray(base64.b64decode(resp["proof"]))
                bad[0] ^= 0xFF
                resp["proof"] = base64.b64encode(bytes(bad)).decode("ascii")
            return resp

        with self.assertRaises(protocol.AuthenticationError):
            sess.start(tamper_proof_exchange, _verify_test_attest(), self._make_wrap(wrap_calls), self.ciphertext, lambda: None)
        self.assertEqual(len(wrap_calls), 1)
        self.assertIsNotNone(wrap_calls[0])

    def test_duplicate_start_and_concurrent_requests(self) -> None:
        guest = FakeGuest("alpha", self.signing_key.public_key(), self.vault_key, self.notes)
        sess = protocol.Session("alpha", "r1", "run1", 1, self.signing_key, chunk_size=2048)

        results: list[str] = []
        barrier = threading.Barrier(4)

        def try_start() -> None:
            barrier.wait()
            try:
                sess.start(guest.exchange, _verify_test_attest(), self._make_wrap(), self.ciphertext, lambda: None)
                results.append("ok")
            except protocol.StateError:
                results.append("state_err")

        threads = [threading.Thread(target=try_start) for _ in range(4)]
        for t in threads:
            t.start()
        for t in threads:
            t.join()
        self.assertEqual(results.count("ok"), 1)
        self.assertEqual(results.count("state_err"), 3)

        bodies: list[bytes] = []
        errors: list[Exception] = []
        req_barrier = threading.Barrier(4)

        def worker() -> None:
            req_barrier.wait()
            try:
                for _ in range(5):
                    ids = sess.request(guest.exchange, "u1", "search", "q_alpha", lambda: None)
                    assert isinstance(ids, list) and len(ids) == 1
                    body = sess.request(guest.exchange, "u1", "read", ids[0], lambda: None)
                    assert isinstance(body, bytes)
                    bodies.append(body)
            except Exception as exc:  # noqa: BLE001 - collect thread failures for the test
                errors.append(exc)

        rthreads = [threading.Thread(target=worker) for _ in range(4)]
        for t in rthreads:
            t.start()
        for t in rthreads:
            t.join()
        self.assertEqual(errors, [])
        self.assertEqual(len(bodies), 20)
        self.assertTrue(all(b == self.notes["q_alpha"] for b in bodies))
        self.assertEqual(sess.sequence, 40)

    def test_stale_reply_rejection_and_nonce_recovery(self) -> None:
        guest = FakeGuest("alpha", self.signing_key.public_key(), self.vault_key, self.notes)
        sess = protocol.Session("alpha", "r1", "run1", 1, self.signing_key)
        sess.start(guest.exchange, _verify_test_attest(), self._make_wrap(), self.ciphertext, lambda: None)

        captured_reply: dict[str, Any] = {}

        def capture_exchange(msg: dict[str, Any]) -> dict[str, Any]:
            resp = guest.exchange(msg)
            captured_reply.clear()
            captured_reply.update(resp)
            return resp

        ids = sess.request(capture_exchange, "u1", "search", "q_alpha", lambda: None)
        self.assertEqual(ids, ["n_0000"])

        with self.assertRaises(protocol.StaleReplyError):
            sess.request(lambda _msg: dict(captured_reply), "u1", "search", "q_alpha", lambda: None)

        def tamper_reply_exchange(msg: dict[str, Any]) -> dict[str, Any]:
            resp = guest.exchange(msg)
            if msg.get("op") == "request" and resp.get("ok") is True:
                ct = bytearray(base64.b64decode(resp["ciphertext"]))
                ct[-1] ^= 0x01
                resp["ciphertext"] = base64.b64encode(bytes(ct)).decode("ascii")
            return resp

        with self.assertRaises(protocol.StaleReplyError):
            sess.request(tamper_reply_exchange, "u1", "search", "q_alpha", lambda: None)

        ids_after = sess.request(guest.exchange, "u1", "search", "q_alpha", lambda: None)
        self.assertEqual(ids_after, ["n_0000"])

    def test_driver_deadline_rejects_expired_reply(self) -> None:
        now = [1700000000.0]
        guest = FakeGuest("alpha", self.signing_key.public_key(), self.vault_key, self.notes)
        sess = protocol.Session("alpha", "r1", "run1", 1, self.signing_key, grant_ttl=5.0, clock=lambda: now[0])
        sess.start(guest.exchange, _verify_test_attest(), self._make_wrap(), self.ciphertext, lambda: None)

        def slow_exchange(msg: dict[str, Any]) -> dict[str, Any]:
            resp = guest.exchange(msg)
            now[0] += 6.0
            return resp

        with self.assertRaises(protocol.GrantExpiredError):
            sess.request(slow_exchange, "u1", "search", "q_alpha", lambda: None)

    def test_stale_handle_raises_typed_error_and_preserves_session(self) -> None:
        guest = FakeGuest("alpha", self.signing_key.public_key(), self.vault_key, self.notes)
        sess = protocol.Session("alpha", "r1", "run1", 1, self.signing_key)
        sess.start(guest.exchange, _verify_test_attest(), self._make_wrap(), self.ciphertext, lambda: None)

        with self.assertRaises(protocol.StaleHandleError):
            sess.request(guest.exchange, "u1", "read", "n_stale_from_old_reader", lambda: None)

        ids = sess.request(guest.exchange, "u1", "search", "q_alpha", lambda: None)
        self.assertEqual(ids, ["n_0000"])


class RealGuestDockerInteropTests(unittest.TestCase):
    """End-to-end tests driving the real static Linux ARM64 cloudguest binary from Python."""

    tmp_dir: tempfile.TemporaryDirectory[str]
    image_tag: str
    pub_alpha_r1: Path
    pub_alpha_r2: Path
    pub_beta_r1: Path

    @classmethod
    def setUpClass(cls) -> None:
        if shutil.which("docker") is None:
            raise unittest.SkipTest("docker unavailable")
        if subprocess.run(["docker", "info"], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL).returncode != 0:
            raise unittest.SkipTest("docker daemon unavailable")

        cls.tmp_dir = tempfile.TemporaryDirectory(prefix="cloudproto-py-interop-")
        root = Path(cls.tmp_dir.name)

        rzm_cli = root / "rzm-cli"
        subprocess.run(
            ["go", "build", "-mod=vendor", "-tags", "fts5", "-o", str(rzm_cli), "."],
            cwd=REPO_ROOT,
            check=True,
        )
        cloudpublish = root / "cloudpublish"
        subprocess.run(
            ["go", "build", "-mod=vendor", "-tags", "fts5", "-o", str(cloudpublish), "./tools/cloudproto/cmd/cloudpublish"],
            cwd=REPO_ROOT,
            check=True,
        )

        cls.pub_alpha_r1 = root / "alpha-r1"
        cls.pub_alpha_r2 = root / "alpha-r2"
        cls.pub_beta_r1 = root / "beta-r1"
        for vault, rev, count, out in [
            ("alpha", "r1", "16", cls.pub_alpha_r1),
            ("alpha", "r2", "8", cls.pub_alpha_r2),
            ("beta", "r1", "8", cls.pub_beta_r1),
        ]:
            subprocess.run(
                [str(cloudpublish), "--cli", str(rzm_cli), "--vault", vault, "--revision", rev, "--count", count, "--out", str(out)],
                check=True,
            )

        guest_bin = root / "cloudguest"
        rec_bin = root / "testrecipient"
        subprocess.run(
            [str(REPO_ROOT / "tools/cloudproto/cmd/cloudguest/build.sh"), "--test-recipient", str(rec_bin), str(guest_bin)],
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
        cls.image_tag = f"rhizome-cloudproto-py-interop:{time.time_ns()}"
        subprocess.run(
            ["docker", "build", "--platform", "linux/arm64", "-q", "-t", cls.image_tag, str(docker_ctx)],
            check=True,
            stdout=subprocess.DEVNULL,
        )

    @classmethod
    def tearDownClass(cls) -> None:
        if hasattr(cls, "image_tag"):
            subprocess.run(["docker", "image", "rm", "-f", cls.image_tag], check=False, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
        if hasattr(cls, "tmp_dir"):
            cls.tmp_dir.cleanup()

    def _spawn_guest(self, vault: str, issuer_hex: str) -> subprocess.Popen[bytes]:
        return subprocess.Popen(
            [
                "docker", "run", "--rm", "-i", "--platform", "linux/arm64",
                "--read-only", "--network=none",
                "--memory=512m", "--memory-swap=512m",
                "--tmpfs", "/tmp:rw,noexec,nosuid,size=128m",
                "-e", "TMPDIR=/tmp",
                self.image_tag,
                "--vault", vault,
                "--issuer", issuer_hex,
            ],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )

    def _pipe_exchange(
        self,
        proc: subprocess.Popen[bytes],
        captured: list[bytes] | None = None,
    ) -> protocol.ExchangeFn:
        assert proc.stdin is not None and proc.stdout is not None
        io_lock = threading.Lock()

        def exchange(msg: dict[str, Any]) -> dict[str, Any]:
            raw = (json.dumps(msg, separators=(",", ":")) + "\n").encode("utf-8")
            with io_lock:
                if captured is not None:
                    captured.append(raw)
                proc.stdin.write(raw)
                proc.stdin.flush()
                reply_line = proc.stdout.readline()
                if not reply_line:
                    raise protocol.ProtocolError("guest closed stdout unexpectedly")
                if captured is not None:
                    captured.append(reply_line)
                return json.loads(reply_line.decode("utf-8"))

        return exchange

    def _close_guest(self, proc: subprocess.Popen[bytes]) -> bytes:
        assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None
        proc.stdin.close()
        stderr = proc.stderr.read()
        proc.stdout.close()
        proc.stderr.close()
        proc.wait(timeout=15)
        return stderr

    def test_4000_note_driver_relay_and_guest(self):
        import socket
        from unittest.mock import Mock, patch

        import test_mailbox_transport as transport
        from driver import Connector, Revision, publish_chunks
        from trials import decode_probes

        vault = transport.VAULT
        root = Path(self.tmp_dir.name)
        out = root / "large"
        subprocess.run(
            [root / "cloudpublish", "--cli", root / "rzm-cli", "--vault", vault,
             "--revision", "r1", "--count", "4000", "--out", out], check=True,
        )
        rev = Revision(vault, "r1", (out / "key.bin").read_bytes(), (out / "ciphertext.bin").read_bytes(),
                       decode_probes(json.loads((out / "probes.json").read_bytes())))
        signer = Ed25519PrivateKey.generate()
        guest = self._spawn_guest(vault, protocol.issuer_public_key_hex(signer))
        self.addCleanup(self._close_guest, guest)

        relay = transport.MailboxTransportIntegrationTests()
        relay.setUpClass()
        self.addCleanup(relay.tearDownClass)
        relay.setUp()
        self.addCleanup(relay.tearDown)
        box = relay._new_mailbox(timeout_s=30)
        publish_chunks(box, rev.ciphertext)
        box.reset()

        sock_dir = tempfile.TemporaryDirectory(dir="/tmp")
        self.addCleanup(sock_dir.cleanup)
        path = str(Path(sock_dir.name) / "reader.sock")
        server = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        self.addCleanup(server.close)
        server.bind(path)
        server.settimeout(15)
        server.listen(1)

        def bridge():
            conn, _ = server.accept()
            with conn, conn.makefile("rb") as stream:
                for request in stream:
                    guest.stdin.write(request)
                    guest.stdin.flush()
                    reply = guest.stdout.readline()
                    if not reply:
                        return
                    conn.sendall(reply)

        thread = threading.Thread(target=bridge, daemon=True)
        thread.start()
        process = relay._start_relay(socket_path=path)
        key = Mock()
        key.wrap.side_effect = lambda doc, secret: _wrap_test_oaep(
            _extract_pub_from_test_doc(doc), rev.key if secret is None else secret)
        events = []
        connector = Connector("rzm-123456789abc", signer, lambda: None,
                              lambda event, **fields: events.append(fields))
        connector.targets[vault] = (rev, box, {}, key)
        verify = _verify_test_attest()
        with patch("attest.verify", lambda n, d, k, m: verify(n, d, k)):
            channel = connector(vault, 1, lambda: None)
        self.assertEqual(events[0]["relay_object_bytes"], len(rev.ciphertext))
        self.assertGreater(events[0]["guest_open_ms"], 0)
        self.assertGreater(events[0]["reader_peak_rss_at_open_kib"], 0)
        self.assertGreater(box.metrics.substituted_refs, 1)
        fetched = box.metrics.relay_object_bytes
        for i in [0, 3999]:
            probe = rev.probes[i]
            ids = channel.request("u1", "search", probe.query, lambda: None)
            self.assertEqual(len(ids), 1)
            self.assertEqual(channel.request("u2", "read", ids[0], lambda: None), probe.body)
        self.assertTrue(all(e["ms"] >= 0 for e in events[1:]))
        self.assertEqual(box.metrics.relay_object_bytes, fetched)
        self.assertFalse(relay.mock_s3.forbidden_ops)
        process.terminate()
        process.communicate(timeout=5)
        thread.join(timeout=5)
        self.assertFalse(thread.is_alive())

    def test_real_static_arm64_guest_full_lifecycle_chunked_and_canary_scan(self) -> None:
        signing_key = Ed25519PrivateKey.generate()
        key_a1 = (self.pub_alpha_r1 / "key.bin").read_bytes()
        ct_a1 = (self.pub_alpha_r1 / "ciphertext.bin").read_bytes()
        probes_a1 = json.loads((self.pub_alpha_r1 / "probes.json").read_text(encoding="utf-8"))
        probes_b1 = json.loads((self.pub_beta_r1 / "probes.json").read_text(encoding="utf-8"))

        proc = self._spawn_guest("alpha", protocol.issuer_public_key_hex(signing_key))
        captured: list[bytes] = []
        exchange = self._pipe_exchange(proc, captured)
        seen_recipients: set[bytes] = set()

        def wrap(document: bytes, secret: bytes | None) -> bytes:
            pub_der = _extract_pub_from_test_doc(document)
            return _wrap_test_oaep(pub_der, key_a1 if secret is None else secret)

        try:
            sess = protocol.Session("alpha", "r1", "py-run-1", 1, signing_key, chunk_size=16384)
            sess.start(exchange, _verify_test_attest(seen_recipients), wrap, ct_a1, lambda: None)

            probe0_query = probes_a1[0]["query"]
            probe0_body = base64.b64decode(probes_a1[0]["body"])
            probe15_query = probes_a1[15]["query"]
            probe15_body = base64.b64decode(probes_a1[15]["body"])

            ids0 = sess.request(exchange, "u1", "search", probe0_query, lambda: None)
            self.assertEqual(len(ids0), 1)
            body0 = sess.request(exchange, "u1", "read", ids0[0], lambda: None)
            self.assertEqual(body0, probe0_body)

            ids15 = sess.request(exchange, "u2", "search", probe15_query, lambda: None)
            self.assertEqual(len(ids15), 1)
            body15 = sess.request(exchange, "u2", "read", ids15[0], lambda: None)
            self.assertEqual(body15, probe15_body)

            multi = sess.request(exchange, "u1", "search", "Sentinel", lambda: None)
            self.assertEqual(len(multi), 16)

            cross = sess.request(exchange, "u1", "search", probes_b1[0]["query"], lambda: None)
            self.assertEqual(cross, [])

            errors: list[Exception] = []
            barrier = threading.Barrier(4)

            def warm_worker(idx: int) -> None:
                barrier.wait()
                try:
                    q = probes_a1[idx]["query"]
                    want = base64.b64decode(probes_a1[idx]["body"])
                    found = sess.request(exchange, f"u{idx}", "search", q, lambda: None)
                    assert isinstance(found, list) and len(found) == 1
                    got = sess.request(exchange, f"u{idx}", "read", found[0], lambda: None)
                    assert got == want
                except Exception as exc:  # noqa: BLE001 - collect thread failures for the test
                    errors.append(exc)

            threads = [threading.Thread(target=warm_worker, args=(i,)) for i in range(4)]
            for t in threads:
                t.start()
            for t in threads:
                t.join()
            self.assertEqual(errors, [])

            req_lines = [line for line in captured if b'"op":"request"' in line and b'"ok":' not in line]
            self.assertTrue(len(req_lines) > 0)
            replay_reply = exchange(json.loads(req_lines[0].decode("utf-8")))
            self.assertEqual(replay_reply.get("ok"), False)
            self.assertEqual(replay_reply.get("code"), "replay")

            canaries = [
                probe0_query.encode("utf-8"),
                probe15_query.encode("utf-8"),
                b"Synthetic Note 00000",
                ids0[0].encode("utf-8"),
                b'"u1"',
                b'"u2"',
            ]
            for frame in captured:
                for canary in canaries:
                    self.assertNotIn(canary, frame)
        finally:
            stderr = self._close_guest(proc)
        self.assertEqual(stderr, b"")

    def test_real_guest_swapped_revision_stale_handle_expired_grant_and_impersonation(self) -> None:
        signing_key = Ed25519PrivateKey.generate()
        key_a1 = (self.pub_alpha_r1 / "key.bin").read_bytes()
        ct_a1 = (self.pub_alpha_r1 / "ciphertext.bin").read_bytes()
        ct_a2 = (self.pub_alpha_r2 / "ciphertext.bin").read_bytes()
        probes_a1 = json.loads((self.pub_alpha_r1 / "probes.json").read_text(encoding="utf-8"))

        def wrap_a1(document: bytes, secret: bytes | None) -> bytes:
            pub_der = _extract_pub_from_test_doc(document)
            return _wrap_test_oaep(pub_der, key_a1 if secret is None else secret)

        proc_swap = self._spawn_guest("alpha", protocol.issuer_public_key_hex(signing_key))
        try:
            sess_swap = protocol.Session("alpha", "r1", "py-run-swap", 1, signing_key)
            with self.assertRaises(protocol.GuestError) as ctx:
                sess_swap.start(self._pipe_exchange(proc_swap), _verify_test_attest(), wrap_a1, ct_a2, lambda: None)
            self.assertEqual(ctx.exception.code, "snapshot_error")
        finally:
            self._close_guest(proc_swap)

        proc_a = self._spawn_guest("alpha", protocol.issuer_public_key_hex(signing_key))
        proc_b = self._spawn_guest("alpha", protocol.issuer_public_key_hex(signing_key))
        try:
            ex_a = self._pipe_exchange(proc_a)
            ex_b = self._pipe_exchange(proc_b)
            wrap_calls: list[bytes | None] = []

            def tracking_wrap(document: bytes, secret: bytes | None) -> bytes:
                wrap_calls.append(secret)
                return wrap_a1(document, secret)

            def split_exchange(msg: dict[str, Any]) -> dict[str, Any]:
                if msg.get("op") == "attest":
                    resp_a = ex_a(msg)
                    ex_b(msg)
                    return resp_a
                return ex_b(msg)

            sess_imp = protocol.Session("alpha", "r1", "py-run-imp", 1, signing_key)
            with self.assertRaises(protocol.ProtocolError):
                sess_imp.start(split_exchange, _verify_test_attest(), tracking_wrap, ct_a1, lambda: None)
            self.assertNotIn(None, wrap_calls)
        finally:
            self._close_guest(proc_a)
            self._close_guest(proc_b)

        proc1 = self._spawn_guest("alpha", protocol.issuer_public_key_hex(signing_key))
        proc2 = self._spawn_guest("alpha", protocol.issuer_public_key_hex(signing_key))
        try:
            ex1 = self._pipe_exchange(proc1)
            ex2 = self._pipe_exchange(proc2)

            sess1 = protocol.Session("alpha", "r1", "py-run-stale", 1, signing_key)
            sess1.start(ex1, _verify_test_attest(), wrap_a1, ct_a1, lambda: None)
            old_handles = sess1.request(ex1, "u1", "search", probes_a1[0]["query"], lambda: None)
            self.assertEqual(len(old_handles), 1)

            fake_clock = [time.time()]
            sess2 = protocol.Session("alpha", "r1", "py-run-stale", 2, signing_key, clock=lambda: fake_clock[0])
            sess2.start(ex2, _verify_test_attest(), wrap_a1, ct_a1, lambda: None)

            with self.assertRaises(protocol.StaleHandleError):
                sess2.request(ex2, "u1", "read", old_handles[0], lambda: None)

            fake_clock[0] = time.time() - 120.0
            with self.assertRaises(protocol.GrantExpiredError):
                sess2.request(ex2, "u1", "search", probes_a1[0]["query"], lambda: None)

            fake_clock[0] = time.time()
            fresh_handles = sess2.request(ex2, "u1", "search", probes_a1[0]["query"], lambda: None)
            self.assertEqual(len(fresh_handles), 1)
            self.assertNotEqual(fresh_handles[0], old_handles[0])
            got_body = sess2.request(ex2, "u1", "read", fresh_handles[0], lambda: None)
            self.assertEqual(got_body, base64.b64decode(probes_a1[0]["body"]))
        finally:
            self._close_guest(proc1)
            self._close_guest(proc2)


if __name__ == "__main__":
    unittest.main()
