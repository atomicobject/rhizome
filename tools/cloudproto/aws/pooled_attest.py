"""SPEC-0150 pooled Nitro attestation verification and single-key-per-vault KMS adapter.

Official AWS KMS Nitro Enclaves condition documentation (`kms:RecipientAttestation:PCR<PCR_ID>`)
explicitly permits custom PCR IDs such as PCR16 alongside PCR0. Offline tests verify policy
construction, mock IAM/KMS evaluation, and Go-to-Python CBOR/CMS roundtrips only; live Nitro
hardware and AWS KMS enforcement require a separate future live probe.
"""

from __future__ import annotations

import hashlib
import json
import re
import struct
import threading
from collections.abc import Callable, Mapping
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from types import TracebackType
from typing import Any, Self

import attest
import boto3
from botocore.exceptions import ClientError
from cryptography import x509

POOLED_PCR_INDEX = 16
VAULT_BINDING_DOMAIN = "rhizome-cloudproto-pcr16-vault-binding-v2"

_PCR_SHA384_BYTES = 48
ZERO_PCR_BYTES = bytes(_PCR_SHA384_BYTES)
_ZERO_PCR_HEX = "00" * _PCR_SHA384_BYTES
_PCR_HEX_RE = re.compile(r"^[0-9a-f]{96}$")
_ACCOUNT_ID_RE = re.compile(r"^[0-9]{12}$")
_SECRET_BYTES = 32
_MAX_DOCUMENT_BYTES = 64 * 1024
_CONTEXT_KEYS = ("revision", "run", "vault")
_MANAGED_BY_TAG_VALUE = "rhizome-cloudproto-aws"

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


def _lp(data: bytes) -> bytes:
    return struct.pack(">I", len(data)) + data


def _lp_str(value: str) -> bytes:
    return _lp(value.encode("utf-8"))


def _sid_suffix(condition_key: str) -> str:
    return re.sub(r"[^A-Za-z0-9]", "", condition_key.removeprefix("kms:RecipientAttestation:"))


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
    expected_account_id: str,
    expected_partition: str,
) -> tuple[str, str]:
    sts = session.client("sts")
    ident = sts.get_caller_identity()
    account = ident.get("Account")
    arn = ident.get("Arn", "")
    if not isinstance(account, str) or not _ACCOUNT_ID_RE.fullmatch(account):
        raise attest.VaultKeyError("STS GetCallerIdentity returned invalid account")
    if account != expected_account_id:
        raise attest.VaultKeyError(
            f"session account {account} does not match expected account {expected_account_id}"
        )
    if not isinstance(arn, str) or not arn.startswith(f"arn:{expected_partition}:"):
        raise attest.VaultKeyError(
            f"session partition does not match expected partition {expected_partition}"
        )
    return account, arn


def _disable_and_schedule_key(
    kms_client: Any,
    *,
    key_id: str,
    key_arn: str | None,
    run: str,
    vault: str,
    pending_window_in_days: int,
) -> attest.DeletionReport:
    target = key_arn or key_id
    desc = kms_client.describe_key(KeyId=target)["KeyMetadata"]
    resolved_id = desc["KeyId"]
    resolved_arn = desc["Arn"]
    current_state = desc["KeyState"]

    if current_state == "PendingDeletion":
        return attest.DeletionReport(
            run=run,
            vault=vault,
            revision=None,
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
        raise attest.VaultKeyError(f"cannot schedule deletion for KMS key in state {current_state}")

    sched = kms_client.schedule_key_deletion(
        KeyId=resolved_arn,
        PendingWindowInDays=pending_window_in_days,
    )
    final_state = sched.get("KeyState", "PendingDeletion")
    if final_state != "PendingDeletion":
        raise attest.VaultKeyError(
            f"unexpected KMS key state after ScheduleKeyDeletion: {final_state}"
        )

    return attest.DeletionReport(
        run=run,
        vault=vault,
        revision=None,
        key_id=sched.get("KeyId", resolved_id),
        key_arn=resolved_arn,
        status="pending_deletion",
        key_state=final_state,
        deletion_date=_format_iso_utc(sched.get("DeletionDate")),
        pending_window_in_days=sched.get("PendingWindowInDays", pending_window_in_days),
        already_scheduled=False,
    )


def validate_binding_id(value: str, field: str) -> str:
    """Validate an opaque identifier used in canonical PCR16 vault bindings."""
    attest.validate_opaque_id(value, field)
    if value in (".", ".."):
        raise ValueError(f"{field} must be a non-empty opaque identifier")
    return value


def validate_pcr0(pcr0: str) -> str:
    """Validate a non-zero 96-character lowercase hex SHA-384 PCR0 digest."""
    if not isinstance(pcr0, str):
        raise TypeError("pcr0 must be a string")
    if not _PCR_HEX_RE.fullmatch(pcr0):
        raise ValueError("pcr0 must be 96 lowercase hex characters")
    if pcr0 == _ZERO_PCR_HEX:
        raise ValueError("pcr0 must not be all-zero debug measurement")
    return pcr0


def vault_binding_bytes(run: str, vault: str) -> bytes:
    """Return canonical domain-separated PCR16 binding: LP(domain) || LP(run) || LP(vault)."""
    validate_binding_id(run, "run")
    validate_binding_id(vault, "vault")
    return _lp_str(VAULT_BINDING_DOMAIN) + _lp_str(run) + _lp_str(vault)


def expected_pcr16_bytes(run: str, vault: str) -> bytes:
    """Compute SHA-384(0x00*48 || vault_binding_bytes(run, vault)) matching NSM ExtendPCR(16)."""
    return hashlib.sha384(ZERO_PCR_BYTES + vault_binding_bytes(run, vault)).digest()


def expected_pcr16(run: str, vault: str) -> str:
    """Return expected locked PCR16 digest as 96 lowercase hex characters."""
    return expected_pcr16_bytes(run, vault).hex()


def pooled_measurements(
    run: str,
    vault: str,
    pcr0: str,
    *,
    extra_measurements: Mapping[str, str] | None = None,
) -> dict[str, str]:
    """Build normalized measurements requiring exact PCR0 and canonical PCR16 for (run, vault)."""
    norm_pcr0 = validate_pcr0(pcr0)
    norm_pcr16 = expected_pcr16(run, vault)
    merged: dict[str, str] = {
        "pcr0": norm_pcr0,
        "pcr16": norm_pcr16,
    }
    if extra_measurements is not None:
        if not isinstance(extra_measurements, Mapping):
            raise TypeError("extra_measurements must be a mapping")
        for key, value in extra_measurements.items():
            if key == "pcr0" and value != norm_pcr0:
                raise ValueError("extra_measurements cannot override pcr0")
            if key == "pcr16" and value != norm_pcr16:
                raise ValueError("extra_measurements cannot override canonical pcr16")
            merged[key] = value
    return attest.validate_measurements(merged)


def verify_pooled_attestation(
    nonce: bytes,
    document: bytes,
    public_key: bytes,
    *,
    run: str,
    vault: str,
    pcr0: str,
    extra_measurements: Mapping[str, str] | None = None,
    root_cert: x509.Certificate | None = None,
    now: datetime | None = None,
    max_age_seconds: int = 300,
    max_future_skew_seconds: int = 30,
) -> dict[str, str]:
    """Verify a pooled Nitro COSE_Sign1 attestation document against PCR0 and canonical PCR16."""
    try:
        expected = pooled_measurements(
            run,
            vault,
            pcr0,
            extra_measurements=extra_measurements,
        )
    except (TypeError, ValueError) as exc:
        raise attest.AttestationError(str(exc)) from exc

    attest.verify(
        nonce,
        document,
        public_key,
        expected,
        root_cert=root_cert,
        now=now,
        max_age_seconds=max_age_seconds,
        max_future_skew_seconds=max_future_skew_seconds,
    )
    return expected


def pooled_kms_key_policy(
    account_id: str,
    role_arn: str,
    run: str,
    vault: str,
    pcr0: str,
    *,
    extra_measurements: Mapping[str, str] | None = None,
    partition: str = "aws",
) -> dict[str, Any]:
    """Build a stable per-vault KMS key policy requiring issuer-only decrypt, context, and PCR0+PCR16.

    The policy stays stable across revisions of the same vault: `run` and `vault` are pinned,
    `revision` must be present and non-empty, `kms:EncryptionContextKeys` is strictly limited to
    `["revision", "run", "vault"]`, and `kms:Decrypt` requires `kms:RecipientAttestation:PCR0` and
    `kms:RecipientAttestation:PCR16` (plus any extra measurements) by the dedicated issuer role only.
    """
    if not isinstance(account_id, str) or not _ACCOUNT_ID_RE.fullmatch(account_id):
        raise ValueError("account_id must be a 12-digit AWS account ID")
    parsed_role = attest.validate_role_arn(role_arn)
    if parsed_role.account_id != account_id:
        raise ValueError("role_arn account does not match account_id")
    if parsed_role.partition != partition:
        raise ValueError("role_arn partition does not match partition")

    attest.validate_run_id(run)
    validate_binding_id(vault, "vault")
    measurements = pooled_measurements(
        run,
        vault,
        pcr0,
        extra_measurements=extra_measurements,
    )
    attest_conds = attest.measurement_conditions(measurements)
    root_principal = f"arn:{partition}:iam::{account_id}:root"
    fixed_ctx_equals = {
        "kms:EncryptionContext:run": run,
        "kms:EncryptionContext:vault": vault,
    }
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
            "Sid": "AllowPublisherAndIssuerEncrypt",
            "Effect": "Allow",
            "Principal": {"AWS": [root_principal, role_arn]},
            "Action": "kms:Encrypt",
            "Resource": "*",
            "Condition": {
                "StringEquals": dict(fixed_ctx_equals),
                "Null": {"kms:EncryptionContext:revision": "false"},
                "StringLike": {"kms:EncryptionContext:revision": "?*"},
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
                "StringEquals": dict(fixed_ctx_equals),
                "Null": {"kms:EncryptionContext:revision": "false"},
                "StringLike": {"kms:EncryptionContext:revision": "?*"},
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
        {
            "Sid": "DenyAbsentContextRevision",
            "Effect": "Deny",
            "Principal": "*",
            "Action": ["kms:Decrypt", "kms:Encrypt"],
            "Resource": "*",
            "Condition": {"Null": {"kms:EncryptionContext:revision": "true"}},
        },
        {
            "Sid": "DenyEmptyContextRevision",
            "Effect": "Deny",
            "Principal": "*",
            "Action": ["kms:Decrypt", "kms:Encrypt"],
            "Resource": "*",
            "Condition": {"StringEquals": {"kms:EncryptionContext:revision": ""}},
        },
    ]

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

    for ctx_key, ctx_val in (("run", run), ("vault", vault)):
        cap = ctx_key.capitalize()
        statements.append(
            {
                "Sid": f"DenyAbsentContext{cap}",
                "Effect": "Deny",
                "Principal": "*",
                "Action": ["kms:Decrypt", "kms:Encrypt"],
                "Resource": "*",
                "Condition": {"Null": {f"kms:EncryptionContext:{ctx_key}": "true"}},
            }
        )
        statements.append(
            {
                "Sid": f"DenyMismatchedContext{cap}",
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


def pooled_issuer_role_policy(
    key_arn: str,
    run: str,
    vault: str,
    pcr0: str,
    *,
    revision: str | None = None,
    extra_measurements: Mapping[str, str] | None = None,
) -> dict[str, Any]:
    """Build least-privilege issuer IAM policy for a pooled vault key.

    Pass `revision=None` for the vault-level role identity policy, or pass an exact `revision`
    to construct a per-revision STS inline session policy (`<= 2048` packed bytes).
    """
    attest.validate_key_arn(key_arn)
    attest.validate_run_id(run)
    validate_binding_id(vault, "vault")
    measurements = pooled_measurements(
        run,
        vault,
        pcr0,
        extra_measurements=extra_measurements,
    )
    attest_conds = attest.measurement_conditions(measurements)
    allowed_ctx_keys = list(_CONTEXT_KEYS)

    base_equals: dict[str, str] = {
        "aws:ResourceTag/RunId": run,
        "aws:ResourceTag/VaultId": vault,
        "kms:EncryptionContext:run": run,
        "kms:EncryptionContext:vault": vault,
    }
    encrypt_cond: dict[str, Any] = {
        "StringEquals": dict(base_equals),
        "ForAllValues:StringEquals": {"kms:EncryptionContextKeys": allowed_ctx_keys},
    }
    if revision is not None:
        validate_binding_id(revision, "revision")
        encrypt_cond["StringEquals"]["kms:EncryptionContext:revision"] = revision
    else:
        encrypt_cond["Null"] = {"kms:EncryptionContext:revision": "false"}
        encrypt_cond["StringLike"] = {"kms:EncryptionContext:revision": "?*"}

    decrypt_cond: dict[str, Any] = {
        k: (dict(v) if isinstance(v, dict) else v) for k, v in encrypt_cond.items()
    }
    decrypt_cond["StringEqualsIgnoreCase"] = dict(attest_conds)

    return {
        "Version": "2012-10-17",
        "Statement": [
            {
                "Sid": "AllowIssuerScopedEncrypt",
                "Effect": "Allow",
                "Action": "kms:Encrypt",
                "Resource": key_arn,
                "Condition": encrypt_cond,
            },
            {
                "Sid": "AllowIssuerAttestedDecrypt",
                "Effect": "Allow",
                "Action": "kms:Decrypt",
                "Resource": key_arn,
                "Condition": decrypt_cond,
            },
        ],
    }


@dataclass(frozen=True)
class WrappedRevisionDEK:
    """Per-revision 32-byte DEK encrypted under the vault's single KMS key."""

    run: str
    vault: str
    revision: str
    key_arn: str
    ciphertext_blob: bytes


class PooledVaultKey:
    """Manages one stable KMS key per vault wrapping distinct per-revision DEKs under PCR0+PCR16."""

    def __init__(
        self,
        session: boto3.Session,
        run: str,
        vault: str,
        pcr0: str,
        role_arn: str,
        *,
        extra_measurements: Mapping[str, str] | None = None,
        pending_window_in_days: int = 7,
        key_id: str | None = None,
        key_arn: str | None = None,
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
        self.run = attest.validate_run_id(run)
        self.vault = validate_binding_id(vault, "vault")
        self.pcr0 = validate_pcr0(pcr0)
        self.pcr16 = expected_pcr16(self.run, self.vault)
        self.measurements = pooled_measurements(
            self.run,
            self.vault,
            self.pcr0,
            extra_measurements=extra_measurements,
        )
        self._extra_measurements = (
            dict(extra_measurements) if extra_measurements is not None else None
        )
        parsed_role = attest.validate_role_arn(role_arn)
        self.role_arn = parsed_role.arn
        self.partition = parsed_role.partition
        self.account_id = parsed_role.account_id
        self.pending_window_in_days = pending_window_in_days

        self.key_id: str | None = key_id
        self.key_arn: str | None = key_arn
        if key_arn is not None:
            part, reg, acct, _ = attest.validate_key_arn(key_arn)
            if part != self.partition or acct != self.account_id or reg != self.region:
                raise ValueError("key_arn does not match session region or role_arn account")

        self.state = attest.KeyState.ACTIVE if self.key_arn else attest.KeyState.NEW
        self._assumed_session_factory = assumed_session_factory
        self._issuer_sessions: dict[str, tuple[dict[str, Any], Any]] = {}

    def __enter__(self) -> Self:
        return self

    def __exit__(
        self,
        exc_type: type[BaseException] | None,
        exc: BaseException | None,
        tb: TracebackType | None,
    ) -> None:
        if self.state != attest.KeyState.CLOSED:
            self.close()

    def key_policy(self) -> dict[str, Any]:
        return pooled_kms_key_policy(
            account_id=self.account_id,
            role_arn=self.role_arn,
            run=self.run,
            vault=self.vault,
            pcr0=self.pcr0,
            extra_measurements=self._extra_measurements,
            partition=self.partition,
        )

    def issuer_role_policy(
        self,
        *,
        revision: str | None = None,
        key_arn: str | None = None,
    ) -> dict[str, Any]:
        target_arn = key_arn or self.key_arn
        if not target_arn:
            raise attest.VaultKeyError("key_arn is unavailable before create()")
        return pooled_issuer_role_policy(
            key_arn=target_arn,
            run=self.run,
            vault=self.vault,
            pcr0=self.pcr0,
            revision=revision,
            extra_measurements=self._extra_measurements,
        )

    def create(self) -> str:
        """Create the single stable KMS key for this (run, vault) pair."""
        if self.state != attest.KeyState.NEW or self.key_id is not None:
            raise attest.VaultKeyError(f"cannot create PooledVaultKey in state {self.state.value}")

        _verify_session_account(self.session, self.account_id, self.partition)
        kms = self.session.client("kms")
        policy_doc = self.key_policy()
        tags = [
            {"TagKey": "RunId", "TagValue": self.run},
            {"TagKey": "ManagedBy", "TagValue": _MANAGED_BY_TAG_VALUE},
            {"TagKey": "VaultId", "TagValue": self.vault},
            {"TagKey": "Mode", "TagValue": "pooled"},
        ]

        created = kms.create_key(
            Description=f"rhizome cloudproto pooled {self.run} {self.vault}",
            KeyUsage="ENCRYPT_DECRYPT",
            KeySpec="SYMMETRIC_DEFAULT",
            Origin="AWS_KMS",
            Policy=json.dumps(policy_doc, separators=(",", ":")),
            Tags=tags,
        )["KeyMetadata"]

        self.key_id = created["KeyId"]
        self.key_arn = created["Arn"]
        self.state = attest.KeyState.ACTIVE
        return self.key_arn

    def encrypt_revision_dek(self, revision: str, secret: bytes) -> WrappedRevisionDEK:
        """Encrypt a fresh 32-byte per-revision DEK under this vault's single KMS key."""
        if self.state != attest.KeyState.ACTIVE or not self.key_arn:
            raise attest.VaultKeyError(
                f"cannot encrypt revision DEK in state {self.state.value}"
            )
        validate_binding_id(revision, "revision")
        if not isinstance(secret, bytes) or len(secret) != _SECRET_BYTES:
            raise ValueError(f"secret must be exactly {_SECRET_BYTES} bytes")

        ctx = attest.encryption_context(self.run, self.vault, revision)
        kms = self.session.client("kms")
        encrypted = kms.encrypt(
            KeyId=self.key_arn,
            Plaintext=secret,
            EncryptionContext=ctx,
        )
        ciphertext = encrypted.get("CiphertextBlob")
        if not isinstance(ciphertext, bytes) or not ciphertext:
            raise attest.VaultKeyError("KMS Encrypt returned empty CiphertextBlob")
        return WrappedRevisionDEK(
            run=self.run,
            vault=self.vault,
            revision=revision,
            key_arn=self.key_arn,
            ciphertext_blob=ciphertext,
        )

    def _issuer_kms_client(self, revision: str) -> Any:
        validate_binding_id(revision, "revision")
        now = datetime.now(UTC)
        cached = self._issuer_sessions.get(revision)
        if cached is not None:
            creds, client = cached
            exp = creds.get("Expiration")
            if isinstance(exp, datetime):
                exp_utc = exp if exp.tzinfo is not None else exp.replace(tzinfo=UTC)
                if exp_utc - timedelta(seconds=60) > now:
                    return client

        session_policy = json.dumps(
            self.issuer_role_policy(revision=revision),
            separators=(",", ":"),
        )
        sts = self.session.client("sts")
        assumed = sts.assume_role(
            RoleArn=self.role_arn,
            RoleSessionName=f"{self.run}-issuer",
            DurationSeconds=900,
            Policy=session_policy,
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
        client = assumed_session.client("kms")
        if len(self._issuer_sessions) >= 32:
            self._issuer_sessions.clear()
        self._issuer_sessions[revision] = (creds, client)
        return client

    def _resolve_wrapped_dek_blob(
        self,
        revision: str,
        wrapped_dek: bytes | WrappedRevisionDEK,
    ) -> bytes:
        validate_binding_id(revision, "revision")
        if isinstance(wrapped_dek, WrappedRevisionDEK):
            if wrapped_dek.run != self.run:
                raise attest.VaultKeyError("wrapped DEK run does not match PooledVaultKey")
            if wrapped_dek.vault != self.vault:
                raise attest.VaultKeyError("wrapped DEK vault does not match PooledVaultKey")
            if wrapped_dek.revision != revision:
                raise attest.VaultKeyError("wrapped DEK revision does not match requested revision")
            if wrapped_dek.key_arn != self.key_arn:
                raise attest.VaultKeyError("wrapped DEK key_arn does not match PooledVaultKey")
            blob = wrapped_dek.ciphertext_blob
        else:
            blob = wrapped_dek
        if not isinstance(blob, bytes) or not blob:
            raise ValueError("wrapped_dek must be non-empty bytes or WrappedRevisionDEK")
        return blob

    def _decrypt_for_recipient(
        self,
        issuer_kms: Any,
        *,
        ciphertext_blob: bytes,
        context: dict[str, str],
        document: bytes,
    ) -> bytes:
        resp = issuer_kms.decrypt(
            KeyId=self.key_arn,
            CiphertextBlob=ciphertext_blob,
            EncryptionContext=dict(context),
            Recipient={
                "KeyEncryptionAlgorithm": "RSAES_OAEP_SHA_256",
                "AttestationDocument": document,
            },
        )
        if resp.get("Plaintext"):
            raise attest.VaultKeyError("KMS Decrypt returned Plaintext despite Recipient parameter")
        returned_key_id = resp.get("KeyId")
        if returned_key_id is not None and returned_key_id != self.key_arn:
            raise attest.VaultKeyError("KMS Decrypt returned mismatched KeyId")
        envelope = resp.get("CiphertextForRecipient")
        if not isinstance(envelope, bytes) or not envelope:
            raise attest.VaultKeyError("KMS Decrypt returned empty CiphertextForRecipient")
        return envelope

    def wrap_revision_dek(
        self,
        revision: str,
        wrapped_dek: bytes | WrappedRevisionDEK,
        document: bytes,
    ) -> bytes:
        """Re-wrap an encrypted per-revision DEK for an attested recipient via issuer-only KMS Decrypt."""
        if self.state != attest.KeyState.ACTIVE or not self.key_arn:
            raise attest.VaultKeyError(
                f"cannot wrap revision DEK in state {self.state.value}"
            )
        if not isinstance(document, bytes) or not (1 <= len(document) <= _MAX_DOCUMENT_BYTES):
            raise ValueError("document must be non-empty bytes within size limit")
        blob = self._resolve_wrapped_dek_blob(revision, wrapped_dek)
        ctx = attest.encryption_context(self.run, self.vault, revision)
        issuer_kms = self._issuer_kms_client(revision)
        return self._decrypt_for_recipient(
            issuer_kms,
            ciphertext_blob=blob,
            context=ctx,
            document=document,
        )

    def wrap_session_secret(
        self,
        revision: str,
        secret: bytes,
        document: bytes,
    ) -> bytes:
        """Encrypt and wrap a fresh 32-byte session secret for an attested recipient under revision context."""
        if self.state != attest.KeyState.ACTIVE or not self.key_arn:
            raise attest.VaultKeyError(
                f"cannot wrap session secret in state {self.state.value}"
            )
        validate_binding_id(revision, "revision")
        if not isinstance(secret, bytes) or len(secret) != _SECRET_BYTES:
            raise ValueError(f"secret must be exactly {_SECRET_BYTES} bytes")
        if not isinstance(document, bytes) or not (1 <= len(document) <= _MAX_DOCUMENT_BYTES):
            raise ValueError("document must be non-empty bytes within size limit")

        ctx = attest.encryption_context(self.run, self.vault, revision)
        issuer_kms = self._issuer_kms_client(revision)
        enc = issuer_kms.encrypt(
            KeyId=self.key_arn,
            Plaintext=secret,
            EncryptionContext=dict(ctx),
        )
        blob = enc.get("CiphertextBlob")
        if not isinstance(blob, bytes) or not blob:
            raise attest.VaultKeyError("KMS Encrypt returned empty CiphertextBlob for session secret")
        return self._decrypt_for_recipient(
            issuer_kms,
            ciphertext_blob=blob,
            context=ctx,
            document=document,
        )

    def verify_and_wrap_revision_dek(
        self,
        *,
        nonce: bytes,
        document: bytes,
        public_key: bytes,
        revision: str,
        wrapped_dek: bytes | WrappedRevisionDEK,
        root_cert: x509.Certificate | None = None,
        now: datetime | None = None,
        max_age_seconds: int = 300,
        max_future_skew_seconds: int = 30,
    ) -> bytes:
        """Verify pooled attestation (PCR0 + canonical PCR16) before wrapping a revision DEK."""
        verify_pooled_attestation(
            nonce,
            document,
            public_key,
            run=self.run,
            vault=self.vault,
            pcr0=self.pcr0,
            extra_measurements=self._extra_measurements,
            root_cert=root_cert,
            now=now,
            max_age_seconds=max_age_seconds,
            max_future_skew_seconds=max_future_skew_seconds,
        )
        return self.wrap_revision_dek(revision, wrapped_dek, document)

    def verify_and_wrap_session_secret(
        self,
        *,
        nonce: bytes,
        document: bytes,
        public_key: bytes,
        revision: str,
        secret: bytes,
        root_cert: x509.Certificate | None = None,
        now: datetime | None = None,
        max_age_seconds: int = 300,
        max_future_skew_seconds: int = 30,
    ) -> bytes:
        """Verify pooled attestation (PCR0 + canonical PCR16) before wrapping a session secret."""
        verify_pooled_attestation(
            nonce,
            document,
            public_key,
            run=self.run,
            vault=self.vault,
            pcr0=self.pcr0,
            extra_measurements=self._extra_measurements,
            root_cert=root_cert,
            now=now,
            max_age_seconds=max_age_seconds,
            max_future_skew_seconds=max_future_skew_seconds,
        )
        return self.wrap_session_secret(revision, secret, document)

    def probe_negative_access(
        self,
        *,
        revision: str,
        wrapped_dek: bytes | WrappedRevisionDEK,
        valid_document: bytes | None = None,
        wrong_pcr0_document: bytes | None = None,
        wrong_pcr16_document: bytes | None = None,
        zero_pcr16_document: bytes | None = None,
        debug_document: bytes | None = None,
        raise_on_failure: bool = True,
    ) -> list[attest.ProbeResult]:
        """Exercise negative KMS access checks against the vault key policy and issuer role."""
        if self.state != attest.KeyState.ACTIVE or not self.key_arn:
            raise attest.VaultKeyError(f"cannot probe PooledVaultKey in state {self.state.value}")
        blob = self._resolve_wrapped_dek_blob(revision, wrapped_dek)
        ctx = attest.encryption_context(self.run, self.vault, revision)

        admin_kms = self.session.client("kms")
        issuer_kms = self._issuer_kms_client(revision)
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
                    CiphertextBlob=blob,
                    EncryptionContext=dict(ctx),
                ),
            ),
            (
                "issuer_decrypt_without_recipient",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=blob,
                    EncryptionContext=dict(ctx),
                ),
            ),
            (
                "issuer_decrypt_wrong_vault_context",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=blob,
                    EncryptionContext={**ctx, "vault": f"{self.vault}-wrong"},
                    **({"Recipient": valid_recipient} if valid_recipient else {}),
                ),
            ),
            (
                "issuer_decrypt_wrong_revision_context",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=blob,
                    EncryptionContext={**ctx, "revision": f"{revision}-wrong"},
                    **({"Recipient": valid_recipient} if valid_recipient else {}),
                ),
            ),
            (
                "issuer_decrypt_missing_revision_context",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=blob,
                    EncryptionContext={"run": self.run, "vault": self.vault},
                    **({"Recipient": valid_recipient} if valid_recipient else {}),
                ),
            ),
            (
                "issuer_decrypt_empty_revision_context",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=blob,
                    EncryptionContext={**ctx, "revision": ""},
                    **({"Recipient": valid_recipient} if valid_recipient else {}),
                ),
            ),
            (
                "issuer_decrypt_extra_context_key",
                lambda: issuer_kms.decrypt(
                    KeyId=self.key_arn,
                    CiphertextBlob=blob,
                    EncryptionContext={**ctx, "extra": "unexpected"},
                    **({"Recipient": valid_recipient} if valid_recipient else {}),
                ),
            ),
            (
                "issuer_generate_data_key_denied",
                lambda: issuer_kms.generate_data_key(
                    KeyId=self.key_arn,
                    KeySpec="AES_256",
                    EncryptionContext=dict(ctx),
                ),
            ),
        ]

        if valid_recipient is not None:
            probes.append(
                (
                    "admin_decrypt_with_valid_recipient",
                    lambda: admin_kms.decrypt(
                        KeyId=self.key_arn,
                        CiphertextBlob=blob,
                        EncryptionContext=dict(ctx),
                        Recipient=valid_recipient,
                    ),
                )
            )
        for name, bad_doc in (
            ("issuer_decrypt_wrong_pcr0_document", wrong_pcr0_document),
            ("issuer_decrypt_wrong_pcr16_document", wrong_pcr16_document),
            ("issuer_decrypt_zero_pcr16_document", zero_pcr16_document),
            ("issuer_decrypt_debug_document", debug_document),
        ):
            if bad_doc is not None:
                probes.append(
                    (
                        name,
                        lambda d=bad_doc: issuer_kms.decrypt(
                            KeyId=self.key_arn,
                            CiphertextBlob=blob,
                            EncryptionContext=dict(ctx),
                            Recipient={
                                "KeyEncryptionAlgorithm": "RSAES_OAEP_SHA_256",
                                "AttestationDocument": d,
                            },
                        ),
                    )
                )

        results: list[attest.ProbeResult] = []
        failures: list[str] = []
        for name, call in probes:
            try:
                call()
            except ClientError as exc:
                code = _client_error_code(exc)
                denied = code == "AccessDeniedException"
                results.append(
                    attest.ProbeResult(
                        name=name,
                        denied=denied,
                        error_code=code,
                        detail=(
                            "denied by policy as expected"
                            if denied
                            else f"unexpected error code {code}"
                        ),
                    )
                )
                if not denied:
                    failures.append(f"{name}:{code}")
            else:
                results.append(
                    attest.ProbeResult(
                        name=name,
                        denied=False,
                        error_code=None,
                        detail="KMS call unexpectedly succeeded",
                    )
                )
                failures.append(f"{name}:UNEXPECTED_SUCCESS")

        if failures and raise_on_failure:
            raise attest.NegativeProbeFailureError(
                f"negative KMS probe failed ({', '.join(failures)})"
            )
        return results

    def close(self) -> attest.DeletionReport:
        self._issuer_sessions.clear()

        if self.key_id is None and self.key_arn is None:
            self.state = attest.KeyState.CLOSED
            return attest.DeletionReport(
                run=self.run,
                vault=self.vault,
                revision=None,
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
            pending_window_in_days=self.pending_window_in_days,
        )
        self.key_id = report.key_id
        self.key_arn = report.key_arn
        self.state = attest.KeyState.CLOSED
        return report

    @classmethod
    def find_run_keys(
        cls,
        session: boto3.Session,
        run: str,
        *,
        account_id: str | None = None,
    ) -> list[attest.KeyInventoryItem]:
        return attest.VaultKey.find_run_keys(session, run, account_id=account_id)

    @classmethod
    def cleanup_run(
        cls,
        session: boto3.Session,
        run: str,
        *,
        account_id: str | None = None,
        pending_window_in_days: int = 7,
    ) -> list[attest.DeletionReport]:
        return attest.VaultKey.cleanup_run(
            session,
            run,
            account_id=account_id,
            pending_window_in_days=pending_window_in_days,
        )


class PooledRevisionIssuer:
    """Protocol-compatible (attest, wrap) issuer binding one revision DEK to verified PCR0+PCR16."""

    def __init__(
        self,
        vault_key: PooledVaultKey,
        revision: str,
        wrapped_dek: WrappedRevisionDEK,
        *,
        root_cert: x509.Certificate | None = None,
        now_fn: Callable[[], datetime] | None = None,
        max_age_seconds: int = 300,
        max_future_skew_seconds: int = 30,
    ) -> None:
        if not isinstance(vault_key, PooledVaultKey):
            raise TypeError("vault_key must be a PooledVaultKey")
        if vault_key.state != attest.KeyState.ACTIVE or not vault_key.key_arn:
            raise attest.VaultKeyError("vault_key must be ACTIVE")
        validate_binding_id(revision, "revision")
        vault_key._resolve_wrapped_dek_blob(revision, wrapped_dek)

        self._vault_key = vault_key
        self._revision = revision
        self._wrapped_dek = wrapped_dek
        self._root_cert = root_cert
        self._now_fn = now_fn
        self._max_age_seconds = max_age_seconds
        self._max_future_skew_seconds = max_future_skew_seconds
        self._lock = threading.Lock()
        self._stage = "new"
        self._proof = None
        self._document = None
        self._expires = None

    def verify(self, nonce: bytes, document: bytes, public_key: bytes) -> dict[str, str]:
        """Verify pooled attestation (PCR0 + canonical PCR16) and authorize document for wrapping."""
        now = self._now_fn() if self._now_fn is not None else None
        verified = verify_pooled_attestation(
            nonce,
            document,
            public_key,
            run=self._vault_key.run,
            vault=self._vault_key.vault,
            pcr0=self._vault_key.pcr0,
            extra_measurements=self._vault_key._extra_measurements,
            root_cert=self._root_cert,
            now=now,
            max_age_seconds=self._max_age_seconds,
            max_future_skew_seconds=self._max_future_skew_seconds,
        )
        with self._lock:
            if self._stage != "new":
                raise attest.AttestationError("one issuer per guest handshake")
            self._document = hashlib.sha256(document).digest()
            self._proof = nonce, public_key
            self._expires = (now or datetime.now(UTC)) + timedelta(seconds=self._max_age_seconds)
            self._stage = "challenge"
        return verified

    def wrap(self, document: bytes, secret: bytes | None = None) -> bytes:
        """Wrap the revision DEK (secret=None) or a fresh session secret only for a verified document."""
        with self._lock:
            now = self._now_fn() if self._now_fn else datetime.now(UTC)
            if (not isinstance(document, bytes) or hashlib.sha256(document).digest() != self._document
                    or self._expires is None or now >= self._expires
                    or self._stage != ("release" if secret is None else "challenge")):
                raise attest.AttestationError("document must pass pooled attestation verification and stage checks")
            # Any ambiguous KMS outcome burns this issuer.
            self._stage = "spent"
            nonce, public_key = self._proof
            verify_pooled_attestation(
                nonce, document, public_key, run=self._vault_key.run, vault=self._vault_key.vault,
                pcr0=self._vault_key.pcr0, extra_measurements=self._vault_key._extra_measurements,
                root_cert=self._root_cert, now=now, max_age_seconds=self._max_age_seconds,
                max_future_skew_seconds=self._max_future_skew_seconds,
            )
            if secret is None:
                return self._vault_key.wrap_revision_dek(self._revision, self._wrapped_dek, document)
            wrapped = self._vault_key.wrap_session_secret(self._revision, secret, document)
            self._stage = "release"
            return wrapped
