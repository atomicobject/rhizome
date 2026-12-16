"""Disposable SPEC-0149 batch 2 AWS identity, AVP authorization, and revocation fencing."""

from __future__ import annotations

import base64
import io
import json
import math
import os
import re
import secrets
import string
import subprocess
import tempfile
import threading
import time
import urllib.parse
import zipfile
from collections.abc import Callable, Sequence
from dataclasses import dataclass, field
from enum import Enum
from pathlib import Path
from typing import Any

import boto3
from botocore.config import Config
from botocore.exceptions import (
    BotoCoreError,
    ClientError,
    ConnectTimeoutError,
    ReadTimeoutError,
    WaiterError,
)

RUN_ID_RE = re.compile(r"^rzm-[0-9a-f]{12}$")
BUCKET_NAME_RE = re.compile(r"^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$")
VAULT_ID_RE = re.compile(r"^[A-Za-z0-9._:-]{1,128}$")
PRINCIPAL_PART_RE = re.compile(r"^[A-Za-z0-9_-]{1,64}$")
COGNITO_ISSUER_RE = re.compile(r"^https://cognito-idp\.[a-z0-9-]+\.amazonaws\.com/([A-Za-z0-9_-]+)$")

SUBJECTS: tuple[str, ...] = ("u1", "u2", "u3")
OPERATIONS: frozenset[str] = frozenset({"search", "read"})
ARCHITECTURES: frozenset[str] = frozenset({"arm64", "x86_64"})

ENTITY_TYPE_USER = "RhizomeCloud::User"
ACTION_TYPE = "RhizomeCloud::Action"
ENTITY_TYPE_VAULT = "RhizomeCloud::Vault"

MAX_LAMBDA_REPLY_BYTES = 4096
EXPECTED_LAMBDA_REPLY_KEYS = frozenset({"principal", "action", "resource", "correlation_id", "allow"})

DEFAULT_REVOCATION_VERIFY_MAX_ATTEMPTS = 10
DEFAULT_REVOCATION_VERIFY_DELAY_SECONDS = 0.5
DEFAULT_REVOCATION_VERIFY_TIMEOUT_SECONDS = 30.0
REVOCATION_PROOF_OPERATION = "read"

STACK_TEMPLATE_PATH = Path(__file__).with_name("identity-stack.yaml")
AUTHORIZER_DIR = Path(__file__).with_name("authorizer")


class IdentityLifecycle(Enum):
    INIT = "init"
    READY = "ready"
    CLOSED = "closed"


class RevocationProofError(RuntimeError):
    """A failed or indeterminate proof never clears the local revocation."""


class ProbeFailureError(RuntimeError):
    """Raised when a negative security or role-restriction probe fails."""

    def __init__(self, message: str, report: dict[str, Any]) -> None:
        super().__init__(message)
        self.report = report


_STACK_OUTPUT_FIELDS: tuple[tuple[str, str], ...] = (
    ("run_id", "RunId"),
    ("user_pool_id", "UserPoolId"),
    ("user_pool_arn", "UserPoolArn"),
    ("user_pool_client_id", "UserPoolClientId"),
    ("policy_store_id", "PolicyStoreId"),
    ("policy_store_arn", "PolicyStoreArn"),
    ("identity_source_id", "IdentitySourceId"),
    ("authorizer_function_name", "AuthorizerFunctionName"),
    ("authorizer_function_arn", "AuthorizerFunctionArn"),
    ("always_allow_function_name", "AlwaysAllowFunctionName"),
    ("always_allow_function_arn", "AlwaysAllowFunctionArn"),
    ("authorizer_role_name", "AuthorizerRoleName"),
    ("authorizer_role_arn", "AuthorizerRoleArn"),
    ("authorizer_boundary_arn", "AuthorizerBoundaryArn"),
    ("authorizer_log_group_name", "AuthorizerLogGroupName"),
    ("always_allow_log_group_name", "AlwaysAllowLogGroupName"),
)


@dataclass(frozen=True, slots=True)
class StackOutputs:
    run_id: str
    user_pool_id: str
    user_pool_arn: str
    user_pool_client_id: str
    policy_store_id: str
    policy_store_arn: str
    identity_source_id: str
    authorizer_function_name: str
    authorizer_function_arn: str
    always_allow_function_name: str
    always_allow_function_arn: str
    authorizer_role_name: str
    authorizer_role_arn: str
    authorizer_boundary_arn: str
    authorizer_log_group_name: str
    always_allow_log_group_name: str

    @classmethod
    def from_cfn_outputs(cls, raw_outputs: Sequence[dict[str, Any]], expected_run: str) -> StackOutputs:
        by_key = {
            item["OutputKey"]: item["OutputValue"]
            for item in raw_outputs
            if isinstance(item, dict) and "OutputKey" in item and "OutputValue" in item
        }
        missing = [cfn_key for _, cfn_key in _STACK_OUTPUT_FIELDS if not by_key.get(cfn_key)]
        if missing:
            raise RuntimeError(f"identity stack missing required outputs: {', '.join(missing)}")
        parsed = cls(**{field_name: str(by_key[cfn_key]) for field_name, cfn_key in _STACK_OUTPUT_FIELDS})
        if parsed.run_id != expected_run:
            raise RuntimeError(f"identity stack RunId output mismatch: expected {expected_run}, got {parsed.run_id}")
        return parsed

    def to_dict(self) -> dict[str, str]:
        return {cfn_key: getattr(self, field_name) for field_name, cfn_key in _STACK_OUTPUT_FIELDS}


@dataclass(slots=True)
class _SubjectBinding:
    subject: str
    username: str
    user_pool_id: str
    cognito_sub: str
    principal_id: str
    access_token: str = field(repr=False)
    allowed_vaults: tuple[str, ...]
    policy_ids: list[str]
    forbid_policy_id: str | None = None
    revoked: bool = False
    generation: int = 1
    revocation_token: str = field(default="", repr=False)
    remote_denial_verified: bool = False
    revoke_lock: threading.Lock = field(default_factory=threading.Lock, repr=False)


@dataclass(frozen=True, slots=True)
class _AuthSnapshot:
    subject: str
    username: str
    user_pool_id: str
    user_pool_client_id: str
    cognito_sub: str
    principal_id: str
    access_token: str = field(repr=False)
    generation: int
    policy_store_id: str
    expected_region: str | None
    function_name: str


def validate_run_id(run: str) -> str:
    if not isinstance(run, str) or not RUN_ID_RE.fullmatch(run):
        raise ValueError("run must match rzm-<12 lowercase hex>")
    return run


def validate_bucket(bucket: str, run: str) -> str:
    if not isinstance(bucket, str) or not BUCKET_NAME_RE.fullmatch(bucket) or ".." in bucket:
        raise ValueError("bucket must be a valid S3 bucket name")
    if not (bucket == run or bucket.startswith((f"{run}-", f"{run}."))):
        raise ValueError("bucket must be prefixed with the run identifier")
    return bucket


def validate_vaults(vaults: Sequence[str]) -> tuple[str, ...]:
    if isinstance(vaults, (str, bytes)):
        raise TypeError("vaults must be a sequence of vault identifiers")
    items = tuple(vaults)
    if len(items) < 2:
        raise ValueError("at least two distinct vaults are required")
    seen: set[str] = set()
    for vault in items:
        if not isinstance(vault, str) or not VAULT_ID_RE.fullmatch(vault):
            raise ValueError("each vault identifier must match [A-Za-z0-9._:-]{1,128}")
        if vault in seen:
            raise ValueError("vault identifiers must be distinct")
        seen.add(vault)
    return items


def subject_vault_grants(vaults: tuple[str, ...]) -> dict[str, tuple[str, ...]]:
    return {
        "u1": vaults,
        "u2": (vaults[0],),
        "u3": (vaults[1],),
    }


def validate_principal_id(principal_id: str) -> tuple[str, str]:
    if not isinstance(principal_id, str):
        raise TypeError("principal must be a string")
    pool_id, sep, sub = principal_id.partition("|")
    if not sep or "|" in sub:
        raise ValueError("principal must have format <userPoolId>|<sub>")
    if not PRINCIPAL_PART_RE.fullmatch(pool_id) or not PRINCIPAL_PART_RE.fullmatch(sub):
        raise ValueError("principal contains invalid characters")
    return pool_id, sub


def build_permit_statement(principal_id: str, vault: str) -> str:
    validate_principal_id(principal_id)
    if not VAULT_ID_RE.fullmatch(vault):
        raise ValueError("invalid vault identifier")
    return (
        "permit(\n"
        f'  principal == {ENTITY_TYPE_USER}::"{principal_id}",\n'
        f'  action in [{ACTION_TYPE}::"search", {ACTION_TYPE}::"read"],\n'
        f'  resource == {ENTITY_TYPE_VAULT}::"{vault}"\n'
        ");"
    )


def build_forbid_statement(principal_id: str) -> str:
    validate_principal_id(principal_id)
    return (
        "forbid(\n"
        f'  principal == {ENTITY_TYPE_USER}::"{principal_id}",\n'
        "  action,\n"
        "  resource\n"
        ");"
    )


def _package_bootstrap_zip(binary_bytes: bytes) -> bytes:
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, mode="w", compression=zipfile.ZIP_DEFLATED) as zf:
        info = zipfile.ZipInfo("bootstrap", date_time=(2020, 1, 1, 0, 0, 0))
        info.create_system = 3
        info.external_attr = 0o100755 << 16
        zf.writestr(info, binary_bytes)
    return buf.getvalue()


def build_authorizer_zip(*, always_allow: bool, architecture: str = "arm64") -> bytes:
    if architecture not in ARCHITECTURES:
        raise ValueError(f"unsupported Lambda architecture: {architecture}")
    tags = "lambda.norpc cloudproto_always_allow" if always_allow else "lambda.norpc"
    env = os.environ.copy()
    env.update({"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": architecture})
    with tempfile.TemporaryDirectory(prefix="rzm-auth-build-") as tmp_dir:
        out_path = Path(tmp_dir) / "bootstrap"
        proc = subprocess.run(
            [
                "go",
                "build",
                "-trimpath",
                "-tags",
                tags,
                "-ldflags=-s -w",
                "-o",
                str(out_path),
                ".",
            ],
            cwd=str(AUTHORIZER_DIR),
            env=env,
            capture_output=True,
            text=True,
            check=False,
        )
        if proc.returncode != 0:
            raise RuntimeError(f"failed to build Go authorizer ({architecture}, always_allow={always_allow}): {proc.stderr.strip()}")
        return _package_bootstrap_zip(out_path.read_bytes())


def _generate_ephemeral_password() -> str:
    rng = secrets.SystemRandom()
    symbols = "!@#$%^&*()-_=+"
    chars = [
        rng.choice(string.ascii_uppercase),
        rng.choice(string.ascii_lowercase),
        rng.choice(string.digits),
        rng.choice(symbols),
    ]
    alphabet = string.ascii_letters + string.digits + symbols
    chars.extend(rng.choice(alphabet) for _ in range(24))
    rng.shuffle(chars)
    return "".join(chars)


def _b64url_decode(segment: str) -> bytes:
    padding = "=" * (-len(segment) % 4)
    return base64.urlsafe_b64decode(segment + padding)


def _decode_jwt_claims(token: str) -> dict[str, Any]:
    if not isinstance(token, str) or not token:
        raise PermissionError("access token missing")
    parts = token.split(".")
    if len(parts) != 3 or any(not p for p in parts):
        raise PermissionError("malformed access token")
    try:
        header = json.loads(_b64url_decode(parts[0]).decode("utf-8"))
        payload = json.loads(_b64url_decode(parts[1]).decode("utf-8"))
    except Exception as exc:
        raise PermissionError("malformed access token") from exc
    if not isinstance(header, dict) or not isinstance(payload, dict):
        raise PermissionError("malformed access token")
    return payload


def _verify_access_token_binding(
    token: str,
    *,
    user_pool_id: str,
    client_id: str,
    cognito_sub: str,
    username: str,
    region: str | None,
    now: float | None = None,
) -> None:
    claims = _decode_jwt_claims(token)
    if claims.get("token_use") != "access":
        raise PermissionError("token is not a Cognito access token")
    if claims.get("sub") != cognito_sub:
        raise PermissionError("access token subject mismatch")
    if claims.get("client_id") != client_id:
        raise PermissionError("access token client mismatch")
    if claims.get("username") != username:
        raise PermissionError("access token username mismatch")

    iss = claims.get("iss")
    if not isinstance(iss, str):
        raise PermissionError("access token issuer missing")
    if region:
        expected_iss = f"https://cognito-idp.{region}.amazonaws.com/{user_pool_id}"
        if iss != expected_iss:
            raise PermissionError("access token issuer mismatch")
    else:
        match = COGNITO_ISSUER_RE.fullmatch(iss)
        if not match or match.group(1) != user_pool_id:
            raise PermissionError("access token issuer mismatch")

    exp = claims.get("exp")
    current = time.time() if now is None else now
    if not isinstance(exp, (int, float)) or isinstance(exp, bool) or exp <= current:
        raise PermissionError("access token expired")


def _strict_json_object(raw: bytes) -> dict[str, Any]:
    def reject_duplicates(pairs: list[tuple[str, Any]]) -> dict[str, Any]:
        result: dict[str, Any] = {}
        for key, value in pairs:
            if key in result:
                raise PermissionError("duplicate JSON key in authorizer reply")
            result[key] = value
        return result

    try:
        parsed = json.loads(raw.decode("utf-8"), object_pairs_hook=reject_duplicates)
    except PermissionError:
        raise
    except Exception as exc:
        raise PermissionError("malformed authorizer reply") from exc
    if not isinstance(parsed, dict):
        raise PermissionError("authorizer reply must be a JSON object")
    return parsed


def _parse_and_verify_lambda_reply(
    raw: bytes,
    *,
    expected_principal: str,
    expected_action: str,
    expected_resource: str,
    expected_correlation_id: str,
) -> bool:
    if not raw or len(raw) > MAX_LAMBDA_REPLY_BYTES:
        raise PermissionError("authorizer reply outside size bounds")
    data = _strict_json_object(raw)
    if set(data.keys()) != EXPECTED_LAMBDA_REPLY_KEYS:
        raise PermissionError("unexpected fields in authorizer reply")
    if type(data["allow"]) is not bool:
        raise PermissionError("authorizer allow field must be boolean")
    if (
        data["principal"] != expected_principal
        or data["action"] != expected_action
        or data["resource"] != expected_resource
        or data["correlation_id"] != expected_correlation_id
    ):
        raise PermissionError("authorizer reply correlation mismatch")
    return data["allow"]


def _verify_avp_token_decision(
    response: dict[str, Any],
    *,
    expected_user_pool_id: str,
    expected_sub: str,
) -> None:
    if not isinstance(response, dict):
        raise PermissionError("invalid Verified Permissions response")
    if response.get("decision") != "ALLOW":
        raise PermissionError("Verified Permissions denied request")
    if response.get("errors"):
        raise PermissionError("Verified Permissions returned evaluation errors")
    determining = response.get("determiningPolicies")
    if not isinstance(determining, list) or len(determining) == 0:
        raise PermissionError("Verified Permissions returned no determining policy")

    principal = response.get("principal")
    if not isinstance(principal, dict):
        raise PermissionError("Verified Permissions response missing principal")
    if principal.get("entityType") != ENTITY_TYPE_USER:
        raise PermissionError("Verified Permissions principal entityType mismatch")
    entity_id = principal.get("entityId")
    try:
        pool_id, sub = validate_principal_id(entity_id)
    except (TypeError, ValueError) as exc:
        raise PermissionError("Verified Permissions principal entityId invalid") from exc
    if pool_id != expected_user_pool_id or sub != expected_sub:
        raise PermissionError("Verified Permissions principal mismatch between token and authorizer")


def _verify_avp_token_denial(
    response: dict[str, Any],
    *,
    expected_user_pool_id: str,
    expected_sub: str,
    expected_forbid_policy_id: str,
) -> tuple[bool, str]:
    if not isinstance(response, dict):
        raise RevocationProofError("revocation remote denial proof failed: invalid Verified Permissions response")

    errors = response.get("errors")
    if errors is not None and (not isinstance(errors, list) or len(errors) > 0):
        raise RevocationProofError("revocation remote denial proof failed: Verified Permissions returned evaluation errors")

    principal = response.get("principal")
    if not isinstance(principal, dict):
        raise RevocationProofError("revocation remote denial proof failed: Verified Permissions response missing principal")
    if principal.get("entityType") != ENTITY_TYPE_USER:
        raise RevocationProofError("revocation remote denial proof failed: Verified Permissions principal entityType mismatch")
    entity_id = principal.get("entityId")
    try:
        pool_id, sub = validate_principal_id(entity_id)
    except (TypeError, ValueError):
        raise RevocationProofError("revocation remote denial proof failed: Verified Permissions principal entityId invalid") from None
    if pool_id != expected_user_pool_id or sub != expected_sub:
        raise RevocationProofError("revocation remote denial proof failed: Verified Permissions principal mismatch")

    determining = response.get("determiningPolicies")
    if not isinstance(determining, list) or any(
        not isinstance(item, dict) or not isinstance(item.get("policyId"), str) or not item["policyId"]
        for item in determining
    ):
        raise RevocationProofError("revocation remote denial proof failed: Verified Permissions determiningPolicies malformed")

    decision = response.get("decision")
    if decision == "ALLOW":
        return False, "Verified Permissions continued to allow revoked token"
    if decision != "DENY":
        raise RevocationProofError("revocation remote denial proof failed: Verified Permissions returned indeterminate decision")

    determining_ids = {item["policyId"] for item in determining}
    if expected_forbid_policy_id not in determining_ids:
        return False, "Verified Permissions denial did not cite revoke forbid policy"
    return True, ""


def _region_from_arn(arn: str) -> str | None:
    parts = arn.split(":")
    if len(parts) >= 4 and parts[3]:
        return parts[3]
    return None


def _error_code(exc: ClientError) -> str:
    return str(exc.response.get("Error", {}).get("Code", ""))


def _error_message(exc: ClientError) -> str:
    return str(exc.response.get("Error", {}).get("Message", ""))


def _extract_cognito_sub(attributes: Sequence[dict[str, Any]]) -> str:
    for attr in attributes:
        if attr.get("Name") == "sub" and attr.get("Value"):
            sub = str(attr["Value"])
            if PRINCIPAL_PART_RE.fullmatch(sub):
                return sub
    raise RuntimeError("Cognito user response missing valid sub attribute")


def _parse_policy_document(doc: Any) -> dict[str, Any]:
    if isinstance(doc, dict):
        return doc
    if isinstance(doc, str):
        parsed = json.loads(urllib.parse.unquote(doc))
        if isinstance(parsed, dict):
            return parsed
    raise RuntimeError("unable to parse IAM policy document")


class Identity:
    """Manages disposable Cognito, Verified Permissions, and Go authorizer infrastructure for one run."""

    def __init__(
        self,
        session: boto3.Session,
        run: str,
        bucket: str,
        *,
        architecture: str = "arm64",
        lambda_timeout_seconds: float = 10.0,
        authorizer_zip_builder: Callable[[bool, str], bytes] | None = None,
        waiter_delay: int = 5,
        waiter_max_attempts: int = 120,
        revocation_verify_max_attempts: int = DEFAULT_REVOCATION_VERIFY_MAX_ATTEMPTS,
        revocation_verify_delay_seconds: float = DEFAULT_REVOCATION_VERIFY_DELAY_SECONDS,
        revocation_verify_timeout_seconds: float = DEFAULT_REVOCATION_VERIFY_TIMEOUT_SECONDS,
    ) -> None:
        if session is None or not callable(getattr(session, "client", None)):
            raise ValueError("session must be a boto3.Session")
        if architecture not in ARCHITECTURES:
            raise ValueError(f"architecture must be one of {sorted(ARCHITECTURES)}")
        if (
            isinstance(lambda_timeout_seconds, bool)
            or not isinstance(lambda_timeout_seconds, (int, float))
            or not math.isfinite(lambda_timeout_seconds)
            or lambda_timeout_seconds <= 0
        ):
            raise ValueError("lambda_timeout_seconds must be positive")
        if (
            isinstance(revocation_verify_max_attempts, bool)
            or not isinstance(revocation_verify_max_attempts, int)
            or revocation_verify_max_attempts < 1
        ):
            raise ValueError("revocation_verify_max_attempts must be a positive integer")
        if (
            isinstance(revocation_verify_delay_seconds, bool)
            or not isinstance(revocation_verify_delay_seconds, (int, float))
            or not math.isfinite(revocation_verify_delay_seconds)
            or revocation_verify_delay_seconds < 0
        ):
            raise ValueError("revocation_verify_delay_seconds must be non-negative")
        if (
            isinstance(revocation_verify_timeout_seconds, bool)
            or not isinstance(revocation_verify_timeout_seconds, (int, float))
            or not math.isfinite(revocation_verify_timeout_seconds)
            or revocation_verify_timeout_seconds <= 0
        ):
            raise ValueError("revocation_verify_timeout_seconds must be positive")

        self.run = validate_run_id(run)
        self.bucket = validate_bucket(bucket, self.run)
        self.stack_name = f"{self.run}-identity"
        self.normal_zip_key = f"{self.run}/identity/authorizer-normal.zip"
        self.always_allow_zip_key = f"{self.run}/identity/authorizer-always-allow.zip"
        self.architecture = architecture

        self._session = session
        self._lambda_timeout_seconds = float(lambda_timeout_seconds)
        self._zip_builder = authorizer_zip_builder
        self._waiter_delay = waiter_delay
        self._waiter_max_attempts = waiter_max_attempts
        self._revocation_verify_max_attempts = revocation_verify_max_attempts
        self._revocation_verify_delay_seconds = float(revocation_verify_delay_seconds)
        self._revocation_verify_timeout_seconds = float(revocation_verify_timeout_seconds)

        self._lock = threading.RLock()
        self._state = IdentityLifecycle.INIT
        self._account_id: str | None = None
        self._outputs: StackOutputs | None = None
        self._vaults: tuple[str, ...] = ()
        self._subjects: dict[str, _SubjectBinding] = {}
        self._clients: dict[str, Any] = {}

    def __repr__(self) -> str:
        return f"Identity(run={self.run!r}, stack_name={self.stack_name!r}, state={self._state.value!r})"

    @property
    def outputs(self) -> dict[str, str]:
        with self._lock:
            if self._outputs is None:
                return {}
            return self._outputs.to_dict()

    def _client(self, service: str) -> Any:
        with self._lock:
            client = self._clients.get(service)
            if client is not None:
                return client
            kwargs: dict[str, Any] = {}
            if service in ("lambda", "verifiedpermissions"):
                kwargs["config"] = Config(
                    connect_timeout=min(self._lambda_timeout_seconds, 5.0),
                    read_timeout=self._lambda_timeout_seconds,
                    retries={"max_attempts": 1},
                )
            client = self._session.client(service, **kwargs)
            self._clients[service] = client
            return client

    def _verify_account(self, *, require_match: bool) -> str:
        ident = self._client("sts").get_caller_identity()
        account_id = str(ident.get("Account", ""))
        if not re.fullmatch(r"^\d{12}$", account_id):
            raise RuntimeError("STS GetCallerIdentity did not return a 12-digit AWS account ID")
        with self._lock:
            if require_match and self._account_id is not None and self._account_id != account_id:
                raise RuntimeError("AWS account mismatch detected before mutation")
            if self._account_id is None:
                self._account_id = account_id
        return account_id

    def _build_zip(self, *, always_allow: bool) -> bytes:
        if self._zip_builder is not None:
            return self._zip_builder(always_allow, self.architecture)
        return build_authorizer_zip(always_allow=always_allow, architecture=self.architecture)

    def create(self, vaults: list[str]) -> dict[str, str]:
        validated_vaults = validate_vaults(vaults)
        with self._lock:
            if self._state == IdentityLifecycle.CLOSED:
                raise RuntimeError("Identity has already been closed")

        account_id = self._verify_account(require_match=True)

        normal_zip = self._build_zip(always_allow=False)
        always_allow_zip = self._build_zip(always_allow=True)
        self._upload_lambda_zip(self.normal_zip_key, normal_zip, account_id)
        self._upload_lambda_zip(self.always_allow_zip_key, always_allow_zip, account_id)

        stack_outputs = self._ensure_stack()
        self._tag_non_cfn_resources(stack_outputs)
        bindings = self._provision_subjects_and_policies(stack_outputs, validated_vaults)

        with self._lock:
            if self._state == IdentityLifecycle.CLOSED:
                raise RuntimeError("Identity was closed while create was in progress")
            self._outputs = stack_outputs
            self._vaults = validated_vaults
            self._subjects = bindings
            self._state = IdentityLifecycle.READY
        return stack_outputs.to_dict()

    def _upload_lambda_zip(self, key: str, payload: bytes, account_id: str) -> None:
        self._client("s3").put_object(
            Bucket=self.bucket,
            Key=key,
            Body=payload,
            ContentType="application/zip",
            Tagging=f"RunId={self.run}",
            ExpectedBucketOwner=account_id,
        )

    def _describe_stack(self) -> dict[str, Any] | None:
        cfn = self._client("cloudformation")
        try:
            resp = cfn.describe_stacks(StackName=self.stack_name)
        except ClientError as exc:
            if _error_code(exc) == "ValidationError" and "does not exist" in _error_message(exc):
                return None
            raise
        stacks = resp.get("Stacks") or []
        if not stacks:
            return None
        stack = stacks[0]
        tags = {tag["Key"]: tag["Value"] for tag in stack.get("Tags", [])}
        if stack.get("StackName") != self.stack_name or tags.get("RunId") != self.run:
            raise RuntimeError("identity stack name or RunId mismatch")
        return stack

    def _stack_failure_summary(self) -> str:
        try:
            events = self._client("cloudformation").describe_stack_events(StackName=self.stack_name).get("StackEvents", [])
        except (ClientError, BotoCoreError):
            return "stack event details unavailable"
        reasons = [
            f"{ev.get('LogicalResourceId')}: {ev.get('ResourceStatusReason')}"
            for ev in events
            if str(ev.get("ResourceStatus", "")).endswith("_FAILED") and ev.get("ResourceStatusReason")
        ]
        return "; ".join(reasons[:5]) if reasons else "no failure event reason recorded"

    def _wait_stack(self, waiter_name: str) -> None:
        cfn = self._client("cloudformation")
        waiter = cfn.get_waiter(waiter_name)
        try:
            waiter.wait(
                StackName=self.stack_name,
                WaiterConfig={"Delay": self._waiter_delay, "MaxAttempts": self._waiter_max_attempts},
            )
        except WaiterError as exc:
            summary = self._stack_failure_summary()
            raise RuntimeError(f"CloudFormation {waiter_name} failed for {self.stack_name}: {summary}") from exc

    def _delete_stack_if_present(self) -> None:
        cfn = self._client("cloudformation")
        stack = self._describe_stack()
        if stack is None:
            return
        status = str(stack.get("StackStatus", ""))
        if status == "DELETE_COMPLETE":
            return
        if status != "DELETE_IN_PROGRESS":
            cfn.delete_stack(StackName=self.stack_name)
        try:
            self._wait_stack("stack_delete_complete")
        except ClientError as exc:
            if _error_code(exc) == "ValidationError" and "does not exist" in _error_message(exc):
                return
            raise

    def _ensure_stack(self) -> StackOutputs:
        cfn = self._client("cloudformation")
        template_body = STACK_TEMPLATE_PATH.read_text(encoding="utf-8")
        parameters = [
            {"ParameterKey": "RunId", "ParameterValue": self.run},
            {"ParameterKey": "LambdaBucket", "ParameterValue": self.bucket},
            {"ParameterKey": "NormalZipKey", "ParameterValue": self.normal_zip_key},
            {"ParameterKey": "AlwaysAllowZipKey", "ParameterValue": self.always_allow_zip_key},
            {"ParameterKey": "LambdaArchitecture", "ParameterValue": self.architecture},
        ]
        tags = [{"Key": "RunId", "Value": self.run}]

        existing = self._describe_stack()
        if existing is not None:
            status = str(existing.get("StackStatus", ""))
            if status in ("ROLLBACK_COMPLETE", "CREATE_FAILED", "DELETE_FAILED", "DELETE_IN_PROGRESS"):
                self._delete_stack_if_present()
                existing = None
            elif status in ("CREATE_COMPLETE", "UPDATE_COMPLETE"):
                try:
                    cfn.update_stack(
                        StackName=self.stack_name,
                        TemplateBody=template_body,
                        Parameters=parameters,
                        Capabilities=["CAPABILITY_NAMED_IAM"],
                        Tags=tags,
                    )
                    self._wait_stack("stack_update_complete")
                except ClientError as exc:
                    if not (_error_code(exc) == "ValidationError" and "No updates are to be performed" in _error_message(exc)):
                        raise
            else:
                raise RuntimeError(f"identity stack {self.stack_name} in unexpected status {status}")

        if existing is None:
            cfn.create_stack(
                StackName=self.stack_name,
                TemplateBody=template_body,
                Parameters=parameters,
                Capabilities=["CAPABILITY_NAMED_IAM"],
                Tags=tags,
                OnFailure="ROLLBACK",
            )
            self._wait_stack("stack_create_complete")

        final_stack = self._describe_stack()
        if final_stack is None:
            raise RuntimeError(f"identity stack {self.stack_name} missing after deployment")
        return StackOutputs.from_cfn_outputs(final_stack.get("Outputs", []), self.run)

    def _tag_non_cfn_resources(self, outputs: StackOutputs) -> None:
        self._client("verifiedpermissions").tag_resource(
            resourceArn=outputs.policy_store_arn,
            tags={"RunId": self.run},
        )
        self._client("iam").tag_policy(
            PolicyArn=outputs.authorizer_boundary_arn,
            Tags=[{"Key": "RunId", "Value": self.run}],
        )

    def _clear_existing_policies(self, policy_store_id: str) -> None:
        vp = self._client("verifiedpermissions")
        next_token: str | None = None
        while True:
            kwargs: dict[str, Any] = {"policyStoreId": policy_store_id}
            if next_token:
                kwargs["nextToken"] = next_token
            resp = vp.list_policies(**kwargs)
            for item in resp.get("policies", []):
                policy_id = item.get("policyId")
                if not policy_id:
                    continue
                try:
                    vp.delete_policy(policyStoreId=policy_store_id, policyId=policy_id)
                except ClientError as exc:
                    if _error_code(exc) != "ResourceNotFoundException":
                        raise
            next_token = resp.get("nextToken")
            if not next_token:
                break

    def _provision_subjects_and_policies(
        self,
        outputs: StackOutputs,
        vaults: tuple[str, ...],
    ) -> dict[str, _SubjectBinding]:
        cognito = self._client("cognito-idp")
        vp = self._client("verifiedpermissions")
        expected_region = self._session.region_name or _region_from_arn(outputs.user_pool_arn)

        self._clear_existing_policies(outputs.policy_store_id)
        grants = subject_vault_grants(vaults)
        bindings: dict[str, _SubjectBinding] = {}
        seen_subs: set[str] = set()

        for subject in SUBJECTS:
            username = f"{self.run}-{subject}"
            cognito_sub = self._ensure_cognito_user(cognito, outputs.user_pool_id, username)
            if cognito_sub in seen_subs:
                raise RuntimeError("Cognito returned duplicate sub across synthetic users")
            seen_subs.add(cognito_sub)

            access_token = self._sign_in_synthetic_user(
                cognito,
                user_pool_id=outputs.user_pool_id,
                client_id=outputs.user_pool_client_id,
                username=username,
                cognito_sub=cognito_sub,
                region=expected_region,
            )
            principal_id = f"{outputs.user_pool_id}|{cognito_sub}"
            validate_principal_id(principal_id)

            policy_ids: list[str] = []
            for vault in grants[subject]:
                created = vp.create_policy(
                    policyStoreId=outputs.policy_store_id,
                    definition={
                        "static": {
                            "description": f"{self.run}-{subject}-{vault}",
                            "statement": build_permit_statement(principal_id, vault),
                        }
                    },
                )
                policy_id = created.get("policyId")
                if not policy_id:
                    raise RuntimeError("Verified Permissions CreatePolicy omitted policyId")
                policy_ids.append(str(policy_id))

            bindings[subject] = _SubjectBinding(
                subject=subject,
                username=username,
                user_pool_id=outputs.user_pool_id,
                cognito_sub=cognito_sub,
                principal_id=principal_id,
                access_token=access_token,
                allowed_vaults=grants[subject],
                policy_ids=policy_ids,
            )
        return bindings

    def _ensure_cognito_user(self, cognito: Any, user_pool_id: str, username: str) -> str:
        try:
            resp = cognito.admin_create_user(
                UserPoolId=user_pool_id,
                Username=username,
                MessageAction="SUPPRESS",
            )
            attrs = (resp.get("User") or {}).get("Attributes", [])
        except ClientError as exc:
            if _error_code(exc) != "UsernameExistsException":
                raise
            cognito.admin_enable_user(UserPoolId=user_pool_id, Username=username)
            got = cognito.admin_get_user(UserPoolId=user_pool_id, Username=username)
            attrs = got.get("UserAttributes", [])
        return _extract_cognito_sub(attrs)

    def _sign_in_synthetic_user(
        self,
        cognito: Any,
        *,
        user_pool_id: str,
        client_id: str,
        username: str,
        cognito_sub: str,
        region: str | None,
    ) -> str:
        ephemeral_password = _generate_ephemeral_password()
        try:
            cognito.admin_set_user_password(
                UserPoolId=user_pool_id,
                Username=username,
                Password=ephemeral_password,
                Permanent=True,
            )
            auth = cognito.admin_initiate_auth(
                UserPoolId=user_pool_id,
                ClientId=client_id,
                AuthFlow="ADMIN_USER_PASSWORD_AUTH",
                AuthParameters={"USERNAME": username, "PASSWORD": ephemeral_password},
            )
        finally:
            ephemeral_password = ""

        if auth.get("ChallengeName"):
            raise RuntimeError("unexpected Cognito auth challenge for synthetic user")
        token = (auth.get("AuthenticationResult") or {}).get("AccessToken")
        if not isinstance(token, str) or not token:
            raise RuntimeError("Cognito authentication response missing AccessToken")
        _verify_access_token_binding(
            token,
            user_pool_id=user_pool_id,
            client_id=client_id,
            cognito_sub=cognito_sub,
            username=username,
            region=region,
        )
        return token

    def _snapshot_for_authorize(self, subject: str, function_name: str | None) -> _AuthSnapshot:
        with self._lock:
            if self._state != IdentityLifecycle.READY or self._outputs is None:
                raise PermissionError("identity is not ready")
            binding = self._subjects.get(subject)
            if binding is None:
                raise PermissionError("unknown subject")
            if binding.revoked or not binding.access_token:
                raise PermissionError("subject access revoked")
            target_fn = function_name or self._outputs.authorizer_function_name
            expected_region = self._session.region_name or _region_from_arn(self._outputs.user_pool_arn)
            return _AuthSnapshot(
                subject=binding.subject,
                username=binding.username,
                user_pool_id=binding.user_pool_id,
                user_pool_client_id=self._outputs.user_pool_client_id,
                cognito_sub=binding.cognito_sub,
                principal_id=binding.principal_id,
                access_token=binding.access_token,
                generation=binding.generation,
                policy_store_id=self._outputs.policy_store_id,
                expected_region=expected_region,
                function_name=target_fn,
            )

    def _check_fence(self, snapshot: _AuthSnapshot) -> None:
        with self._lock:
            if self._state != IdentityLifecycle.READY:
                raise PermissionError("identity closed during authorization")
            binding = self._subjects.get(snapshot.subject)
            if (
                binding is None
                or binding.revoked
                or binding.generation != snapshot.generation
                or binding.principal_id != snapshot.principal_id
                or binding.access_token != snapshot.access_token
            ):
                raise PermissionError("subject revoked or generation invalidated in flight")

    def _invoke_authorizer(self, snapshot: _AuthSnapshot, vault: str, operation: str) -> bool:
        correlation_id = secrets.token_hex(16)
        payload = json.dumps(
            {
                "principal": snapshot.principal_id,
                "action": operation,
                "resource": vault,
                "correlation_id": correlation_id,
            },
            separators=(",", ":"),
        ).encode("utf-8")

        try:
            resp = self._client("lambda").invoke(
                FunctionName=snapshot.function_name,
                InvocationType="RequestResponse",
                Payload=payload,
            )
        except (ConnectTimeoutError, ReadTimeoutError, TimeoutError) as exc:
            raise PermissionError("authorizer Lambda invocation timed out") from exc
        except (ClientError, BotoCoreError) as exc:
            raise PermissionError("authorizer Lambda invocation failed") from exc

        if not isinstance(resp, dict):
            raise PermissionError("authorizer Lambda returned malformed response")
        if resp.get("StatusCode") != 200 or resp.get("FunctionError"):
            raise PermissionError("authorizer Lambda returned function error")
        body_stream = resp.get("Payload")
        if body_stream is None:
            raise PermissionError("authorizer Lambda returned empty payload")
        try:
            raw = body_stream.read(MAX_LAMBDA_REPLY_BYTES + 1)
        except Exception as exc:
            raise PermissionError("failed to read authorizer Lambda payload") from exc
        if isinstance(raw, str):
            raw = raw.encode("utf-8")
        return _parse_and_verify_lambda_reply(
            raw,
            expected_principal=snapshot.principal_id,
            expected_action=operation,
            expected_resource=vault,
            expected_correlation_id=correlation_id,
        )

    def _check_avp_with_token(self, snapshot: _AuthSnapshot, vault: str, operation: str) -> None:
        try:
            resp = self._client("verifiedpermissions").is_authorized_with_token(
                policyStoreId=snapshot.policy_store_id,
                accessToken=snapshot.access_token,
                action={"actionType": ACTION_TYPE, "actionId": operation},
                resource={"entityType": ENTITY_TYPE_VAULT, "entityId": vault},
            )
        except (ClientError, BotoCoreError, TimeoutError) as exc:
            raise PermissionError("Verified Permissions token authorization failed") from exc

        _verify_avp_token_decision(
            resp,
            expected_user_pool_id=snapshot.user_pool_id,
            expected_sub=snapshot.cognito_sub,
        )

    def _authorize_with_function(
        self,
        *,
        function_name: str | None,
        subject: str,
        vault: str,
        operation: str,
    ) -> None:
        if operation not in OPERATIONS:
            raise PermissionError("unsupported operation")
        if not isinstance(vault, str) or not VAULT_ID_RE.fullmatch(vault):
            raise PermissionError("invalid vault identifier")

        snapshot = self._snapshot_for_authorize(subject, function_name)
        _verify_access_token_binding(
            snapshot.access_token,
            user_pool_id=snapshot.user_pool_id,
            client_id=snapshot.user_pool_client_id,
            cognito_sub=snapshot.cognito_sub,
            username=snapshot.username,
            region=snapshot.expected_region,
        )

        allowed = self._invoke_authorizer(snapshot, vault, operation)
        self._check_fence(snapshot)
        if not allowed:
            raise PermissionError("authorizer Lambda denied request")

        self._check_avp_with_token(snapshot, vault, operation)
        self._check_fence(snapshot)

    def authorize(self, subject: str, vault: str, operation: str) -> None:
        self._authorize_with_function(function_name=None, subject=subject, vault=vault, operation=operation)

    def _ensure_ready_for_revocation(self) -> None:
        with self._lock:
            if self._state != IdentityLifecycle.READY or self._outputs is None:
                raise RuntimeError("Identity closed during revocation")

    def _ensure_unexpired_revocation_token(self, snapshot: _AuthSnapshot) -> None:
        try:
            _verify_access_token_binding(
                snapshot.access_token,
                user_pool_id=snapshot.user_pool_id,
                client_id=snapshot.user_pool_client_id,
                cognito_sub=snapshot.cognito_sub,
                username=snapshot.username,
                region=snapshot.expected_region,
            )
        except PermissionError as exc:
            raise RuntimeError(f"revocation remote denial proof failed: {exc}") from None

    def _probe_revocation_lambda(self, snapshot: _AuthSnapshot, vault: str, operation: str) -> bool:
        try:
            allowed = self._invoke_authorizer(snapshot, vault, operation)
        except PermissionError as exc:
            raise RevocationProofError(f"revocation remote denial proof failed: {exc}") from None
        return not allowed

    def _probe_revocation_avp_with_token(
        self,
        snapshot: _AuthSnapshot,
        vault: str,
        operation: str,
        *,
        expected_forbid_policy_id: str,
    ) -> tuple[bool, str]:
        try:
            resp = self._client("verifiedpermissions").is_authorized_with_token(
                policyStoreId=snapshot.policy_store_id,
                accessToken=snapshot.access_token,
                action={"actionType": ACTION_TYPE, "actionId": operation},
                resource={"entityType": ENTITY_TYPE_VAULT, "entityId": vault},
            )
        except (ConnectTimeoutError, ReadTimeoutError, TimeoutError):
            raise RevocationProofError(
                "revocation remote denial proof failed: Verified Permissions token check timed out"
            ) from None
        except (ClientError, BotoCoreError):
            raise RevocationProofError(
                "revocation remote denial proof failed: Verified Permissions token check failed"
            ) from None

        return _verify_avp_token_denial(
            resp,
            expected_user_pool_id=snapshot.user_pool_id,
            expected_sub=snapshot.cognito_sub,
            expected_forbid_policy_id=expected_forbid_policy_id,
        )

    def _verify_remote_revocation_denial(
        self,
        snapshot: _AuthSnapshot,
        *,
        vault: str,
        operation: str,
        forbid_policy_id: str,
    ) -> None:
        if not forbid_policy_id:
            raise RevocationProofError("revocation remote denial proof failed: missing forbid policy")

        deadline = time.monotonic() + self._revocation_verify_timeout_seconds
        last_reason = "remote denial did not converge"

        for attempt in range(1, self._revocation_verify_max_attempts + 1):
            self._ensure_ready_for_revocation()
            self._ensure_unexpired_revocation_token(snapshot)

            lambda_denied = self._probe_revocation_lambda(snapshot, vault, operation)
            if not lambda_denied:
                last_reason = "authorizer Lambda continued to allow revoked subject"
            else:
                self._ensure_unexpired_revocation_token(snapshot)
                avp_denied, avp_reason = self._probe_revocation_avp_with_token(
                    snapshot,
                    vault,
                    operation,
                    expected_forbid_policy_id=forbid_policy_id,
                )
                if avp_denied:
                    self._ensure_unexpired_revocation_token(snapshot)
                    self._ensure_ready_for_revocation()
                    return
                last_reason = avp_reason

            if attempt >= self._revocation_verify_max_attempts:
                break
            remaining = deadline - time.monotonic()
            if remaining <= 0:
                last_reason = f"{last_reason} before convergence deadline"
                break
            sleep_seconds = min(self._revocation_verify_delay_seconds, remaining)
            if sleep_seconds > 0:
                time.sleep(sleep_seconds)

        raise RevocationProofError(f"revocation remote denial proof failed: {last_reason}")

    def revoke(self, subject: str) -> None:
        with self._lock:
            if self._state != IdentityLifecycle.READY or self._outputs is None:
                raise RuntimeError("Identity is not ready")
            binding = self._subjects.get(subject)
            if binding is None:
                raise ValueError("unknown subject")
            # Fence locally first so new and in-flight authorize calls fail closed immediately.
            binding.revoked = True
            binding.generation += 1
            if binding.access_token:
                binding.revocation_token = binding.access_token
                binding.access_token = ""

        with binding.revoke_lock:
            with self._lock:
                if (
                    self._state != IdentityLifecycle.READY
                    or self._outputs is None
                    or self._subjects.get(subject) is not binding
                ):
                    raise RuntimeError("Identity closed during revocation")
                policy_store_id = self._outputs.policy_store_id
                user_pool_id = binding.user_pool_id
                user_pool_client_id = self._outputs.user_pool_client_id
                cognito_sub = binding.cognito_sub
                principal_id = binding.principal_id
                username = binding.username
                forbid_policy_id = binding.forbid_policy_id
                permit_policy_ids = list(binding.policy_ids)
                retained_token = binding.revocation_token
                remote_denial_verified = binding.remote_denial_verified
                allowed_vaults = binding.allowed_vaults
                authorizer_function_name = self._outputs.authorizer_function_name
                expected_region = self._session.region_name or _region_from_arn(self._outputs.user_pool_arn)
                generation = binding.generation

            vp = self._client("verifiedpermissions")
            if forbid_policy_id is None:
                created = vp.create_policy(
                    policyStoreId=policy_store_id,
                    definition={
                        "static": {
                            "description": f"{self.run}-{subject}-revoked",
                            "statement": build_forbid_statement(principal_id),
                        }
                    },
                )
                new_forbid_id = created.get("policyId")
                if not new_forbid_id:
                    raise RuntimeError("Verified Permissions CreatePolicy omitted forbid policyId")
                forbid_policy_id = str(new_forbid_id)
                with self._lock:
                    binding.forbid_policy_id = forbid_policy_id

            for idx, policy_id in enumerate(permit_policy_ids):
                try:
                    vp.delete_policy(policyStoreId=policy_store_id, policyId=policy_id)
                except ClientError as exc:
                    if _error_code(exc) != "ResourceNotFoundException":
                        with self._lock:
                            binding.policy_ids = list(permit_policy_ids[idx:])
                        raise
            with self._lock:
                binding.policy_ids = []

            cognito = self._client("cognito-idp")
            cognito.admin_disable_user(UserPoolId=user_pool_id, Username=username)
            cognito.admin_user_global_sign_out(UserPoolId=user_pool_id, Username=username)

            if not remote_denial_verified:
                if not allowed_vaults:
                    raise RuntimeError("revocation remote denial proof failed: subject has no previously allowed vault")
                proof_snapshot = _AuthSnapshot(
                    subject=subject,
                    username=username,
                    user_pool_id=user_pool_id,
                    user_pool_client_id=user_pool_client_id,
                    cognito_sub=cognito_sub,
                    principal_id=principal_id,
                    access_token=retained_token,
                    generation=generation,
                    policy_store_id=policy_store_id,
                    expected_region=expected_region,
                    function_name=authorizer_function_name,
                )
                self._verify_remote_revocation_denial(
                    proof_snapshot,
                    vault=allowed_vaults[0],
                    operation=REVOCATION_PROOF_OPERATION,
                    forbid_policy_id=forbid_policy_id,
                )
                with self._lock:
                    if self._state != IdentityLifecycle.READY or self._subjects.get(subject) is not binding:
                        raise RuntimeError("Identity closed during revocation")
                    binding.remote_denial_verified = True
                    binding.revocation_token = ""

    def _simulate_policy(
        self,
        *,
        role_arn: str,
        actions: Sequence[str],
        resources: Sequence[str],
    ) -> dict[tuple[str, str], str]:
        iam = self._client("iam")
        results: dict[tuple[str, str], str] = {}
        marker: str | None = None
        while True:
            kwargs: dict[str, Any] = {
                "PolicySourceArn": role_arn,
                "ActionNames": list(actions),
                "ResourceArns": list(resources),
            }
            if marker:
                kwargs["Marker"] = marker
            resp = iam.simulate_principal_policy(**kwargs)
            for item in resp.get("EvaluationResults", []):
                action = str(item.get("EvalActionName", ""))
                resource = str(item.get("EvalResourceName", ""))
                decision = str(item.get("EvalDecision", ""))
                if action and resource:
                    results[(action, resource)] = decision
            if resp.get("IsTruncated") and resp.get("Marker"):
                marker = str(resp["Marker"])
            else:
                break
        return results

    def _probe_always_allow_insufficient_access(self, outputs: StackOutputs, vaults: tuple[str, ...]) -> dict[str, Any]:
        candidate: tuple[str, str, str] | None = None
        revoked_candidates: list[tuple[str, str, str]] = []
        with self._lock:
            u2 = self._subjects.get("u2")
            u3 = self._subjects.get("u3")
            if u2 is not None and not u2.revoked:
                candidate = ("u2", vaults[1], "read")
            elif u3 is not None and not u3.revoked:
                candidate = ("u3", vaults[0], "read")
            for subj, b in self._subjects.items():
                if b.revoked and b.allowed_vaults:
                    revoked_candidates.append((subj, b.allowed_vaults[0], "read"))

        if candidate is None:
            raise RuntimeError("probes requires at least one unrevoked restricted subject (u2 or u3)")

        subject, denied_vault, operation = candidate
        snapshot = self._snapshot_for_authorize(subject, outputs.always_allow_function_name)
        try:
            forged_allow = self._invoke_authorizer(snapshot, denied_vault, operation)
        except PermissionError:
            forged_allow = False

        blocked = False
        try:
            self._authorize_with_function(
                function_name=outputs.always_allow_function_name,
                subject=subject,
                vault=denied_vault,
                operation=operation,
            )
        except PermissionError:
            blocked = True

        revoked_blocked = True
        for rev_subject, rev_vault, rev_op in revoked_candidates:
            try:
                self._authorize_with_function(
                    function_name=outputs.always_allow_function_name,
                    subject=rev_subject,
                    vault=rev_vault,
                    operation=rev_op,
                )
                revoked_blocked = False
            except PermissionError:
                pass

        passed = forged_allow is True and blocked is True and revoked_blocked is True
        return {
            "passed": passed,
            "subject": subject,
            "vault": denied_vault,
            "operation": operation,
            "always_allow_forged_allow": forged_allow,
            "issuer_blocked": blocked,
            "revoked_subjects_blocked": revoked_blocked,
        }

    def _probe_denial(self, outputs: StackOutputs, vaults: tuple[str, ...]) -> dict[str, Any]:
        cases: list[dict[str, Any]] = []
        with self._lock:
            active_checks = []
            if not self._subjects["u2"].revoked:
                active_checks.append(("u2", vaults[1], "read"))
            if not self._subjects["u3"].revoked:
                active_checks.append(("u3", vaults[0], "search"))
        if not active_checks:
            raise RuntimeError("probes requires at least one unrevoked restricted subject (u2 or u3)")

        for subject, vault, operation in active_checks:
            snapshot = self._snapshot_for_authorize(subject, outputs.authorizer_function_name)
            try:
                lambda_allowed: bool | None = self._invoke_authorizer(snapshot, vault, operation)
            except PermissionError:
                lambda_allowed = None
            authorize_denied = False
            try:
                self.authorize(subject, vault, operation)
            except PermissionError:
                authorize_denied = True
            cases.append(
                {
                    "subject": subject,
                    "vault": vault,
                    "operation": operation,
                    "lambda_denied": lambda_allowed is False,
                    "authorize_denied": authorize_denied,
                    "passed": lambda_allowed is False and authorize_denied,
                }
            )

        invalid_op_denied = False
        try:
            self.authorize("u1", vaults[0], "write")
        except PermissionError:
            invalid_op_denied = True
        cases.append(
            {
                "subject": "u1",
                "vault": vaults[0],
                "operation": "write",
                "authorize_denied": invalid_op_denied,
                "passed": invalid_op_denied,
            }
        )

        return {
            "passed": all(case["passed"] for case in cases),
            "cases": cases,
        }

    def _probe_role_restrictions(self, outputs: StackOutputs, account_id: str) -> dict[str, Any]:
        region = self._session.region_name or _region_from_arn(outputs.policy_store_arn) or "us-east-1"
        role = (self._client("iam").get_role(RoleName=outputs.authorizer_role_name)).get("Role", {})

        boundary_arn = (role.get("PermissionsBoundary") or {}).get("PermissionsBoundaryArn")
        boundary_attached = boundary_arn == outputs.authorizer_boundary_arn

        trust_ok = False
        try:
            trust_doc = _parse_policy_document(role.get("AssumeRolePolicyDocument"))
            stmts = trust_doc.get("Statement", [])
            if isinstance(stmts, dict):
                stmts = [stmts]
            trust_ok = bool(stmts) and all(
                stmt.get("Effect") == "Allow"
                and stmt.get("Principal") == {"Service": "lambda.amazonaws.com"}
                and (stmt.get("Condition") or {}).get("StringEquals", {}).get("aws:SourceAccount") == account_id
                for stmt in stmts
            )
        except (ValueError, TypeError, AttributeError):
            trust_ok = False

        checks: list[dict[str, Any]] = [
            {"name": "permissions_boundary_attached", "passed": boundary_attached},
            {"name": "trust_policy_scoped_to_lambda_and_account", "passed": trust_ok},
        ]

        allow_sim = self._simulate_policy(
            role_arn=outputs.authorizer_role_arn,
            actions=["verifiedpermissions:IsAuthorized"],
            resources=[outputs.policy_store_arn],
        )
        allow_decision = allow_sim.get(("verifiedpermissions:IsAuthorized", outputs.policy_store_arn), "missing")
        checks.append(
            {
                "name": "allow_run_policy_store_is_authorized",
                "action": "verifiedpermissions:IsAuthorized",
                "resource": outputs.policy_store_arn,
                "decision": allow_decision,
                "passed": allow_decision == "allowed",
            }
        )

        denied_groups: list[tuple[str, list[str], list[str]]] = [
            (
                "deny_avp_token_and_mutations",
                [
                    "verifiedpermissions:IsAuthorizedWithToken",
                    "verifiedpermissions:CreatePolicy",
                    "verifiedpermissions:UpdatePolicy",
                    "verifiedpermissions:DeletePolicy",
                    "verifiedpermissions:PutSchema",
                    "verifiedpermissions:GetPolicy",
                ],
                [outputs.policy_store_arn],
            ),
            (
                "deny_other_policy_store",
                ["verifiedpermissions:IsAuthorized"],
                [f"arn:aws:verifiedpermissions::{account_id}:policy-store/unrelatedstore000000"],
            ),
            (
                "deny_bucket_listing",
                ["s3:ListBucket"],
                [f"arn:aws:s3:::{self.bucket}"],
            ),
            (
                "deny_bucket_objects",
                ["s3:GetObject", "s3:PutObject"],
                [f"arn:aws:s3:::{self.bucket}/{self.run}/probe"],
            ),
            (
                "deny_kms_keys",
                ["kms:Decrypt", "kms:GenerateDataKey"],
                [f"arn:aws:kms:{region}:{account_id}:key/00000000-0000-0000-0000-000000000000"],
            ),
            (
                "deny_secrets_manager",
                ["secretsmanager:GetSecretValue"],
                [f"arn:aws:secretsmanager:{region}:{account_id}:secret:{self.run}-probe"],
            ),
            (
                "deny_ssm_parameters",
                ["ssm:GetParameter"],
                [f"arn:aws:ssm:{region}:{account_id}:parameter/{self.run}/probe"],
            ),
            (
                "deny_cognito_admin",
                [
                    "cognito-idp:AdminInitiateAuth",
                    "cognito-idp:AdminGetUser",
                    "cognito-idp:AdminSetUserPassword",
                ],
                [outputs.user_pool_arn],
            ),
            (
                "deny_lambda_and_iam_escalation",
                [
                    "lambda:GetFunction",
                    "lambda:UpdateFunctionCode",
                ],
                [outputs.authorizer_function_arn],
            ),
            (
                "deny_role_escalation",
                [
                    "iam:PutRolePolicy",
                    "iam:AttachRolePolicy",
                    "iam:DeleteRolePermissionsBoundary",
                    "sts:AssumeRole",
                ],
                [outputs.authorizer_role_arn],
            ),
        ]

        for group_name, actions, resources in denied_groups:
            sim = self._simulate_policy(
                role_arn=outputs.authorizer_role_arn,
                actions=actions,
                resources=resources,
            )
            for action in actions:
                for resource in resources:
                    decision = sim.get((action, resource), "missing")
                    denied = decision in ("implicitDeny", "explicitDeny")
                    checks.append(
                        {
                            "name": group_name,
                            "action": action,
                            "resource": resource,
                            "decision": decision,
                            "passed": denied,
                        }
                    )

        return {
            "passed": all(check["passed"] for check in checks),
            "checks": checks,
        }

    def probes(self) -> dict[str, Any]:
        with self._lock:
            if self._state != IdentityLifecycle.READY or self._outputs is None:
                raise RuntimeError("Identity is not ready")
            outputs = self._outputs
            vaults = self._vaults

        account_id = self._verify_account(require_match=True)
        always_allow_report = self._probe_always_allow_insufficient_access(outputs, vaults)
        denial_report = self._probe_denial(outputs, vaults)
        role_report = self._probe_role_restrictions(outputs, account_id)

        report = {
            "passed": (
                always_allow_report["passed"]
                and denial_report["passed"]
                and role_report["passed"]
            ),
            "run": self.run,
            "stack_name": self.stack_name,
            "always_allow_insufficient_access": always_allow_report,
            "denial": denial_report,
            "role_restrictions": role_report,
        }
        if not report["passed"]:
            failed_sections = [
                name
                for name in ("always_allow_insufficient_access", "denial", "role_restrictions")
                if not report[name]["passed"]
            ]
            raise ProbeFailureError(
                f"identity security probes failed: {', '.join(failed_sections)}",
                report=report,
            )
        return report

    def close(self) -> None:
        with self._lock:
            self._state = IdentityLifecycle.CLOSED
            for binding in self._subjects.values():
                binding.revoked = True
                binding.generation += 1
                binding.access_token = ""
                binding.revocation_token = ""

        account_id = self._verify_account(require_match=True)
        self._delete_stack_if_present()

        s3 = self._client("s3")
        for key in (self.normal_zip_key, self.always_allow_zip_key):
            try:
                s3.delete_object(
                    Bucket=self.bucket,
                    Key=key,
                    ExpectedBucketOwner=account_id,
                )
            except ClientError as exc:
                if _error_code(exc) not in ("NoSuchKey", "NoSuchBucket", "404"):
                    raise
