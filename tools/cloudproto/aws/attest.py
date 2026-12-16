"""AWS Nitro attestation verification and KMS VaultKey lifecycle for SPEC-0149."""

from __future__ import annotations

import hmac
import io
import json
import re
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from enum import Enum
from types import TracebackType
from typing import Any, Self

import boto3
import cbor2
from botocore.exceptions import ClientError
from cryptography import x509
from cryptography.exceptions import InvalidSignature
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec, rsa
from cryptography.hazmat.primitives.asymmetric.utils import encode_dss_signature
from cryptography.x509.oid import ExtensionOID

AWS_NITRO_ROOT_G1_SHA256 = (
    "641a0321a3e244efe456463195d606317ed7cdcc3c1756e09893f3c68f79bb5b"
)

AWS_NITRO_ROOT_G1_PEM = (
    "-----BEGIN CERTIFICATE-----\n"
    "MIICETCCAZagAwIBAgIRAPkxdWgbkK/hHUbMtOTn+FYwCgYIKoZIzj0EAwMwSTEL\n"
    "MAkGA1UEBhMCVVMxDzANBgNVBAoMBkFtYXpvbjEMMAoGA1UECwwDQVdTMRswGQYD\n"
    "VQQDDBJhd3Mubml0cm8tZW5jbGF2ZXMwHhcNMTkxMDI4MTMyODA1WhcNNDkxMDI4\n"
    "MTQyODA1WjBJMQswCQYDVQQGEwJVUzEPMA0GA1UECgwGQW1hem9uMQwwCgYDVQQL\n"
    "DANBV1MxGzAZBgNVBAMMEmF3cy5uaXRyby1lbmNsYXZlczB2MBAGByqGSM49AgEG\n"
    "BSuBBAAiA2IABPwCVOumCMHzaHDimtqQvkY4MpJzbolL//Zy2YlES1BR5TSksfbb\n"
    "48C8WBoyt7F2Bw7eEtaaP+ohG2bnUs990d0JX28TcPQXCEPZ3BABIeTPYwEoCWZE\n"
    "h8l5YoQwTcU/9KNCMEAwDwYDVR0TAQH/BAUwAwEB/zAdBgNVHQ4EFgQUkCW1DdkF\n"
    "R+eWw5b6cp3PmanfS5YwDgYDVR0PAQH/BAQDAgGGMAoGCCqGSM49BAMDA2kAMGYC\n"
    "MQCjfy+Rocm9Xue4YnwWmNJVA44fA0P5W2OpYow9OYCVRaEevL8uO1XYru5xtMPW\n"
    "rfMCMQCi85sWBbJwKKXdS6BptQFuZbT73o/gBh1qUxl/nNr12UO8Yfwr6wPLb+6N\n"
    "IwLz3/Y=\n"
    "-----END CERTIFICATE-----\n"
)

_RUN_ID_RE = re.compile(r"^rzm-[0-9a-f]{12}$")
_OPAQUE_ID_RE = re.compile(r"^[A-Za-z0-9._:/-]{1,128}$")
_PCR_KEY_RE = re.compile(r"^pcr(0|[1-9]|[12][0-9]|3[01])$")
_PCR_HEX_RE = re.compile(r"^[0-9a-f]{96}$")
_SERVICE_NAME_RE = re.compile(r"^[a-z0-9-]+\.amazonaws\.com$")
_ROLE_ARN_RE = re.compile(
    r"^arn:(aws|aws-us-gov|aws-cn):iam::([0-9]{12}):role/((?:[A-Za-z0-9_+=,.@-]+/)*[A-Za-z0-9_+=,.@-]{1,64})$"
)
_KEY_ARN_RE = re.compile(
    r"^arn:(aws|aws-us-gov|aws-cn):kms:([a-z0-9-]+):([0-9]{12}):key/([0-9a-fA-F-]+)$"
)
_PRINCIPAL_ARN_RE = re.compile(
    r"^arn:(aws|aws-us-gov|aws-cn):(iam|sts)::([0-9]{12}):(root|(?:role|user|assumed-role)/[A-Za-z0-9_+=,.@/-]{1,512})$"
)

_COSE_SIGN1_TAG = 18
_COSE_ALG_HEADER = 1
_COSE_ALG_ES384 = -35
_MAX_DOCUMENT_BYTES = 64 * 1024
_MAX_PAYLOAD_BYTES = 16 * 1024
_MAX_NONCE_BYTES = 512
_MAX_USER_DATA_BYTES = 1024
_MAX_PUBLIC_KEY_BYTES = 1024
_MAX_CERT_DER_BYTES = 4096
_MAX_CABUNDLE_LEN = 8
_PCR_SHA384_BYTES = 48
_ZERO_PCR_BYTES = bytes(_PCR_SHA384_BYTES)
_ZERO_PCR_HEX = "00" * _PCR_SHA384_BYTES
_SECRET_BYTES = 32
_ALLOWED_PAYLOAD_KEYS = frozenset(
    {
        "module_id",
        "digest",
        "timestamp",
        "pcrs",
        "certificate",
        "cabundle",
        "public_key",
        "user_data",
        "nonce",
    }
)
_REQUIRED_PAYLOAD_KEYS = frozenset(
    {
        "module_id",
        "digest",
        "timestamp",
        "pcrs",
        "certificate",
        "cabundle",
        "public_key",
        "nonce",
    }
)
_ALLOWED_CRITICAL_EXTENSIONS = frozenset(
    {
        ExtensionOID.BASIC_CONSTRAINTS,
        ExtensionOID.KEY_USAGE,
    }
)
_ADMIN_KMS_ACTIONS = [
    "kms:DescribeKey",
    "kms:GetKeyPolicy",
    "kms:ListKeyPolicies",
    "kms:PutKeyPolicy",
    "kms:GetKeyRotationStatus",
    "kms:ListResourceTags",
    "kms:TagResource",
    "kms:UntagResource",
    "kms:DisableKey",
    "kms:EnableKey",
    "kms:ScheduleKeyDeletion",
    "kms:CancelKeyDeletion",
]
_FORBIDDEN_EXPORT_ACTIONS = [
    "kms:GenerateDataKey",
    "kms:GenerateDataKeyWithoutPlaintext",
    "kms:GenerateDataKeyPair",
    "kms:GenerateDataKeyPairWithoutPlaintext",
    "kms:DeriveSharedSecret",
    "kms:ReEncryptFrom",
    "kms:ReEncryptTo",
    "kms:CreateGrant",
]
_CONTEXT_KEYS = ("revision", "run", "vault")
_MANAGED_BY_TAG_VALUE = "rhizome-cloudproto-aws"


class AttestationError(ValueError):
    """Raised when Nitro attestation document validation fails."""


class VaultKeyError(RuntimeError):
    """Raised when a VaultKey lifecycle or KMS boundary check fails."""


class NegativeProbeFailureError(VaultKeyError):
    """Raised when an unauthorized KMS probe unexpectedly succeeds."""


class KeyState(Enum):
    NEW = "new"
    ACTIVE = "active"
    CLOSED = "closed"


@dataclass(frozen=True)
class ParsedRoleArn:
    arn: str
    partition: str
    account_id: str
    role_name: str


@dataclass(frozen=True)
class DeletionReport:
    run: str
    vault: str | None
    revision: str | None
    key_id: str | None
    key_arn: str | None
    status: str
    key_state: str | None
    deletion_date: str | None
    pending_window_in_days: int
    already_scheduled: bool

    def to_dict(self) -> dict[str, Any]:
        return {
            "run": self.run,
            "vault": self.vault,
            "revision": self.revision,
            "key_id": self.key_id,
            "key_arn": self.key_arn,
            "status": self.status,
            "key_state": self.key_state,
            "deletion_date": self.deletion_date,
            "pending_window_in_days": self.pending_window_in_days,
            "already_scheduled": self.already_scheduled,
        }


@dataclass(frozen=True)
class KeyInventoryItem:
    key_id: str
    key_arn: str
    key_state: str
    deletion_date: str | None
    tags: dict[str, str]

    def to_dict(self) -> dict[str, Any]:
        return {
            "key_id": self.key_id,
            "key_arn": self.key_arn,
            "key_state": self.key_state,
            "deletion_date": self.deletion_date,
            "tags": dict(self.tags),
        }


@dataclass(frozen=True)
class ProbeResult:
    name: str
    denied: bool
    error_code: str | None
    detail: str

    def to_dict(self) -> dict[str, Any]:
        return {
            "name": self.name,
            "denied": self.denied,
            "error_code": self.error_code,
            "detail": self.detail,
        }


def pinned_aws_root_certificate() -> x509.Certificate:
    cert = x509.load_pem_x509_certificate(AWS_NITRO_ROOT_G1_PEM.encode("ascii"))
    fingerprint = cert.fingerprint(hashes.SHA256()).hex()
    if fingerprint != AWS_NITRO_ROOT_G1_SHA256:
        raise AttestationError("pinned AWS Nitro Root-G1 fingerprint mismatch")
    return cert


_PINNED_AWS_ROOT_CERT = pinned_aws_root_certificate()


def validate_run_id(run: str) -> str:
    if not isinstance(run, str) or not _RUN_ID_RE.fullmatch(run):
        raise ValueError("run must match rzm-<12 lowercase hex>")
    return run


def validate_opaque_id(value: str, field: str) -> str:
    if not isinstance(value, str) or not _OPAQUE_ID_RE.fullmatch(value):
        raise ValueError(f"{field} must be a non-empty opaque identifier")
    return value


def validate_role_arn(role_arn: str) -> ParsedRoleArn:
    if not isinstance(role_arn, str):
        raise TypeError("role_arn must be a string")
    match = _ROLE_ARN_RE.fullmatch(role_arn)
    if not match:
        raise ValueError("role_arn must be a concrete IAM role ARN")
    return ParsedRoleArn(
        arn=role_arn,
        partition=match.group(1),
        account_id=match.group(2),
        role_name=match.group(3),
    )


def validate_key_arn(key_arn: str) -> tuple[str, str, str, str]:
    if not isinstance(key_arn, str):
        raise TypeError("key_arn must be a string")
    match = _KEY_ARN_RE.fullmatch(key_arn)
    if not match:
        raise ValueError("key_arn must be a concrete KMS key ARN")
    return match.group(1), match.group(2), match.group(3), match.group(4)


def validate_measurements(measurements: Mapping[str, str]) -> dict[str, str]:
    if not isinstance(measurements, Mapping) or not measurements:
        raise ValueError("measurements must be a non-empty mapping")
    normalized: dict[str, str] = {}
    for key, value in measurements.items():
        if not isinstance(key, str) or not isinstance(value, str):
            raise TypeError("measurement keys and values must be strings")
        if key == "pcr8_service_name":
            if not _SERVICE_NAME_RE.fullmatch(value):
                raise ValueError("pcr8_service_name must be a lowercase AWS service name")
            normalized[key] = value
            continue
        if not _PCR_KEY_RE.fullmatch(key):
            raise ValueError(f"unsupported measurement key: {key}")
        if not _PCR_HEX_RE.fullmatch(value):
            raise ValueError(f"{key} must be 96 lowercase hex characters")
        if value == _ZERO_PCR_HEX:
            raise ValueError(f"{key} must not be all-zero debug measurement")
        normalized[key] = value
    if "pcr0" not in normalized and "pcr17" not in normalized:
        raise ValueError("measurements must include pcr0 or pcr17")
    return dict(sorted(normalized.items()))


def validate_rsa_spki_der(public_key: bytes) -> rsa.RSAPublicKey:
    if not isinstance(public_key, bytes) or not (1 <= len(public_key) <= _MAX_PUBLIC_KEY_BYTES):
        raise AttestationError("public_key must be DER-encoded RSA SPKI bytes")
    try:
        loaded = serialization.load_der_public_key(public_key)
    except Exception as exc:
        raise AttestationError(f"invalid DER public_key: {exc}") from exc
    if not isinstance(loaded, rsa.RSAPublicKey):
        raise AttestationError("public_key must be an RSA public key")
    if loaded.key_size < 2048:
        raise AttestationError("RSA public_key must be at least 2048 bits")
    canonical = loaded.public_bytes(
        encoding=serialization.Encoding.DER,
        format=serialization.PublicFormat.SubjectPublicKeyInfo,
    )
    if canonical != public_key:
        raise AttestationError("public_key must be canonical DER SubjectPublicKeyInfo")
    return loaded


def _decode_cbor_exact(raw: bytes, label: str) -> Any:
    stream = io.BytesIO(raw)
    try:
        value = cbor2.CBORDecoder(stream).decode()
    except Exception as exc:
        raise AttestationError(f"invalid CBOR in {label}: {exc}") from exc
    if stream.tell() != len(raw):
        raise AttestationError(f"trailing bytes after CBOR in {label}")
    return value


def _is_strict_int(value: Any) -> bool:
    return isinstance(value, int) and not isinstance(value, bool)


def _check_critical_extensions(cert: x509.Certificate) -> None:
    for ext in cert.extensions:
        if ext.critical and ext.oid not in _ALLOWED_CRITICAL_EXTENSIONS:
            raise AttestationError(f"unsupported critical certificate extension: {ext.oid.dotted_string}")


def _check_cert_validity(cert: x509.Certificate, moment: datetime) -> None:
    if moment < cert.not_valid_before_utc or moment > cert.not_valid_after_utc:
        raise AttestationError("certificate is outside validity period")


def _check_aki_ski_match(child: x509.Certificate, issuer: x509.Certificate) -> None:
    try:
        aki = child.extensions.get_extension_for_oid(ExtensionOID.AUTHORITY_KEY_IDENTIFIER).value
    except x509.ExtensionNotFound:
        return
    if aki.key_identifier is None:
        return
    try:
        ski = issuer.extensions.get_extension_for_oid(ExtensionOID.SUBJECT_KEY_IDENTIFIER).value
    except x509.ExtensionNotFound:
        raise AttestationError("issuer missing SubjectKeyIdentifier required by child AKI")
    if aki.key_identifier != ski.digest:
        raise AttestationError("certificate AKI does not match issuer SKI")


def _verify_cert_chain(
    leaf_der: bytes,
    cabundle_der: list[bytes],
    root_cert: x509.Certificate,
    now: datetime,
    doc_time: datetime,
) -> x509.Certificate:
    if not isinstance(leaf_der, bytes) or not (1 <= len(leaf_der) <= _MAX_CERT_DER_BYTES):
        raise AttestationError("invalid leaf certificate bytes")
    if not isinstance(cabundle_der, (list, tuple)) or not (1 <= len(cabundle_der) <= _MAX_CABUNDLE_LEN):
        raise AttestationError("invalid cabundle length")

    try:
        leaf = x509.load_der_x509_certificate(leaf_der)
    except Exception as exc:
        raise AttestationError(f"invalid leaf X.509 certificate: {exc}") from exc

    bundle: list[x509.Certificate] = []
    for idx, entry in enumerate(cabundle_der):
        if not isinstance(entry, bytes) or not (1 <= len(entry) <= _MAX_CERT_DER_BYTES):
            raise AttestationError(f"invalid cabundle[{idx}] bytes")
        try:
            bundle.append(x509.load_der_x509_certificate(entry))
        except Exception as exc:
            raise AttestationError(f"invalid cabundle[{idx}] X.509 certificate: {exc}") from exc

    pinned_der = root_cert.public_bytes(serialization.Encoding.DER)
    if bundle[0].public_bytes(serialization.Encoding.DER) != pinned_der:
        raise AttestationError("cabundle root does not match pinned root certificate")

    try:
        root_cert.verify_directly_issued_by(root_cert)
    except Exception as exc:
        raise AttestationError(f"pinned root self-signature invalid: {exc}") from exc

    # Nitro cabundle is ordered [root, interm_1, ..., interm_N]; reverse intermediates for leaf-to-root path checks.
    chain = [leaf, *reversed(bundle[1:]), root_cert]
    if len({c.public_bytes(serialization.Encoding.DER) for c in chain}) != len(chain):
        raise AttestationError("certificate chain contains duplicate certificates")

    for cert in chain:
        _check_critical_extensions(cert)
        _check_cert_validity(cert, now)
        _check_cert_validity(cert, doc_time)

    try:
        leaf_bc = leaf.extensions.get_extension_for_oid(ExtensionOID.BASIC_CONSTRAINTS).value
        if leaf_bc.ca:
            raise AttestationError("leaf certificate must not be a CA")
    except x509.ExtensionNotFound:
        pass

    try:
        leaf_ku = leaf.extensions.get_extension_for_oid(ExtensionOID.KEY_USAGE).value
    except x509.ExtensionNotFound as exc:
        raise AttestationError("leaf certificate missing KeyUsage extension") from exc
    if not leaf_ku.digital_signature or leaf_ku.key_cert_sign or leaf_ku.crl_sign:
        raise AttestationError("leaf certificate KeyUsage must allow only digitalSignature for signing")

    leaf_pub = leaf.public_key()
    if not isinstance(leaf_pub, ec.EllipticCurvePublicKey) or not isinstance(leaf_pub.curve, ec.SECP384R1):
        raise AttestationError("leaf certificate public key must be EC P-384")

    for idx in range(1, len(chain)):
        ca_cert = chain[idx]
        try:
            bc = ca_cert.extensions.get_extension_for_oid(ExtensionOID.BASIC_CONSTRAINTS).value
        except x509.ExtensionNotFound as exc:
            raise AttestationError("CA certificate missing BasicConstraints") from exc
        if not bc.ca:
            raise AttestationError("intermediate or root certificate is not a CA")
        intermediates_below = idx - 1
        if bc.path_length is not None and intermediates_below > bc.path_length:
            raise AttestationError("certificate chain exceeds BasicConstraints pathLenConstraint")

        try:
            ku = ca_cert.extensions.get_extension_for_oid(ExtensionOID.KEY_USAGE).value
        except x509.ExtensionNotFound as exc:
            raise AttestationError("CA certificate missing KeyUsage") from exc
        if not ku.key_cert_sign:
            raise AttestationError("CA certificate missing keyCertSign KeyUsage")

    for idx in range(len(chain) - 1):
        child = chain[idx]
        issuer = chain[idx + 1]
        try:
            child.verify_directly_issued_by(issuer)
        except Exception as exc:
            raise AttestationError(f"certificate chain link {idx} invalid: {exc}") from exc
        _check_aki_ski_match(child, issuer)

    return leaf


def verify(
    nonce: bytes,
    document: bytes,
    public_key: bytes,
    measurements: Mapping[str, str],
    *,
    root_cert: x509.Certificate | None = None,
    now: datetime | None = None,
    max_age_seconds: int = 300,
    max_future_skew_seconds: int = 30,
) -> None:
    """Verify a Nitro COSE_Sign1 attestation document against pinned root, time, nonce, public key, and PCRs."""
    if not isinstance(nonce, bytes) or not (1 <= len(nonce) <= _MAX_NONCE_BYTES):
        raise AttestationError("nonce must be 1..512 bytes")
    if not isinstance(document, bytes) or not (1 <= len(document) <= _MAX_DOCUMENT_BYTES):
        raise AttestationError("document must be non-empty bytes within size limit")
    validate_rsa_spki_der(public_key)
    try:
        expected_measurements = validate_measurements(measurements)
    except (TypeError, ValueError) as exc:
        raise AttestationError(str(exc)) from exc

    if max_age_seconds <= 0 or max_future_skew_seconds < 0:
        raise AttestationError("invalid attestation time bounds")

    if now is None:
        check_time = datetime.now(UTC)
    else:
        if now.tzinfo is None:
            raise AttestationError("now must be timezone-aware")
        check_time = now.astimezone(UTC)

    pinned_root = _PINNED_AWS_ROOT_CERT if root_cert is None else root_cert
    if not isinstance(pinned_root, x509.Certificate):
        raise AttestationError("root_cert must be an x509.Certificate")

    outer = _decode_cbor_exact(document, "COSE_Sign1")
    if isinstance(outer, cbor2.CBORTag):
        if outer.tag != _COSE_SIGN1_TAG:
            raise AttestationError(f"unexpected CBOR tag {outer.tag}; expected COSE_Sign1 tag 18")
        cose_array = outer.value
    else:
        cose_array = outer

    if not isinstance(cose_array, (list, tuple)) or len(cose_array) != 4:
        raise AttestationError("COSE_Sign1 must be a 4-element array")

    protected_bytes, unprotected, payload_bytes, signature = cose_array
    if not isinstance(protected_bytes, bytes) or not protected_bytes:
        raise AttestationError("COSE_Sign1 protected header must be non-empty bytes")
    protected_map = _decode_cbor_exact(protected_bytes, "COSE protected header")
    if not isinstance(protected_map, Mapping) or set(protected_map.keys()) != {_COSE_ALG_HEADER}:
        raise AttestationError("COSE protected header must contain only alg")
    if protected_map.get(_COSE_ALG_HEADER) != _COSE_ALG_ES384:
        raise AttestationError("COSE algorithm must be ES384 (-35)")

    if not isinstance(unprotected, Mapping) or unprotected:
        raise AttestationError("COSE_Sign1 unprotected header must be an empty map")

    if not isinstance(payload_bytes, bytes) or not (1 <= len(payload_bytes) <= _MAX_PAYLOAD_BYTES):
        raise AttestationError("COSE_Sign1 payload must be non-empty bytes within size limit")
    if not isinstance(signature, bytes) or len(signature) != 96:
        raise AttestationError("COSE_Sign1 ES384 signature must be 96 bytes")

    payload = _decode_cbor_exact(payload_bytes, "attestation payload")
    if not isinstance(payload, Mapping):
        raise AttestationError("attestation payload must be a CBOR map")
    if not all(isinstance(k, str) for k in payload):
        raise AttestationError("attestation payload keys must be text strings")
    unknown_keys = set(payload.keys()) - _ALLOWED_PAYLOAD_KEYS
    if unknown_keys:
        raise AttestationError(f"unexpected attestation payload fields: {sorted(unknown_keys)}")
    missing_keys = _REQUIRED_PAYLOAD_KEYS - set(payload.keys())
    if missing_keys:
        raise AttestationError(f"missing attestation payload fields: {sorted(missing_keys)}")

    module_id = payload["module_id"]
    if not isinstance(module_id, str) or not module_id:
        raise AttestationError("attestation module_id must be a non-empty string")
    if payload["digest"] != "SHA384":
        raise AttestationError("attestation digest must be SHA384")

    timestamp_ms = payload["timestamp"]
    if not _is_strict_int(timestamp_ms) or timestamp_ms <= 0:
        raise AttestationError("attestation timestamp must be a positive integer")
    try:
        doc_time = datetime.fromtimestamp(timestamp_ms / 1000.0, tz=UTC)
    except (OverflowError, OSError, ValueError) as exc:
        raise AttestationError(f"invalid attestation timestamp: {exc}") from exc

    if doc_time < check_time - timedelta(seconds=max_age_seconds):
        raise AttestationError("attestation document timestamp is too old")
    if doc_time > check_time + timedelta(seconds=max_future_skew_seconds):
        raise AttestationError("attestation document timestamp is in the future")

    user_data = payload.get("user_data")
    if user_data is not None and (not isinstance(user_data, bytes) or len(user_data) > _MAX_USER_DATA_BYTES):
        raise AttestationError("attestation user_data must be bytes within size limit or null")

    doc_nonce = payload["nonce"]
    if not isinstance(doc_nonce, bytes) or not hmac.compare_digest(doc_nonce, nonce):
        raise AttestationError("attestation nonce mismatch")

    doc_public_key = payload["public_key"]
    if not isinstance(doc_public_key, bytes) or not hmac.compare_digest(doc_public_key, public_key):
        raise AttestationError("attestation public_key mismatch")

    pcrs = payload["pcrs"]
    if not isinstance(pcrs, Mapping) or not (1 <= len(pcrs) <= 32):
        raise AttestationError("attestation pcrs must be a map of 1..32 registers")
    for pcr_idx, pcr_val in pcrs.items():
        if not _is_strict_int(pcr_idx) or not (0 <= pcr_idx < 32):
            raise AttestationError("attestation pcr index must be an integer in 0..31")
        if not isinstance(pcr_val, bytes) or len(pcr_val) != _PCR_SHA384_BYTES:
            raise AttestationError("attestation pcr value must be 48 SHA-384 bytes")

    leaf_cert = _verify_cert_chain(
        leaf_der=payload["certificate"],
        cabundle_der=payload["cabundle"],
        root_cert=pinned_root,
        now=check_time,
        doc_time=doc_time,
    )

    r_int = int.from_bytes(signature[:48], "big")
    s_int = int.from_bytes(signature[48:], "big")
    if r_int == 0 or s_int == 0:
        raise AttestationError("COSE_Sign1 signature components must be non-zero")
    sig_structure = cbor2.dumps(["Signature1", protected_bytes, b"", payload_bytes])
    leaf_pub = leaf_cert.public_key()
    assert isinstance(leaf_pub, ec.EllipticCurvePublicKey)
    try:
        leaf_pub.verify(encode_dss_signature(r_int, s_int), sig_structure, ec.ECDSA(hashes.SHA384()))
    except InvalidSignature as exc:
        raise AttestationError("COSE_Sign1 signature verification failed") from exc

    for key, expected in expected_measurements.items():
        if key == "pcr8_service_name":
            pcr8 = pcrs.get(8)
            if pcr8 is None or hmac.compare_digest(pcr8, _ZERO_PCR_BYTES):
                raise AttestationError("attestation missing non-zero PCR8 for service binding")
            continue
        idx = int(key[3:])
        actual = pcrs.get(idx)
        if actual is None:
            raise AttestationError(f"attestation missing required {key}")
        if hmac.compare_digest(actual, _ZERO_PCR_BYTES):
            raise AttestationError(f"attestation {key} is all-zero debug measurement")
        if not hmac.compare_digest(actual, bytes.fromhex(expected)):
            raise AttestationError(f"attestation {key} measurement mismatch")


def encryption_context(run: str, vault: str, revision: str) -> dict[str, str]:
    validate_run_id(run)
    validate_opaque_id(vault, "vault")
    validate_opaque_id(revision, "revision")
    return {
        "revision": revision,
        "run": run,
        "vault": vault,
    }


def measurement_conditions(measurements: Mapping[str, str]) -> dict[str, str]:
    normalized = validate_measurements(measurements)
    conditions: dict[str, str] = {}
    for key, value in normalized.items():
        if key == "pcr8_service_name":
            conditions["kms:RecipientAttestation:PCR8:ServiceName"] = value
        else:
            pcr_num = int(key[3:])
            conditions[f"kms:RecipientAttestation:PCR{pcr_num}"] = value
    return conditions


def _sid_suffix(condition_key: str) -> str:
    return re.sub(r"[^A-Za-z0-9]", "", condition_key.removeprefix("kms:RecipientAttestation:"))


def kms_key_policy(
    account_id: str,
    role_arn: str,
    run: str,
    vault: str,
    revision: str,
    measurements: Mapping[str, str],
    *,
    partition: str = "aws",
) -> dict[str, Any]:
    parsed_role = validate_role_arn(role_arn)
    if parsed_role.account_id != account_id:
        raise ValueError("role_arn account does not match account_id")
    if parsed_role.partition != partition:
        raise ValueError("role_arn partition does not match partition")

    ctx = encryption_context(run, vault, revision)
    attest_conds = measurement_conditions(measurements)
    root_principal = f"arn:{partition}:iam::{account_id}:root"
    ctx_equals = {f"kms:EncryptionContext:{k}": v for k, v in ctx.items()}
    allowed_ctx_keys = list(_CONTEXT_KEYS)

    statements: list[dict[str, Any]] = [
        {
            "Sid": "AllowKeyAdministration",
            "Effect": "Allow",
            "Principal": {"AWS": root_principal},
            "Action": list(_ADMIN_KMS_ACTIONS),
            "Resource": "*",
        },
        {
            "Sid": "AllowSetupAndIssuerEncrypt",
            "Effect": "Allow",
            "Principal": {"AWS": [root_principal, role_arn]},
            "Action": "kms:Encrypt",
            "Resource": "*",
            "Condition": {
                "StringEquals": dict(ctx_equals),
                "ForAllValues:StringEquals": {"kms:EncryptionContextKeys": allowed_ctx_keys},
            },
        },
        {
            "Sid": "AllowIssuerAttestedDecrypt",
            "Effect": "Allow",
            "Principal": {"AWS": role_arn},
            "Action": "kms:Decrypt",
            "Resource": "*",
            "Condition": {
                "StringEquals": dict(ctx_equals),
                "ForAllValues:StringEquals": {"kms:EncryptionContextKeys": allowed_ctx_keys},
                "StringEqualsIgnoreCase": dict(attest_conds),
            },
        },
        {
            "Sid": "DenyNonIssuerDecrypt",
            "Effect": "Deny",
            "Principal": "*",
            "Action": "kms:Decrypt",
            "Resource": "*",
            "Condition": {
                "ArnNotEquals": {"aws:PrincipalArn": role_arn},
            },
        },
        {
            "Sid": "DenyUnsupportedCryptographicExports",
            "Effect": "Deny",
            "Principal": "*",
            "Action": list(_FORBIDDEN_EXPORT_ACTIONS),
            "Resource": "*",
        },
        {
            "Sid": "DenyUnexpectedEncryptionContextKeys",
            "Effect": "Deny",
            "Principal": "*",
            "Action": ["kms:Decrypt", "kms:Encrypt"],
            "Resource": "*",
            "Condition": {
                "ForAnyValue:StringNotEquals": {"kms:EncryptionContextKeys": allowed_ctx_keys},
            },
        },
    ]

    # One Deny statement per required condition key produces OR semantics across all mismatches and absences.
    for cond_key, expected_val in attest_conds.items():
        tag = _sid_suffix(cond_key)
        statements.append(
            {
                "Sid": f"DenyAbsentAttestation{tag}",
                "Effect": "Deny",
                "Principal": "*",
                "Action": "kms:Decrypt",
                "Resource": "*",
                "Condition": {"Null": {cond_key: "true"}},
            }
        )
        statements.append(
            {
                "Sid": f"DenyMismatchedAttestation{tag}",
                "Effect": "Deny",
                "Principal": "*",
                "Action": "kms:Decrypt",
                "Resource": "*",
                "Condition": {"StringNotEqualsIgnoreCase": {cond_key: expected_val}},
            }
        )

    for ctx_key, ctx_val in ctx.items():
        statements.append(
            {
                "Sid": f"DenyMismatchedContext{ctx_key.capitalize()}",
                "Effect": "Deny",
                "Principal": "*",
                "Action": ["kms:Decrypt", "kms:Encrypt"],
                "Resource": "*",
                "Condition": {"StringNotEquals": {f"kms:EncryptionContext:{ctx_key}": ctx_val}},
            }
        )

    return {
        "Version": "2012-10-17",
        "Statement": statements,
    }


def issuer_role_policy(
    key_arn: str,
    run: str,
    vault: str,
    revision: str,
    measurements: Mapping[str, str],
) -> dict[str, Any]:
    """Build the least-privilege IAM identity policy for the dedicated issuer role."""
    validate_key_arn(key_arn)
    ctx = encryption_context(run, vault, revision)
    attest_conds = measurement_conditions(measurements)
    ctx_equals = {
        "aws:ResourceTag/RunId": run,
        **{f"kms:EncryptionContext:{k}": v for k, v in ctx.items()},
    }
    allowed_ctx_keys = list(_CONTEXT_KEYS)

    return {
        "Version": "2012-10-17",
        "Statement": [
            {
                "Sid": "AllowIssuerScopedEncrypt",
                "Effect": "Allow",
                "Action": "kms:Encrypt",
                "Resource": key_arn,
                "Condition": {
                    "StringEquals": dict(ctx_equals),
                    "ForAllValues:StringEquals": {"kms:EncryptionContextKeys": allowed_ctx_keys},
                },
            },
            {
                "Sid": "AllowIssuerAttestedDecrypt",
                "Effect": "Allow",
                "Action": "kms:Decrypt",
                "Resource": key_arn,
                "Condition": {
                    "StringEquals": dict(ctx_equals),
                    "ForAllValues:StringEquals": {"kms:EncryptionContextKeys": allowed_ctx_keys},
                    "StringEqualsIgnoreCase": dict(attest_conds),
                },
            },
        ],
    }


def issuer_permissions_boundary(
    account_id: str,
    region: str,
    run: str,
    *,
    partition: str = "aws",
) -> dict[str, Any]:
    """Build a run-scoped IAM permissions boundary for the dedicated issuer role."""
    if not re.fullmatch(r"[0-9]{12}", account_id):
        raise ValueError("account_id must be a 12-digit AWS account ID")
    if not re.fullmatch(r"[a-z0-9-]+", region):
        raise ValueError("region must be a valid AWS region name")
    if partition not in {"aws", "aws-us-gov", "aws-cn"}:
        raise ValueError("unsupported AWS partition")
    validate_run_id(run)

    return {
        "Version": "2012-10-17",
        "Statement": [
            {
                "Sid": "RestrictIssuerToRunKMSKeys",
                "Effect": "Allow",
                "Action": ["kms:Encrypt", "kms:Decrypt"],
                "Resource": f"arn:{partition}:kms:{region}:{account_id}:key/*",
                "Condition": {
                    "StringEquals": {
                        "aws:ResourceTag/RunId": run,
                        "kms:EncryptionContext:run": run,
                    }
                },
            }
        ],
    }


def issuer_trust_policy(
    principal_arn: str,
    *,
    external_id: str | None = None,
) -> dict[str, Any]:
    """Build an IAM role trust policy allowing only the designated caller to assume the issuer role."""
    if not isinstance(principal_arn, str) or not _PRINCIPAL_ARN_RE.fullmatch(principal_arn):
        raise ValueError("principal_arn must be a concrete IAM or STS principal ARN")
    statement: dict[str, Any] = {
        "Sid": "AllowDesignatedIssuerAssumption",
        "Effect": "Allow",
        "Principal": {"AWS": principal_arn},
        "Action": "sts:AssumeRole",
    }
    if external_id is not None:
        validate_opaque_id(external_id, "external_id")
        statement["Condition"] = {"StringEquals": {"sts:ExternalId": external_id}}
    return {
        "Version": "2012-10-17",
        "Statement": [statement],
    }


def _format_iso_utc(value: Any) -> str | None:
    if value is None:
        return None
    if isinstance(value, datetime):
        dt = value if value.tzinfo is not None else value.replace(tzinfo=UTC)
        return dt.astimezone(UTC).isoformat()
    return str(value)


def _client_error_code(exc: ClientError) -> str:
    return str(exc.response.get("Error", {}).get("Code", "UnknownClientError"))


def _verify_session_account(
    session: boto3.Session,
    expected_account_id: str | None,
    expected_partition: str | None = None,
) -> tuple[str, str]:
    sts = session.client("sts")
    ident = sts.get_caller_identity()
    account = ident.get("Account")
    arn = ident.get("Arn", "")
    if not isinstance(account, str) or not re.fullmatch(r"[0-9]{12}", account):
        raise VaultKeyError("STS GetCallerIdentity returned invalid account")
    if expected_account_id is not None and account != expected_account_id:
        raise VaultKeyError(
            f"session account {account} does not match expected account {expected_account_id}"
        )
    if expected_partition is not None and not arn.startswith(f"arn:{expected_partition}:"):
        raise VaultKeyError(
            f"session partition does not match expected partition {expected_partition}"
        )
    return account, arn


def _list_key_tags(kms_client: Any, key_id: str) -> dict[str, str]:
    tags: dict[str, str] = {}
    marker: str | None = None
    while True:
        kwargs: dict[str, Any] = {"KeyId": key_id}
        if marker is not None:
            kwargs["Marker"] = marker
        resp = kms_client.list_resource_tags(**kwargs)
        for item in resp.get("Tags", []):
            tags[item["TagKey"]] = item["TagValue"]
        if not resp.get("Truncated"):
            break
        marker = resp.get("NextMarker")
        if not marker:
            break
    return tags


def _disable_and_schedule_key(
    kms_client: Any,
    *,
    key_id: str,
    key_arn: str | None,
    run: str,
    vault: str | None,
    revision: str | None,
    pending_window_in_days: int,
) -> DeletionReport:
    target = key_arn or key_id
    desc = kms_client.describe_key(KeyId=target)["KeyMetadata"]
    resolved_id = desc["KeyId"]
    resolved_arn = desc["Arn"]
    current_state = desc["KeyState"]

    if current_state == "PendingDeletion":
        return DeletionReport(
            run=run,
            vault=vault,
            revision=revision,
            key_id=resolved_id,
            key_arn=resolved_arn,
            status="pending_deletion",
            key_state=current_state,
            deletion_date=_format_iso_utc(desc.get("DeletionDate")),
            pending_window_in_days=pending_window_in_days,
            already_scheduled=True,
        )

    if current_state == "Enabled":
        kms_client.disable_key(KeyId=resolved_arn)
    elif current_state != "Disabled":
        raise VaultKeyError(f"cannot schedule deletion for KMS key in state {current_state}")

    sched = kms_client.schedule_key_deletion(
        KeyId=resolved_arn,
        PendingWindowInDays=pending_window_in_days,
    )
    final_state = sched.get("KeyState", "PendingDeletion")
    if final_state != "PendingDeletion":
        raise VaultKeyError(f"unexpected KMS key state after ScheduleKeyDeletion: {final_state}")

    return DeletionReport(
        run=run,
        vault=vault,
        revision=revision,
        key_id=sched.get("KeyId", resolved_id),
        key_arn=resolved_arn,
        status="pending_deletion",
        key_state=final_state,
        deletion_date=_format_iso_utc(sched.get("DeletionDate")),
        pending_window_in_days=sched.get("PendingWindowInDays", pending_window_in_days),
        already_scheduled=False,
    )


class VaultKey:
    """Manages one ephemeral attested KMS key and its wrapped vault secret."""

    def __init__(
        self,
        session: boto3.Session,
        run: str,
        vault: str,
        revision: str,
        measurements: Mapping[str, str],
        role_arn: str,
        *,
        pending_window_in_days: int = 7,
        key_id: str | None = None,
        key_arn: str | None = None,
        wrapped_key: bytes | None = None,
        assumed_session_factory: Callable[[Mapping[str, Any], str], boto3.Session] | None = None,
    ) -> None:
        if not isinstance(session, boto3.Session):
            raise TypeError("session must be a boto3.Session")
        if not session.region_name:
            raise ValueError("session must have an explicit region_name")
        if not (7 <= pending_window_in_days <= 30):
            raise ValueError("pending_window_in_days must be between 7 and 30")

        self.session = session
        self.region = session.region_name
        self.run = validate_run_id(run)
        self.vault = validate_opaque_id(vault, "vault")
        self.revision = validate_opaque_id(revision, "revision")
        self.measurements = validate_measurements(measurements)
        parsed_role = validate_role_arn(role_arn)
        self.role_arn = parsed_role.arn
        self.partition = parsed_role.partition
        self.account_id = parsed_role.account_id
        self.pending_window_in_days = pending_window_in_days
        self.encryption_context = encryption_context(self.run, self.vault, self.revision)

        self.key_id: str | None = key_id
        self.key_arn: str | None = key_arn
        if key_arn is not None:
            part, reg, acct, _ = validate_key_arn(key_arn)
            if part != self.partition or acct != self.account_id or reg != self.region:
                raise ValueError("key_arn does not match session region or role_arn account")
        self.wrapped_key: bytes | None = wrapped_key
        if wrapped_key is not None and (not isinstance(wrapped_key, bytes) or not wrapped_key):
            raise ValueError("wrapped_key must be non-empty bytes")

        self.state = KeyState.ACTIVE if (self.key_arn and self.wrapped_key) else KeyState.NEW
        self._assumed_session_factory = assumed_session_factory
        self._issuer_creds: dict[str, Any] | None = None
        self._issuer_kms_cache: Any = None

    def __enter__(self) -> Self:
        return self

    def __exit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        tb: TracebackType | None,
    ) -> None:
        if self.state != KeyState.CLOSED:
            self.close()

    def key_policy(self) -> dict[str, Any]:
        return kms_key_policy(
            account_id=self.account_id,
            role_arn=self.role_arn,
            run=self.run,
            vault=self.vault,
            revision=self.revision,
            measurements=self.measurements,
            partition=self.partition,
        )

    def issuer_role_policy(self, key_arn: str | None = None) -> dict[str, Any]:
        target_arn = key_arn or self.key_arn
        if not target_arn:
            raise VaultKeyError("key_arn is unavailable before create()")
        return issuer_role_policy(
            key_arn=target_arn,
            run=self.run,
            vault=self.vault,
            revision=self.revision,
            measurements=self.measurements,
        )

    def create(self, secret: bytes) -> bytes:
        if self.state != KeyState.NEW or self.key_id is not None:
            raise VaultKeyError(f"cannot create VaultKey in state {self.state.value}")
        if not isinstance(secret, bytes) or len(secret) != _SECRET_BYTES:
            raise ValueError(f"secret must be exactly {_SECRET_BYTES} bytes")

        _verify_session_account(self.session, self.account_id, self.partition)
        kms = self.session.client("kms")
        policy_doc = self.key_policy()
        tags = [
            {"TagKey": "RunId", "TagValue": self.run},
            {"TagKey": "ManagedBy", "TagValue": _MANAGED_BY_TAG_VALUE},
            {"TagKey": "VaultId", "TagValue": self.vault},
            {"TagKey": "RevisionId", "TagValue": self.revision},
        ]

        created = kms.create_key(
            Description=f"rhizome cloudproto {self.run} {self.vault} {self.revision}",
            KeyUsage="ENCRYPT_DECRYPT",
            KeySpec="SYMMETRIC_DEFAULT",
            Origin="AWS_KMS",
            Policy=json.dumps(policy_doc, separators=(",", ":")),
            Tags=tags,
        )["KeyMetadata"]

        self.key_id = created["KeyId"]
        self.key_arn = created["Arn"]

        encrypted = kms.encrypt(
            KeyId=self.key_arn,
            Plaintext=secret,
            EncryptionContext=dict(self.encryption_context),
        )
        ciphertext = encrypted.get("CiphertextBlob")
        if not isinstance(ciphertext, bytes) or not ciphertext:
            raise VaultKeyError("KMS Encrypt returned empty CiphertextBlob")

        self.wrapped_key = ciphertext
        self.state = KeyState.ACTIVE
        return ciphertext

    def _issuer_kms_client(self) -> Any:
        now = datetime.now(UTC)
        if self._issuer_creds is not None and self._issuer_kms_cache is not None:
            exp = self._issuer_creds.get("Expiration")
            if isinstance(exp, datetime):
                exp_utc = exp if exp.tzinfo is not None else exp.replace(tzinfo=UTC)
                if exp_utc - timedelta(seconds=60) > now:
                    return self._issuer_kms_cache

        sts = self.session.client("sts")
        assumed = sts.assume_role(
            RoleArn=self.role_arn,
            RoleSessionName=f"{self.run}-issuer",
            DurationSeconds=900,
            Policy=json.dumps(self.issuer_role_policy(), separators=(",", ":")),
        )
        creds = assumed["Credentials"]
        if self._assumed_session_factory is not None:
            assumed_session = self._assumed_session_factory(creds, self.region)
        else:
            assumed_session = boto3.Session(
                aws_access_key_id=creds["AccessKeyId"],
                aws_secret_access_key=creds["SecretAccessKey"],
                aws_session_token=creds["SessionToken"],
                region_name=self.region,
            )
        self._issuer_creds = creds
        self._issuer_kms_cache = assumed_session.client("kms")
        return self._issuer_kms_cache

    def wrap(self, document: bytes, secret: bytes | None = None) -> bytes:
        if self.state != KeyState.ACTIVE or not self.key_arn or not self.wrapped_key:
            raise VaultKeyError(f"cannot wrap VaultKey in state {self.state.value}")
        if not isinstance(document, bytes) or not (1 <= len(document) <= _MAX_DOCUMENT_BYTES):
            raise ValueError("document must be non-empty bytes within size limit")
        if secret is not None and (not isinstance(secret, bytes) or len(secret) != _SECRET_BYTES):
            raise ValueError(f"secret must be None or exactly {_SECRET_BYTES} bytes")

        issuer_kms = self._issuer_kms_client()
        if secret is None:
            ciphertext_blob = self.wrapped_key
        else:
            enc = issuer_kms.encrypt(
                KeyId=self.key_arn,
                Plaintext=secret,
                EncryptionContext=dict(self.encryption_context),
            )
            ciphertext_blob = enc.get("CiphertextBlob")
            if not isinstance(ciphertext_blob, bytes) or not ciphertext_blob:
                raise VaultKeyError("KMS Encrypt returned empty CiphertextBlob for session secret")

        resp = issuer_kms.decrypt(
            KeyId=self.key_arn,
            CiphertextBlob=ciphertext_blob,
            EncryptionContext=dict(self.encryption_context),
            Recipient={
                "KeyEncryptionAlgorithm": "RSAES_OAEP_SHA_256",
                "AttestationDocument": document,
            },
        )
        if resp.get("Plaintext"):
            raise VaultKeyError("KMS Decrypt returned Plaintext despite Recipient parameter")
        returned_key_id = resp.get("KeyId")
        if returned_key_id is not None and returned_key_id != self.key_arn:
            raise VaultKeyError("KMS Decrypt returned mismatched KeyId")
        envelope = resp.get("CiphertextForRecipient")
        if not isinstance(envelope, bytes) or not envelope:
            raise VaultKeyError("KMS Decrypt returned empty CiphertextForRecipient")
        return envelope

    def close(self) -> DeletionReport:
        self._issuer_creds = None
        self._issuer_kms_cache = None

        if self.key_id is None and self.key_arn is None:
            self.state = KeyState.CLOSED
            return DeletionReport(
                run=self.run,
                vault=self.vault,
                revision=self.revision,
                key_id=None,
                key_arn=None,
                status="not_created",
                key_state=None,
                deletion_date=None,
                pending_window_in_days=self.pending_window_in_days,
                already_scheduled=False,
            )

        _verify_session_account(self.session, self.account_id, self.partition)
        kms = self.session.client("kms")
        report = _disable_and_schedule_key(
            kms,
            key_id=self.key_id or "",
            key_arn=self.key_arn,
            run=self.run,
            vault=self.vault,
            revision=self.revision,
            pending_window_in_days=self.pending_window_in_days,
        )
        self.key_id = report.key_id
        self.key_arn = report.key_arn
        self.wrapped_key = None
        self.state = KeyState.CLOSED
        return report

    def probe_negative_access(
        self,
        *,
        valid_document: bytes | None = None,
        wrong_measurement_document: bytes | None = None,
        debug_document: bytes | None = None,
        raise_on_failure: bool = True,
    ) -> list[ProbeResult]:
        """Exercise negative KMS access checks against the active key policy and issuer role."""
        if self.state != KeyState.ACTIVE or not self.key_arn or not self.wrapped_key:
            raise VaultKeyError(f"cannot probe VaultKey in state {self.state.value}")

        admin_kms = self.session.client("kms")
        issuer_kms = self._issuer_kms_client()
        valid_recipient = (
            {
                "KeyEncryptionAlgorithm": "RSAES_OAEP_SHA_256",
                "AttestationDocument": valid_document,
            }
            if valid_document is not None
            else None
        )

        probes: list[tuple[str, Callable[[], Any]]] = [
            (
                "admin_decrypt_without_recipient",
                lambda: admin_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=self.wrapped_key,
                    EncryptionContext=dict(self.encryption_context),
                ),
            ),
            (
                "issuer_decrypt_without_recipient",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=self.wrapped_key,
                    EncryptionContext=dict(self.encryption_context),
                ),
            ),
            (
                "issuer_decrypt_wrong_vault_context",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=self.wrapped_key,
                    EncryptionContext={**self.encryption_context, "vault": f"{self.vault}-wrong"},
                    **({"Recipient": valid_recipient} if valid_recipient else {}),
                ),
            ),
            (
                "issuer_decrypt_wrong_revision_context",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=self.wrapped_key,
                    EncryptionContext={
                        **self.encryption_context,
                        "revision": f"{self.revision}-wrong",
                    },
                    **({"Recipient": valid_recipient} if valid_recipient else {}),
                ),
            ),
            (
                "issuer_decrypt_extra_context_key",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=self.wrapped_key,
                    EncryptionContext={**self.encryption_context, "extra": "unexpected"},
                    **({"Recipient": valid_recipient} if valid_recipient else {}),
                ),
            ),
            (
                "issuer_generate_data_key_denied",
                lambda: issuer_kms.generate_data_key(
                    KeyId=self.key_arn,
                    KeySpec="AES_256",
                    EncryptionContext=dict(self.encryption_context),
                ),
            ),
        ]

        if valid_recipient is not None:
            probes.append(
                (
                    "admin_decrypt_with_valid_recipient",
                    lambda: admin_kms.decrypt(
                        KeyId=self.key_arn,
                        CiphertextBlob=self.wrapped_key,
                        EncryptionContext=dict(self.encryption_context),
                        Recipient=valid_recipient,
                    ),
                )
            )
        if wrong_measurement_document is not None:
            probes.append(
                (
                    "issuer_decrypt_wrong_measurement_document",
                    lambda: issuer_kms.decrypt(
                        KeyId=self.key_arn,
                        CiphertextBlob=self.wrapped_key,
                        EncryptionContext=dict(self.encryption_context),
                        Recipient={
                            "KeyEncryptionAlgorithm": "RSAES_OAEP_SHA_256",
                            "AttestationDocument": wrong_measurement_document,
                        },
                    ),
                )
            )
        if debug_document is not None:
            probes.append(
                (
                    "issuer_decrypt_debug_document",
                    lambda: issuer_kms.decrypt(
                        KeyId=self.key_arn,
                        CiphertextBlob=self.wrapped_key,
                        EncryptionContext=dict(self.encryption_context),
                        Recipient={
                            "KeyEncryptionAlgorithm": "RSAES_OAEP_SHA_256",
                            "AttestationDocument": debug_document,
                        },
                    ),
                )
            )

        results: list[ProbeResult] = []
        failures: list[str] = []
        for name, call in probes:
            try:
                call()
            except ClientError as exc:
                code = _client_error_code(exc)
                denied = code == "AccessDeniedException"
                results.append(
                    ProbeResult(
                        name=name,
                        denied=denied,
                        error_code=code,
                        detail="denied by policy as expected" if denied else f"unexpected error code {code}",
                    )
                )
                if not denied:
                    failures.append(f"{name}:{code}")
            else:
                results.append(
                    ProbeResult(
                        name=name,
                        denied=False,
                        error_code=None,
                        detail="KMS call unexpectedly succeeded",
                    )
                )
                failures.append(f"{name}:UNEXPECTED_SUCCESS")

        if failures and raise_on_failure:
            raise NegativeProbeFailureError(
                f"negative KMS probe failed ({', '.join(failures)})"
            )
        return results

    @classmethod
    def find_run_keys(
        cls,
        session: boto3.Session,
        run: str,
        *,
        account_id: str | None = None,
    ) -> list[KeyInventoryItem]:
        if not isinstance(session, boto3.Session):
            raise TypeError("session must be a boto3.Session")
        if not session.region_name:
            raise ValueError("session must have an explicit region_name")
        validate_run_id(run)
        _verify_session_account(session, account_id)

        kms = session.client("kms")
        items: list[KeyInventoryItem] = []
        marker: str | None = None
        while True:
            kwargs: dict[str, Any] = {}
            if marker is not None:
                kwargs["Marker"] = marker
            page = kms.list_keys(**kwargs)
            for entry in page.get("Keys", []):
                kid = entry["KeyId"]
                try:
                    meta = kms.describe_key(KeyId=kid)["KeyMetadata"]
                    if meta.get("KeyManager") != "CUSTOMER":
                        continue
                    tags = _list_key_tags(kms, meta["Arn"])
                except ClientError as exc:
                    if _client_error_code(exc) == "AccessDeniedException":
                        continue
                    raise
                if tags.get("RunId") != run:
                    continue
                items.append(
                    KeyInventoryItem(
                        key_id=meta["KeyId"],
                        key_arn=meta["Arn"],
                        key_state=meta["KeyState"],
                        deletion_date=_format_iso_utc(meta.get("DeletionDate")),
                        tags=tags,
                    )
                )
            if not page.get("Truncated"):
                break
            marker = page.get("NextMarker")
            if not marker:
                break
        return items

    @classmethod
    def cleanup_run(
        cls,
        session: boto3.Session,
        run: str,
        *,
        account_id: str | None = None,
        pending_window_in_days: int = 7,
    ) -> list[DeletionReport]:
        if not (7 <= pending_window_in_days <= 30):
            raise ValueError("pending_window_in_days must be between 7 and 30")
        owned = cls.find_run_keys(session, run, account_id=account_id)
        kms = session.client("kms")
        reports: list[DeletionReport] = []
        for item in owned:
            reports.append(
                _disable_and_schedule_key(
                    kms,
                    key_id=item.key_id,
                    key_arn=item.key_arn,
                    run=run,
                    vault=item.tags.get("VaultId"),
                    revision=item.tags.get("RevisionId"),
                    pending_window_in_days=pending_window_in_days,
                )
            )
        return reports
