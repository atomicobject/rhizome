"""Unit, malicious-relay, concurrency/cancel, and real Docker scratch interop tests for warm_protocol."""

from __future__ import annotations

import base64
import hashlib
import json
import os
import shutil
import subprocess
import sys
import tempfile
import threading
import time
import unittest
from collections.abc import Callable
from contextlib import suppress
from pathlib import Path
from typing import Any, BinaryIO

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import padding, rsa
from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from cryptography.hazmat.primitives.ciphers.aead import AESGCM

_THIS_DIR = str(Path(__file__).resolve().parent)
if _THIS_DIR not in sys.path:
    sys.path.insert(0, _THIS_DIR)

import protocol
import warm_protocol
import warm_protocol_fixture

REPO_ROOT = Path(__file__).resolve().parents[3]


def _make_pipe_pair() -> tuple[tuple[BinaryIO, BinaryIO], tuple[BinaryIO, BinaryIO]]:
    """Return ((client_r, client_w), (guest_r, guest_w)) backed by OS pipes."""
    c2g_r, c2g_w = os.pipe()
    g2c_r, g2c_w = os.pipe()
    client_r = os.fdopen(g2c_r, "rb", buffering=0)
    client_w = os.fdopen(c2g_w, "wb", buffering=0)
    guest_r = os.fdopen(c2g_r, "rb", buffering=0)
    guest_w = os.fdopen(g2c_w, "wb", buffering=0)
    return (client_r, client_w), (guest_r, guest_w)


class FakePooledGuest:
    """In-process Python v2 pooled guest over OS pipes for deterministic unit tests."""

    def __init__(
        self,
        guest_r: BinaryIO,
        guest_w: BinaryIO,
        issuer_pub: Any,
        vault_key: bytes,
        notes: dict[str, bytes],
        *,
        tamper_proof: bool = False,
        swap_attest_pub: bool = False,
        tamper_reply_seq: int | None = None,
        duplicate_reply_seq: int | None = None,
        reorder_pair: tuple[int, int] | None = None,
        before_exec: Callable[[int, str, str, threading.Event], None] | None = None,
    ) -> None:
        self._r = guest_r
        self._w = guest_w
        self._w_lock = threading.Lock()
        self._issuer_pub = issuer_pub
        self._vault_key = vault_key
        self._handles = {f"n_{i:04d}": body for i, body in enumerate(notes.values())}
        self._query_to_handles = {q: [f"n_{i:04d}"] for i, q in enumerate(notes.keys())}
        self._tamper_proof = tamper_proof
        self._swap_attest_pub = swap_attest_pub
        self._tamper_reply_seq = tamper_reply_seq
        self._duplicate_reply_seq = duplicate_reply_seq
        self._reorder_pair = reorder_pair
        self._before_exec = before_exec

        self.rsa_priv = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        self.pub_der = self.rsa_priv.public_key().public_bytes(
            encoding=serialization.Encoding.DER,
            format=serialization.PublicFormat.SubjectPublicKeyInfo,
        )
        self.pub_hash = hashlib.sha256(self.pub_der).digest()
        self.assign_challenge = os.urandom(32)

        self.bound_run = ""
        self.bound_vault = ""
        self.revision = ""
        self.lease = ""
        self.session_id = ""
        self.binding = b""
        self.c2g: AESGCM | None = None
        self.g2c: AESGCM | None = None
        self.c2g_iv = b""
        self.g2c_iv = b""
        self.session_nonce = b""
        self.seen_seqs: set[int] = set()
        self.last_cancel_seq = 0
        self.cancel_events: dict[int, threading.Event] = {}
        self.cancel_lock = threading.Lock()
        self.held_reply_lock = threading.Lock()
        self.held_reply: bytes | None = None
        self.reorder_ready = threading.Event()

        self._thread = threading.Thread(target=self._serve, name="fake-pooled-guest", daemon=True)
        self._thread.start()

    def _send(self, obj: dict[str, Any]) -> None:
        with self._w_lock:
            warm_protocol.write_json_frame(self._w, obj)

    def _serve(self) -> None:
        try:
            self._send({
                "v": 2,
                "op": "hello",
                "ok": True,
                "fingerprint": self.pub_hash.hex(),
                "challenge": self.assign_challenge.hex(),
            })

            assign = warm_protocol.read_json_frame(self._r, max_bytes=warm_protocol.MAX_CONTROL_FRAME_BYTES)
            assert assign["op"] == "assign"
            self.bound_run = assign["run"]
            self.bound_vault = assign["vault"]
            self.revision = assign["revision"]
            self.lease = assign["lease"]
            self.session_id = assign["session_id"]
            self.binding = warm_protocol.PooledGuest._encode_binding(
                self.bound_run, self.bound_vault, self.revision, self.lease, assign["generation"], self.session_id,
            )
            attest_nonce = base64.b64decode(assign["attest_nonce"])
            tr_assign = (
                warm_protocol._lp(warm_protocol._DOMAIN_ASSIGN_V2)
                + self.binding
                + warm_protocol._lp(self.pub_hash)
                + warm_protocol._lp(self.assign_challenge)
                + warm_protocol._lp(attest_nonce)
            )
            self._issuer_pub.verify(base64.b64decode(assign["signature"]), tr_assign)

            pub_out = self.pub_der
            if self._swap_attest_pub:
                other = rsa.generate_private_key(public_exponent=65537, key_size=2048)
                pub_out = other.public_key().public_bytes(
                    encoding=serialization.Encoding.DER,
                    format=serialization.PublicFormat.SubjectPublicKeyInfo,
                )
            doc = json.dumps({
                "test_only": True,
                "pooled": True,
                "nonce": assign["attest_nonce"],
                "public_key": base64.b64encode(pub_out).decode("ascii"),
                "run": self.bound_run,
                "vault": self.bound_vault,
                "pcr16": warm_protocol_fixture.expected_pcr16(self.bound_run, self.bound_vault),
                "pcr16_locked": True,
            }).encode("utf-8")
            self._send({
                "v": 2,
                "op": "assign",
                "ok": True,
                "document": base64.b64encode(doc).decode("ascii"),
                "public_key": base64.b64encode(pub_out).decode("ascii"),
            })

            chal = warm_protocol.read_json_frame(self._r, max_bytes=warm_protocol.MAX_CONTROL_FRAME_BYTES)
            assert chal["op"] == "challenge"
            env = base64.b64decode(chal["envelope"])
            chal_env_hash = hashlib.sha256(env).digest()
            tr_chal = (
                warm_protocol._lp(warm_protocol._DOMAIN_CHALLENGE_V2)
                + self.binding
                + warm_protocol._lp(self.pub_hash)
                + warm_protocol._lp(self.assign_challenge)
                + warm_protocol._lp(attest_nonce)
                + warm_protocol._lp(chal_env_hash)
            )
            self._issuer_pub.verify(base64.b64decode(chal["signature"]), tr_chal)
            secret = self.rsa_priv.decrypt(
                env,
                padding.OAEP(
                    mgf=padding.MGF1(algorithm=hashes.SHA256()),
                    algorithm=hashes.SHA256(),
                    label=warm_protocol_fixture.TEST_ENVELOPE_LABEL,
                ),
            )
            chal_trans_hash = hashlib.sha256(tr_chal).digest()
            proof_key, c2g_k, g2c_k, self.c2g_iv, self.g2c_iv = warm_protocol._derive_keys_v2(secret, chal_trans_hash)
            self.c2g = AESGCM(c2g_k)
            self.g2c = AESGCM(g2c_k)
            handshake_nonce = os.urandom(32)
            proof = bytearray(warm_protocol._compute_proof_v2(proof_key, chal_trans_hash, handshake_nonce))
            if self._tamper_proof:
                proof[0] ^= 0xFF
            self._send({
                "v": 2,
                "op": "challenge",
                "ok": True,
                "proof": base64.b64encode(bytes(proof)).decode("ascii"),
                "guest_challenge": base64.b64encode(handshake_nonce).decode("ascii"),
            })

            open_msg = warm_protocol.read_json_frame(self._r, max_bytes=warm_protocol.MAX_CONTROL_FRAME_BYTES)
            assert open_msg["op"] == "open"
            raw_ct = warm_protocol.read_frame(self._r, max_bytes=warm_protocol.MAX_CIPHERTEXT_BYTES)
            ct_hash = hashlib.sha256(raw_ct).digest()
            if ct_hash.hex() != open_msg["ciphertext_sha256"]:
                self._send({"v": 2, "op": "open", "ok": False, "code": "snapshot_error"})
                return

            self.session_nonce = os.urandom(32)
            ack_plain = json.dumps({
                "session_nonce": base64.b64encode(self.session_nonce).decode("ascii"),
                "open_ms": 1.25,
                "peak_rss_kib": 4096,
            }).encode("utf-8")
            ack_aad = (
                warm_protocol._lp(warm_protocol._DOMAIN_OPEN_ACK_V2)
                + self.binding
                + warm_protocol._lp(ct_hash)
                + warm_protocol._lp(handshake_nonce)
            )
            ack_ct = self.g2c.encrypt(
                warm_protocol._derive_nonce_v2(self.g2c_iv, warm_protocol._DIR_G2C_REPLY, 0),
                ack_plain,
                ack_aad,
            )
            self._send({
                "v": 2,
                "op": "open",
                "ok": True,
                "done": True,
                "ciphertext": base64.b64encode(ack_ct).decode("ascii"),
            })

            workers: list[threading.Thread] = []
            while True:
                msg = warm_protocol.read_json_frame(self._r, max_bytes=warm_protocol.MAX_CONTROL_FRAME_BYTES)
                op = msg.get("op")
                if op == "cancel":
                    cseq = msg["cancel_seq"]
                    assert cseq > self.last_cancel_seq
                    self.last_cancel_seq = cseq
                    caad = warm_protocol._lp(warm_protocol._DOMAIN_CANCEL_AAD_V2) + self.binding + warm_protocol._be64(cseq)
                    cplain = self.c2g.decrypt(
                        warm_protocol._derive_nonce_v2(self.c2g_iv, warm_protocol._DIR_C2G_CANCEL, cseq),
                        base64.b64decode(msg["ciphertext"]),
                        caad,
                    )
                    target = json.loads(cplain.decode("utf-8"))["target_seq"]
                    with self.cancel_lock:
                        ev = self.cancel_events.get(target)
                    if ev is not None:
                        ev.set()
                    continue

                if op != "request":
                    self._send({"v": 2, "op": str(op), "ok": False, "code": "invalid_state"})
                    return

                seq = msg["seq"]
                if seq in self.seen_seqs:
                    self._send({"v": 2, "op": "request", "ok": False, "seq": seq, "code": "replay"})
                    return
                self.seen_seqs.add(seq)
                req_aad = warm_protocol._lp(warm_protocol._DOMAIN_REQ_AAD_V2) + self.binding + warm_protocol._be64(seq)
                plain = self.c2g.decrypt(
                    warm_protocol._derive_nonce_v2(self.c2g_iv, warm_protocol._DIR_C2G_REQ, seq),
                    base64.b64decode(msg["ciphertext"]),
                    req_aad,
                )
                inner = json.loads(plain.decode("utf-8"))
                cancel_ev = threading.Event()
                with self.cancel_lock:
                    self.cancel_events[seq] = cancel_ev
                t = threading.Thread(target=self._run_worker, args=(seq, inner, cancel_ev), daemon=True)
                t.start()
                workers.append(t)
        except (protocol.ProtocolError, OSError, ValueError):
            return
        finally:
            for s in (self._w, self._r):
                with suppress(OSError, ValueError):
                    s.close()

    def _run_worker(self, seq: int, inner: dict[str, Any], cancel_ev: threading.Event) -> None:
        assert self.g2c is not None
        grant = inner["grant"]
        op = grant["operation"]
        value = inner["value"]
        try:
            if self._before_exec is not None:
                self._before_exec(seq, op, value, cancel_ev)

            if cancel_ev.is_set():
                reply: dict[str, Any] = {"ok": False, "code": "cancelled", "query_ms": 0.1}
            elif op == "search":
                if value == "__invalid_query__":
                    reply = {"ok": False, "code": "invalid_query", "query_ms": 0.1}
                elif value == "__expired__":
                    reply = {"ok": False, "code": "grant_expired", "query_ms": 0.1}
                else:
                    reply = {
                        "ok": True,
                        "revision": self.revision,
                        "ids": self._query_to_handles.get(value, []),
                        "query_ms": 0.2,
                    }
            elif op == "read":
                if value in self._handles:
                    reply = {
                        "ok": True,
                        "revision": self.revision,
                        "body": base64.b64encode(self._handles[value]).decode("ascii"),
                        "query_ms": 0.2,
                    }
                else:
                    reply = {"ok": False, "code": "stale_handle", "query_ms": 0.1}
            else:
                reply = {"ok": False, "code": "invalid_request"}

            resp_aad = (
                warm_protocol._lp(warm_protocol._DOMAIN_RESP_AAD_V2)
                + self.binding
                + warm_protocol._be64(seq)
                + warm_protocol._lp(bytes.fromhex(grant["request_digest"]))
                + warm_protocol._lp(base64.b64decode(grant["request_nonce"]))
            )
            sealed = bytearray(
                self.g2c.encrypt(
                    warm_protocol._derive_nonce_v2(self.g2c_iv, warm_protocol._DIR_G2C_REPLY, seq),
                    json.dumps(reply, separators=(",", ":")).encode("utf-8"),
                    resp_aad,
                )
            )
            if self._tamper_reply_seq == seq:
                sealed[-1] ^= 0x01
            frame = {
                "v": 2,
                "op": "request",
                "ok": True,
                "lease": self.lease,
                "session_id": self.session_id,
                "seq": seq,
                "ciphertext": base64.b64encode(bytes(sealed)).decode("ascii"),
            }
            if self._reorder_pair is not None:
                hold_seq, trigger_seq = self._reorder_pair
                if seq == hold_seq:
                    self.reorder_ready.wait(timeout=5.0)
                    self._send(frame)
                    return
                if seq == trigger_seq:
                    self._send(frame)
                    self.reorder_ready.set()
                    return

            self._send(frame)
            if self._duplicate_reply_seq == seq:
                self._send(frame)
        except (protocol.ProtocolError, OSError, ValueError):
            return
        finally:
            with self.cancel_lock:
                self.cancel_events.pop(seq, None)


class WarmProtocolFixtureTests(unittest.TestCase):
    def _make_doc(
        self,
        priv: rsa.RSAPrivateKey,
        nonce: bytes,
        run: str,
        vault: str,
        overrides: dict[str, Any] | None = None,
    ) -> tuple[bytes, bytes]:
        pub_der = priv.public_key().public_bytes(
            encoding=serialization.Encoding.DER,
            format=serialization.PublicFormat.SubjectPublicKeyInfo,
        )
        payload: dict[str, Any] = {
            "test_only": True,
            "pooled": True,
            "nonce": base64.b64encode(nonce).decode("ascii"),
            "public_key": base64.b64encode(pub_der).decode("ascii"),
            "run": run,
            "vault": vault,
            "pcr16": warm_protocol_fixture.expected_pcr16(run, vault),
            "pcr16_locked": True,
        }
        if overrides:
            payload.update(overrides)
        return json.dumps(payload).encode("utf-8"), pub_der

    def test_fixture_callbacks_enforce_binding_and_two_stage_wrap(self) -> None:
        priv = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        key = os.urandom(32)
        nonce = os.urandom(32)
        doc, pub_der = self._make_doc(priv, nonce, "run-1", "alpha")

        attest, wrap = warm_protocol_fixture.callbacks("run-1", "alpha", key)
        with self.assertRaises(PermissionError):
            wrap(doc, os.urandom(32))

        attest(nonce, doc, pub_der)
        with self.assertRaises(PermissionError):
            wrap(doc, None)  # cannot skip stage 1

        secret = os.urandom(32)
        env1 = wrap(doc, secret)
        got_secret = priv.decrypt(
            env1,
            padding.OAEP(mgf=padding.MGF1(hashes.SHA256()), algorithm=hashes.SHA256(), label=warm_protocol_fixture.TEST_ENVELOPE_LABEL),
        )
        self.assertEqual(got_secret, secret)

        env2 = wrap(doc, None)
        got_key = priv.decrypt(
            env2,
            padding.OAEP(mgf=padding.MGF1(hashes.SHA256()), algorithm=hashes.SHA256(), label=warm_protocol_fixture.TEST_ENVELOPE_LABEL),
        )
        self.assertEqual(got_key, key)

        with self.assertRaises(PermissionError):
            wrap(doc, None)  # no 3rd wrap

    def test_fixture_callbacks_reject_wrong_run_vault_pcr16_or_unlocked(self) -> None:
        priv = rsa.generate_private_key(public_exponent=65537, key_size=2048)
        key = os.urandom(32)
        nonce = os.urandom(32)
        for overrides in [
            {"run": "run-other"},
            {"vault": "beta"},
            {"pcr16": "00" * 48},
            {"pcr16_locked": False},
            {"pooled": False},
            {"nonce": base64.b64encode(os.urandom(32)).decode("ascii")},
        ]:
            with self.subTest(overrides=overrides):
                doc, pub_der = self._make_doc(priv, nonce, "run-1", "alpha", overrides)
                attest, _ = warm_protocol_fixture.callbacks("run-1", "alpha", key)
                with self.assertRaises(protocol.AuthenticationError):
                    attest(nonce, doc, pub_der)


class PooledGuestUnitTests(unittest.TestCase):
    def setUp(self) -> None:
        self.signing_key = Ed25519PrivateKey.generate()
        self.vault_key = os.urandom(32)
        self.ciphertext = b"synthetic-sealed-v2-" * 200
        self.notes = {
            "q_alpha": b"# Alpha\n\nsecret alpha\n",
            "q_beta": b"# Beta\n\nsecret beta\n",
        }

    def _spawn_fake(self, *, clock=None, **kwargs: Any) -> tuple[warm_protocol.PooledGuest, FakePooledGuest]:
        (cr, cw), (gr, gw) = _make_pipe_pair()
        fake = FakePooledGuest(gr, gw, self.signing_key.public_key(), self.vault_key, self.notes, **kwargs)
        guest = warm_protocol.PooledGuest(cr, cw, self.signing_key, clock=clock)
        self.addCleanup(guest.close)
        return guest, fake

    def test_boot_hello_registers_before_start_and_guards_state(self) -> None:
        guest, fake = self._spawn_fake()
        self.assertEqual(len(guest.fingerprint), 64)
        self.assertEqual(len(guest.challenge), 64)
        self.assertEqual(guest.fingerprint, fake.pub_hash.hex())
        self.assertEqual(guest.challenge, fake.assign_challenge.hex())
        self.assertFalse(guest.ready)

        with self.assertRaises(protocol.StateError):
            guest.request("u1", "search", "q_alpha", lambda: None)

        # Caller durably registers (fingerprint, challenge) before start.
        registered = (guest.fingerprint, guest.challenge)
        self.assertEqual(registered, (fake.pub_hash.hex(), fake.assign_challenge.hex()))

        attest, wrap = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest, wrap, lambda: None)
        self.assertTrue(guest.ready)
        self.assertEqual(guest.peak_rss_kib, 4096)
        self.assertEqual(guest.open_ms, 1.25)

        with self.assertRaises(protocol.StateError):
            guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest, wrap, lambda: None)

        ids = guest.request("u1", "search", "q_alpha", lambda: None)
        self.assertEqual(ids, ["n_0000"])
        self.assertEqual(guest.request("u1", "read", ids[0], lambda: None), self.notes["q_alpha"])

        guest.close()
        with self.assertRaises(protocol.StateError):
            guest.request("u1", "search", "q_alpha", lambda: None)

    def test_authorization_checkpoints_during_start_and_isolation_on_request(self) -> None:
        for fail_on in range(1, 7):
            with self.subTest(start_fail_on=fail_on):
                guest, _ = self._spawn_fake()
                base_attest, base_wrap = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
                wrap_calls: list[bytes | None] = []

                def tracking_wrap(doc: bytes, secret: bytes | None, bw=base_wrap, wc=wrap_calls) -> bytes:
                    wc.append(secret)
                    return bw(doc, secret)

                calls = 0

                def authorize(fail_on=fail_on) -> None:
                    nonlocal calls
                    calls += 1
                    if calls == fail_on:
                        raise PermissionError(f"denied at {fail_on}")

                with self.assertRaises(PermissionError):
                    guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, base_attest, tracking_wrap, authorize)
                self.assertFalse(guest.ready)
                if fail_on <= 4:
                    self.assertNotIn(None, wrap_calls)

        # Request-level pre-send and post-reply user denials stay isolated!
        guest, _ = self._spawn_fake()
        attest, wrap = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest, wrap, lambda: None)

        with self.assertRaises(PermissionError):
            guest.request("u_revoked", "search", "q_alpha", lambda: (_ for _ in ()).throw(PermissionError("denied")))

        req_calls = 0

        def deny_post_reply() -> None:
            nonlocal req_calls
            req_calls += 1
            if req_calls == 2:
                raise PermissionError("revoked mid-flight")

        with self.assertRaises(PermissionError):
            guest.request("u_mid", "search", "q_alpha", deny_post_reply)
        self.assertEqual(req_calls, 2)

        # Sibling user still succeeds!
        self.assertEqual(guest.request("u_ok", "search", "q_alpha", lambda: None), ["n_0000"])

    def test_final_authorization_cannot_deliver_after_expiry_or_cancellation(self) -> None:
        now = time.time()
        guest, _ = self._spawn_fake(clock=lambda: now)
        attest, wrap = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest, wrap, lambda: None)
        cancelled = threading.Event()

        def expire():
            nonlocal now
            now += 600

        def request_with_final_action(action):
            actions = iter((lambda: None, action))
            guest.request("u1", "search", "q_alpha", lambda: next(actions)(), cancel_event=cancelled)

        with self.assertRaises(protocol.GrantExpiredError):
            request_with_final_action(expire)
        with self.assertRaises(warm_protocol.RequestCancelledError):
            request_with_final_action(cancelled.set)
        self.assertEqual(guest.request("u2", "search", "q_beta", lambda: None), ["n_0001"])

    def test_tampered_proof_and_fingerprint_swap_block_vault_key(self) -> None:
        guest, _ = self._spawn_fake(tamper_proof=True)
        attest, base_wrap = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        wrap_calls: list[bytes | None] = []

        def tracking_wrap(doc: bytes, secret: bytes | None) -> bytes:
            wrap_calls.append(secret)
            return base_wrap(doc, secret)

        with self.assertRaises(protocol.AuthenticationError):
            guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest, tracking_wrap, lambda: None)
        self.assertEqual(len(wrap_calls), 1)
        self.assertIsNotNone(wrap_calls[0])

        guest2, _ = self._spawn_fake(swap_attest_pub=True)
        attest2, wrap2 = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        with self.assertRaises(protocol.AuthenticationError):
            guest2.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest2, wrap2, lambda: None)

    def test_out_of_order_concurrent_replies_and_error_isolation(self) -> None:
        guest, _ = self._spawn_fake(reorder_pair=(1, 2))
        attest, wrap = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest, wrap, lambda: None)

        out: dict[int, Any] = {}
        errs: list[Exception] = []

        def call_search(idx: int, q: str) -> None:
            try:
                out[idx] = guest.request(f"u{idx}", "search", q, lambda: None)
            except Exception as exc:  # noqa: BLE001
                errs.append(exc)

        t1 = threading.Thread(target=call_search, args=(1, "q_alpha"))
        t2 = threading.Thread(target=call_search, args=(2, "q_beta"))
        t1.start()
        time.sleep(0.02)
        t2.start()
        t1.join(timeout=5.0)
        t2.join(timeout=5.0)
        self.assertEqual(errs, [])
        self.assertEqual(out[1], ["n_0000"])
        self.assertEqual(out[2], ["n_0001"])

        # Isolated inner errors do not fence session.
        with self.assertRaises(protocol.StaleHandleError):
            guest.request("u1", "read", "n_stale", lambda: None)
        with self.assertRaises(protocol.GuestError) as gctx:
            guest.request("u1", "search", "__invalid_query__", lambda: None)
        self.assertEqual(gctx.exception.code, "invalid_query")
        with self.assertRaises(protocol.GrantExpiredError):
            guest.request("u1", "search", "__expired__", lambda: None)
        self.assertEqual(guest.request("u1", "search", "q_alpha", lambda: None), ["n_0000"])

    def test_no_explicit_timeout_uses_grant_ttl_and_cancel_holds_slot_until_reply(self) -> None:
        blocked = threading.Event()
        cancel_seen = threading.Event()
        def hold(seq, op, value, cancel):
            if seq == 1:
                cancel.wait(2)
                cancel_seen.set()
                blocked.wait(2)

        guest, _ = self._spawn_fake(before_exec=hold)
        guest._max_concurrent = 1
        guest._grant_ttl = 0.1
        attest, wrap = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest, wrap, lambda: None)
        try:
            with self.assertRaises(protocol.GrantExpiredError):
                guest.request("u1", "search", "q_alpha", lambda: None)
            self.assertTrue(cancel_seen.wait(1))
            with self.assertRaisesRegex(protocol.GrantExpiredError, "queued"):
                guest.request("u2", "search", "q_beta", lambda: None, timeout=0.05)
        finally:
            blocked.set()
        guest._grant_ttl = 3
        self.assertEqual(guest.request("u2", "search", "q_beta", lambda: None), ["n_0001"])

    def test_cancel_and_timeout_isolation_vs_tampered_reply_fence(self) -> None:
        seq1_started = threading.Event()
        release_seq1 = threading.Event()

        def hook(seq: int, _op: str, _val: str, cancel_ev: threading.Event) -> None:
            if seq == 1:
                seq1_started.set()
                while not release_seq1.is_set() and not cancel_ev.is_set():
                    time.sleep(0.005)

        guest, _ = self._spawn_fake(before_exec=hook)
        attest, wrap = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, attest, wrap, lambda: None)

        cancel_ev = threading.Event()
        err_box: list[Exception] = []

        def slow_caller() -> None:
            try:
                guest.request("u1", "search", "q_alpha", lambda: None, cancel_event=cancel_ev)
            except Exception as exc:  # noqa: BLE001
                err_box.append(exc)

        t = threading.Thread(target=slow_caller)
        t.start()
        self.assertTrue(seq1_started.wait(timeout=5.0))
        cancel_ev.set()
        t.join(timeout=5.0)
        self.assertEqual(len(err_box), 1)
        self.assertIsInstance(err_box[0], warm_protocol.RequestCancelledError)
        release_seq1.set()

        # Session stays healthy for subsequent callers!
        self.assertEqual(guest.request("u2", "search", "q_beta", lambda: None), ["n_0001"])

        # Caller timeout while request is delayed is also isolated!
        seq_timeout_started = threading.Event()
        release_timeout = threading.Event()

        def timeout_hook(seq: int, _op: str, _val: str, cancel_ev: threading.Event) -> None:
            if seq == 1:
                seq_timeout_started.set()
                while not release_timeout.is_set() and not cancel_ev.is_set():
                    time.sleep(0.005)

        guest_to, _ = self._spawn_fake(before_exec=timeout_hook)
        a_to, w_to = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest_to.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, a_to, w_to, lambda: None)
        with self.assertRaises(protocol.GrantExpiredError):
            guest_to.request("u1", "search", "q_alpha", lambda: None, timeout=0.05)
        release_timeout.set()
        self.assertEqual(guest_to.request("u2", "search", "q_beta", lambda: None), ["n_0001"])

        # Tampered reply for a cancelled seq must STILL fence the session!
        seq_tc_started = threading.Event()
        release_tc = threading.Event()

        def tc_hook(seq: int, _op: str, _val: str, _cancel_ev: threading.Event) -> None:
            if seq == 1:
                seq_tc_started.set()
                release_tc.wait(timeout=5.0)

        guest_tc, _ = self._spawn_fake(tamper_reply_seq=1, before_exec=tc_hook)
        a_tc, w_tc = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest_tc.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, a_tc, w_tc, lambda: None)
        with self.assertRaises(protocol.GrantExpiredError):
            guest_tc.request("u1", "search", "q_alpha", lambda: None, timeout=0.05)
        release_tc.set()
        deadline_tc = time.monotonic() + 2.0
        while guest_tc.ready and time.monotonic() < deadline_tc:
            time.sleep(0.01)
        self.assertFalse(guest_tc.ready)
        with self.assertRaises(protocol.StateError):
            guest_tc.request("u1", "search", "q_alpha", lambda: None)

        # Tampered reply for seq=1 must fence entire session.
        guest_bad, _ = self._spawn_fake(tamper_reply_seq=1)
        a2, w2 = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest_bad.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, a2, w2, lambda: None)
        with self.assertRaises(protocol.StaleReplyError):
            guest_bad.request("u1", "search", "q_alpha", lambda: None)
        self.assertFalse(guest_bad.ready)
        with self.assertRaises(protocol.StateError):
            guest_bad.request("u1", "search", "q_alpha", lambda: None)

        # Duplicate reply for seq=1 must fence entire session.
        guest_dup, _ = self._spawn_fake(duplicate_reply_seq=1)
        a3, w3 = warm_protocol_fixture.callbacks("run-1", "alpha", self.vault_key)
        guest_dup.start("run-1", "alpha", "r1", 1, "lease-1", self.ciphertext, a3, w3, lambda: None)

        def wait_for_replay():
            deadline = time.monotonic() + 2.0
            while guest_dup.ready and time.monotonic() < deadline:
                time.sleep(0.01)
            self.assertFalse(guest_dup.ready)

        # Hold delivery authorization until the second frame has fenced the session.
        gates = iter((lambda: None, wait_for_replay))
        with self.assertRaisesRegex(protocol.StateError, "retired before delivery"):
            guest_dup.request("u1", "search", "q_alpha", lambda: next(gates)())
        self.assertFalse(guest_dup.ready)
        with self.assertRaises(protocol.StateError):
            guest_dup.request("u1", "search", "q_alpha", lambda: None)


class MaliciousRelay:
    """Bidirectional framed proxy between PooledGuest and a real Docker guest."""

    def __init__(
        self,
        proc: subprocess.Popen[bytes],
        *,
        on_c2g: Callable[[bytes, bool], list[bytes] | None] | None = None,
        on_g2c: Callable[[bytes], list[bytes] | None] | None = None,
    ) -> None:
        assert proc.stdin is not None and proc.stdout is not None
        self.proc = proc
        self._on_c2g = on_c2g
        self._on_g2c = on_g2c
        (self.client_r, self.client_w), (self._proxy_r, self._proxy_w) = _make_pipe_pair()
        self.captured_c2g: list[bytes] = []
        self.captured_g2c: list[bytes] = []
        self._lock = threading.Lock()
        self._guest_write_lock = threading.Lock()
        self._client_write_lock = threading.Lock()
        self._t_c2g = threading.Thread(target=self._pump_c2g, daemon=True)
        self._t_g2c = threading.Thread(target=self._pump_g2c, daemon=True)
        self._t_c2g.start()
        self._t_g2c.start()

    def inject_to_guest(self, payload: bytes) -> None:
        assert self.proc.stdin is not None
        with self._guest_write_lock:
            warm_protocol.write_frame(self.proc.stdin, payload)

    def inject_to_client(self, payload: bytes) -> None:
        with self._client_write_lock:
            warm_protocol.write_frame(self._proxy_w, payload)

    def drop_client_side(self) -> None:
        with suppress(OSError, ValueError):
            self._proxy_w.close()

    def _pump_c2g(self) -> None:
        assert self.proc.stdin is not None
        expect_raw_body = False
        try:
            while True:
                max_b = warm_protocol.MAX_CIPHERTEXT_BYTES if expect_raw_body else warm_protocol.MAX_CONTROL_FRAME_BYTES
                frame = warm_protocol.read_frame(self._proxy_r, max_bytes=max_b)
                is_raw = expect_raw_body
                if expect_raw_body:
                    expect_raw_body = False
                else:
                    with suppress(ValueError):
                        parsed = json.loads(frame.decode("utf-8"))
                        if isinstance(parsed, dict) and parsed.get("op") == "open":
                            expect_raw_body = True

                with self._lock:
                    self.captured_c2g.append(frame)

                out_frames = [frame]
                if self._on_c2g is not None:
                    res = self._on_c2g(frame, is_raw)
                    if res is None:
                        return
                    out_frames = res
                for f in out_frames:
                    with self._guest_write_lock:
                        warm_protocol.write_frame(self.proc.stdin, f)
        except (protocol.ProtocolError, OSError, ValueError):
            return
        finally:
            with suppress(OSError, ValueError):
                self.proc.stdin.close()

    def _pump_g2c(self) -> None:
        assert self.proc.stdout is not None
        try:
            while True:
                frame = warm_protocol.read_frame(self.proc.stdout, max_bytes=warm_protocol.MAX_REPLY_FRAME_BYTES)
                with self._lock:
                    self.captured_g2c.append(frame)
                out_frames = [frame]
                if self._on_g2c is not None:
                    res = self._on_g2c(frame)
                    if res is None:
                        return
                    out_frames = res
                for f in out_frames:
                    with self._client_write_lock:
                        warm_protocol.write_frame(self._proxy_w, f)
        except (protocol.ProtocolError, OSError, ValueError):
            return
        finally:
            with suppress(OSError, ValueError):
                self._proxy_w.close()

    def close(self) -> None:
        for s in (self.client_w, self._proxy_r, self._proxy_w):
            with suppress(OSError, ValueError):
                s.close()
        self._t_c2g.join(timeout=2.0)
        self._t_g2c.join(timeout=2.0)
        with suppress(OSError, ValueError):
            self.client_r.close()


class RealPooledGuestDockerInteropTests(unittest.TestCase):
    """Real static Linux ARM64 cloudguest --pooled + testrecipient --pooled in FROM scratch Docker."""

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

        cls.tmp_dir = tempfile.TemporaryDirectory(prefix="cloudproto-pooled-interop-")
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
        cls.image_tag = f"rhizome-cloudproto-pooled-interop:{time.time_ns()}"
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

    def _spawn_pooled(self, issuer_hex: str) -> subprocess.Popen[bytes]:
        return subprocess.Popen(
            [
                "docker", "run", "--rm", "-i", "--platform", "linux/arm64",
                "--read-only", "--network=none",
                "--memory=512m", "--memory-swap=512m",
                "--tmpfs", "/tmp:rw,noexec,nosuid,size=128m",
                "-e", "TMPDIR=/tmp",
                self.image_tag,
                "--pooled",
                "--issuer", issuer_hex,
            ],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )

    def _reap_proc(self, proc: subprocess.Popen[bytes]) -> bytes:
        assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None
        with suppress(OSError, ValueError):
            proc.stdin.close()
        try:
            stderr = proc.stderr.read()
        except (OSError, ValueError):
            stderr = b""
        for s in (proc.stdout, proc.stderr):
            with suppress(OSError, ValueError):
                s.close()
        try:
            proc.wait(timeout=15)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait(timeout=5)
        return stderr

    def test_real_docker_pooled_lifecycle_concurrent_isolation_and_canary_scan(self) -> None:
        signing_key = Ed25519PrivateKey.generate()
        key_a1 = (self.pub_alpha_r1 / "key.bin").read_bytes()
        ct_a1 = (self.pub_alpha_r1 / "ciphertext.bin").read_bytes()
        probes_a1 = json.loads((self.pub_alpha_r1 / "probes.json").read_text(encoding="utf-8"))
        probes_b1 = json.loads((self.pub_beta_r1 / "probes.json").read_text(encoding="utf-8"))

        proc = self._spawn_pooled(warm_protocol.issuer_public_key_hex(signing_key))
        relay = MaliciousRelay(proc)
        guest = warm_protocol.PooledGuest(relay.client_r, relay.client_w, signing_key)
        try:
            # Caller durably registers fingerprint + challenge BEFORE start.
            self.assertEqual(len(guest.fingerprint), 64)
            self.assertEqual(len(guest.challenge), 64)

            seen_recipients: set[bytes] = set()
            attest, wrap = warm_protocol_fixture.callbacks("docker-run-1", "alpha", key_a1, seen_pub_hashes=seen_recipients)
            guest.start("docker-run-1", "alpha", "r1", 1, "lease-0001", ct_a1, attest, wrap, lambda: None)

            self.assertTrue(guest.ready)
            self.assertIsNotNone(guest.open_ms)
            self.assertGreater(guest.open_ms or 0.0, 0.0)
            self.assertIsNotNone(guest.peak_rss_kib)
            self.assertGreater(guest.peak_rss_kib or 0, 0)

            # Raw ciphertext body frame was sent verbatim (not base64 chunks).
            self.assertIn(ct_a1, relay.captured_c2g)

            probe0_query = probes_a1[0]["query"]
            probe0_body = base64.b64decode(probes_a1[0]["body"])
            probe15_query = probes_a1[15]["query"]
            probe15_body = base64.b64decode(probes_a1[15]["body"])

            ids0 = guest.request("u1", "search", probe0_query, lambda: None)
            self.assertEqual(len(ids0), 1)
            self.assertEqual(guest.request("u1", "read", ids0[0], lambda: None), probe0_body)

            ids15 = guest.request("u2", "search", probe15_query, lambda: None)
            self.assertEqual(len(ids15), 1)
            self.assertEqual(guest.request("u2", "read", ids15[0], lambda: None), probe15_body)

            self.assertEqual(len(guest.request("u1", "search", "Sentinel", lambda: None)), 16)
            self.assertEqual(guest.request("u1", "search", probes_b1[0]["query"], lambda: None), [])

            # Concurrent 8-thread workload + isolated errors mixed in!
            errors: list[Exception] = []
            barrier = threading.Barrier(8)

            def worker(idx: int) -> None:
                barrier.wait()
                try:
                    for round_idx in range(3):
                        p = probes_a1[(idx + round_idx) % 16]
                        found = guest.request(f"u{idx}", "search", p["query"], lambda: None)
                        assert isinstance(found, list) and len(found) == 1
                        body = guest.request(f"u{idx}", "read", found[0], lambda: None)
                        assert body == base64.b64decode(p["body"])
                except Exception as exc:  # noqa: BLE001
                    errors.append(exc)

            threads = [threading.Thread(target=worker, args=(i,)) for i in range(8)]
            for t in threads:
                t.start()
            for t in threads:
                t.join(timeout=30.0)
            self.assertEqual(errors, [])

            # Error isolation: stale handle + user denial preserve healthy session.
            with self.assertRaises(protocol.StaleHandleError):
                guest.request("u1", "read", "n_stale_from_old_reader", lambda: None)
            with self.assertRaises(PermissionError):
                guest.request("u_revoked", "search", probe0_query, lambda: (_ for _ in ()).throw(PermissionError("revoked")))
            self.assertEqual(guest.request("u1", "read", ids0[0], lambda: None), probe0_body)

            # Canary scan over all wire frames (excluding raw sealed ciphertext frame itself).
            canaries = [
                probe0_query.encode("utf-8"),
                probe15_query.encode("utf-8"),
                b"Synthetic Note 00000",
                ids0[0].encode("utf-8"),
                b'"u1"',
                b'"u2"',
            ]
            for frame in relay.captured_c2g + relay.captured_g2c:
                if frame == ct_a1:
                    continue
                for canary in canaries:
                    self.assertNotIn(canary, frame)

            guest.close()
        finally:
            guest.close()
            relay.close()
            stderr = self._reap_proc(proc)
        self.assertEqual(stderr, b"")

    def test_real_docker_malicious_relay_attacks(self) -> None:
        signing_key = Ed25519PrivateKey.generate()
        issuer_hex = warm_protocol.issuer_public_key_hex(signing_key)
        key_a1 = (self.pub_alpha_r1 / "key.bin").read_bytes()
        ct_a1 = (self.pub_alpha_r1 / "ciphertext.bin").read_bytes()
        ct_a2 = (self.pub_alpha_r2 / "ciphertext.bin").read_bytes()
        probes_a1 = json.loads((self.pub_alpha_r1 / "probes.json").read_text(encoding="utf-8"))

        # 1. Tampered hello.challenge rejected by real guest before bind/attest.
        proc_ch = self._spawn_pooled(issuer_hex)
        def tamper_hello(frame: bytes) -> list[bytes]:
            msg = json.loads(frame.decode("utf-8"))
            if msg.get("op") == "hello":
                msg["challenge"] = ("0" if msg["challenge"][0] != "0" else "1") + msg["challenge"][1:]
                return [json.dumps(msg, separators=(",", ":")).encode("utf-8")]
            return [frame]
        relay_ch = MaliciousRelay(proc_ch, on_g2c=tamper_hello)
        guest_ch = warm_protocol.PooledGuest(relay_ch.client_r, relay_ch.client_w, signing_key)
        try:
            attest, wrap = warm_protocol_fixture.callbacks("run-tamper", "alpha", key_a1)
            with self.assertRaises(protocol.AuthenticationError):
                guest_ch.start("run-tamper", "alpha", "r1", 1, "lease-1", ct_a1, attest, wrap, lambda: None)
        finally:
            guest_ch.close()
            relay_ch.close()
            self._reap_proc(proc_ch)

        # 2. Wrong vault/run binding rejected by warm_protocol_fixture before wrap.
        proc_wv = self._spawn_pooled(issuer_hex)
        assert proc_wv.stdout is not None and proc_wv.stdin is not None
        guest_wv = warm_protocol.PooledGuest(proc_wv.stdout, proc_wv.stdin, signing_key)
        try:
            attest_beta, wrap_beta = warm_protocol_fixture.callbacks("run-wv", "beta", key_a1)
            with self.assertRaises(protocol.AuthenticationError):
                guest_wv.start("run-wv", "alpha", "r1", 1, "lease-1", ct_a1, attest_beta, wrap_beta, lambda: None)
        finally:
            guest_wv.close()
            self._reap_proc(proc_wv)

        # 3. Guest swap impersonation between two real prebooted Docker containers blocks vault key wrap.
        proc_a = self._spawn_pooled(issuer_hex)
        proc_b = self._spawn_pooled(issuer_hex)
        assert proc_a.stdout and proc_a.stdin and proc_b.stdout and proc_b.stdin
        # Read hello from both A and B, feed A's hello to client, forward client's assign to B.
        hello_a = warm_protocol.read_frame(proc_a.stdout, max_bytes=warm_protocol.MAX_CONTROL_FRAME_BYTES)
        _hello_b = warm_protocol.read_frame(proc_b.stdout, max_bytes=warm_protocol.MAX_CONTROL_FRAME_BYTES)
        (cr, cw), (pr, pw) = _make_pipe_pair()

        def swap_proxy() -> None:
            try:
                warm_protocol.write_frame(pw, hello_a)
                assign_frame = warm_protocol.read_frame(pr, max_bytes=warm_protocol.MAX_CONTROL_FRAME_BYTES)
                warm_protocol.write_frame(proc_b.stdin, assign_frame)
                reply = warm_protocol.read_frame(proc_b.stdout, max_bytes=warm_protocol.MAX_CONTROL_FRAME_BYTES)
                warm_protocol.write_frame(pw, reply)
            except (protocol.ProtocolError, OSError, ValueError):
                return
            finally:
                for s in (pw, pr):
                    with suppress(OSError, ValueError):
                        s.close()

        st = threading.Thread(target=swap_proxy, daemon=True)
        st.start()
        guest_swap = warm_protocol.PooledGuest(cr, cw, signing_key)
        wrap_calls: list[bytes | None] = []
        attest_sw, wrap_sw = warm_protocol_fixture.callbacks("run-swap", "alpha", key_a1)
        try:
            with self.assertRaises(protocol.AuthenticationError):
                guest_swap.start(
                    "run-swap", "alpha", "r1", 1, "lease-1", ct_a1,
                    attest_sw,
                    lambda d, s: (wrap_calls.append(s), wrap_sw(d, s))[1],
                    lambda: None,
                )
            self.assertEqual(wrap_calls, [])
        finally:
            guest_swap.close()
            st.join(timeout=5.0)
            self._reap_proc(proc_a)
            self._reap_proc(proc_b)

        # 4. Swapped revision ciphertext rejected with snapshot_error.
        proc_sr = self._spawn_pooled(issuer_hex)
        assert proc_sr.stdout and proc_sr.stdin
        guest_sr = warm_protocol.PooledGuest(proc_sr.stdout, proc_sr.stdin, signing_key)
        try:
            attest_sr, wrap_sr = warm_protocol_fixture.callbacks("run-sr", "alpha", key_a1)
            with self.assertRaises(protocol.GuestError) as gctx:
                guest_sr.start("run-sr", "alpha", "r1", 1, "lease-1", ct_a2, attest_sr, wrap_sr, lambda: None)
            self.assertEqual(gctx.exception.code, "snapshot_error")
        finally:
            guest_sr.close()
            self._reap_proc(proc_sr)

        # 5. Tampered raw ciphertext body frame rejected before vault unwrap.
        proc_tb = self._spawn_pooled(issuer_hex)
        def flip_raw_body(frame: bytes, is_raw: bool) -> list[bytes]:
            if is_raw:
                mut = bytearray(frame)
                mut[len(mut) // 2] ^= 0xFF
                return [bytes(mut)]
            return [frame]
        relay_tb = MaliciousRelay(proc_tb, on_c2g=flip_raw_body)
        guest_tb = warm_protocol.PooledGuest(relay_tb.client_r, relay_tb.client_w, signing_key)
        try:
            attest_tb, wrap_tb = warm_protocol_fixture.callbacks("run-tb", "alpha", key_a1)
            with self.assertRaises(protocol.GuestError) as gctx:
                guest_tb.start("run-tb", "alpha", "r1", 1, "lease-1", ct_a1, attest_tb, wrap_tb, lambda: None)
            self.assertEqual(gctx.exception.code, "snapshot_error")
        finally:
            guest_tb.close()
            relay_tb.close()
            self._reap_proc(proc_tb)

        # 6. Out-of-order reply reordering by relay succeeds cleanly, then replay fences guest,
        # and tampered reply / EOF fences client!
        proc_oo = self._spawn_pooled(issuer_hex)
        held_seq1: list[bytes] = []

        def reorder_g2c(frame: bytes) -> list[bytes]:
            msg = json.loads(frame.decode("utf-8"))
            if msg.get("op") == "request" and msg.get("seq") == 1:
                held_seq1.append(frame)
                return []
            if msg.get("op") == "request" and msg.get("seq") == 2 and held_seq1:
                return [frame, held_seq1.pop()]
            return [frame]

        relay_oo = MaliciousRelay(proc_oo, on_g2c=reorder_g2c)
        guest_oo = warm_protocol.PooledGuest(relay_oo.client_r, relay_oo.client_w, signing_key)
        try:
            attest_oo, wrap_oo = warm_protocol_fixture.callbacks("run-oo", "alpha", key_a1)
            guest_oo.start("run-oo", "alpha", "r1", 1, "lease-1", ct_a1, attest_oo, wrap_oo, lambda: None)

            res_map: dict[int, Any] = {}
            err_list: list[Exception] = []

            def run_q(idx: int) -> None:
                try:
                    res_map[idx] = guest_oo.request(f"u{idx}", "search", probes_a1[idx]["query"], lambda: None)
                except Exception as exc:  # noqa: BLE001
                    err_list.append(exc)

            t1 = threading.Thread(target=run_q, args=(0,))
            t2 = threading.Thread(target=run_q, args=(1,))
            t1.start()
            time.sleep(0.05)
            t2.start()
            t1.join(timeout=10.0)
            t2.join(timeout=10.0)
            self.assertEqual(err_list, [])
            self.assertEqual(len(res_map[0]), 1)
            self.assertEqual(len(res_map[1]), 1)
            self.assertNotEqual(res_map[0][0], res_map[1][0])

            # Replay captured seq=1 encrypted request frame directly into real guest -> guest returns replay and fences!
            req_frames = [
                f for f in relay_oo.captured_c2g
                if f != ct_a1 and json.loads(f.decode("utf-8")).get("op") == "request"
            ]
            self.assertTrue(len(req_frames) >= 1)
            relay_oo.inject_to_guest(req_frames[0])

            # Wait briefly for guest's replay error frame to fence PooledGuest!
            deadline = time.monotonic() + 3.0
            while guest_oo.ready and time.monotonic() < deadline:
                time.sleep(0.02)
            self.assertFalse(guest_oo.ready)
            with self.assertRaises(protocol.StateError):
                guest_oo.request("u1", "search", probes_a1[0]["query"], lambda: None)
        finally:
            guest_oo.close()
            relay_oo.close()
            self._reap_proc(proc_oo)

        # 7. Tampered encrypted reply bit flip fences client immediately.
        proc_tr = self._spawn_pooled(issuer_hex)
        def flip_reply(frame: bytes) -> list[bytes]:
            msg = json.loads(frame.decode("utf-8"))
            if msg.get("op") == "request" and msg.get("ok") is True:
                ct = bytearray(base64.b64decode(msg["ciphertext"]))
                ct[-1] ^= 0x01
                msg["ciphertext"] = base64.b64encode(bytes(ct)).decode("ascii")
                return [json.dumps(msg, separators=(",", ":")).encode("utf-8")]
            return [frame]
        relay_tr = MaliciousRelay(proc_tr, on_g2c=flip_reply)
        guest_tr = warm_protocol.PooledGuest(relay_tr.client_r, relay_tr.client_w, signing_key)
        try:
            attest_tr, wrap_tr = warm_protocol_fixture.callbacks("run-tr", "alpha", key_a1)
            guest_tr.start("run-tr", "alpha", "r1", 1, "lease-1", ct_a1, attest_tr, wrap_tr, lambda: None)
            with self.assertRaises(protocol.StaleReplyError):
                guest_tr.request("u1", "search", probes_a1[0]["query"], lambda: None)
            self.assertFalse(guest_tr.ready)
        finally:
            guest_tr.close()
            relay_tr.close()
            self._reap_proc(proc_tr)

        # 8. Mid-session EOF disconnect fences client immediately.
        proc_eof = self._spawn_pooled(issuer_hex)
        relay_eof = MaliciousRelay(proc_eof)
        guest_eof = warm_protocol.PooledGuest(relay_eof.client_r, relay_eof.client_w, signing_key)
        try:
            attest_e, wrap_e = warm_protocol_fixture.callbacks("run-eof", "alpha", key_a1)
            guest_eof.start("run-eof", "alpha", "r1", 1, "lease-1", ct_a1, attest_e, wrap_e, lambda: None)
            relay_eof.drop_client_side()
            deadline = time.monotonic() + 2.0
            while guest_eof.ready and time.monotonic() < deadline:
                time.sleep(0.01)
            self.assertFalse(guest_eof.ready)
            with self.assertRaises(protocol.StateError):
                guest_eof.request("u1", "search", probes_a1[0]["query"], lambda: None)
        finally:
            guest_eof.close()
            relay_eof.close()
            self._reap_proc(proc_eof)

    def test_real_docker_concurrency_and_cancellation(self) -> None:
        signing_key = Ed25519PrivateKey.generate()
        issuer_hex = warm_protocol.issuer_public_key_hex(signing_key)
        key_a1 = (self.pub_alpha_r1 / "key.bin").read_bytes()
        ct_a1 = (self.pub_alpha_r1 / "ciphertext.bin").read_bytes()
        probes_a1 = json.loads((self.pub_alpha_r1 / "probes.json").read_text(encoding="utf-8"))

        proc = self._spawn_pooled(issuer_hex)
        seq1_reply_held = threading.Event()
        release_seq1_reply = threading.Event()
        held_frames: list[bytes] = []

        def hold_seq1_reply(frame: bytes) -> list[bytes]:
            msg = json.loads(frame.decode("utf-8"))
            if msg.get("op") == "request" and msg.get("seq") == 1:
                held_frames.append(frame)
                seq1_reply_held.set()
                return []
            return [frame]

        relay = MaliciousRelay(proc, on_g2c=hold_seq1_reply)
        guest = warm_protocol.PooledGuest(relay.client_r, relay.client_w, signing_key)
        try:
            attest, wrap = warm_protocol_fixture.callbacks("run-cancel", "alpha", key_a1)
            guest.start("run-cancel", "alpha", "r1", 1, "lease-1", ct_a1, attest, wrap, lambda: None)

            cancel_ev = threading.Event()
            cancel_err: list[Exception] = []

            def caller1() -> None:
                try:
                    guest.request("u1", "search", probes_a1[0]["query"], lambda: None, cancel_event=cancel_ev)
                except Exception as exc:  # noqa: BLE001
                    cancel_err.append(exc)

            t1 = threading.Thread(target=caller1)
            t1.start()
            self.assertTrue(seq1_reply_held.wait(timeout=10.0))

            # Run 7 sibling concurrent requests while caller1 is in flight!
            sibling_errs: list[Exception] = []
            sibling_results: dict[int, bytes] = {}
            bar = threading.Barrier(7)

            def sibling(idx: int) -> None:
                bar.wait()
                try:
                    found = guest.request(f"u{idx + 2}", "search", probes_a1[idx + 1]["query"], lambda: None)
                    assert isinstance(found, list) and len(found) == 1
                    body = guest.request(f"u{idx + 2}", "read", found[0], lambda: None)
                    assert isinstance(body, bytes)
                    sibling_results[idx] = body
                except Exception as exc:  # noqa: BLE001
                    sibling_errs.append(exc)

            sthreads = [threading.Thread(target=sibling, args=(i,)) for i in range(7)]
            for t in sthreads:
                t.start()

            # Cancel caller1 while siblings are active!
            cancel_ev.set()
            t1.join(timeout=5.0)
            self.assertEqual(len(cancel_err), 1)
            self.assertIsInstance(cancel_err[0], warm_protocol.RequestCancelledError)

            for t in sthreads:
                t.join(timeout=15.0)
            self.assertEqual(sibling_errs, [])
            for idx in range(7):
                self.assertEqual(sibling_results[idx], base64.b64decode(probes_a1[idx + 1]["body"]))

            # Now release the delayed genuine reply for cancelled seq=1 -> verified & silently discarded!
            self.assertEqual(len(held_frames), 1)
            relay.inject_to_client(held_frames[0])
            release_seq1_reply.set()

            # Follow-up request proves session is still completely healthy!
            after = guest.request("u1", "search", probes_a1[0]["query"], lambda: None)
            self.assertEqual(len(after), 1)
            self.assertEqual(guest.request("u1", "read", after[0], lambda: None), base64.b64decode(probes_a1[0]["body"]))
        finally:
            guest.close()
            relay.close()
            self._reap_proc(proc)


if __name__ == "__main__":
    unittest.main()
