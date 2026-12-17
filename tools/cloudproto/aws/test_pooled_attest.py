"""Offline negative, policy, single-key-per-vault, and Go-recipient roundtrip tests for pooled_attest.py."""

from __future__ import annotations

import base64
import fnmatch
import hashlib
import json
import os
import stat
import struct
import subprocess
import sys
from dataclasses import dataclass, field
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any

import attest
import boto3
import cbor2
import pooled_attest
import pytest
from botocore.exceptions import ClientError
from cryptography import x509
from cryptography.hazmat.primitives import serialization
from test_attest import (
    ACCOUNT_ID,
    ADMIN_ARN,
    BASE_TIME,
    DEBUG_ZERO_PCR_HEX,
    ISSUER_ROLE_ARN,
    OTHER_RUN_ID,
    PCR0_HEX,
    RECIPIENT_DIR,
    REGION,
    RUN_ID,
    VAULT_ID,
    WRONG_PCR_HEX,
    _client_error,
    _openssl_ber_cms_encrypt,
    build_test_pki,
    generate_rsa_keypair,
    sign_attestation_document,
)

OTHER_VAULT_ID = "vault-beta-02"
REV_1 = "rev-20261217-0001"
REV_2 = "rev-20261217-0002"
PCR16_ALPHA_HEX = pooled_attest.expected_pcr16(RUN_ID, VAULT_ID)
PCR16_BETA_HEX = pooled_attest.expected_pcr16(RUN_ID, OTHER_VAULT_ID)


def _as_list(value: Any) -> list[Any]:
    return list(value) if isinstance(value, list) else [value]


def _match_iam_wildcard(pattern: str, text: str) -> bool:
    """Match AWS IAM wildcard patterns (* and ? without character-class interpretation)."""
    # Translate * -> .* and ? -> . safely without fnmatch [] semantics.
    i = 0
    memo: dict[tuple[int, int], bool] = {}

    def match(pi: int, ti: int) -> bool:
        key = (pi, ti)
        if key in memo:
            return memo[key]
        while pi < len(pattern) and ti < len(text):
            ch = pattern[pi]
            if ch == "*":
                res = match(pi + 1, ti) or match(pi, ti + 1)
                memo[key] = res
                return res
            if ch == "?" or ch == text[ti]:
                pi += 1
                ti += 1
                continue
            memo[key] = False
            return False
        while pi < len(pattern) and pattern[pi] == "*":
            pi += 1
        res = pi == len(pattern) and ti == len(text)
        memo[key] = res
        return res

    _ = i
    return match(0, 0)


def _eval_iam_condition(operator: str, key: str, policy_vals: list[Any], req_ctx: dict[str, Any]) -> bool:
    """Evaluate AWS IAM condition operators using real absent-key semantics."""
    present = key in req_ctx and req_ctx[key] is not None
    raw_val = req_ctx.get(key)

    if operator == "Null":
        want_null = str(policy_vals[0]).lower() == "true"
        return (not present) == want_null

    if operator == "ArnNotEquals":
        if not present:
            return False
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
            return False
        return all(str(raw_val) != str(pv) for pv in policy_vals)

    if operator == "StringNotEqualsIgnoreCase":
        if not present:
            return False
        return all(str(raw_val).lower() != str(pv).lower() for pv in policy_vals)

    if operator == "StringLike":
        if not present:
            return False
        return any(_match_iam_wildcard(str(pv), str(raw_val)) for pv in policy_vals)

    if operator == "ForAllValues:StringEquals":
        if not present:
            return True
        req_vals = _as_list(raw_val)
        return all(any(str(rv) == str(pv) for pv in policy_vals) for rv in req_vals)

    if operator == "ForAnyValue:StringNotEquals":
        if not present:
            return False
        req_vals = _as_list(raw_val)
        if not req_vals:
            return False
        return any(all(str(rv) != str(pv) for pv in policy_vals) for rv in req_vals)

    raise AssertionError(f"unsupported IAM operator in pooled evaluator: {operator}")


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


def evaluate_strict_policy(
    policy: dict[str, Any],
    *,
    principal_arn: str,
    action: str,
    resource: str,
    context: dict[str, Any],
    account_id: str = ACCOUNT_ID,
    is_resource_policy: bool = True,
) -> str:
    """Evaluate an IAM or KMS policy returning 'explicit_deny', 'allow', or 'implicit_deny'."""
    allowed = False
    for stmt in policy["Statement"]:
        if is_resource_policy and not _principal_matches(
            stmt.get("Principal"), principal_arn, account_id
        ):
            continue
        if not any(fnmatch.fnmatchcase(action, a) for a in _as_list(stmt["Action"])):
            continue
        if not any(fnmatch.fnmatchcase(resource, r) for r in _as_list(stmt["Resource"])):
            continue
        cond_block = stmt.get("Condition", {})
        cond_ok = True
        for op, kv in cond_block.items():
            for key, raw_pv in kv.items():
                if not _eval_iam_condition(op, key, _as_list(raw_pv), context):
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


@dataclass
class _MockKeyRecord:
    key_id: str
    key_arn: str
    policy: dict[str, Any]
    tags: dict[str, str]
    key_manager: str = "CUSTOMER"
    key_state: str = "Enabled"
    deletion_date: datetime | None = None
    ciphertexts: dict[bytes, tuple[bytes, dict[str, str]]] = field(default_factory=dict)


class PooledMockAWSBackend:
    """In-memory STS + KMS simulator enforcing key policy, role policy, boundary, AND STS session policy."""

    def __init__(
        self,
        *,
        account_id: str = ACCOUNT_ID,
        region: str = REGION,
        return_plaintext_bug: bool = False,
        mismatched_key_id_bug: bool = False,
        permissive_decrypt_bug: bool = False,
    ) -> None:
        self.account_id = account_id
        self.region = region
        self.return_plaintext_bug = return_plaintext_bug
        self.mismatched_key_id_bug = mismatched_key_id_bug
        self.permissive_decrypt_bug = permissive_decrypt_bug
        self.keys: dict[str, _MockKeyRecord] = {}
        self.role_policies: dict[str, dict[str, Any]] = {}
        self.role_boundaries: dict[str, dict[str, Any]] = {}
        self.session_policies: dict[str, dict[str, Any]] = {}
        self.assume_role_calls: list[dict[str, Any]] = []
        self._key_seq = 0
        self._ct_seq = 0
        self._sess_seq = 0

    def register_issuer_role(
        self,
        role_arn: str,
        *,
        identity_policy: dict[str, Any],
        permissions_boundary: dict[str, Any],
    ) -> None:
        self.role_policies[role_arn] = identity_policy
        self.role_boundaries[role_arn] = permissions_boundary

    def make_session(
        self,
        principal_arn: str = ADMIN_ARN,
        *,
        session_policy: dict[str, Any] | None = None,
    ) -> boto3.Session:
        backend = self

        class _BoundSession(boto3.Session):
            def client(self, service_name: str, *args: Any, **kwargs: Any) -> Any:
                if service_name == "sts":
                    return _MockSTSClient(backend, principal_arn)
                if service_name == "kms":
                    return _MockKMSClient(backend, principal_arn, session_policy=session_policy)
                raise AssertionError(f"unexpected AWS client requested: {service_name}")

        return _BoundSession(
            aws_access_key_id="test-local-only",
            aws_secret_access_key="test-local-only",
            region_name=self.region,
        )

    def assumed_session_factory(self, creds: dict[str, Any], region: str) -> boto3.Session:
        assert region == self.region
        token = creds["SessionToken"]
        role_arn, sess_id = token.split("|", 1)
        return self.make_session(
            principal_arn=role_arn,
            session_policy=self.session_policies.get(sess_id),
        )

    def _authorize(
        self,
        *,
        principal_arn: str,
        action: str,
        record: _MockKeyRecord,
        context: dict[str, Any],
        session_policy: dict[str, Any] | None,
    ) -> None:
        kp_result = evaluate_strict_policy(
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
            rp_result = evaluate_strict_policy(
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
            pb_result = evaluate_strict_policy(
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

        if session_policy is not None:
            sp_result = evaluate_strict_policy(
                session_policy,
                principal_arn=principal_arn,
                action=action,
                resource=record.key_arn,
                context=context,
                account_id=self.account_id,
                is_resource_policy=False,
            )
            if sp_result != "allow":
                raise _client_error(action, "AccessDeniedException", f"session policy {sp_result}")


class _MockSTSClient:
    def __init__(self, backend: PooledMockAWSBackend, principal_arn: str) -> None:
        self._backend = backend
        self._principal_arn = principal_arn

    def get_caller_identity(self) -> dict[str, str]:
        return {
            "UserId": "AROAEXAMPLE:session",
            "Account": self._backend.account_id,
            "Arn": self._principal_arn,
        }

    def assume_role(self, **kwargs: Any) -> dict[str, Any]:
        policy_str = kwargs.get("Policy")
        if policy_str is not None:
            assert len(policy_str) <= 2048, f"STS inline session policy exceeds 2048 bytes: {len(policy_str)}"
        self._backend.assume_role_calls.append(dict(kwargs))
        self._backend._sess_seq += 1
        sess_id = f"sess-{self._backend._sess_seq}"
        if policy_str is not None:
            self._backend.session_policies[sess_id] = json.loads(policy_str)
        return {
            "Credentials": {
                "AccessKeyId": "test-assumed-key",
                "SecretAccessKey": "test-assumed-secret",
                "SessionToken": f"{kwargs['RoleArn']}|{sess_id}",
                "Expiration": datetime.now(UTC) + timedelta(minutes=15),
            }
        }


class _MockKMSClient:
    def __init__(
        self,
        backend: PooledMockAWSBackend,
        principal_arn: str,
        *,
        session_policy: dict[str, Any] | None = None,
    ) -> None:
        self._backend = backend
        self._principal_arn = principal_arn
        self._session_policy = session_policy

    def create_key(self, **kwargs: Any) -> dict[str, Any]:
        policy = json.loads(kwargs["Policy"])
        lockout = evaluate_strict_policy(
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
        kid = f"22222222-2222-4222-8222-{self._backend._key_seq:012x}"
        karn = f"arn:aws:kms:{self._backend.region}:{self._backend.account_id}:key/{kid}"
        tags = {t["TagKey"]: t["TagValue"] for t in kwargs.get("Tags", [])}
        rec = _MockKeyRecord(key_id=kid, key_arn=karn, policy=policy, tags=tags)
        self._backend.keys[kid] = rec
        self._backend.keys[karn] = rec
        return {"KeyMetadata": {"KeyId": kid, "Arn": karn, "KeyState": rec.key_state, "KeyManager": "CUSTOMER"}}

    def _build_request_context(
        self,
        record: _MockKeyRecord,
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
            session_policy=self._session_policy,
        )
        self._backend._ct_seq += 1
        blob = f"pooled-ct-{self._backend._ct_seq:08d}".encode("ascii")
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
                session_policy=self._session_policy,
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
            session_policy=self._session_policy,
        )
        return {"Plaintext": os.urandom(32), "CiphertextBlob": b"unused", "KeyId": rec.key_arn}

    def describe_key(self, **kwargs: Any) -> dict[str, Any]:
        rec = self._backend.keys[kwargs["KeyId"]]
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
        self._backend.keys[kwargs["KeyId"]].key_state = "Disabled"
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
        return {
            "Tags": [{"TagKey": k, "TagValue": v} for k, v in rec.tags.items()],
            "Truncated": False,
        }


def test_canonical_vault_binding_and_expected_pcr16() -> None:
    binding = pooled_attest.vault_binding_bytes(RUN_ID, VAULT_ID)
    domain_b = pooled_attest.VAULT_BINDING_DOMAIN.encode("utf-8")
    run_b = RUN_ID.encode("utf-8")
    vault_b = VAULT_ID.encode("utf-8")
    want = (
        struct.pack(">I", len(domain_b))
        + domain_b
        + struct.pack(">I", len(run_b))
        + run_b
        + struct.pack(">I", len(vault_b))
        + vault_b
    )
    assert binding == want

    assert pooled_attest.vault_binding_bytes("ab", "c") != pooled_attest.vault_binding_bytes("a", "bc")
    assert pooled_attest.expected_pcr16("ab", "c") != pooled_attest.expected_pcr16("a", "bc")
    assert PCR16_ALPHA_HEX != PCR16_BETA_HEX
    assert PCR16_ALPHA_HEX != DEBUG_ZERO_PCR_HEX
    assert len(PCR16_ALPHA_HEX) == 96
    assert pooled_attest.expected_pcr16_bytes(RUN_ID, VAULT_ID) == hashlib.sha384(
        b"\x00" * 48 + binding
    ).digest()

    for bad in ("", ".", "..", "has space", "bad\nchar", "x" * 129):
        with pytest.raises(ValueError):
            pooled_attest.vault_binding_bytes(bad, VAULT_ID)
        with pytest.raises(ValueError):
            pooled_attest.vault_binding_bytes(RUN_ID, bad)


def test_verify_pooled_attestation_checks_pcr0_and_locked_pcr16() -> None:
    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    nonce = b"pooled-verify-nonce-01"

    valid_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={
            0: bytes.fromhex(PCR0_HEX),
            16: bytes.fromhex(PCR16_ALPHA_HEX),
        },
    )

    verified = pooled_attest.verify_pooled_attestation(
        nonce,
        valid_doc,
        pub_spki,
        run=RUN_ID,
        vault=VAULT_ID,
        pcr0=PCR0_HEX,
        root_cert=pki.root_cert,
        now=BASE_TIME,
    )
    assert verified == {"pcr0": PCR0_HEX, "pcr16": PCR16_ALPHA_HEX}

    # Wrong vault must fail PCR16 check.
    with pytest.raises(attest.AttestationError, match="pcr16 measurement mismatch"):
        pooled_attest.verify_pooled_attestation(
            nonce,
            valid_doc,
            pub_spki,
            run=RUN_ID,
            vault=OTHER_VAULT_ID,
            pcr0=PCR0_HEX,
            root_cert=pki.root_cert,
            now=BASE_TIME,
        )

    # Wrong run must fail PCR16 check.
    with pytest.raises(attest.AttestationError, match="pcr16 measurement mismatch"):
        pooled_attest.verify_pooled_attestation(
            nonce,
            valid_doc,
            pub_spki,
            run=OTHER_RUN_ID,
            vault=VAULT_ID,
            pcr0=PCR0_HEX,
            root_cert=pki.root_cert,
            now=BASE_TIME,
        )

    # Wrong PCR0 must fail even when PCR16 matches.
    with pytest.raises(attest.AttestationError, match="pcr0 measurement mismatch"):
        pooled_attest.verify_pooled_attestation(
            nonce,
            valid_doc,
            pub_spki,
            run=RUN_ID,
            vault=VAULT_ID,
            pcr0=WRONG_PCR_HEX,
            root_cert=pki.root_cert,
            now=BASE_TIME,
        )

    # Unbound pooled guest with all-zero PCR16 must fail closed.
    zero_pcr16_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={
            0: bytes.fromhex(PCR0_HEX),
            16: bytes.fromhex(DEBUG_ZERO_PCR_HEX),
        },
    )
    with pytest.raises(attest.AttestationError, match="all-zero debug"):
        pooled_attest.verify_pooled_attestation(
            nonce,
            zero_pcr16_doc,
            pub_spki,
            run=RUN_ID,
            vault=VAULT_ID,
            pcr0=PCR0_HEX,
            root_cert=pki.root_cert,
            now=BASE_TIME,
        )

    # Missing PCR16 must fail closed.
    missing_pcr16_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX)},
    )
    with pytest.raises(attest.AttestationError, match="missing required pcr16"):
        pooled_attest.verify_pooled_attestation(
            nonce,
            missing_pcr16_doc,
            pub_spki,
            run=RUN_ID,
            vault=VAULT_ID,
            pcr0=PCR0_HEX,
            root_cert=pki.root_cert,
            now=BASE_TIME,
        )

    # Caller cannot override canonical PCR16 via extra_measurements.
    with pytest.raises(attest.AttestationError, match="cannot override canonical pcr16"):
        pooled_attest.verify_pooled_attestation(
            nonce,
            valid_doc,
            pub_spki,
            run=RUN_ID,
            vault=VAULT_ID,
            pcr0=PCR0_HEX,
            extra_measurements={"pcr16": WRONG_PCR_HEX},
            root_cert=pki.root_cert,
            now=BASE_TIME,
        )


def test_pooled_kms_policy_and_role_policy_enforce_issuer_context_and_pcr0_pcr16() -> None:
    kp = pooled_attest.pooled_kms_key_policy(
        account_id=ACCOUNT_ID,
        role_arn=ISSUER_ROLE_ARN,
        run=RUN_ID,
        vault=VAULT_ID,
        pcr0=PCR0_HEX,
    )
    assert len(json.dumps(kp, separators=(",", ":"))) < 32768

    key_arn = f"arn:aws:kms:{REGION}:{ACCOUNT_ID}:key/22222222-2222-4222-8222-000000000001"
    vault_rp = pooled_attest.pooled_issuer_role_policy(
        key_arn=key_arn,
        run=RUN_ID,
        vault=VAULT_ID,
        pcr0=PCR0_HEX,
    )
    rev1_sp = pooled_attest.pooled_issuer_role_policy(
        key_arn=key_arn,
        run=RUN_ID,
        vault=VAULT_ID,
        pcr0=PCR0_HEX,
        revision=REV_1,
    )
    assert len(json.dumps(rev1_sp, separators=(",", ":"))) <= 2048

    pb = attest.issuer_permissions_boundary(ACCOUNT_ID, REGION, RUN_ID)

    valid_rev1_ctx = {
        "aws:PrincipalArn": ISSUER_ROLE_ARN,
        "aws:ResourceTag/RunId": RUN_ID,
        "aws:ResourceTag/VaultId": VAULT_ID,
        "kms:EncryptionContextKeys": ["revision", "run", "vault"],
        "kms:EncryptionContext:run": RUN_ID,
        "kms:EncryptionContext:vault": VAULT_ID,
        "kms:EncryptionContext:revision": REV_1,
        "kms:RecipientAttestation:PCR0": PCR0_HEX.upper(),
        "kms:RecipientAttestation:PCR16": PCR16_ALPHA_HEX.upper(),
    }
    valid_rev2_ctx = {**valid_rev1_ctx, "kms:EncryptionContext:revision": REV_2}

    # Same stable per-vault key policy and vault role policy allow both rev-1 and rev-2.
    for ctx in (valid_rev1_ctx, valid_rev2_ctx):
        assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=ctx) == "allow"
        assert evaluate_strict_policy(vault_rp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource=key_arn, context=ctx, is_resource_policy=False) == "allow"
        assert evaluate_strict_policy(pb, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource=key_arn, context=ctx, is_resource_policy=False) == "allow"

    # Per-revision STS session policy allows rev-1 and denies rev-2.
    assert evaluate_strict_policy(rev1_sp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource=key_arn, context=valid_rev1_ctx, is_resource_policy=False) == "allow"
    assert evaluate_strict_policy(rev1_sp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource=key_arn, context=valid_rev2_ctx, is_resource_policy=False) == "implicit_deny"

    # Admin decrypt is explicitly denied even with valid PCR0+PCR16 and context.
    admin_ctx = {**valid_rev1_ctx, "aws:PrincipalArn": ADMIN_ARN}
    assert evaluate_strict_policy(kp, principal_arn=ADMIN_ARN, action="kms:Decrypt", resource="*", context=admin_ctx) == "explicit_deny"

    # Absent PCR16, wrong PCR16, zero PCR16, or wrong PCR0 are all explicitly denied.
    no_pcr16 = {k: v for k, v in valid_rev1_ctx.items() if k != "kms:RecipientAttestation:PCR16"}
    assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=no_pcr16) == "explicit_deny"

    wrong_pcr16 = {**valid_rev1_ctx, "kms:RecipientAttestation:PCR16": PCR16_BETA_HEX}
    assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=wrong_pcr16) == "explicit_deny"

    zero_pcr16 = {**valid_rev1_ctx, "kms:RecipientAttestation:PCR16": DEBUG_ZERO_PCR_HEX}
    assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=zero_pcr16) == "explicit_deny"

    wrong_pcr0 = {**valid_rev1_ctx, "kms:RecipientAttestation:PCR0": WRONG_PCR_HEX}
    assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=wrong_pcr0) == "explicit_deny"

    # Absent revision, empty revision, wrong vault, wrong run, or extra context key are explicitly denied.
    no_rev = {
        k: v
        for k, v in valid_rev1_ctx.items()
        if k != "kms:EncryptionContext:revision"
    }
    no_rev["kms:EncryptionContextKeys"] = ["run", "vault"]
    assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=no_rev) == "explicit_deny"
    assert evaluate_strict_policy(kp, principal_arn=ADMIN_ARN, action="kms:Encrypt", resource="*", context={**no_rev, "aws:PrincipalArn": ADMIN_ARN}) == "explicit_deny"

    empty_rev = {**valid_rev1_ctx, "kms:EncryptionContext:revision": ""}
    assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=empty_rev) == "explicit_deny"

    wrong_vault = {**valid_rev1_ctx, "kms:EncryptionContext:vault": OTHER_VAULT_ID}
    assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=wrong_vault) == "explicit_deny"

    extra_key = {**valid_rev1_ctx, "kms:EncryptionContextKeys": ["revision", "run", "vault", "extra"]}
    assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action="kms:Decrypt", resource="*", context=extra_key) == "explicit_deny"

    # Export actions remain explicitly denied.
    for action in ("kms:GenerateDataKey", "kms:DeriveSharedSecret", "kms:ReEncryptTo", "kms:CreateGrant"):
        assert evaluate_strict_policy(kp, principal_arn=ISSUER_ROLE_ARN, action=action, resource="*", context=valid_rev1_ctx) == "explicit_deny"


def test_single_kms_key_per_vault_wraps_multiple_revision_deks_and_blocks_cross_revision_or_vault() -> None:
    backend = PooledMockAWSBackend()
    admin_session = backend.make_session(ADMIN_ARN)

    vk = pooled_attest.PooledVaultKey(
        admin_session,
        RUN_ID,
        VAULT_ID,
        PCR0_HEX,
        ISSUER_ROLE_ARN,
        assumed_session_factory=backend.assumed_session_factory,
    )
    key_arn = vk.create()
    assert key_arn == vk.key_arn
    assert len({r.key_id for r in backend.keys.values()}) == 1

    backend.register_issuer_role(
        ISSUER_ROLE_ARN,
        identity_policy=vk.issuer_role_policy(),
        permissions_boundary=attest.issuer_permissions_boundary(ACCOUNT_ID, REGION, RUN_ID),
    )

    # Encrypt two distinct per-revision DEKs under the SAME KMS key without changing key policy.
    dek1_plain = os.urandom(32)
    dek2_plain = os.urandom(32)
    dek1 = vk.encrypt_revision_dek(REV_1, dek1_plain)
    dek2 = vk.encrypt_revision_dek(REV_2, dek2_plain)
    assert dek1.key_arn == dek2.key_arn == key_arn
    assert dek1.ciphertext_blob != dek2.ciphertext_blob
    assert len({r.key_id for r in backend.keys.values()}) == 1

    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    nonce = b"multi-rev-nonce-01"
    valid_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX), 16: bytes.fromhex(PCR16_ALPHA_HEX)},
    )
    wrong_pcr0_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(WRONG_PCR_HEX), 16: bytes.fromhex(PCR16_ALPHA_HEX)},
    )
    wrong_pcr16_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX), 16: bytes.fromhex(PCR16_BETA_HEX)},
    )
    zero_pcr16_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX), 16: bytes.fromhex(DEBUG_ZERO_PCR_HEX)},
    )
    debug_doc = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(DEBUG_ZERO_PCR_HEX), 16: bytes.fromhex(DEBUG_ZERO_PCR_HEX)},
    )

    probes = vk.probe_negative_access(
        revision=REV_1,
        wrapped_dek=dek1,
        valid_document=valid_doc,
        wrong_pcr0_document=wrong_pcr0_doc,
        wrong_pcr16_document=wrong_pcr16_doc,
        zero_pcr16_document=zero_pcr16_doc,
        debug_document=debug_doc,
    )
    assert len(probes) == 13
    assert all(p.denied and p.error_code == "AccessDeniedException" for p in probes)

    # Verify + wrap both revisions and session secrets using the single KMS key.
    env_dek1 = vk.verify_and_wrap_revision_dek(
        nonce=nonce,
        document=valid_doc,
        public_key=pub_spki,
        revision=REV_1,
        wrapped_dek=dek1,
        root_cert=pki.root_cert,
        now=BASE_TIME,
    )
    env_sess1 = vk.verify_and_wrap_session_secret(
        nonce=nonce,
        document=valid_doc,
        public_key=pub_spki,
        revision=REV_1,
        secret=os.urandom(32),
        root_cert=pki.root_cert,
        now=BASE_TIME,
    )
    env_dek2 = vk.verify_and_wrap_revision_dek(
        nonce=nonce,
        document=valid_doc,
        public_key=pub_spki,
        revision=REV_2,
        wrapped_dek=dek2,
        root_cert=pki.root_cert,
        now=BASE_TIME,
    )
    assert env_dek1 and env_sess1 and env_dek2

    # STS AssumeRole called once per revision (cached for rev-1 session secret, fresh for rev-2).
    assert len(backend.assume_role_calls) == 2
    assert json.loads(backend.assume_role_calls[0]["Policy"]) == vk.issuer_role_policy(revision=REV_1)
    assert json.loads(backend.assume_role_calls[1]["Policy"]) == vk.issuer_role_policy(revision=REV_2)

    # Cross-revision metadata mismatch fails closed locally before KMS.
    with pytest.raises(attest.VaultKeyError, match="revision does not match"):
        vk.wrap_revision_dek(REV_2, dek1, valid_doc)

    # Even raw rev-1 ciphertext blob passed under rev-2 context fails KMS AEAD context check.
    with pytest.raises(ClientError) as exc_info:
        vk.wrap_revision_dek(REV_2, dek1.ciphertext_blob, valid_doc)
    assert exc_info.value.response["Error"]["Code"] == "InvalidCiphertextException"

    # PooledRevisionIssuer refuses to wrap an unverified document.
    rev_issuer = pooled_attest.PooledRevisionIssuer(
        vk,
        REV_1,
        dek1,
        root_cert=pki.root_cert,
        now_fn=lambda: BASE_TIME,
    )
    with pytest.raises(attest.AttestationError, match="must pass pooled attestation verification"):
        rev_issuer.wrap(valid_doc, None)
    rev_issuer.verify(nonce, valid_doc, pub_spki)
    with pytest.raises(attest.AttestationError):
        rev_issuer.wrap(valid_doc, None)
    assert rev_issuer.wrap(valid_doc, os.urandom(32))
    assert rev_issuer.wrap(valid_doc, None)
    with pytest.raises(attest.AttestationError):
        rev_issuer.wrap(valid_doc, None)
    with pytest.raises(attest.AttestationError):
        rev_issuer.verify(nonce, valid_doc, pub_spki)

    # Cleanup schedules deletion idempotently and finds the pooled key by RunId tag.
    found = pooled_attest.PooledVaultKey.find_run_keys(admin_session, RUN_ID, account_id=ACCOUNT_ID)
    assert [k.key_arn for k in found] == [key_arn]

    report1 = vk.close()
    assert report1.status == "pending_deletion"
    assert report1.already_scheduled is False
    assert report1.revision is None
    report2 = vk.close()
    assert report2.already_scheduled is True
    with pytest.raises(attest.VaultKeyError, match="state closed"):
        vk.wrap_revision_dek(REV_1, dek1, valid_doc)


def test_cross_vault_isolation_in_same_run() -> None:
    backend = PooledMockAWSBackend()
    admin_session = backend.make_session(ADMIN_ARN)

    vk_alpha = pooled_attest.PooledVaultKey(
        admin_session,
        RUN_ID,
        VAULT_ID,
        PCR0_HEX,
        ISSUER_ROLE_ARN,
        assumed_session_factory=backend.assumed_session_factory,
    )
    vk_beta = pooled_attest.PooledVaultKey(
        admin_session,
        RUN_ID,
        OTHER_VAULT_ID,
        PCR0_HEX,
        ISSUER_ROLE_ARN,
        assumed_session_factory=backend.assumed_session_factory,
    )
    arn_alpha = vk_alpha.create()
    arn_beta = vk_beta.create()
    assert arn_alpha != arn_beta

    # Issuer role identity policy covers BOTH vaults in the run; PCR16 + key policy must still isolate them.
    combined_role_policy = {
        "Version": "2012-10-17",
        "Statement": [
            *vk_alpha.issuer_role_policy()["Statement"],
            *vk_beta.issuer_role_policy()["Statement"],
        ],
    }
    backend.register_issuer_role(
        ISSUER_ROLE_ARN,
        identity_policy=combined_role_policy,
        permissions_boundary=attest.issuer_permissions_boundary(ACCOUNT_ID, REGION, RUN_ID),
    )

    dek_alpha = vk_alpha.encrypt_revision_dek(REV_1, os.urandom(32))
    dek_beta = vk_beta.encrypt_revision_dek(REV_1, os.urandom(32))

    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    nonce = b"cross-vault-nonce"
    doc_alpha = sign_attestation_document(
        pki,
        nonce=nonce,
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX), 16: bytes.fromhex(PCR16_ALPHA_HEX)},
    )

    # Alpha-bound enclave unwraps alpha DEK, but is denied by beta's KMS key policy (PCR16 mismatch).
    assert vk_alpha.wrap_revision_dek(REV_1, dek_alpha, doc_alpha)
    with pytest.raises(ClientError) as exc_info:
        vk_beta.wrap_revision_dek(REV_1, dek_beta, doc_alpha)
    assert exc_info.value.response["Error"]["Code"] == "AccessDeniedException"

    # Run-level cleanup finds and schedules deletion for both vault keys.
    found = pooled_attest.PooledVaultKey.find_run_keys(admin_session, RUN_ID, account_id=ACCOUNT_ID)
    assert {k.key_arn for k in found} == {arn_alpha, arn_beta}
    reports = pooled_attest.PooledVaultKey.cleanup_run(admin_session, RUN_ID, account_id=ACCOUNT_ID)
    assert {r.key_arn for r in reports} == {arn_alpha, arn_beta}
    assert all(r.status == "pending_deletion" for r in reports)


def test_pooled_vault_key_fail_closed_on_misconfigured_kms() -> None:
    pki = build_test_pki()
    _, pub_spki = generate_rsa_keypair()
    doc = sign_attestation_document(
        pki,
        nonce=b"fail-closed-pooled",
        public_key=pub_spki,
        pcrs={0: bytes.fromhex(PCR0_HEX), 16: bytes.fromhex(PCR16_ALPHA_HEX)},
    )

    for bug_kwargs, err_match in (
        ({"return_plaintext_bug": True}, "Plaintext"),
        ({"mismatched_key_id_bug": True}, "mismatched KeyId"),
    ):
        backend = PooledMockAWSBackend(**bug_kwargs)
        vk = pooled_attest.PooledVaultKey(
            backend.make_session(ADMIN_ARN),
            RUN_ID,
            VAULT_ID,
            PCR0_HEX,
            ISSUER_ROLE_ARN,
            assumed_session_factory=backend.assumed_session_factory,
        )
        vk.create()
        dek = vk.encrypt_revision_dek(REV_1, os.urandom(32))
        with pytest.raises(attest.VaultKeyError, match=err_match):
            vk.wrap_revision_dek(REV_1, dek, doc)

    perm_backend = PooledMockAWSBackend(permissive_decrypt_bug=True)
    vk_perm = pooled_attest.PooledVaultKey(
        perm_backend.make_session(ADMIN_ARN),
        RUN_ID,
        VAULT_ID,
        PCR0_HEX,
        ISSUER_ROLE_ARN,
        assumed_session_factory=perm_backend.assumed_session_factory,
    )
    vk_perm.create()
    dek_perm = vk_perm.encrypt_revision_dek(REV_1, os.urandom(32))
    with pytest.raises(attest.NegativeProbeFailureError, match="UNEXPECTED_SUCCESS"):
        vk_perm.probe_negative_access(revision=REV_1, wrapped_dek=dek_perm, valid_document=doc)


def test_cross_language_pooled_roundtrip_with_go_recipient(tmp_path: Path) -> None:
    pki = build_test_pki()
    root_pem = pki.root_cert.public_bytes(serialization.Encoding.PEM)
    cabundle_b64 = [base64.b64encode(d).decode("ascii") for d in pki.cabundle_der()]
    leaf_b64 = base64.b64encode(pki.leaf_der()).decode("ascii")
    leaf_key_pem = pki.leaf_key.private_bytes(
        encoding=serialization.Encoding.PEM,
        format=serialization.PrivateFormat.PKCS8,
        encryption_algorithm=serialization.NoEncryption(),
    )

    state_file = tmp_path / "nsm_state.json"
    state_file.write_text(
        json.dumps({"pcr16": "00" * 48, "locked": False}),
        encoding="utf-8",
    )

    nsm_script = tmp_path / "fake_pooled_nsm.py"
    nsm_script.write_text(
        f"""#!{sys.executable}
import base64, hashlib, json, sys, cbor2
from pathlib import Path
from cryptography.hazmat.primitives import hashes, serialization
from cryptography.hazmat.primitives.asymmetric import ec
from cryptography.hazmat.primitives.asymmetric.utils import decode_dss_signature

state_path = Path({str(state_file)!r})
state = json.loads(state_path.read_text(encoding="utf-8"))
req = cbor2.loads(sys.stdin.buffer.read())

if "DescribePCR" in req:
    idx = req["DescribePCR"]["index"]
    assert idx == 16
    resp = {{"DescribePCR": {{"lock": state["locked"], "data": bytes.fromhex(state["pcr16"])}}}}
elif "ExtendPCR" in req:
    idx = req["ExtendPCR"]["index"]
    assert idx == 16
    if state["locked"]:
        resp = {{"Error": "ReadOnlyIndex"}}
    else:
        cur = bytes.fromhex(state["pcr16"])
        new_pcr = hashlib.sha384(cur + req["ExtendPCR"]["data"]).digest()
        state["pcr16"] = new_pcr.hex()
        state_path.write_text(json.dumps(state), encoding="utf-8")
        resp = {{"ExtendPCR": {{"data": new_pcr}}}}
elif "LockPCR" in req:
    idx = req["LockPCR"]["index"]
    assert idx == 16
    state["locked"] = True
    state_path.write_text(json.dumps(state), encoding="utf-8")
    resp = "LockPCR"
elif "Attestation" in req:
    att = req["Attestation"]
    assert att["user_data"] is None
    leaf_key = serialization.load_pem_private_key({leaf_key_pem!r}, password=None)
    payload = {{
        "module_id": "i-pooled-roundtrip-enc01",
        "digest": "SHA384",
        "timestamp": {int(BASE_TIME.timestamp() * 1000)},
        "pcrs": {{
            0: bytes.fromhex({PCR0_HEX!r}),
            16: bytes.fromhex(state["pcr16"]),
        }},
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
    resp = {{"Attestation": {{"document": doc}}}}
else:
    resp = {{"Error": "InvalidOperation"}}

sys.stdout.buffer.write(cbor2.dumps(resp))
""",
        encoding="utf-8",
    )
    nsm_script.chmod(nsm_script.stat().st_mode | stat.S_IXUSR)

    test_bin = tmp_path / "recipient.test"
    subprocess.run(
        ["go", "test", "-c", "-o", str(test_bin), "."],
        cwd=str(RECIPIENT_DIR),
        check=True,
        capture_output=True,
        text=True,
    )

    env = dict(os.environ)
    env["RECIPIENT_INTEROP_POOLED_NSM"] = str(nsm_script)

    proc = subprocess.Popen(
        [str(test_bin), "-test.run", "^TestInteropPooledServePipe$"],
        cwd=str(RECIPIENT_DIR),
        stdin=subprocess.PIPE,
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        text=True,
        env=env,
    )
    assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None

    def send_recv(msg: dict[str, Any]) -> dict[str, Any]:
        assert proc.stdin is not None and proc.stdout is not None
        proc.stdin.write(json.dumps(msg) + "\n")
        proc.stdin.flush()
        line = proc.stdout.readline()
        assert line, "unexpected EOF from Go pooled recipient"
        return json.loads(line)

    try:
        nonce = os.urandom(32)
        nonce_b64 = base64.b64encode(nonce).decode("ascii")

        # 1. Attest before prepare is rejected.
        pre_err = send_recv({"nonce": nonce_b64})
        assert "error" in pre_err

        # 2. Prepare returns fresh RSA SPKI public key.
        prep = send_recv({"op": "prepare"})
        assert prep.get("ok") is True and "public_key" in prep and "error" not in prep
        prepared_pub_b64 = prep["public_key"]
        prepared_pub_der = base64.b64decode(prepared_pub_b64)

        # 3. Attest after prepare but before bind is still rejected.
        unlocked_err = send_recv({"nonce": nonce_b64})
        assert "error" in unlocked_err

        # 4. Bind extends and locks PCR16 via CBOR NSM.
        bound = send_recv({"op": "bind", "run": RUN_ID, "vault": VAULT_ID})
        assert bound == {"ok": True}

        nsm_state = json.loads(state_file.read_text(encoding="utf-8"))
        assert nsm_state["locked"] is True
        assert nsm_state["pcr16"] == PCR16_ALPHA_HEX

        # 5. Attest returns COSE_Sign1 document on the exact same key from prepare.
        att_resp = send_recv({"nonce": nonce_b64})
        assert "error" not in att_resp and "ok" not in att_resp
        assert att_resp["public_key"] == prepared_pub_b64
        document = base64.b64decode(att_resp["document"])

        # 6. Python issuer verifies Go's attestation against PCR0 + locked PCR16.
        root_cert = x509.load_pem_x509_certificate(root_pem)
        pooled_attest.verify_pooled_attestation(
            nonce,
            document,
            prepared_pub_der,
            run=RUN_ID,
            vault=VAULT_ID,
            pcr0=PCR0_HEX,
            root_cert=root_cert,
            now=BASE_TIME,
        )
        with pytest.raises(attest.AttestationError, match="pcr16"):
            pooled_attest.verify_pooled_attestation(
                nonce,
                document,
                prepared_pub_der,
                run=RUN_ID,
                vault=OTHER_VAULT_ID,
                pcr0=PCR0_HEX,
                root_cert=root_cert,
                now=BASE_TIME,
            )

        # 7. Single KMS key per vault wraps rev-1 DEK + session secret into real OpenSSL BER CMS envelopes.
        backend = PooledMockAWSBackend()
        vk = pooled_attest.PooledVaultKey(
            backend.make_session(ADMIN_ARN),
            RUN_ID,
            VAULT_ID,
            PCR0_HEX,
            ISSUER_ROLE_ARN,
            assumed_session_factory=backend.assumed_session_factory,
        )
        vk.create()
        backend.register_issuer_role(
            ISSUER_ROLE_ARN,
            identity_policy=vk.issuer_role_policy(),
            permissions_boundary=attest.issuer_permissions_boundary(ACCOUNT_ID, REGION, RUN_ID),
        )
        dek1_secret = os.urandom(32)
        dek2_secret = os.urandom(32)
        session_secret = os.urandom(32)
        dek1 = vk.encrypt_revision_dek(REV_1, dek1_secret)
        _dek2 = vk.encrypt_revision_dek(REV_2, dek2_secret)

        issuer = pooled_attest.PooledRevisionIssuer(
            vk,
            REV_1,
            dek1,
            root_cert=root_cert,
            now_fn=lambda: BASE_TIME,
        )
        issuer.verify(nonce, document, prepared_pub_der)
        env_session = issuer.wrap(document, session_secret)
        env_dek = issuer.wrap(document, None)

        # 8. Go pooled recipient unwraps both CMS envelopes on the SAME RSA private key.
        dek_resp = send_recv({"envelope": base64.b64encode(env_dek).decode("ascii")})
        assert "error" not in dek_resp and "ok" not in dek_resp
        assert base64.b64decode(dek_resp["secret"]) == dek1_secret

        sess_resp = send_recv({"envelope": base64.b64encode(env_session).decode("ascii")})
        assert "error" not in sess_resp and "ok" not in sess_resp
        assert base64.b64decode(sess_resp["secret"]) == session_secret

        # 9. Duplicate bind returns error, terminates immediately, and ignores any subsequent request.
        proc.stdin.write(
            json.dumps({"op": "bind", "run": RUN_ID, "vault": OTHER_VAULT_ID})
            + "\n"
            + json.dumps({"nonce": nonce_b64})
            + "\n"
        )
        proc.stdin.flush()
        dup_resp = json.loads(proc.stdout.readline())
        assert "duplicate bind" in dup_resp.get("error", "")

        proc.stdin.close()
        remaining_out = proc.stdout.read()
        stderr_text = proc.stderr.read()
        rc = proc.wait(timeout=30)
        assert rc != 0
        assert "duplicate bind" in remaining_out or "duplicate bind" in stderr_text
        assert '"document"' not in remaining_out and '"secret"' not in remaining_out
        assert vk.close().status == "pending_deletion"
    finally:
        if proc.poll() is None:
            proc.kill()
            proc.wait(timeout=5)
        proc.stdout.close()
        proc.stderr.close()
        proc.stdin.close()
