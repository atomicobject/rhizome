"""Test-only mock attestation and envelope wrap callbacks paired with cmd/cloudguest/testrecipient --pooled."""

from __future__ import annotations

import base64
import hashlib
import hmac
import json
import struct
import threading

from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import padding, rsa

import protocol

TEST_ENVELOPE_LABEL = b"rhizome-cloudproto-test-envelope-v1"
_PCR16_DOMAIN = b"rhizome-cloudproto-pcr16-vault-binding-v2"
_ZERO_PCR16 = bytes(48)

__all__ = [
    "TEST_ENVELOPE_LABEL",
    "expected_pcr16",
    "callbacks",
]


def _lp(data: bytes) -> bytes:
    return struct.pack(">I", len(data)) + data


def expected_pcr16(run: str, vault: str) -> str:
    """Compute the simulated SHA-384 PCR16 hex binding (run, vault) matching testrecipient --pooled."""
    run = protocol._validate_label(run, "run")
    vault = protocol._validate_label(vault, "vault")
    extend_data = _lp(_PCR16_DOMAIN) + _lp(run.encode("utf-8")) + _lp(vault.encode("utf-8"))
    return hashlib.sha384(_ZERO_PCR16 + extend_data).hexdigest()


def _wrap_test_oaep(public_key_der: bytes, secret: bytes) -> bytes:
    pub = serialization.load_der_public_key(public_key_der)
    if not isinstance(pub, rsa.RSAPublicKey):
        raise protocol.AuthenticationError("recipient public key must be RSA")
    return pub.encrypt(
        secret,
        padding.OAEP(
            mgf=padding.MGF1(algorithm=hashes.SHA256()),
            algorithm=hashes.SHA256(),
            label=TEST_ENVELOPE_LABEL,
        ),
    )


def callbacks(
    run: str,
    vault: str,
    key: bytes,
    *,
    seen_pub_hashes: set[bytes] | None = None,
) -> tuple[protocol.AttestFn, protocol.WrapFn]:
    """Return paired test-only (attest, wrap) callbacks matching testrecipient --pooled.

    attest(nonce, document, public_key) verifies the synthetic test_only pooled
    attestation document bound to (run, vault), simulated locked PCR16, nonce,
    and public_key. wrap(document, secret) enforces strict 2-stage wrapping on
    the exact attested document (challenge secret first, vault key second).
    """
    run = protocol._validate_label(run, "run")
    vault = protocol._validate_label(vault, "vault")
    if not isinstance(key, (bytes, bytearray)) or len(key) != 32:
        raise ValueError("key must be 32 bytes")
    vault_key = bytes(key)
    want_pcr16 = expected_pcr16(run, vault)

    lock = threading.Lock()
    state: dict[str, object] = {
        "document": None,
        "public_key": None,
        "stage": 0,  # 0=unattested, 1=attested, 2=challenged, 3=released
    }

    def attest(nonce: bytes, document: bytes, public_key: bytes) -> None:
        if not isinstance(nonce, bytes) or len(nonce) != 32:
            raise protocol.AuthenticationError("attestation nonce must be 32 bytes")
        if not isinstance(document, bytes) or not document:
            raise protocol.AuthenticationError("attestation document must be non-empty bytes")
        protocol._validate_rsa_spki(public_key)

        try:
            parsed = json.loads(document.decode("utf-8"))
        except Exception as exc:
            raise protocol.AuthenticationError("malformed synthetic attestation document") from exc
        if not isinstance(parsed, dict):
            raise protocol.AuthenticationError("attestation document must be a JSON object")
        if parsed.get("test_only") is not True or parsed.get("pooled") is not True:
            raise protocol.AuthenticationError("expected synthetic pooled test_only document")

        doc_nonce = protocol._b64d(parsed.get("nonce"), max_bytes=32, exact_len=32)
        if not hmac.compare_digest(doc_nonce, nonce):
            raise protocol.AuthenticationError("attestation nonce mismatch")

        doc_pub = protocol._b64d(parsed.get("public_key"), max_bytes=protocol.MAX_PUBLIC_KEY_BYTES)
        if not hmac.compare_digest(doc_pub, public_key):
            raise protocol.AuthenticationError("attestation public_key mismatch")

        if parsed.get("run") != run or parsed.get("vault") != vault:
            raise protocol.AuthenticationError("attestation run/vault binding mismatch")
        if parsed.get("pcr16_locked") is not True:
            raise protocol.AuthenticationError("attestation pcr16 is not locked")
        got_pcr16 = parsed.get("pcr16")
        if not isinstance(got_pcr16, str) or not hmac.compare_digest(got_pcr16, want_pcr16):
            raise protocol.AuthenticationError("attestation pcr16 measurement mismatch")

        with lock:
            if state["stage"] != 0:
                raise protocol.AuthenticationError("repeated attestation on callback pair")
            if seen_pub_hashes is not None:
                digest = hashlib.sha256(public_key).digest()
                if digest in seen_pub_hashes:
                    raise protocol.AuthenticationError("repeated recipient public key")
                seen_pub_hashes.add(digest)
            state["document"] = document
            state["public_key"] = public_key
            state["stage"] = 1

    def wrap(document: bytes, secret: bytes | None) -> bytes:
        with lock:
            stage = state["stage"]
            attested_doc = state["document"]
            attested_pub = state["public_key"]
            if stage == 0 or not isinstance(attested_doc, bytes) or not isinstance(attested_pub, bytes):
                raise PermissionError("unregistered recipient")
            if document != attested_doc:
                raise PermissionError("wrap document does not match attested document")
            if stage == 1:
                if not isinstance(secret, (bytes, bytearray)) or len(secret) != 32:
                    raise PermissionError("stage 1 wrap requires 32-byte challenge secret")
                payload = bytes(secret)
                state["stage"] = 2
            elif stage == 2:
                if secret is not None:
                    raise PermissionError("stage 2 wrap requires secret=None for vault key release")
                payload = vault_key
                state["stage"] = 3
            else:
                raise PermissionError("envelope release already completed")

        return _wrap_test_oaep(attested_pub, payload)

    return attest, wrap
