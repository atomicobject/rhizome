"""Offline negative, policy, lifecycle, and Go-recipient roundtrip tests for attest.py."""

from __future__ import annotations

import base64
import json
import os
import shutil
import stat
import subprocess
import sys
import tempfile
from dataclasses import dataclass, field
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import attest
import boto3
import cbor2
import pytest
from botocore.exceptions import ClientError
from cryptography import x509
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec, rsa
from cryptography.hazmat.primitives.asymmetric.utils import decode_dss_signature
from cryptography.x509.oid import ExtensionOID, NameOID, ObjectIdentifier

HERE = Path(__file__).resolve().parent
RECIPIENT_DIR = HERE / "recipient"
ROOT_FIXTURE_PATH = HERE / "fixtures" / "aws_nitro_root_g1.pem"

ACCOUNT_ID = "123456789012"
REGION = "us-east-1"
RUN_ID = "rzm-a1b2c3d4e5f6"
OTHER_RUN_ID = "rzm-001122334455"
VAULT_ID = "vault-alpha-01"
REVISION_ID = "rev-20261216-0001"
ADMIN_ARN = f"arn:aws:iam::{ACCOUNT_ID}:role/rhizome-operator-admin"
ISSUER_ROLE_ARN = f"arn:aws:iam::{ACCOUNT_ID}:role/rhizome-issuer-{RUN_ID}"
PCR0_HEX = "11" * 48
PCR8_HEX = "88" * 48
PCR17_HEX = "77" * 48
WRONG_PCR_HEX = "99" * 48
DEBUG_ZERO_PCR_HEX = "00" * 48
BASE_TIME = datetime(2026, 12, 16, 17, 0, 0, tzinfo=UTC)


@dataclass
class FakePKI:
    root_key: ec.EllipticCurvePrivateKey
    root_cert: x509.Certificate
    interm_keys: list[ec.EllipticCurvePrivateKey]
    interm_certs: list[x509.Certificate]
    leaf_key: ec.EllipticCurvePrivateKey
    leaf_cert: x509.Certificate

    def cabundle_der(self) -> list[bytes]:
        certs = [self.root_cert, *self.interm_certs]
        return [c.public_bytes(serialization.Encoding.DER) for c in certs]

    def leaf_der(self) -> bytes:
        return self.leaf_cert.public_bytes(serialization.Encoding.DER)


def _issue_cert(
    *,
    subject_cn: str,
    public_key: Any,
    issuer_cert: x509.Certificate | None,
    issuer_key: Any,
    not_before: datetime,
    not_after: datetime,
    is_ca: bool,
    path_length: int | None = None,
    include_basic_constraints: bool = True,
    include_key_usage: bool = True,
    digital_signature: bool = True,
    key_cert_sign: bool = False,
    crl_sign: bool = False,
    aki_override: bytes | None = None,
    extra_critical_extension: tuple[ObjectIdentifier, bytes] | None = None,
) -> x509.Certificate:
    subject = x509.Name(
        [
            x509.NameAttribute(NameOID.COUNTRY_NAME, "US"),
            x509.NameAttribute(NameOID.ORGANIZATION_NAME, "Test"),
            x509.NameAttribute(NameOID.COMMON_NAME, subject_cn),
        ]
    )
    issuer = subject if issuer_cert is None else issuer_cert.subject
    builder = (
        x509.CertificateBuilder()
        .subject_name(subject)
        .issuer_name(issuer)
        .public_key(public_key)
        .serial_number(x509.random_serial_number())
        .not_valid_before(not_before)
        .not_valid_after(not_after)
        .add_extension(x509.SubjectKeyIdentifier.from_public_key(public_key), critical=False)
    )
    if issuer_cert is not None:
        if aki_override is not None:
            builder = builder.add_extension(
                x509.AuthorityKeyIdentifier(
                    key_identifier=aki_override,
                    authority_cert_issuer=None,
                    authority_cert_serial_number=None,
                ),
                critical=False,
            )
        else:
            issuer_ski = issuer_cert.extensions.get_extension_for_oid(
                ExtensionOID.SUBJECT_KEY_IDENTIFIER
            ).value
            builder = builder.add_extension(
                x509.AuthorityKeyIdentifier.from_issuer_subject_key_identifier(issuer_ski),
                critical=False,
            )
    if include_basic_constraints:
        builder = builder.add_extension(
            x509.BasicConstraints(ca=is_ca, path_length=path_length),
            critical=True,
        )
    if include_key_usage:
        builder = builder.add_extension(
            x509.KeyUsage(
                digital_signature=digital_signature,
                content_commitment=False,
                key_encipherment=False,
                data_encipherment=False,
                key_agreement=False,
                key_cert_sign=key_cert_sign,
                crl_sign=crl_sign,
                encipher_only=False,
                decipher_only=False,
            ),
            critical=True,
        )
    if extra_critical_extension is not None:
        oid, val = extra_critical_extension
        builder = builder.add_extension(x509.UnrecognizedExtension(oid, val), critical=True)
    return builder.sign(issuer_key, hashes.SHA384())


def build_test_pki(
    now: datetime = BASE_TIME,
    *,
    num_intermediates: int = 2,
    interm_path_lengths: list[int | None] | None = None,
    leaf_curve: ec.EllipticCurve | None = None,
    leaf_not_before: datetime | None = None,
    leaf_not_after: datetime | None = None,
    interm_not_after: datetime | None = None,
    root_not_after: datetime | None = None,
    leaf_is_ca: bool = False,
    leaf_digital_signature: bool = True,
    leaf_key_cert_sign: bool = False,
    leaf_include_ku: bool = True,
    interm_is_ca: bool = True,
    interm_key_cert_sign: bool = True,
    leaf_aki_override: bytes | None = None,
    leaf_extra_critical: tuple[ObjectIdentifier, bytes] | None = None,
) -> FakePKI:
    root_key = ec.generate_private_key(ec.SECP384R1())
    root_cert = _issue_cert(
        subject_cn="test.nitro-enclaves",
        public_key=root_key.public_key(),
        issuer_cert=None,
        issuer_key=root_key,
        not_before=now - timedelta(days=365),
        not_after=root_not_after or (now + timedelta(days=3650)),
        is_ca=True,
        key_cert_sign=True,
        crl_sign=True,
    )

    interm_keys: list[ec.EllipticCurvePrivateKey] = []
    interm_certs: list[x509.Certificate] = []
    parent_key = root_key
    parent_cert = root_cert
    for idx in range(num_intermediates):
        key = ec.generate_private_key(ec.SECP384R1())
        pl = interm_path_lengths[idx] if interm_path_lengths else None
        cert = _issue_cert(
            subject_cn=f"interm-{idx}.nitro-enclaves",
            public_key=key.public_key(),
            issuer_cert=parent_cert,
            issuer_key=parent_key,
            not_before=now - timedelta(days=30),
            not_after=interm_not_after or (now + timedelta(days=365)),
            is_ca=interm_is_ca,
            path_length=pl,
            key_cert_sign=interm_key_cert_sign,
            crl_sign=True,
        )
        interm_keys.append(key)
        interm_certs.append(cert)
        parent_key = key
        parent_cert = cert

    leaf_key = ec.generate_private_key(leaf_curve or ec.SECP384R1())
    leaf_cert = _issue_cert(
        subject_cn="i-0123456789abcdef0",
        public_key=leaf_key.public_key(),
        issuer_cert=parent_cert,
        issuer_key=parent_key,
        not_before=leaf_not_before or (now - timedelta(hours=1)),
        not_after=leaf_not_after or (now + timedelta(hours=3)),
        is_ca=leaf_is_ca,
        include_key_usage=leaf_include_ku,
        digital_signature=leaf_digital_signature,
        key_cert_sign=leaf_key_cert_sign,
        aki_override=leaf_aki_override,
        extra_critical_extension=leaf_extra_critical,
    )
    return FakePKI(
        root_key=root_key,
        root_cert=root_cert,
        interm_keys=interm_keys,
        interm_certs=interm_certs,
        leaf_key=leaf_key,
        leaf_cert=leaf_cert,
    )


def generate_rsa_keypair(bits: int = 2048) -> tuple[rsa.RSAPrivateKey, bytes]:
    priv = rsa.generate_private_key(public_exponent=65537, key_size=bits)
    spki = priv.public_key().public_bytes(
        encoding=serialization.Encoding.DER,
        format=serialization.PublicFormat.SubjectPublicKeyInfo,
    )
    return priv, spki


def sign_attestation_document(
    pki: FakePKI,
    *,
    nonce: bytes | None,
    public_key: bytes | None,
    pcrs: dict[int, bytes],
    timestamp_ms: int | None = None,
    tagged: bool = False,
    protected_map: dict[int, Any] | None = None,
    unprotected: dict[Any, Any] | None = None,
    payload_overrides: dict[str, Any] | None = None,
    signing_key: ec.EllipticCurvePrivateKey | None = None,
    hash_alg: hashes.HashAlgorithm | None = None,
    cabundle_override: list[bytes] | None = None,
) -> bytes:
    if timestamp_ms is None:
        timestamp_ms = int(BASE_TIME.timestamp() * 1000)
    payload: dict[str, Any] = {
        "module_id": "i-0123456789abcdef0-enc0123456789abcdef",
        "digest": "SHA384",
        "timestamp": timestamp_ms,
        "pcrs": pcrs,
        "certificate": pki.leaf_der(),
        "cabundle": pki.cabundle_der() if cabundle_override is None else cabundle_override,
        "public_key": public_key,
        "user_data": None,
        "nonce": nonce,
    }
    if payload_overrides:
        for k, v in payload_overrides.items():
            if v is _DELETE:
                payload.pop(k, None)
            else:
                payload[k] = v

    protected_bytes = cbor2.dumps({1: -35} if protected_map is None else protected_map)
    payload_bytes = cbor2.dumps(payload)
    sig_structure = cbor2.dumps(["Signature1", protected_bytes, b"", payload_bytes])
    signer = signing_key or pki.leaf_key
    der_sig = signer.sign(sig_structure, ec.ECDSA(hash_alg or hashes.SHA384()))
    r_int, s_int = decode_dss_signature(der_sig)
    coord_size = (signer.curve.key_size + 7) // 8
    raw_sig = r_int.to_bytes(coord_size, "big") + s_int.to_bytes(coord_size, "big")
    cose_array = [protected_bytes, {} if unprotected is None else unprotected, payload_bytes, raw_sig]
    outer: Any = cbor2.CBORTag(18, cose_array) if tagged else cose_array
    return cbor2.dumps(outer)


_DELETE = object()


def _as_list(value: Any) -> list[Any]:
    return list(value) if isinstance(value, list) else [value]


def _match_wildcard(pattern: str, text: str) -> bool:
    if pattern == "*":
        return True
    if "*" not in pattern:
        return pattern == text
    parts = pattern.split("*")
    if not text.startswith(parts[0]) or not text.endswith(parts[-1]):
        return False
    pos = len(parts[0])
    end = len(text) - len(parts[-1])
    for part in parts[1:-1]:
        idx = text.find(part, pos, end)
        if idx == -1:
            return False
        pos = idx + len(part)
    return True


def _eval_condition_operator(operator: str, key: str, policy_vals: list[Any], req_ctx: dict[str, Any]) -> bool:
    present = key in req_ctx and req_ctx[key] is not None
    raw_val = req_ctx.get(key)

    if operator == "Null":
        want_null = str(policy_vals[0]).lower() == "true"
        return (not present) == want_null

    if operator == "ArnNotEquals":
        if not present:
            return True
        return all(str(raw_val) != str(pv) for pv in policy_vals)

    if operator == "StringEquals":
        if not present:
            return False
        return any(str(raw_val) == str(pv) for pv in policy_vals)

    if operator == "StringEqualsIgnoreCase":
        if not present:
            return False
        return any(str(raw_val).lower() == str(pv).lower() for pv in policy_vals)

    if operator == "StringNotEquals":
        if not present:
            return True
        return all(str(raw_val) != str(pv) for pv in policy_vals)

    if operator == "StringNotEqualsIgnoreCase":
        if not present:
            return True
        return all(str(raw_val).lower() != str(pv).lower() for pv in policy_vals)

    if operator == "ForAllValues:StringEquals":
        if not present:
            return True
        req_vals = _as_list(raw_val)
        return all(any(str(rv) == str(pv) for pv in policy_vals) for rv in req_vals)

    if operator == "ForAnyValue:StringNotEquals":
        if not present:
            return True
        req_vals = _as_list(raw_val)
        if not req_vals:
            return True
        return any(all(str(rv) != str(pv) for pv in policy_vals) for rv in req_vals)

    raise AssertionError(f"unsupported IAM operator in test evaluator: {operator}")


def _principal_matches(stmt_principal: Any, principal_arn: str, account_id: str) -> bool:
    if stmt_principal == "*":
        return True
    if isinstance(stmt_principal, dict) and "AWS" in stmt_principal:
        allowed = _as_list(stmt_principal["AWS"])
        root_arn = f"arn:aws:iam::{account_id}:root"
        for candidate in allowed:
            if candidate == "*" or candidate == principal_arn:
                return True
            if candidate == root_arn and principal_arn.startswith(f"arn:aws:iam::{account_id}:"):
                return True
    return False


def evaluate_policy(
    policy: dict[str, Any],
    *,
    principal_arn: str,
    action: str,
    resource: str,
    context: dict[str, Any],
    account_id: str = ACCOUNT_ID,
    is_resource_policy: bool = True,
) -> str:
    """Return 'explicit_deny', 'allow', or 'implicit_deny' using AWS IAM condition rules."""
    allowed = False
    for stmt in policy["Statement"]:
        if is_resource_policy and not _principal_matches(stmt.get("Principal"), principal_arn, account_id):
            continue
        if not any(_match_wildcard(a, action) for a in _as_list(stmt["Action"])):
            continue
        if not any(_match_wildcard(r, resource) for r in _as_list(stmt["Resource"])):
            continue
        cond_block = stmt.get("Condition", {})
        cond_ok = True
        for op, kv in cond_block.items():
            for key, raw_pv in kv.items():
                if not _eval_condition_operator(op, key, _as_list(raw_pv), context):
                    cond_ok = False
                    break
            if not cond_ok:
                break
        if not cond_ok:
            continue
        if stmt["Effect"] == "Deny":
            return "explicit_deny"
        if stmt["Effect"] == "Allow":
            allowed = True
    return "allow" if allowed else "implicit_deny"


def _openssl_ber_cms_encrypt(public_key_spki_der: bytes, plaintext: bytes) -> bytes:
    """Wrap plaintext into a real OpenSSL BER indefinite-length CMS EnvelopedData for an RSA SPKI key."""
    openssl_path = shutil.which("openssl")
    assert openssl_path is not None, "openssl binary is required for CMS BER roundtrip tests"

    # OpenSSL `cms -encrypt -recip` needs an X.509 certificate wrapping the recipient RSA public key.
    # For testing, sign a temporary cert carrying the exact recipient RSA public key with a throwaway CA key.
    pub = serialization.load_der_public_key(public_key_spki_der)
    ca_key = ec.generate_private_key(ec.SECP384R1())
    now = datetime.now(UTC)
    subject = x509.Name([x509.NameAttribute(NameOID.COMMON_NAME, "kms-recipient-ephemeral")])
    cert = (
        x509.CertificateBuilder()
        .subject_name(subject)
        .issuer_name(subject)
        .public_key(pub)
        .serial_number(x509.random_serial_number())
        .not_valid_before(now - timedelta(minutes=5))
        .not_valid_after(now + timedelta(hours=1))
        .add_extension(
            x509.KeyUsage(
                digital_signature=False,
                content_commitment=False,
                key_encipherment=True,
                data_encipherment=False,
                key_agreement=False,
                key_cert_sign=False,
                crl_sign=False,
                encipher_only=False,
                decipher_only=False,
            ),
            critical=True,
        )
        .sign(ca_key, hashes.SHA384())
    )

    with tempfile.TemporaryDirectory() as tmp:
        cert_file = Path(tmp) / "recip.pem"
        plain_file = Path(tmp) / "plain.bin"
        out_file = Path(tmp) / "out.cms"
        cert_file.write_bytes(cert.public_bytes(serialization.Encoding.PEM))
        plain_file.write_bytes(plaintext)
        subprocess.run(
            [
                openssl_path,
                "cms",
                "-encrypt",
                "-binary",
                "-stream",
                "-aes-256-cbc",
                "-outform",
                "DER",
                "-in",
                str(plain_file),
                "-out",
                str(out_file),
                "-recip",
                str(cert_file),
                "-keyopt",
                "rsa_padding_mode:oaep",
                "-keyopt",
                "rsa_oaep_md:sha256",
                "-keyopt",
                "rsa_mgf1_md:sha256",
            ],
            check=True,
            capture_output=True,
        )
        return out_file.read_bytes()


def _client_error(op: str, code: str, message: str = "denied") -> ClientError:
    return ClientError({"Error": {"Code": code, "Message": message}}, op)


@dataclass
class _FakeKeyRecord:
    key_id: str
    key_arn: str
    policy: dict[str, Any]
    tags: dict[str, str]
    key_manager: str = "CUSTOMER"
    key_state: str = "Enabled"
    deletion_date: datetime | None = None
    inaccessible: bool = False
    ciphertexts: dict[bytes, tuple[bytes, dict[str, str]]] = field(default_factory=dict)


class LocalAWSBackend:
    """In-memory STS + KMS simulator enforcing generated IAM/KMS policies and OpenSSL BER CMS wrapping."""

    def __init__(
        self,
        *,
        account_id: str = ACCOUNT_ID,
        region: str = REGION,
        pcr8_service_map: dict[str, str] | None = None,
        permissive_decrypt_bug: bool = False,
        return_plaintext_bug: bool = False,
        mismatched_key_id_bug: bool = False,
    ) -> None:
        self.account_id = account_id
        self.region = region
        self.pcr8_service_map = pcr8_service_map or {}
        self.permissive_decrypt_bug = permissive_decrypt_bug
        self.return_plaintext_bug = return_plaintext_bug
        self.mismatched_key_id_bug = mismatched_key_id_bug
        self.keys: dict[str, _FakeKeyRecord] = {}
        self.role_policies: dict[str, dict[str, Any]] = {}
        self.role_boundaries: dict[str, dict[str, Any]] = {}
        self.assume_role_calls: list[dict[str, Any]] = []
        self._key_seq = 0
        self._ct_seq = 0

    def register_issuer_role(
        self,
        role_arn: str,
        *,
        identity_policy: dict[str, Any],
        permissions_boundary: dict[str, Any],
    ) -> None:
        self.role_policies[role_arn] = identity_policy
        self.role_boundaries[role_arn] = permissions_boundary

    def seed_key(
        self,
        *,
        tags: dict[str, str],
        key_manager: str = "CUSTOMER",
        key_state: str = "Enabled",
        deletion_date: datetime | None = None,
        inaccessible: bool = False,
    ) -> _FakeKeyRecord:
        self._key_seq += 1
        kid = f"00000000-0000-4000-8000-{self._key_seq:012x}"
        karn = f"arn:aws:kms:{self.region}:{self.account_id}:key/{kid}"
        rec = _FakeKeyRecord(
            key_id=kid,
            key_arn=karn,
            policy={"Version": "2012-10-17", "Statement": []},
            tags=dict(tags),
            key_manager=key_manager,
            key_state=key_state,
            deletion_date=deletion_date,
            inaccessible=inaccessible,
        )
        self.keys[kid] = rec
        self.keys[karn] = rec
        return rec

    def make_session(self, principal_arn: str = ADMIN_ARN) -> boto3.Session:
        backend = self

        class _BoundSession(boto3.Session):
            def client(self, service_name: str, *args: Any, **kwargs: Any) -> Any:
                if service_name == "sts":
                    return _FakeSTSClient(backend, principal_arn)
                if service_name == "kms":
                    return _FakeKMSClient(backend, principal_arn)
                raise AssertionError(f"unexpected AWS client requested: {service_name}")

        return _BoundSession(
            aws_access_key_id="test-local-only",
            aws_secret_access_key="test-local-only",
            region_name=self.region,
        )

    def assumed_session_factory(self, creds: dict[str, Any], region: str) -> boto3.Session:
        assert region == self.region
        role_arn = creds["SessionToken"].removeprefix("assumed:")
        return self.make_session(principal_arn=role_arn)

    def _authorize(
        self,
        *,
        principal_arn: str,
        action: str,
        record: _FakeKeyRecord,
        context: dict[str, Any],
    ) -> None:
        kp_result = evaluate_policy(
            record.policy,
            principal_arn=principal_arn,
            action=action,
            resource="*",
            context=context,
            account_id=self.account_id,
            is_resource_policy=True,
        )
        if kp_result != "allow":
            raise _client_error(action, "AccessDeniedException", f"key policy {kp_result}")

        if principal_arn in self.role_policies:
            rp_result = evaluate_policy(
                self.role_policies[principal_arn],
                principal_arn=principal_arn,
                action=action,
                resource=record.key_arn,
                context=context,
                account_id=self.account_id,
                is_resource_policy=False,
            )
            if rp_result != "allow":
                raise _client_error(action, "AccessDeniedException", f"role policy {rp_result}")

        if principal_arn in self.role_boundaries:
            pb_result = evaluate_policy(
                self.role_boundaries[principal_arn],
                principal_arn=principal_arn,
                action=action,
                resource=record.key_arn,
                context=context,
                account_id=self.account_id,
                is_resource_policy=False,
            )
            if pb_result != "allow":
                raise _client_error(action, "AccessDeniedException", f"boundary {pb_result}")


class _FakeSTSClient:
    def __init__(self, backend: LocalAWSBackend, principal_arn: str) -> None:
        self._backend = backend
        self._principal_arn = principal_arn

    def get_caller_identity(self) -> dict[str, str]:
        return {
            "UserId": "AROAEXAMPLE:session",
            "Account": self._backend.account_id,
            "Arn": self._principal_arn,
        }

    def assume_role(self, **kwargs: Any) -> dict[str, Any]:
        self._backend.assume_role_calls.append(dict(kwargs))
        return {
            "Credentials": {
                "AccessKeyId": "test-assumed-key",
                "SecretAccessKey": "test-assumed-secret",
                "SessionToken": f"assumed:{kwargs['RoleArn']}",
                "Expiration": datetime.now(UTC) + timedelta(minutes=15),
            }
        }


class _FakeKMSClient:
    def __init__(self, backend: LocalAWSBackend, principal_arn: str) -> None:
        self._backend = backend
        self._principal_arn = principal_arn

    def create_key(self, **kwargs: Any) -> dict[str, Any]:
        policy = json.loads(kwargs["Policy"])
        lockout = evaluate_policy(
            policy,
            principal_arn=self._principal_arn,
            action="kms:PutKeyPolicy",
            resource="*",
            context={"aws:PrincipalArn": self._principal_arn},
            account_id=self._backend.account_id,
            is_resource_policy=True,
        )
        if lockout != "allow":
            raise _client_error("CreateKey", "MalformedPolicyDocumentException", "lockout check failed")

        self._backend._key_seq += 1
        kid = f"11111111-1111-4111-8111-{self._backend._key_seq:012x}"
        karn = f"arn:aws:kms:{self._backend.region}:{self._backend.account_id}:key/{kid}"
        tags = {t["TagKey"]: t["TagValue"] for t in kwargs.get("Tags", [])}
        rec = _FakeKeyRecord(key_id=kid, key_arn=karn, policy=policy, tags=tags)
        self._backend.keys[kid] = rec
        self._backend.keys[karn] = rec
        return {"KeyMetadata": {"KeyId": kid, "Arn": karn, "KeyState": rec.key_state, "KeyManager": "CUSTOMER"}}

    def _build_request_context(
        self,
        record: _FakeKeyRecord,
        enc_ctx: dict[str, str] | None,
        recipient: dict[str, Any] | None,
    ) -> tuple[dict[str, Any], bytes | None]:
        req_ctx: dict[str, Any] = {"aws:PrincipalArn": self._principal_arn}
        for tk, tv in record.tags.items():
            req_ctx[f"aws:ResourceTag/{tk}"] = tv
        if enc_ctx:
            req_ctx["kms:EncryptionContextKeys"] = list(enc_ctx.keys())
            for ck, cv in enc_ctx.items():
                req_ctx[f"kms:EncryptionContext:{ck}"] = cv

        recip_pub: bytes | None = None
        if recipient is not None:
            if recipient.get("KeyEncryptionAlgorithm") != "RSAES_OAEP_SHA_256":
                raise _client_error("Decrypt", "ValidationException", "invalid KeyEncryptionAlgorithm")
            raw_doc = recipient["AttestationDocument"]
            outer = cbor2.loads(raw_doc)
            cose = outer.value if isinstance(outer, cbor2.CBORTag) else outer
            payload = cbor2.loads(cose[2])
            recip_pub = payload["public_key"]
            for idx, val in payload["pcrs"].items():
                hex_val = val.hex()
                req_ctx[f"kms:RecipientAttestation:PCR{idx}"] = hex_val
                if idx == 0:
                    req_ctx["kms:RecipientAttestation:ImageSha384"] = hex_val
                if idx == 8 and hex_val in self._backend.pcr8_service_map:
                    req_ctx["kms:RecipientAttestation:PCR8:ServiceName"] = self._backend.pcr8_service_map[hex_val]
        return req_ctx, recip_pub

    def encrypt(self, **kwargs: Any) -> dict[str, Any]:
        rec = self._backend.keys[kwargs["KeyId"]]
        if rec.key_state != "Enabled":
            raise _client_error("Encrypt", "DisabledException")
        enc_ctx = kwargs.get("EncryptionContext") or {}
        req_ctx, _ = self._build_request_context(rec, enc_ctx, None)
        self._backend._authorize(
            principal_arn=self._principal_arn,
            action="kms:Encrypt",
            record=rec,
            context=req_ctx,
        )
        self._backend._ct_seq += 1
        blob = f"ct-{self._backend._ct_seq:08d}".encode("ascii")
        rec.ciphertexts[blob] = (bytes(kwargs["Plaintext"]), dict(enc_ctx))
        return {"CiphertextBlob": blob, "KeyId": rec.key_arn}

    def decrypt(self, **kwargs: Any) -> dict[str, Any]:
        rec = self._backend.keys[kwargs["KeyId"]]
        if rec.key_state != "Enabled":
            raise _client_error("Decrypt", "DisabledException")
        enc_ctx = kwargs.get("EncryptionContext") or {}
        recipient = kwargs.get("Recipient")
        req_ctx, recip_pub = self._build_request_context(rec, enc_ctx, recipient)
        if not self._backend.permissive_decrypt_bug:
            self._backend._authorize(
                principal_arn=self._principal_arn,
                action="kms:Decrypt",
                record=rec,
                context=req_ctx,
            )
        blob = kwargs["CiphertextBlob"]
        if blob not in rec.ciphertexts:
            raise _client_error("Decrypt", "InvalidCiphertextException")
        plaintext, stored_ctx = rec.ciphertexts[blob]
        if stored_ctx != enc_ctx:
            raise _client_error("Decrypt", "InvalidCiphertextException")
        returned_key = rec.key_arn
        if self._backend.mismatched_key_id_bug:
            returned_key = f"arn:aws:kms:{self._backend.region}:{self._backend.account_id}:key/deadbeef-0000-4000-8000-000000000000"
        if recipient is None or self._backend.return_plaintext_bug:
            return {"KeyId": returned_key, "Plaintext": plaintext}
        assert recip_pub is not None
        cms_ber = _openssl_ber_cms_encrypt(recip_pub, plaintext)
        return {"KeyId": returned_key, "CiphertextForRecipient": cms_ber}

    def generate_data_key(self, **kwargs: Any) -> dict[str, Any]:
        rec = self._backend.keys[kwargs["KeyId"]]
        req_ctx, _ = self._build_request_context(rec, kwargs.get("EncryptionContext"), None)
        self._backend._authorize(
            principal_arn=self._principal_arn,
            action="kms:GenerateDataKey",
            record=rec,
            context=req_ctx,
        )
        return {"Plaintext": os.urandom(32), "CiphertextBlob": b"unused", "KeyId": rec.key_arn}

    def describe_key(self, **kwargs: Any) -> dict[str, Any]:
        rec = self._backend.keys[kwargs["KeyId"]]
        if rec.inaccessible:
            raise _client_error("DescribeKey", "AccessDeniedException")
        meta: dict[str, Any] = {
            "KeyId": rec.key_id,
            "Arn": rec.key_arn,
            "KeyState": rec.key_state,
            "KeyManager": rec.key_manager,
        }
        if rec.deletion_date is not None:
            meta["DeletionDate"] = rec.deletion_date
        return {"KeyMetadata": meta}

    def disable_key(self, **kwargs: Any) -> dict[str, Any]:
        rec = self._backend.keys[kwargs["KeyId"]]
        rec.key_state = "Disabled"
        return {}

    def schedule_key_deletion(self, **kwargs: Any) -> dict[str, Any]:
        rec = self._backend.keys[kwargs["KeyId"]]
        days = kwargs["PendingWindowInDays"]
        assert 7 <= days <= 30
        rec.key_state = "PendingDeletion"
        rec.deletion_date = BASE_TIME + timedelta(days=days)
        return {
            "KeyId": rec.key_id,
            "DeletionDate": rec.deletion_date,
            "KeyState": "PendingDeletion",
            "PendingWindowInDays": days,
        }

    def list_keys(self, **kwargs: Any) -> dict[str, Any]:
        unique = {r.key_id: r for r in self._backend.keys.values()}
        return {
            "Keys": [{"KeyId": r.key_id, "KeyArn": r.key_arn} for r in unique.values()],
            "Truncated": False,
        }

    def list_resource_tags(self, **kwargs: Any) -> dict[str, Any]:
        rec = self._backend.keys[kwargs["KeyId"]]
        if rec.inaccessible:
            raise _client_error("ListResourceTags", "AccessDeniedException")
        return {
            "Tags": [{"TagKey": k, "TagValue": v} for k, v in rec.tags.items()],
            "Truncated": False,
        }


def test_pinned_aws_nitro_root_g1_matches_fixture_and_rejects_untrusted_root() -> None:
    fixture_pem = ROOT_FIXTURE_PATH.read_text(encoding="ascii")
    assert fixture_pem.strip() == attest.AWS_NITRO_ROOT_G1_PEM.strip()
    fixture_cert = x509.load_pem_x509_certificate(fixture_pem.encode("ascii"))

    root = attest.pinned_aws_root_certificate()
    assert fixture_cert.public_bytes(serialization.Encoding.DER) == root.public_bytes(
        serialization.Encoding.DER
    )
    assert root.fingerprint(hashes.SHA256()).hex() == attest.AWS_NITRO_ROOT_G1_SHA256
    assert root.subject.get_attributes_for_oid(NameOID.COMMON_NAME)[0].value == "aws.nitro-enclaves"

    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    nonce = b"pinned-root-check-nonce"
    doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX)},
    )
    with pytest.raises(attest.AttestationError, match="pinned root"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, now=BASE_TIME)


@pytest.mark.parametrize("tagged", [False, True])
def test_verify_accepts_valid_pcr0_and_pcr17_documents(tagged: bool) -> None:
    pki = build_test_pki(num_intermediates=2, interm_path_lengths=[1, 0])
    _, pub_spki = generate_rsa_keypair()
    nonce = b"valid-challenge-nonce-01"
    pcrs = {
        0: bytes.fromhex(PCR0_HEX),
        8: bytes.fromhex(PCR8_HEX),
        17: bytes.fromhex(PCR17_HEX),
    }
    doc = sign_attestation_document(pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs, tagged=tagged)

    attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)
    attest.verify(
        nonce,
        doc,
        pub_spki,
        {"pcr17": PCR17_HEX, "pcr8_service_name": "ecs.amazonaws.com"},
        root_cert=pki.root_cert,
        now=BASE_TIME,
    )


def test_verify_rejects_cose_signature_and_structure_tampering() -> None:
    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    nonce = b"nonce-cose-checks"
    pcrs = {0: bytes.fromhex(PCR0_HEX)}
    valid = sign_attestation_document(pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)

    with pytest.raises(attest.AttestationError, match="trailing bytes"):
        attest.verify(nonce, valid + b"\x00", pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    cose = cbor2.loads(valid)
    bad_sig = bytearray(cose[3])
    bad_sig[-1] ^= 0x01
    tampered_sig_doc = cbor2.dumps([cose[0], cose[1], cose[2], bytes(bad_sig)])
    with pytest.raises(attest.AttestationError, match="signature verification failed"):
        attest.verify(nonce, tampered_sig_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    tampered_payload = bytearray(cose[2])
    tampered_payload[-1] ^= 0x01
    tampered_payload_doc = cbor2.dumps([cose[0], cose[1], bytes(tampered_payload), cose[3]])
    with pytest.raises(attest.AttestationError):
        attest.verify(nonce, tampered_payload_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    wrong_tag_doc = cbor2.dumps(cbor2.CBORTag(17, cose))
    with pytest.raises(attest.AttestationError, match="CBOR tag"):
        attest.verify(nonce, wrong_tag_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    bad_alg_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs=pcrs,
        protected_map={1: -7},
    )
    with pytest.raises(attest.AttestationError, match="ES384"):
        attest.verify(nonce, bad_alg_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    non_empty_unprotected = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs=pcrs,
        unprotected={4: b"kid"},
    )
    with pytest.raises(attest.AttestationError, match="unprotected header"):
        attest.verify(nonce, non_empty_unprotected, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)


def test_verify_rejects_time_nonce_public_key_and_pcr_mismatches() -> None:
    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    _, other_pub_spki = generate_rsa_keypair()
    nonce = b"fresh-nonce-1234"
    pcrs = {0: bytes.fromhex(PCR0_HEX), 17: bytes.fromhex(PCR17_HEX), 8: bytes.fromhex(PCR8_HEX)}

    old_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs=pcrs,
        timestamp_ms=int((BASE_TIME - timedelta(seconds=301)).timestamp() * 1000),
    )
    with pytest.raises(attest.AttestationError, match="too old"):
        attest.verify(nonce, old_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    future_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs=pcrs,
        timestamp_ms=int((BASE_TIME + timedelta(seconds=31)).timestamp() * 1000),
    )
    with pytest.raises(attest.AttestationError, match="future"):
        attest.verify(nonce, future_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    valid_doc = sign_attestation_document(pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)

    with pytest.raises(attest.AttestationError, match="nonce mismatch"):
        attest.verify(b"different-nonce", valid_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    with pytest.raises(attest.AttestationError, match="public_key mismatch"):
        attest.verify(nonce, valid_doc, other_pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    with pytest.raises(attest.AttestationError, match="pcr0 measurement mismatch"):
        attest.verify(nonce, valid_doc, pub_spki, {"pcr0": WRONG_PCR_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    with pytest.raises(attest.AttestationError, match="pcr17 measurement mismatch"):
        attest.verify(nonce, valid_doc, pub_spki, {"pcr17": WRONG_PCR_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    debug_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(DEBUG_ZERO_PCR_HEX), 17: bytes.fromhex(PCR17_HEX), 8: bytes.fromhex(DEBUG_ZERO_PCR_HEX)},
    )
    with pytest.raises(attest.AttestationError, match="all-zero debug"):
        attest.verify(nonce, debug_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)
    with pytest.raises(attest.AttestationError, match="PCR8"):
        attest.verify(
            nonce,
            debug_doc,
            pub_spki,
            {"pcr17": PCR17_HEX, "pcr8_service_name": "ecs.amazonaws.com"},
            root_cert=pki.root_cert,
            now=BASE_TIME,
        )

    missing_pcr_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX)},
    )
    with pytest.raises(attest.AttestationError, match="missing required pcr17"):
        attest.verify(nonce, missing_pcr_doc, pub_spki, {"pcr17": PCR17_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    unknown_field_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs=pcrs,
        payload_overrides={"unexpected_field": b"x"},
    )
    with pytest.raises(attest.AttestationError, match="unexpected attestation payload fields"):
        attest.verify(nonce, unknown_field_doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    ec_pub_der = ec.generate_private_key(ec.SECP384R1()).public_key().public_bytes(
        serialization.Encoding.DER, serialization.PublicFormat.SubjectPublicKeyInfo
    )
    with pytest.raises(attest.AttestationError, match="RSA public key"):
        attest.verify(nonce, valid_doc, ec_pub_der, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)

    _, small_rsa_spki = generate_rsa_keypair(bits=1024)
    small_rsa_doc = sign_attestation_document(pki, nonce=nonce, public_key=small_rsa_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="2048 bits"):
        attest.verify(nonce, small_rsa_doc, small_rsa_spki, {"pcr0": PCR0_HEX}, root_cert=pki.root_cert, now=BASE_TIME)


def test_verify_rejects_invalid_certificate_chains() -> None:
    _, pub_spki = generate_rsa_keypair()
    nonce = b"cert-chain-nonce"
    pcrs = {0: bytes.fromhex(PCR0_HEX)}

    expired_leaf_pki = build_test_pki(leaf_not_after=BASE_TIME - timedelta(minutes=1))
    doc = sign_attestation_document(expired_leaf_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="validity period"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=expired_leaf_pki.root_cert, now=BASE_TIME)

    future_leaf_pki = build_test_pki(leaf_not_before=BASE_TIME + timedelta(minutes=1))
    doc = sign_attestation_document(future_leaf_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="validity period"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=future_leaf_pki.root_cert, now=BASE_TIME)

    bad_pathlen_pki = build_test_pki(num_intermediates=2, interm_path_lengths=[0, 0])
    doc = sign_attestation_document(bad_pathlen_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="pathLenConstraint"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=bad_pathlen_pki.root_cert, now=BASE_TIME)

    ca_leaf_pki = build_test_pki(leaf_is_ca=True)
    doc = sign_attestation_document(ca_leaf_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="must not be a CA"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=ca_leaf_pki.root_cert, now=BASE_TIME)

    non_ca_interm_pki = build_test_pki(num_intermediates=1, interm_is_ca=False)
    doc = sign_attestation_document(non_ca_interm_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="not a CA"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=non_ca_interm_pki.root_cert, now=BASE_TIME)

    no_certsign_pki = build_test_pki(num_intermediates=1, interm_key_cert_sign=False)
    doc = sign_attestation_document(no_certsign_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="keyCertSign"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=no_certsign_pki.root_cert, now=BASE_TIME)

    no_digsig_leaf_pki = build_test_pki(leaf_digital_signature=False)
    doc = sign_attestation_document(no_digsig_leaf_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="digitalSignature"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=no_digsig_leaf_pki.root_cert, now=BASE_TIME)

    p256_leaf_pki = build_test_pki(leaf_curve=ec.SECP256R1())
    doc = sign_attestation_document(p256_leaf_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs, hash_alg=hashes.SHA256())
    with pytest.raises(attest.AttestationError):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=p256_leaf_pki.root_cert, now=BASE_TIME)

    crit_ext_pki = build_test_pki(leaf_extra_critical=(ObjectIdentifier("1.2.3.4.5.6.7"), b"\x05\x00"))
    doc = sign_attestation_document(crit_ext_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="critical certificate extension"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=crit_ext_pki.root_cert, now=BASE_TIME)

    bad_aki_pki = build_test_pki(leaf_aki_override=b"\x00" * 20)
    doc = sign_attestation_document(bad_aki_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs)
    with pytest.raises(attest.AttestationError, match="AKI"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=bad_aki_pki.root_cert, now=BASE_TIME)

    good_pki = build_test_pki(num_intermediates=2)
    reversed_bundle = list(reversed(good_pki.cabundle_der()))
    doc = sign_attestation_document(good_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs, cabundle_override=reversed_bundle)
    with pytest.raises(attest.AttestationError, match="pinned root"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=good_pki.root_cert, now=BASE_TIME)

    dup_bundle = [good_pki.root_cert.public_bytes(serialization.Encoding.DER), *good_pki.cabundle_der()]
    doc = sign_attestation_document(good_pki, nonce=nonce, public_key=pub_spki, pcrs=pcrs, cabundle_override=dup_bundle)
    with pytest.raises(attest.AttestationError, match="duplicate certificates"):
        attest.verify(nonce, doc, pub_spki, {"pcr0": PCR0_HEX}, root_cert=good_pki.root_cert, now=BASE_TIME)


def test_kms_key_policy_and_iam_helpers_enforce_attested_least_privilege() -> None:
    measurements = {"pcr17": PCR17_HEX, "pcr8_service_name": "ecs.amazonaws.com"}
    kp = attest.kms_key_policy(
        account_id=ACCOUNT_ID,
        role_arn=ISSUER_ROLE_ARN,
        run=RUN_ID,
        vault=VAULT_ID,
        revision=REVISION_ID,
        measurements=measurements,
    )
    assert len(json.dumps(kp)) < 32768

    key_arn = f"arn:aws:kms:{REGION}:{ACCOUNT_ID}:key/11111111-1111-4111-8111-000000000001"
    rp = attest.issuer_role_policy(
        key_arn=key_arn,
        run=RUN_ID,
        vault=VAULT_ID,
        revision=REVISION_ID,
        measurements=measurements,
    )
    pb = attest.issuer_permissions_boundary(ACCOUNT_ID, REGION, RUN_ID)
    trust = attest.issuer_trust_policy(ADMIN_ARN, external_id=RUN_ID)
    assert trust["Statement"][0]["Principal"]["AWS"] == ADMIN_ARN
    assert trust["Statement"][0]["Condition"]["StringEquals"]["sts:ExternalId"] == RUN_ID

    valid_ctx = {
        "aws:PrincipalArn": ISSUER_ROLE_ARN,
        "aws:ResourceTag/RunId": RUN_ID,
        "kms:EncryptionContextKeys": ["revision", "run", "vault"],
        "kms:EncryptionContext:run": RUN_ID,
        "kms:EncryptionContext:vault": VAULT_ID,
        "kms:EncryptionContext:revision": REVISION_ID,
        "kms:RecipientAttestation:PCR17": PCR17_HEX.upper(),
        "kms:RecipientAttestation:PCR8:ServiceName": "ecs.amazonaws.com",
    }

    assert evaluate_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=valid_ctx) == "allow"
    assert evaluate_policy(rp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource=key_arn, context=valid_ctx, is_resource_policy=False) == "allow"
    assert evaluate_policy(pb, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource=key_arn, context=valid_ctx, is_resource_policy=False) == "allow"

    admin_valid_ctx = {**valid_ctx, "aws:PrincipalArn": ADMIN_ARN}
    assert evaluate_policy(kp, principal_arn=ADMIN_ARN, action="kms:Decrypt", resource="*", context=admin_valid_ctx) == "explicit_deny"

    admin_no_recip = {
        "aws:PrincipalArn": ADMIN_ARN,
        "kms:EncryptionContextKeys": ["revision", "run", "vault"],
        "kms:EncryptionContext:run": RUN_ID,
        "kms:EncryptionContext:vault": VAULT_ID,
        "kms:EncryptionContext:revision": REVISION_ID,
    }
    assert evaluate_policy(kp, principal_arn=ADMIN_ARN, action="kms:Decrypt", resource="*", context=admin_no_recip) == "explicit_deny"

    issuer_no_recip = {**admin_no_recip, "aws:PrincipalArn": ISSUER_ROLE_ARN}
    assert evaluate_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=issuer_no_recip) == "explicit_deny"

    wrong_pcr17 = {**valid_ctx, "kms:RecipientAttestation:PCR17": WRONG_PCR_HEX}
    assert evaluate_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=wrong_pcr17) == "explicit_deny"

    wrong_service = {**valid_ctx, "kms:RecipientAttestation:PCR8:ServiceName": "eks.amazonaws.com"}
    assert evaluate_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=wrong_service) == "explicit_deny"

    wrong_vault = {**valid_ctx, "kms:EncryptionContext:vault": "vault-beta"}
    assert evaluate_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=wrong_vault) == "explicit_deny"

    extra_ctx_key = {**valid_ctx, "kms:EncryptionContextKeys": ["revision", "run", "vault", "extra"]}
    assert evaluate_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=extra_ctx_key) == "explicit_deny"

    for forbidden in ("kms:GenerateDataKey", "kms:DeriveSharedSecret", "kms:ReEncryptTo", "kms:CreateGrant"):
        assert evaluate_policy(kp, principal_arn=ISSUER_ROLE_ARN, action=forbidden, resource="*", context=valid_ctx) == "explicit_deny"

    for admin_action in ("kms:PutKeyPolicy", "kms:DescribeKey", "kms:DisableKey", "kms:ScheduleKeyDeletion", "kms:ListResourceTags"):
        assert evaluate_policy(kp, principal_arn=ADMIN_ARN, action=admin_action, resource="*", context={"aws:PrincipalArn": ADMIN_ARN}) == "allow"

    wrong_run_tag = {**valid_ctx, "aws:ResourceTag/RunId": OTHER_RUN_ID}
    assert evaluate_policy(rp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource=key_arn, context=wrong_run_tag, is_resource_policy=False) == "implicit_deny"
    assert evaluate_policy(pb, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource=key_arn, context=wrong_run_tag, is_resource_policy=False) == "implicit_deny"


def test_vault_key_validation_lifecycle_cleanup_and_negative_probe() -> None:
    backend = LocalAWSBackend(pcr8_service_map={PCR8_HEX: "ecs.amazonaws.com"})
    admin_session = backend.make_session(ADMIN_ARN)
    measurements = {"pcr17": PCR17_HEX, "pcr8_service_name": "ecs.amazonaws.com"}

    with pytest.raises(ValueError, match="rzm-"):
        attest.VaultKey(admin_session, "rzm-UPPERCASE123", VAULT_ID, REVISION_ID, measurements, ISSUER_ROLE_ARN)
    with pytest.raises(ValueError, match="pcr0 or pcr17"):
        attest.VaultKey(admin_session, RUN_ID, VAULT_ID, REVISION_ID, {"pcr8": PCR8_HEX}, ISSUER_ROLE_ARN)
    with pytest.raises(ValueError, match="all-zero"):
        attest.VaultKey(admin_session, RUN_ID, VAULT_ID, REVISION_ID, {"pcr0": DEBUG_ZERO_PCR_HEX}, ISSUER_ROLE_ARN)
    with pytest.raises(ValueError, match="role_arn"):
        attest.VaultKey(admin_session, RUN_ID, VAULT_ID, REVISION_ID, measurements, "arn:aws:iam::123456789012:root")

    vk = attest.VaultKey(
        admin_session,
        RUN_ID,
        VAULT_ID,
        REVISION_ID,
        measurements,
        ISSUER_ROLE_ARN,
        assumed_session_factory=backend.assumed_session_factory,
    )
    vault_secret = os.urandom(32)
    wrapped_blob = vk.create(vault_secret)
    assert wrapped_blob
    assert vk.key_arn is not None
    assert vk.state == attest.KeyState.ACTIVE

    backend.register_issuer_role(
        ISSUER_ROLE_ARN,
        identity_policy=vk.issuer_role_policy(),
        permissions_boundary=attest.issuer_permissions_boundary(ACCOUNT_ID, REGION, RUN_ID),
    )

    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    valid_doc = sign_attestation_document(
        pki,
        nonce=b"probe-valid",
        public_key=pub_spki,
        pcrs={17: bytes.fromhex(PCR17_HEX), 8: bytes.fromhex(PCR8_HEX)},
    )
    wrong_doc = sign_attestation_document(
        pki,
        nonce=b"probe-wrong",
        public_key=pub_spki,
        pcrs={17: bytes.fromhex(WRONG_PCR_HEX), 8: bytes.fromhex(PCR8_HEX)},
    )
    debug_doc = sign_attestation_document(
        pki,
        nonce=b"probe-debug",
        public_key=pub_spki,
        pcrs={17: bytes.fromhex(DEBUG_ZERO_PCR_HEX), 8: bytes.fromhex(DEBUG_ZERO_PCR_HEX)},
    )

    probes = vk.probe_negative_access(
        valid_document=valid_doc,
        wrong_measurement_document=wrong_doc,
        debug_document=debug_doc,
    )
    assert len(probes) == 9
    assert all(p.denied and p.error_code == "AccessDeniedException" for p in probes)

    env_vault = vk.wrap(valid_doc, None)
    env_session = vk.wrap(valid_doc, os.urandom(32))
    assert env_vault and env_session and env_vault != env_session
    assert len(backend.assume_role_calls) == 1
    assert backend.assume_role_calls[0]["RoleArn"] == ISSUER_ROLE_ARN
    scope = backend.assume_role_calls[0]["Policy"]
    assert len(scope) <= 2048 and json.loads(scope) == vk.issuer_role_policy()

    report1 = vk.close()
    assert report1.status == "pending_deletion"
    assert report1.key_state == "PendingDeletion"
    assert report1.pending_window_in_days == 7
    assert report1.already_scheduled is False
    assert report1.deletion_date is not None
    assert vk.state == attest.KeyState.CLOSED

    with pytest.raises(attest.VaultKeyError, match="state closed"):
        vk.wrap(valid_doc, None)

    report2 = vk.close()
    assert report2.status == "pending_deletion"
    assert report2.already_scheduled is True
    assert report2.deletion_date == report1.deletion_date


def test_vault_key_fail_closed_on_misconfigured_kms_responses_and_probes() -> None:
    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    doc = sign_attestation_document(
        pki,
        nonce=b"fail-closed-nonce",
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX)},
    )

    permissive_backend = LocalAWSBackend(permissive_decrypt_bug=True)
    vk_perm = attest.VaultKey(
        permissive_backend.make_session(ADMIN_ARN),
        RUN_ID,
        VAULT_ID,
        REVISION_ID,
        {"pcr0": PCR0_HEX},
        ISSUER_ROLE_ARN,
        assumed_session_factory=permissive_backend.assumed_session_factory,
    )
    vk_perm.create(os.urandom(32))
    with pytest.raises(attest.NegativeProbeFailureError, match="UNEXPECTED_SUCCESS"):
        vk_perm.probe_negative_access(valid_document=doc)

    plaintext_backend = LocalAWSBackend(return_plaintext_bug=True)
    vk_pt = attest.VaultKey(
        plaintext_backend.make_session(ADMIN_ARN),
        RUN_ID,
        VAULT_ID,
        REVISION_ID,
        {"pcr0": PCR0_HEX},
        ISSUER_ROLE_ARN,
        assumed_session_factory=plaintext_backend.assumed_session_factory,
    )
    vk_pt.create(os.urandom(32))
    with pytest.raises(attest.VaultKeyError, match="Plaintext"):
        vk_pt.wrap(doc, None)

    mismatch_backend = LocalAWSBackend(mismatched_key_id_bug=True)
    vk_mm = attest.VaultKey(
        mismatch_backend.make_session(ADMIN_ARN),
        RUN_ID,
        VAULT_ID,
        REVISION_ID,
        {"pcr0": PCR0_HEX},
        ISSUER_ROLE_ARN,
        assumed_session_factory=mismatch_backend.assumed_session_factory,
    )
    vk_mm.create(os.urandom(32))
    with pytest.raises(attest.VaultKeyError, match="mismatched KeyId"):
        vk_mm.wrap(doc, None)

    wrong_acct_backend = LocalAWSBackend(account_id="999999999999")
    vk_wrong_acct = attest.VaultKey(
        wrong_acct_backend.make_session("arn:aws:iam::999999999999:role/other-admin"),
        RUN_ID,
        VAULT_ID,
        REVISION_ID,
        {"pcr0": PCR0_HEX},
        ISSUER_ROLE_ARN,
    )
    with pytest.raises(attest.VaultKeyError, match="does not match expected account"):
        vk_wrong_acct.create(os.urandom(32))

    partial_backend = LocalAWSBackend()
    partial_session = partial_backend.make_session(ADMIN_ARN)
    orig_client = partial_session.client

    def failing_encrypt_client(service_name: str, *args: Any, **kwargs: Any) -> Any:
        client = orig_client(service_name, *args, **kwargs)
        if service_name == "kms":
            def boom(**_kw: Any) -> Any:
                raise _client_error("Encrypt", "InternalFailure", "injected failure")

            client.encrypt = boom
        return client

    partial_session.client = failing_encrypt_client  # type: ignore[method-assign]
    vk_partial = attest.VaultKey(
        partial_session,
        RUN_ID,
        VAULT_ID,
        REVISION_ID,
        {"pcr0": PCR0_HEX},
        ISSUER_ROLE_ARN,
    )
    with pytest.raises(ClientError):
        vk_partial.create(os.urandom(32))
    assert vk_partial.state == attest.KeyState.NEW
    assert vk_partial.key_arn is not None
    partial_report = vk_partial.close()
    assert partial_report.status == "pending_deletion"
    assert partial_report.key_arn == vk_partial.key_arn


def test_run_ownership_tag_discovery_and_idempotent_cleanup() -> None:
    backend = LocalAWSBackend()
    session = backend.make_session(ADMIN_ARN)

    owned_enabled = backend.seed_key(tags={"RunId": RUN_ID, "VaultId": VAULT_ID, "RevisionId": REVISION_ID})
    owned_pending = backend.seed_key(
        tags={"RunId": RUN_ID, "VaultId": "vault-2", "RevisionId": REVISION_ID},
        key_state="PendingDeletion",
        deletion_date=BASE_TIME + timedelta(days=7),
    )
    other_run = backend.seed_key(tags={"RunId": OTHER_RUN_ID})
    aws_managed = backend.seed_key(tags={"RunId": RUN_ID}, key_manager="AWS")
    foreign_denied = backend.seed_key(tags={"RunId": RUN_ID}, inaccessible=True)

    found = attest.VaultKey.find_run_keys(session, RUN_ID, account_id=ACCOUNT_ID)
    assert {item.key_id for item in found} == {owned_enabled.key_id, owned_pending.key_id}

    reports = attest.VaultKey.cleanup_run(session, RUN_ID, account_id=ACCOUNT_ID)
    by_id = {r.key_id: r for r in reports}
    assert set(by_id.keys()) == {owned_enabled.key_id, owned_pending.key_id}
    assert by_id[owned_enabled.key_id].status == "pending_deletion"
    assert by_id[owned_enabled.key_id].already_scheduled is False
    assert by_id[owned_pending.key_id].status == "pending_deletion"
    assert by_id[owned_pending.key_id].already_scheduled is True
    assert other_run.key_state == "Enabled"
    assert aws_managed.key_state == "Enabled"
    assert foreign_denied.key_state == "Enabled"


def test_cross_language_roundtrip_with_go_recipient(tmp_path: Path) -> None:
    pki = build_test_pki()
    root_pem = pki.root_cert.public_bytes(serialization.Encoding.PEM)
    cabundle_b64 = [base64.b64encode(d).decode("ascii") for d in pki.cabundle_der()]
    leaf_b64 = base64.b64encode(pki.leaf_der()).decode("ascii")
    leaf_key_pem = pki.leaf_key.private_bytes(
        encoding=serialization.Encoding.PEM,
        format=serialization.PrivateFormat.PKCS8,
        encryption_algorithm=serialization.NoEncryption(),
    )

    signer_script = tmp_path / "fake_nsm_signer.py"
    signer_script.write_text(
        f"""#!{sys.executable}
import base64, sys, cbor2
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.hazmat.primitives.asymmetric.utils import decode_dss_signature

req = cbor2.loads(sys.stdin.buffer.read())
att = req["Attestation"]
assert att["user_data"] is None
leaf_key = serialization.load_pem_private_key({leaf_key_pem!r}, password=None)
payload = {{
    "module_id": "i-roundtrip-enc01",
    "digest": "SHA384",
    "timestamp": {int(BASE_TIME.timestamp() * 1000)},
    "pcrs": {{0: bytes.fromhex({PCR0_HEX!r})}},
    "certificate": base64.b64decode({leaf_b64!r}),
    "cabundle": [base64.b64decode(x) for x in {cabundle_b64!r}],
    "public_key": att["public_key"],
    "user_data": None,
    "nonce": att["nonce"],
}}
protected = cbor2.dumps({{1: -35}})
payload_bytes = cbor2.dumps(payload)
sig_struct = cbor2.dumps(["Signature1", protected, b"", payload_bytes])
der_sig = leaf_key.sign(sig_struct, ec.ECDSA(hashes.SHA384()))
r_int, s_int = decode_dss_signature(der_sig)
raw_sig = r_int.to_bytes(48, "big") + s_int.to_bytes(48, "big")
doc = cbor2.dumps([protected, {{}}, payload_bytes, raw_sig])
sys.stdout.buffer.write(cbor2.dumps({{"Attestation": {{"document": doc}}}}))
""",
        encoding="utf-8",
    )
    signer_script.chmod(signer_script.stat().st_mode | stat.S_IXUSR)

    test_bin = tmp_path / "recipient.test"
    subprocess.run(
        ["go", "test", "-c", "-o", str(test_bin), "."],
        cwd=str(RECIPIENT_DIR),
        check=True,
        capture_output=True,
        text=True,
    )

    env = dict(os.environ)
    env["RECIPIENT_INTEROP_SIGNER"] = str(signer_script)

    proc = subprocess.Popen(
        [str(test_bin), "-test.run", "^TestInteropServePipe$"],
        cwd=str(RECIPIENT_DIR),
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        env=env,
    )
    assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None

    try:
        nonce = os.urandom(32)
        proc.stdin.write(json.dumps({"nonce": base64.b64encode(nonce).decode("ascii")}) + "\n")
        proc.stdin.flush()

        att_line = proc.stdout.readline()
        att_resp = json.loads(att_line)
        assert "error" not in att_resp, att_resp
        document = base64.b64decode(att_resp["document"])
        public_key = base64.b64decode(att_resp["public_key"])

        root_cert = x509.load_pem_x509_certificate(root_pem)
        attest.verify(nonce, document, public_key, {"pcr0": PCR0_HEX}, root_cert=root_cert, now=BASE_TIME)

        backend = LocalAWSBackend()
        vk = attest.VaultKey(
            backend.make_session(ADMIN_ARN),
            RUN_ID,
            VAULT_ID,
            REVISION_ID,
            {"pcr0": PCR0_HEX},
            ISSUER_ROLE_ARN,
            assumed_session_factory=backend.assumed_session_factory,
        )
        vault_secret = os.urandom(32)
        session_secret = os.urandom(32)
        vk.create(vault_secret)
        backend.register_issuer_role(
            ISSUER_ROLE_ARN,
            identity_policy=vk.issuer_role_policy(),
            permissions_boundary=attest.issuer_permissions_boundary(ACCOUNT_ID, REGION, RUN_ID),
        )

        env_vault = vk.wrap(document, None)
        proc.stdin.write(json.dumps({"envelope": base64.b64encode(env_vault).decode("ascii")}) + "\n")
        proc.stdin.flush()
        vault_resp = json.loads(proc.stdout.readline())
        assert "error" not in vault_resp, vault_resp
        assert base64.b64decode(vault_resp["secret"]) == vault_secret

        env_session = vk.wrap(document, session_secret)
        proc.stdin.write(json.dumps({"envelope": base64.b64encode(env_session).decode("ascii")}) + "\n")
        proc.stdin.flush()
        session_resp = json.loads(proc.stdout.readline())
        assert "error" not in session_resp, session_resp
        assert base64.b64decode(session_resp["secret"]) == session_secret

        close_report = vk.close()
        assert close_report.status == "pending_deletion"

        proc.stdin.close()
        remaining_out = proc.stdout.read()
        stderr_text = proc.stderr.read()
        rc = proc.wait(timeout=30)
        assert rc == 0, f"go interop test failed: rc={rc}\nstdout={remaining_out}\nstderr={stderr_text}"
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=5)
        proc.stdout.close()
        proc.stderr.close()
        proc.stdin.close()
