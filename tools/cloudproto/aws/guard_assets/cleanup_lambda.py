#!/usr/bin/env python3
"""Run-scoped dependency-ordered AWS cleanup engine and expiry Lambda handler.

Shared single source of truth used both locally by Guard.close() and inside the
independent EventBridge-scheduled cleanup Lambda (<run>-expiry-cleanup).
"""

from __future__ import annotations

import argparse
import hashlib
import hmac
import json
import os
import re
import sys
import time
from collections.abc import Callable, Iterable
from dataclasses import dataclass
from datetime import UTC, datetime
from typing import Any

import boto3
from botocore.exceptions import ClientError

REGION = "us-east-1"
DEFAULT_SCHEDULE_GROUP = "default"
RUN_ID_RE = re.compile(r"\Arzm-[0-9a-f]{12}\Z")
ACCOUNT_ID_RE = re.compile(r"\A[0-9]{12}\Z")
REHEARSAL_ID_RE = re.compile(r"\Areh-[0-9a-f]{16}\Z")
UTC_TIMESTAMP_RE = re.compile(
    r"\A[0-9]{4}-[0-9]{2}-[0-9]{2}T[0-9]{2}:[0-9]{2}:[0-9]{2}Z\Z"
)
IAM_ROLE_ARN_RE = re.compile(
    r"\Aarn:aws:iam::([0-9]{12}):role/(?:.+/)?([A-Za-z0-9_+=,.@-]{1,64})\Z"
)

RUN_TAG_KEY = "RunId"
MANAGED_BY_TAG_KEY = "ManagedBy"
MANAGED_BY_TAG_VALUE = "rhizome-cloudproto-aws-guard"
EXPIRES_AT_TAG_KEY = "ExpiresAt"
PURPOSE_TAG_KEY = "Purpose"
REHEARSAL_ID_TAG_KEY = "RehearsalId"
HOST_RESERVE_PURPOSE = "host-subnet-ip-reservation"
REHEARSAL_PURPOSE = "guard-rehearsal"

EVENT_AUTH_SECRET_ENV = "EVENT_AUTH_SECRET"
MIN_EVENT_AUTH_SECRET_LEN = 32

KMS_PENDING_WINDOW_DAYS = 7
DEFAULT_POLL_INTERVAL_SECONDS = 5.0
DEFAULT_WAIT_TIMEOUT_SECONDS = 900.0

ECS_MANAGED_EC2_TAG_KEYS = frozenset(
    {
        "aws:ecs:clusterName",
        "aws:ecs:capacityProvider",
        "aws:ecs:managedBy",
        "AmazonECSManaged",
    }
)
RESERVED_ECS_CAPACITY_PROVIDERS = frozenset({"FARGATE", "FARGATE_SPOT"})

NOT_FOUND_ERROR_CODES = frozenset(
    {
        "NoSuchBucket",
        "NoSuchEntity",
        "NoSuchTagSet",
        "NoSuchUpload",
        "ResourceNotFoundException",
        "RepositoryNotFoundException",
        "ClusterNotFoundException",
        "ServiceNotFoundException",
        "NotFoundException",
        "InvalidVpcID.NotFound",
        "InvalidSubnetID.NotFound",
        "InvalidGroup.NotFound",
        "InvalidNetworkInterfaceID.NotFound",
        "InvalidInternetGatewayID.NotFound",
        "InvalidRouteTableID.NotFound",
        "InvalidAllocationID.NotFound",
        "InvalidVpcEndpointId.NotFound",
        "NatGatewayNotFound",
        "InvalidLaunchTemplateName.NotFoundException",
        "InvalidLaunchTemplateId.NotFound",
        "InvalidKeyPair.NotFound",
        "InvalidInstanceID.NotFound",
        "InvalidAssociationID.NotFound",
    }
)

ACTIVE_CFN_STATUSES = (
    "CREATE_IN_PROGRESS",
    "CREATE_FAILED",
    "CREATE_COMPLETE",
    "ROLLBACK_IN_PROGRESS",
    "ROLLBACK_FAILED",
    "ROLLBACK_COMPLETE",
    "DELETE_IN_PROGRESS",
    "DELETE_FAILED",
    "UPDATE_IN_PROGRESS",
    "UPDATE_COMPLETE_CLEANUP_IN_PROGRESS",
    "UPDATE_COMPLETE",
    "UPDATE_FAILED",
    "UPDATE_ROLLBACK_IN_PROGRESS",
    "UPDATE_ROLLBACK_FAILED",
    "UPDATE_ROLLBACK_COMPLETE_CLEANUP_IN_PROGRESS",
    "UPDATE_ROLLBACK_COMPLETE",
    "REVIEW_IN_PROGRESS",
    "IMPORT_IN_PROGRESS",
    "IMPORT_COMPLETE",
    "IMPORT_ROLLBACK_IN_PROGRESS",
    "IMPORT_ROLLBACK_FAILED",
    "IMPORT_ROLLBACK_COMPLETE",
)

PRIMARY_WORKLOAD_SUFFIXES = ("issuer", "managed", "direct", "rehearsal")
SECONDARY_WORKLOAD_SUFFIXES = ("identity",)


class GuardError(RuntimeError):
    """Base error for guard validation, provisioning, rehearsal, and cleanup."""


class AccountVerificationError(GuardError):
    """Raised when STS identity or region does not match the verified target."""


class GuardStateError(GuardError):
    """Raised when a lifecycle operation runs out of order or against invalid state."""


class PrerequisiteError(GuardError):
    """Raised when a required AWS prerequisite such as a service-linked role is missing."""


class NetworkInvariantError(GuardError):
    """Raised when the temporary network fails AWS-01 or no-inbound checks."""


class RehearsalError(GuardError):
    """Raised when independent expiry cleanup rehearsal fails."""


@dataclass(frozen=True)
class CallerIdentity:
    account: str
    arn: str
    user_id: str
    region: str


@dataclass(frozen=True)
class ResidualResource:
    service: str
    kind: str
    identifier: str
    state: str = ""
    detail: str = ""

    def to_dict(self) -> dict[str, str]:
        return {
            "service": self.service,
            "kind": self.kind,
            "identifier": self.identifier,
            "state": self.state,
            "detail": self.detail,
        }


@dataclass(frozen=True)
class PendingDeletion:
    service: str
    kind: str
    identifier: str
    arn: str
    state: str
    deletion_date: str

    def to_dict(self) -> dict[str, str]:
        return {
            "service": self.service,
            "kind": self.kind,
            "identifier": self.identifier,
            "arn": self.arn,
            "state": self.state,
            "deletion_date": self.deletion_date,
        }


@dataclass(frozen=True)
class InventoryReport:
    run: str
    account: str
    region: str
    checked_at: str
    exclude_guard: bool
    residual: tuple[ResidualResource, ...]
    pending_deletions: tuple[PendingDeletion, ...]

    @property
    def is_clean(self) -> bool:
        return len(self.residual) == 0

    def to_dict(self) -> dict[str, Any]:
        return {
            "run": self.run,
            "account": self.account,
            "region": self.region,
            "checked_at": self.checked_at,
            "exclude_guard": self.exclude_guard,
            "is_clean": self.is_clean,
            "residual": [item.to_dict() for item in self.residual],
            "pending_deletions": [item.to_dict() for item in self.pending_deletions],
        }


@dataclass(frozen=True)
class CleanupReport:
    run: str
    account: str
    region: str
    verified_account: str
    keep_guard: bool
    guard_removed: bool
    actions: tuple[str, ...]
    errors: tuple[str, ...]
    inventory: InventoryReport

    @property
    def residual(self) -> tuple[ResidualResource, ...]:
        return self.inventory.residual

    @property
    def pending_deletions(self) -> tuple[PendingDeletion, ...]:
        return self.inventory.pending_deletions

    @property
    def is_clean(self) -> bool:
        return self.inventory.is_clean and len(self.errors) == 0

    def to_dict(self) -> dict[str, Any]:
        return {
            "run": self.run,
            "account": self.account,
            "region": self.region,
            "verified_account": self.verified_account,
            "keep_guard": self.keep_guard,
            "guard_removed": self.guard_removed,
            "is_clean": self.is_clean,
            "actions": list(self.actions),
            "errors": list(self.errors),
            "inventory": self.inventory.to_dict(),
        }


class ResidualResourcesError(GuardError):
    """Raised when cleanup finishes with errors or unremoved run-owned resources."""

    def __init__(self, message: str, report: CleanupReport | InventoryReport) -> None:
        super().__init__(message)
        self.report = report


def utc_now() -> datetime:
    return datetime.now(UTC).replace(microsecond=0)


def format_utc(dt: datetime) -> str:
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=UTC)
    return dt.astimezone(UTC).strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_utc(value: Any, *, field_name: str = "timestamp") -> datetime:
    if not isinstance(value, str) or not UTC_TIMESTAMP_RE.fullmatch(value):
        raise GuardError(
            f"Invalid {field_name} {value!r}: expected UTC ISO-8601 YYYY-MM-DDTHH:MM:SSZ."
        )
    try:
        return datetime.strptime(value, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=UTC)
    except ValueError as exc:
        raise GuardError(f"Invalid {field_name} {value!r}: {exc}") from exc


def validate_rehearsal_id(rehearsal_id: Any) -> str:
    if not isinstance(rehearsal_id, str) or not REHEARSAL_ID_RE.fullmatch(
        rehearsal_id
    ):
        raise GuardError(
            f"Invalid rehearsal_id {rehearsal_id!r}: expected 'reh-' followed by 16 lowercase hex characters."
        )
    return rehearsal_id


def validate_event_auth_secret(secret: Any) -> str:
    if not isinstance(secret, str) or len(secret) < MIN_EVENT_AUTH_SECRET_LEN:
        raise GuardStateError(
            f"{EVENT_AUTH_SECRET_ENV} is missing or shorter than {MIN_EVENT_AUTH_SECRET_LEN} characters."
        )
    return secret


def compute_event_auth_mac(secret: str, payload: dict[str, Any]) -> str:
    validated_secret = validate_event_auth_secret(secret)
    unsigned = {k: v for k, v in payload.items() if k != "auth_mac"}
    canonical = json.dumps(unsigned, sort_keys=True, separators=(",", ":")).encode(
        "utf-8"
    )
    return hmac.new(
        validated_secret.encode("utf-8"), canonical, hashlib.sha256
    ).hexdigest()


def sign_event_payload(secret: str, payload: dict[str, Any]) -> dict[str, Any]:
    signed = {k: v for k, v in payload.items() if k != "auth_mac"}
    signed["auth_mac"] = compute_event_auth_mac(secret, signed)
    return signed


def verify_event_auth_mac(secret: str, payload: dict[str, Any]) -> bool:
    provided = payload.get("auth_mac")
    if not isinstance(provided, str) or not provided:
        return False
    expected = compute_event_auth_mac(secret, payload)
    return hmac.compare_digest(expected, provided)


def parse_iam_role_arn(role_arn: str) -> tuple[str, str] | None:
    match = IAM_ROLE_ARN_RE.fullmatch(role_arn)
    if match is None:
        return None
    return match.group(1), match.group(2)


def guard_stack_name(run: str) -> str:
    return f"{run}-guard"


def network_stack_name(run: str) -> str:
    return f"{run}-network"


def rehearsal_stack_name(run: str) -> str:
    return f"{run}-rehearsal"


def cleanup_lambda_name(run: str) -> str:
    return f"{run}-expiry-cleanup"


def expiry_schedule_name(run: str) -> str:
    return f"{run}-expiry-cleanup"


def rehearsal_schedule_name(run: str) -> str:
    return f"{run}-expiry-rehearsal"


def rehearsal_alias_name(run: str) -> str:
    return f"alias/{run}-rehearsal"


def cleanup_log_group_name(run: str) -> str:
    return f"/aws/lambda/{run}-expiry-cleanup"


def guard_boundary_name(run: str) -> str:
    return f"{run}-guard-boundary"


def cleanup_role_name(run: str) -> str:
    return f"{run}-expiry-cleanup-role"


def scheduler_role_name(run: str) -> str:
    return f"{run}-expiry-scheduler-role"


def work_bucket_name(run: str, account: str) -> str:
    return f"{run}-{account}-work"


def rehearsal_bucket_name(run: str, account: str) -> str:
    return f"{run}-{account}-rehearsal"


def expected_cleanup_lambda_arn(account: str, run: str) -> str:
    return f"arn:aws:lambda:{REGION}:{account}:function:{cleanup_lambda_name(run)}"


def expected_cleanup_role_arn(account: str, run: str) -> str:
    return f"arn:aws:iam::{account}:role/{cleanup_role_name(run)}"


def expected_scheduler_role_arn(account: str, run: str) -> str:
    return f"arn:aws:iam::{account}:role/{scheduler_role_name(run)}"


def expected_guard_boundary_arn(account: str, run: str) -> str:
    return f"arn:aws:iam::{account}:policy/{guard_boundary_name(run)}"


def expected_default_schedule_group_arn(account: str) -> str:
    return f"arn:aws:scheduler:{REGION}:{account}:schedule-group/{DEFAULT_SCHEDULE_GROUP}"


def validate_run_id(run: str) -> str:
    if not isinstance(run, str) or not RUN_ID_RE.fullmatch(run):
        raise GuardError(
            f"Invalid run ID {run!r}: expected 'rzm-' followed by 12 lowercase hex characters."
        )
    return run


def validate_account_id(account: str) -> str:
    if not isinstance(account, str) or not ACCOUNT_ID_RE.fullmatch(account):
        raise GuardError(
            f"Invalid AWS account ID {account!r}: expected 12 ASCII digits."
        )
    return account


def validate_session(session: boto3.Session) -> boto3.Session:
    if not isinstance(session, boto3.Session):
        raise GuardError(f"Expected boto3.Session, got {type(session).__name__}.")
    if session.region_name != REGION:
        raise AccountVerificationError(
            f"Session region must be {REGION!r}, got {session.region_name!r}."
        )
    return session


def verify_account(session: boto3.Session, expected_account: str) -> CallerIdentity:
    validate_session(session)
    validate_account_id(expected_account)
    sts = session.client("sts", region_name=REGION)
    try:
        identity = sts.get_caller_identity()
    except ClientError as exc:
        raise AccountVerificationError(
            f"STS GetCallerIdentity failed: {exc}"
        ) from exc
    actual_account = str(identity.get("Account", ""))
    arn = str(identity.get("Arn", ""))
    user_id = str(identity.get("UserId", ""))
    if actual_account != expected_account:
        raise AccountVerificationError(
            f"STS account mismatch: expected {expected_account}, got {actual_account!r}."
        )
    if arn:
        arn_parts = arn.split(":")
        if len(arn_parts) < 5 or arn_parts[4] != expected_account:
            raise AccountVerificationError(
                f"STS caller ARN {arn!r} does not match expected account {expected_account}."
            )
    return CallerIdentity(
        account=actual_account,
        arn=arn,
        user_id=user_id,
        region=REGION,
    )


def tags_to_dict(tags: Any) -> dict[str, str]:
    if not tags:
        return {}
    if isinstance(tags, dict):
        return {str(k): str(v) for k, v in tags.items()}
    result: dict[str, str] = {}
    for entry in tags:
        if not isinstance(entry, dict):
            continue
        key = entry.get("Key") or entry.get("key") or entry.get("TagKey")
        if key is None:
            continue
        value = entry.get("Value")
        if value is None:
            value = entry.get("value")
        if value is None:
            value = entry.get("TagValue", "")
        result[str(key)] = str(value)
    return result


def has_run_prefix(name: str, run: str, *, allow_slash: bool = False) -> bool:
    if not name:
        return False
    if name == run or name.startswith(f"{run}-"):
        return True
    return allow_slash and name.startswith(f"{run}/")


def is_owned_named(
    name: str, tags: dict[str, str], run: str, *, allow_slash: bool = False
) -> bool:
    return tags.get(RUN_TAG_KEY) == run and has_run_prefix(
        name, run, allow_slash=allow_slash
    )


def is_ecs_managed_instance(tags: dict[str, str]) -> bool:
    return any(bool(tags.get(key)) for key in ECS_MANAGED_EC2_TAG_KEYS)


def is_owned_direct_instance(tags: dict[str, str], run: str) -> bool:
    return (
        tags.get(RUN_TAG_KEY) == run
        and has_run_prefix(tags.get("Name", ""), run)
        and not is_ecs_managed_instance(tags)
    )


def is_owned_ecs_managed_instance(tags: dict[str, str], run: str) -> bool:
    if not is_ecs_managed_instance(tags):
        return False
    cluster_tag = tags.get("aws:ecs:clusterName", "")
    if has_run_prefix(cluster_tag, run):
        return True
    return tags.get(RUN_TAG_KEY) == run


def is_host_reservation_eni(tags: dict[str, str], run: str) -> bool:
    name = tags.get("Name", "")
    if not is_owned_named(name, tags, run):
        return False
    return tags.get(PURPOSE_TAG_KEY) == HOST_RESERVE_PURPOSE or name.startswith(
        f"{run}-host-ip-reserve-"
    )


def is_guard_stack(name: str, run: str) -> bool:
    return name == guard_stack_name(run)


def is_guard_log_group(name: str, run: str) -> bool:
    return name == cleanup_log_group_name(run)


def is_guard_role(name: str, run: str) -> bool:
    return name in (cleanup_role_name(run), scheduler_role_name(run))


def is_guard_policy(name: str, run: str) -> bool:
    return name == guard_boundary_name(run)


def error_code(exc: ClientError) -> str:
    return str(exc.response.get("Error", {}).get("Code", ""))


def error_message(exc: ClientError) -> str:
    return str(exc.response.get("Error", {}).get("Message", ""))


def is_not_found(exc: ClientError) -> bool:
    code = error_code(exc)
    msg = error_message(exc).lower()
    if code in NOT_FOUND_ERROR_CODES:
        return True
    if code == "ValidationError" and "does not exist" in msg:
        return True
    if "not found" in msg or "does not exist" in msg:
        return code in ("ValidationException", "InvalidRequestException", "ClientException")
    return False


def is_access_denied(exc: ClientError) -> bool:
    return error_code(exc) in (
        "AccessDenied",
        "AccessDeniedException",
        "UnauthorizedOperation",
    )


def _paginate_next_token(
    call: Callable[..., dict[str, Any]],
    items_key: str,
    *,
    token_param: str = "NextToken",
    response_token_key: str = "NextToken",
    **kwargs: Any,
) -> list[Any]:
    items: list[Any] = []
    token: str | None = None
    while True:
        params = dict(kwargs)
        if token is not None:
            params[token_param] = token
        resp = call(**params)
        items.extend(resp.get(items_key, []))
        if "IsTruncated" in resp and not resp["IsTruncated"]:
            return items
        token = resp.get(response_token_key)
        if not token:
            return items


def _cluster_name_from_arn(arn_or_name: str) -> str:
    if "/" in arn_or_name:
        return arn_or_name.rsplit("/", 1)[-1]
    return arn_or_name


def _format_deletion_date(raw: Any) -> str:
    if isinstance(raw, datetime):
        return format_utc(raw)
    return str(raw)


def _chunks(items: list[Any], size: int) -> Iterable[list[Any]]:
    for idx in range(0, len(items), size):
        yield items[idx : idx + size]


class RunCleaner:
    """Dependency-ordered cleanup and residue inventory for a single run."""

    def __init__(
        self,
        session: boto3.Session,
        run: str,
        account: str,
        *,
        poll_interval_seconds: float = DEFAULT_POLL_INTERVAL_SECONDS,
        wait_timeout_seconds: float = DEFAULT_WAIT_TIMEOUT_SECONDS,
        clock: Callable[[], datetime] | None = None,
        sleep: Callable[[float], None] | None = None,
    ) -> None:
        self.session = validate_session(session)
        self.run = validate_run_id(run)
        self.account = validate_account_id(account)
        self.poll_interval_seconds = max(0.0, float(poll_interval_seconds))
        self.wait_timeout_seconds = max(0.1, float(wait_timeout_seconds))
        self.clock = clock or utc_now
        self.sleep = sleep or time.sleep
        self._clients: dict[str, Any] = {}

    def client(self, service: str) -> Any:
        cached = self._clients.get(service)
        if cached is None:
            cached = self.session.client(service, region_name=REGION)
            self._clients[service] = cached
        return cached

    def verify(self) -> CallerIdentity:
        return verify_account(self.session, self.account)

    def _wait_until(
        self,
        predicate: Callable[[], bool],
        *,
        description: str,
        timeout_seconds: float | None = None,
    ) -> bool:
        timeout = self.wait_timeout_seconds if timeout_seconds is None else timeout_seconds
        if self.sleep is time.sleep:
            deadline = time.monotonic() + timeout
            while True:
                if predicate():
                    return True
                if time.monotonic() >= deadline:
                    return False
                self.sleep(self.poll_interval_seconds)
        elapsed = 0.0
        step = self.poll_interval_seconds if self.poll_interval_seconds > 0 else 1.0
        while True:
            if predicate():
                return True
            if elapsed >= timeout:
                return False
            self.sleep(self.poll_interval_seconds)
            elapsed += step

    def _list_owned_stacks(self, *, exclude_guard: bool) -> list[dict[str, Any]]:
        cfn = self.client("cloudformation")
        summaries = _paginate_next_token(
            cfn.list_stacks,
            "StackSummaries",
            StackStatusFilter=list(ACTIVE_CFN_STATUSES),
        )
        owned: list[dict[str, Any]] = []
        seen: set[str] = set()
        for summary in summaries:
            name = str(summary.get("StackName", ""))
            if name in seen or not has_run_prefix(name, self.run):
                continue
            if exclude_guard and is_guard_stack(name, self.run):
                continue
            try:
                stacks = cfn.describe_stacks(StackName=name).get("Stacks", [])
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            for stack in stacks:
                status = str(stack.get("StackStatus", ""))
                if status == "DELETE_COMPLETE":
                    continue
                tags = tags_to_dict(stack.get("Tags", []))
                if is_owned_named(name, tags, self.run):
                    owned.append(stack)
                    seen.add(name)
        return owned

    def _list_owned_ecs_clusters(self) -> list[dict[str, Any]]:
        ecs = self.client("ecs")
        cluster_arns = _paginate_next_token(
            ecs.list_clusters,
            "clusterArns",
            token_param="nextToken",
            response_token_key="nextToken",
        )
        candidate_arns = [
            arn
            for arn in cluster_arns
            if has_run_prefix(_cluster_name_from_arn(arn), self.run)
        ]
        if not candidate_arns:
            return []
        owned: list[dict[str, Any]] = []
        for batch in _chunks(candidate_arns, 100):
            resp = ecs.describe_clusters(clusters=batch, include=["TAGS"])
            for cluster in resp.get("clusters", []):
                if cluster.get("status") == "INACTIVE":
                    continue
                name = str(cluster.get("clusterName", ""))
                tags = tags_to_dict(cluster.get("tags", []))
                if is_owned_named(name, tags, self.run):
                    owned.append(cluster)
        return owned

    def _list_owned_capacity_providers(
        self, cluster_names: list[str]
    ) -> list[dict[str, Any]]:
        ecs = self.client("ecs")
        found: dict[str, dict[str, Any]] = {}
        for cluster_name in cluster_names:
            try:
                providers = _paginate_next_token(
                    ecs.describe_capacity_providers,
                    "capacityProviders",
                    token_param="nextToken",
                    response_token_key="nextToken",
                    cluster=cluster_name,
                    include=["TAGS"],
                )
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            for cp in providers:
                name = str(cp.get("name", ""))
                if name in RESERVED_ECS_CAPACITY_PROVIDERS:
                    continue
                if cp.get("status") == "INACTIVE":
                    continue
                tags = tags_to_dict(cp.get("tags", []))
                if has_run_prefix(name, self.run) and (
                    tags.get(RUN_TAG_KEY) == self.run
                    or cp.get("cluster") == cluster_name
                    or cp.get("managedInstancesProvider") is not None
                ):
                    cp_copy = dict(cp)
                    cp_copy.setdefault("_cluster", cluster_name)
                    found[name] = cp_copy
        try:
            all_cps = _paginate_next_token(
                ecs.describe_capacity_providers,
                "capacityProviders",
                token_param="nextToken",
                response_token_key="nextToken",
                include=["TAGS"],
            )
        except ClientError as exc:
            if not is_not_found(exc):
                raise
            all_cps = []
        for cp in all_cps:
            name = str(cp.get("name", ""))
            if name in RESERVED_ECS_CAPACITY_PROVIDERS or name in found:
                continue
            if cp.get("status") == "INACTIVE":
                continue
            tags = tags_to_dict(cp.get("tags", []))
            if is_owned_named(name, tags, self.run):
                found[name] = cp
        return list(found.values())

    @staticmethod
    def _is_task_definition_not_found(exc: ClientError) -> bool:
        if is_not_found(exc):
            return True
        code = error_code(exc)
        msg = error_message(exc).lower()
        return code in ("ClientException", "InvalidParameterException") and any(
            needle in msg
            for needle in ("not found", "does not exist", "unable to describe", "cannot find")
        )

    def _is_owned_task_definition_arn(self, arn: str) -> bool:
        if not isinstance(arn, str) or ":task-definition/" not in arn:
            return False
        parts = arn.split(":", 5)
        if len(parts) != 6 or parts[0] != "arn" or parts[2] != "ecs":
            return False
        if parts[3] != REGION or parts[4] != self.account:
            return False
        resource = parts[5]
        if not resource.startswith("task-definition/"):
            return False
        fam_rev = resource[len("task-definition/") :]
        if ":" not in fam_rev:
            return False
        family, rev = fam_rev.rsplit(":", 1)
        if not rev.isdigit():
            return False
        return has_run_prefix(family, self.run)

    def _list_owned_task_definition_families(self) -> list[str]:
        ecs = self.client("ecs")
        raw_families = _paginate_next_token(
            ecs.list_task_definition_families,
            "families",
            token_param="nextToken",
            response_token_key="nextToken",
            familyPrefix=self.run,
            status="ALL",
        )
        return sorted(
            {
                str(family)
                for family in raw_families
                if has_run_prefix(str(family), self.run)
            }
        )

    def _list_owned_task_definitions(
        self,
        *,
        statuses: tuple[str, ...] = ("ACTIVE", "INACTIVE", "DELETE_IN_PROGRESS"),
    ) -> list[tuple[str, str]]:
        ecs = self.client("ecs")
        families = self._list_owned_task_definition_families()
        candidates: list[tuple[str, str]] = []
        seen_arns: set[str] = set()

        for status in statuses:
            for family in families:
                arns = _paginate_next_token(
                    ecs.list_task_definitions,
                    "taskDefinitionArns",
                    token_param="nextToken",
                    response_token_key="nextToken",
                    familyPrefix=family,
                    status=status,
                )
                for arn in arns:
                    arn_str = str(arn)
                    if arn_str not in seen_arns and self._is_owned_task_definition_arn(
                        arn_str
                    ):
                        seen_arns.add(arn_str)
                        candidates.append((arn_str, status))

            if status == "DELETE_IN_PROGRESS":
                dip_arns = _paginate_next_token(
                    ecs.list_task_definitions,
                    "taskDefinitionArns",
                    token_param="nextToken",
                    response_token_key="nextToken",
                    status="DELETE_IN_PROGRESS",
                )
                for arn in dip_arns:
                    arn_str = str(arn)
                    if arn_str not in seen_arns and self._is_owned_task_definition_arn(
                        arn_str
                    ):
                        seen_arns.add(arn_str)
                        candidates.append((arn_str, status))

        owned: list[tuple[str, str]] = []
        for arn, status in candidates:
            try:
                tags = tags_to_dict(
                    ecs.list_tags_for_resource(resourceArn=arn).get("tags", [])
                )
            except ClientError as exc:
                if self._is_task_definition_not_found(exc):
                    continue
                raise
            if tags.get(RUN_TAG_KEY) == self.run:
                owned.append((arn, status))
        return owned

    def _remaining_fleets(self) -> list[ResidualResource]:
        # DescribeFleets with filters can omit instant fleets visible by ID.
        ec2 = self.client("ec2")
        tags = _paginate_next_token(
            ec2.describe_tags, "Tags",
            Filters=[
                {"Name": "resource-type", "Values": ["fleet"]},
                {"Name": "key", "Values": [RUN_TAG_KEY]},
                {"Name": "value", "Values": [self.run]},
            ],
        )
        remaining = []
        for fleet_id in sorted({tag["ResourceId"] for tag in tags}):
            try:
                fleets = ec2.describe_fleets(FleetIds=[fleet_id])["Fleets"]
            except ClientError as exc:
                if exc.response["Error"]["Code"] == "InvalidFleetID.NotFound":
                    continue
                raise
            for fleet in fleets:
                if fleet["FleetId"] != fleet_id or fleet["FleetState"] == "deleted":
                    continue
                if tags_to_dict(fleet.get("Tags", [])).get(RUN_TAG_KEY) == self.run:
                    remaining.append(ResidualResource(
                        service="ec2", kind="fleet", identifier=fleet_id,
                        state=fleet["FleetState"], detail=fleet["Type"],
                    ))
        return remaining

    def _list_owned_ec2_instances(self) -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
        ec2 = self.client("ec2")
        by_id: dict[str, dict[str, Any]] = {}
        queries = [
            [{"Name": f"tag:{RUN_TAG_KEY}", "Values": [self.run]}],
            [{"Name": "tag:aws:ecs:clusterName", "Values": [self.run, f"{self.run}-*"]}],
        ]
        for filters in queries:
            reservations = _paginate_next_token(
                ec2.describe_instances,
                "Reservations",
                Filters=filters,
                IncludeManagedResources=True,
            )
            for reservation in reservations:
                for inst in reservation.get("Instances", []):
                    state = str(inst.get("State", {}).get("Name", ""))
                    if state == "terminated":
                        continue
                    by_id[str(inst["InstanceId"])] = inst
        direct: list[dict[str, Any]] = []
        ecs_managed: list[dict[str, Any]] = []
        for inst in by_id.values():
            tags = tags_to_dict(inst.get("Tags", []))
            if is_owned_ecs_managed_instance(tags, self.run):
                ecs_managed.append(inst)
            elif is_owned_direct_instance(tags, self.run):
                direct.append(inst)
        return direct, ecs_managed

    def _list_owned_buckets(
        self, *, rehearsal_only: bool = False, rehearsal_id: str | None = None
    ) -> list[str]:
        s3 = self.client("s3")
        buckets = s3.list_buckets().get("Buckets", [])
        expected_rehearsal_bucket = rehearsal_bucket_name(self.run, self.account)
        owned: list[str] = []
        for bucket in buckets:
            name = str(bucket.get("Name", ""))
            if rehearsal_only:
                if name != expected_rehearsal_bucket:
                    continue
            elif not has_run_prefix(name, self.run):
                continue
            try:
                tag_set = s3.get_bucket_tagging(
                    Bucket=name, ExpectedBucketOwner=self.account
                ).get("TagSet", [])
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            tags = tags_to_dict(tag_set)
            if tags.get(RUN_TAG_KEY) != self.run:
                continue
            if rehearsal_only:
                if tags.get(PURPOSE_TAG_KEY) != REHEARSAL_PURPOSE:
                    continue
                if (
                    rehearsal_id is not None
                    and tags.get(REHEARSAL_ID_TAG_KEY) != rehearsal_id
                ):
                    continue
            owned.append(name)
        return sorted(owned)

    def _list_owned_ecr_repositories(self) -> list[dict[str, Any]]:
        ecr = self.client("ecr")
        try:
            repos = _paginate_next_token(
                ecr.describe_repositories,
                "repositories",
                token_param="nextToken",
                response_token_key="nextToken",
            )
        except ClientError as exc:
            if is_not_found(exc):
                return []
            raise
        owned: list[dict[str, Any]] = []
        for repo in repos:
            name = str(repo.get("repositoryName", ""))
            if not has_run_prefix(name, self.run, allow_slash=True):
                continue
            arn = str(repo.get("repositoryArn", ""))
            try:
                tags = tags_to_dict(
                    ecr.list_tags_for_resource(resourceArn=arn).get("tags", [])
                )
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            if tags.get(RUN_TAG_KEY) == self.run:
                owned.append(repo)
        return owned

    def _list_owned_kms_keys_and_aliases(
        self, *, rehearsal_only: bool = False, rehearsal_id: str | None = None
    ) -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
        kms = self.client("kms")
        keys = _paginate_next_token(
            kms.list_keys,
            "Keys",
            token_param="Marker",
            response_token_key="NextMarker",
        )
        owned_keys: list[dict[str, Any]] = []
        for entry in keys:
            key_id = str(entry.get("KeyId", ""))
            try:
                meta = kms.describe_key(KeyId=key_id).get("KeyMetadata", {})
            except ClientError as exc:
                if is_not_found(exc) or is_access_denied(exc):
                    continue
                raise
            if meta.get("KeyManager") != "CUSTOMER":
                continue
            try:
                raw_tags = _paginate_next_token(
                    kms.list_resource_tags,
                    "Tags",
                    token_param="Marker",
                    response_token_key="NextMarker",
                    KeyId=key_id,
                )
            except ClientError as exc:
                if is_not_found(exc) or is_access_denied(exc):
                    continue
                raise
            tags = tags_to_dict(raw_tags)
            if tags.get(RUN_TAG_KEY) != self.run:
                continue
            if rehearsal_only:
                if tags.get(PURPOSE_TAG_KEY) != REHEARSAL_PURPOSE:
                    continue
                if (
                    rehearsal_id is not None
                    and tags.get(REHEARSAL_ID_TAG_KEY) != rehearsal_id
                ):
                    continue
            owned_keys.append(meta)

        owned_key_ids = {str(meta["KeyId"]) for meta in owned_keys}
        aliases = _paginate_next_token(
            kms.list_aliases,
            "Aliases",
            token_param="Marker",
            response_token_key="NextMarker",
        )
        expected_rehearsal_alias = rehearsal_alias_name(self.run)
        owned_aliases: list[dict[str, Any]] = []
        for alias in aliases:
            alias_name = str(alias.get("AliasName", ""))
            if not alias_name.startswith("alias/"):
                continue
            if rehearsal_only:
                if alias_name != expected_rehearsal_alias:
                    continue
            else:
                short_name = alias_name.removeprefix("alias/")
                if not has_run_prefix(short_name, self.run, allow_slash=True):
                    continue
            target_key_id = str(alias.get("TargetKeyId", ""))
            if not target_key_id or target_key_id not in owned_key_ids:
                continue
            owned_aliases.append(alias)
        return owned_keys, owned_aliases

    def inspect_guard_role_ownership(
        self, role_name: str
    ) -> tuple[str, dict[str, Any] | None, str]:
        if role_name == cleanup_role_name(self.run):
            expected_arn = expected_cleanup_role_arn(self.account, self.run)
        elif role_name == scheduler_role_name(self.run):
            expected_arn = expected_scheduler_role_arn(self.account, self.run)
        else:
            return ("ambiguous", None, f"unexpected guard role name {role_name!r}")

        iam = self.client("iam")
        try:
            role = iam.get_role(RoleName=role_name).get("Role", {})
        except ClientError as exc:
            if is_not_found(exc):
                return ("missing", None, f"role {role_name} does not exist")
            if is_access_denied(exc):
                return ("ambiguous", None, f"access denied reading role {role_name}")
            raise

        actual_arn = str(role.get("Arn", ""))
        if actual_arn != expected_arn:
            return (
                "ambiguous",
                role,
                f"role {role_name} ARN {actual_arn!r} does not match expected {expected_arn!r}",
            )

        boundary = role.get("PermissionsBoundary")
        if not isinstance(boundary, dict) or boundary.get("PermissionsBoundaryArn") != expected_guard_boundary_arn(self.account, self.run):
            return ("ambiguous", role, f"role {role_name} has a missing or mismatched boundary")

        try:
            raw_tags = _paginate_next_token(
                iam.list_role_tags,
                "Tags",
                token_param="Marker",
                response_token_key="Marker",
                RoleName=role_name,
            )
        except ClientError as exc:
            if is_not_found(exc):
                return ("missing", None, f"role {role_name} disappeared")
            if is_access_denied(exc):
                return ("ambiguous", role, f"access denied reading tags for role {role_name}")
            raise

        tags = tags_to_dict(raw_tags)
        if tags.get(RUN_TAG_KEY) != self.run:
            return (
                "ambiguous",
                role,
                f"role {role_name} missing tag {RUN_TAG_KEY}={self.run}",
            )
        if tags.get(MANAGED_BY_TAG_KEY) != MANAGED_BY_TAG_VALUE:
            return (
                "ambiguous",
                role,
                f"role {role_name} missing tag {MANAGED_BY_TAG_KEY}={MANAGED_BY_TAG_VALUE}",
            )
        return ("owned", role, "")

    def inspect_cleanup_lambda_ownership(
        self, *, cleanup_role_status: str | None = None
    ) -> tuple[str, dict[str, Any] | None, str]:
        fn_name = cleanup_lambda_name(self.run)
        expected_arn = expected_cleanup_lambda_arn(self.account, self.run)
        expected_role = expected_cleanup_role_arn(self.account, self.run)
        lam = self.client("lambda")
        try:
            fn_cfg = lam.get_function_configuration(FunctionName=fn_name)
        except ClientError as exc:
            if is_not_found(exc):
                return ("missing", None, f"function {fn_name} does not exist")
            if is_access_denied(exc):
                return ("ambiguous", None, f"access denied reading function {fn_name}")
            raise

        actual_arn = str(fn_cfg.get("FunctionArn", ""))
        if actual_arn != expected_arn:
            return (
                "ambiguous",
                fn_cfg,
                f"function {fn_name} ARN {actual_arn!r} does not match expected {expected_arn!r}",
            )

        actual_role = str(fn_cfg.get("Role", ""))
        if actual_role != expected_role:
            return (
                "ambiguous",
                fn_cfg,
                f"function {fn_name} role {actual_role!r} does not match expected {expected_role!r}",
            )

        env_vars = fn_cfg.get("Environment", {}).get("Variables", {})
        if not isinstance(env_vars, dict):
            env_vars = {}
        if (
            env_vars.get("RUN_ID") != self.run
            or env_vars.get("EXPECTED_ACCOUNT") != self.account
            or env_vars.get("EXPECTED_REGION") != REGION
        ):
            return (
                "ambiguous",
                fn_cfg,
                f"function {fn_name} environment does not match pinned run/account/region",
            )

        try:
            tags = tags_to_dict(lam.list_tags(Resource=expected_arn).get("Tags", {}))
        except ClientError as exc:
            if is_not_found(exc):
                return ("missing", None, f"function {fn_name} disappeared")
            if is_access_denied(exc):
                return ("ambiguous", fn_cfg, f"access denied reading tags for function {fn_name}")
            raise

        if tags.get(RUN_TAG_KEY) != self.run:
            return (
                "ambiguous",
                fn_cfg,
                f"function {fn_name} missing tag {RUN_TAG_KEY}={self.run}",
            )
        if tags.get(MANAGED_BY_TAG_KEY) != MANAGED_BY_TAG_VALUE:
            return (
                "ambiguous",
                fn_cfg,
                f"function {fn_name} missing tag {MANAGED_BY_TAG_KEY}={MANAGED_BY_TAG_VALUE}",
            )

        role_status = cleanup_role_status
        role_reason = ""
        if role_status is None:
            role_status, _, role_reason = self.inspect_guard_role_ownership(
                cleanup_role_name(self.run)
            )
        if role_status != "owned":
            return (
                "ambiguous",
                fn_cfg,
                f"cleanup execution role ownership unverified ({role_reason or role_status})",
            )
        return ("owned", fn_cfg, "")

    def inspect_schedule_ownership(
        self,
        schedule_name: str,
        *,
        expected_reason: str | None = None,
        expected_rehearsal_id: str | None = None,
        lambda_status: str | None = None,
        scheduler_role_status: str | None = None,
    ) -> tuple[str, dict[str, Any] | None, str]:
        sched = self.client("scheduler")
        try:
            sched_cfg = sched.get_schedule(
                Name=schedule_name, GroupName=DEFAULT_SCHEDULE_GROUP
            )
        except ClientError as exc:
            if is_not_found(exc):
                return ("missing", None, f"schedule {schedule_name} does not exist")
            if is_access_denied(exc):
                return (
                    "ambiguous",
                    None,
                    f"access denied reading schedule {schedule_name}",
                )
            raise

        group_name = str(sched_cfg.get("GroupName") or DEFAULT_SCHEDULE_GROUP)
        target = sched_cfg.get("Target")
        target_dict = target if isinstance(target, dict) else {}
        target_arn = str(target_dict.get("Arn", ""))
        role_arn = str(target_dict.get("RoleArn", ""))
        raw_input = target_dict.get("Input")
        payload: dict[str, Any] | None = None
        if isinstance(raw_input, str) and raw_input:
            try:
                parsed = json.loads(raw_input)
                if isinstance(parsed, dict):
                    payload = parsed
            except json.JSONDecodeError:
                payload = None

        exp_lambda_arn = expected_cleanup_lambda_arn(self.account, self.run)
        exp_role_arn = expected_scheduler_role_arn(self.account, self.run)
        is_guard_sched_name = schedule_name in (
            expiry_schedule_name(self.run),
            rehearsal_schedule_name(self.run),
        )
        claims_our_run = (
            is_guard_sched_name
            or target_arn == exp_lambda_arn
            or role_arn == exp_role_arn
            or (payload is not None and payload.get("run") == self.run)
        )
        if not claims_our_run:
            return ("foreign", sched_cfg, "schedule targets unrelated resources")

        if group_name != DEFAULT_SCHEDULE_GROUP:
            return (
                "ambiguous",
                sched_cfg,
                f"schedule {schedule_name} group {group_name!r} != {DEFAULT_SCHEDULE_GROUP!r}",
            )
        if target_arn != exp_lambda_arn:
            return (
                "ambiguous",
                sched_cfg,
                f"schedule {schedule_name} target {target_arn!r} != {exp_lambda_arn!r}",
            )
        if role_arn != exp_role_arn:
            return (
                "ambiguous",
                sched_cfg,
                f"schedule {schedule_name} role {role_arn!r} != {exp_role_arn!r}",
            )
        if payload is None:
            return (
                "ambiguous",
                sched_cfg,
                f"schedule {schedule_name} target Input is missing or invalid JSON",
            )
        if (
            payload.get("run") != self.run
            or payload.get("account") != self.account
            or payload.get("region") != REGION
        ):
            return (
                "ambiguous",
                sched_cfg,
                f"schedule {schedule_name} payload run/account/region mismatch",
            )

        payload_reason = payload.get("reason")
        if schedule_name == expiry_schedule_name(self.run):
            if payload_reason != "expiry" or payload.get("keep_guard") is not False:
                return (
                    "ambiguous",
                    sched_cfg,
                    f"expiry schedule {schedule_name} payload must have reason='expiry' and keep_guard=False",
                )
        elif schedule_name == rehearsal_schedule_name(self.run):
            if payload_reason != "rehearsal" or payload.get("keep_guard") is not True:
                return (
                    "ambiguous",
                    sched_cfg,
                    f"rehearsal schedule {schedule_name} payload must have reason='rehearsal' and keep_guard=True",
                )
        elif payload_reason not in ("expiry", "rehearsal"):
            return (
                "ambiguous",
                sched_cfg,
                f"schedule {schedule_name} has unexpected reason {payload_reason!r}",
            )

        if expected_reason is not None and payload_reason != expected_reason:
            return (
                "ambiguous",
                sched_cfg,
                f"schedule {schedule_name} reason {payload_reason!r} != expected {expected_reason!r}",
            )
        if (
            expected_rehearsal_id is not None
            and payload.get("rehearsal_id") != expected_rehearsal_id
        ):
            return (
                "ambiguous",
                sched_cfg,
                f"schedule {schedule_name} rehearsal_id {payload.get('rehearsal_id')!r} != expected {expected_rehearsal_id!r}",
            )

        resolved_sched_role_status = scheduler_role_status
        sched_role_reason = ""
        if resolved_sched_role_status is None:
            resolved_sched_role_status, _, sched_role_reason = (
                self.inspect_guard_role_ownership(scheduler_role_name(self.run))
            )
        if resolved_sched_role_status != "owned":
            return (
                "ambiguous",
                sched_cfg,
                f"scheduler execution role ownership unverified ({sched_role_reason or resolved_sched_role_status})",
            )

        resolved_lambda_status = lambda_status
        lambda_reason = ""
        if resolved_lambda_status is None:
            resolved_lambda_status, _, lambda_reason = (
                self.inspect_cleanup_lambda_ownership()
            )
        if resolved_lambda_status != "owned":
            return (
                "ambiguous",
                sched_cfg,
                f"target cleanup function ownership unverified ({lambda_reason or resolved_lambda_status})",
            )

        return ("owned", sched_cfg, "")

    def _inspect_run_lambdas(
        self, *, exclude_guard: bool
    ) -> tuple[list[dict[str, Any]], list[tuple[str, str]]]:
        lam = self.client("lambda")
        owned: list[dict[str, Any]] = []
        ambiguous: list[tuple[str, str]] = []
        if not exclude_guard:
            status, cfg, reason = self.inspect_cleanup_lambda_ownership()
            if status == "owned" and cfg is not None:
                owned.append(cfg)
            elif status == "ambiguous":
                ambiguous.append((cleanup_lambda_name(self.run), reason))
        for name in (f"{self.run}-authorizer", f"{self.run}-authorizer-always-allow"):
            try:
                fn = lam.get_function_configuration(FunctionName=name)
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            expected_arn = f"arn:aws:lambda:{REGION}:{self.account}:function:{name}"
            if fn.get("FunctionArn") != expected_arn or fn.get("FunctionName") != name:
                ambiguous.append((name, "function ARN mismatch"))
                continue
            arn = str(fn.get("FunctionArn", ""))
            try:
                tags = tags_to_dict(lam.list_tags(Resource=arn).get("Tags", {}))
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            if tags.get(RUN_TAG_KEY) != self.run:
                continue
            role_arn = str(fn.get("Role", ""))
            parsed_role = parse_iam_role_arn(role_arn)
            if (
                parsed_role is None
                or parsed_role[0] != self.account
                or not has_run_prefix(parsed_role[1], self.run)
            ):
                ambiguous.append(
                    (
                        name,
                        f"function role {role_arn!r} is not owned by {self.run} in account {self.account}",
                    )
                )
                continue
            owned.append(fn)
        return owned, ambiguous

    def _inspect_run_schedules(
        self, *, exclude_guard: bool
    ) -> tuple[list[dict[str, Any]], list[tuple[str, str]]]:
        sched = self.client("scheduler")
        schedules = _paginate_next_token(
            sched.list_schedules,
            "Schedules",
            GroupName=DEFAULT_SCHEDULE_GROUP,
            NamePrefix=f"{self.run}-",
        )
        candidates = [
            item
            for item in schedules
            if str(item.get("Name", "")).startswith(f"{self.run}-")
        ]
        if not candidates:
            return [], []

        cleanup_role_status, _, _ = self.inspect_guard_role_ownership(
            cleanup_role_name(self.run)
        )
        scheduler_role_status, _, _ = self.inspect_guard_role_ownership(
            scheduler_role_name(self.run)
        )
        lambda_status, _, _ = self.inspect_cleanup_lambda_ownership(
            cleanup_role_status=cleanup_role_status
        )

        owned: list[dict[str, Any]] = []
        ambiguous: list[tuple[str, str]] = []
        expiry_name = expiry_schedule_name(self.run)
        for item in candidates:
            name = str(item.get("Name", ""))
            status, cfg, reason = self.inspect_schedule_ownership(
                name,
                lambda_status=lambda_status,
                scheduler_role_status=scheduler_role_status,
            )
            if status in ("missing", "foreign"):
                continue
            if status == "owned":
                if exclude_guard and name == expiry_name:
                    continue
                owned.append(cfg or item)
            elif status == "ambiguous":
                ambiguous.append((name, reason))
        return owned, ambiguous

    def _list_owned_cognito_pools(self) -> list[dict[str, Any]]:
        cognito = self.client("cognito-idp")
        try:
            pools = _paginate_next_token(
                cognito.list_user_pools,
                "UserPools",
                MaxResults=60,
            )
        except ClientError as exc:
            if is_not_found(exc):
                return []
            raise
        owned: list[dict[str, Any]] = []
        for pool in pools:
            name = str(pool.get("Name", ""))
            if not has_run_prefix(name, self.run):
                continue
            pool_id = str(pool["Id"])
            try:
                detail = cognito.describe_user_pool(UserPoolId=pool_id).get(
                    "UserPool", {}
                )
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            tags = tags_to_dict(detail.get("UserPoolTags", {}))
            if tags.get(RUN_TAG_KEY) == self.run:
                owned.append(detail)
        return owned

    def _list_owned_policy_stores(self) -> list[dict[str, Any]]:
        avp = self.client("verifiedpermissions")
        try:
            stores = _paginate_next_token(
                avp.list_policy_stores,
                "policyStores",
                token_param="nextToken",
                response_token_key="nextToken",
            )
        except ClientError as exc:
            if is_not_found(exc):
                return []
            raise
        owned: list[dict[str, Any]] = []
        for store in stores:
            arn = str(store.get("arn", ""))
            if not arn:
                continue
            try:
                tags = tags_to_dict(
                    avp.list_tags_for_resource(resourceArn=arn).get("tags", {})
                )
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            if tags.get(RUN_TAG_KEY) == self.run:
                owned.append(store)
        return owned

    def _list_owned_log_groups(self, *, exclude_guard: bool) -> list[dict[str, Any]]:
        logs = self.client("logs")
        prefixes = (
            f"/aws/lambda/{self.run}-",
            f"/ecs/{self.run}",
            f"/rhizome/{self.run}",
            f"{self.run}-",
        )
        seen: set[str] = set()
        owned: list[dict[str, Any]] = []
        for prefix in prefixes:
            groups = _paginate_next_token(
                logs.describe_log_groups,
                "logGroups",
                token_param="nextToken",
                response_token_key="nextToken",
                logGroupNamePrefix=prefix,
            )
            for group in groups:
                name = str(group.get("logGroupName", ""))
                if name in seen:
                    continue
                seen.add(name)
                if exclude_guard and is_guard_log_group(name, self.run):
                    continue
                arn = str(group.get("arn", "")).removesuffix(":*")
                try:
                    tags = tags_to_dict(
                        logs.list_tags_for_resource(resourceArn=arn).get("tags", {})
                    )
                except ClientError as exc:
                    if is_not_found(exc):
                        continue
                    raise
                if tags.get(RUN_TAG_KEY) == self.run:
                    owned.append(group)
        return owned

    def _list_owned_iam_roles_and_policies(
        self, *, exclude_guard: bool
    ) -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
        iam = self.client("iam")
        roles = _paginate_next_token(
            iam.list_roles,
            "Roles",
            token_param="Marker",
            response_token_key="Marker",
        )
        owned_roles: list[dict[str, Any]] = []
        for role in roles:
            name = str(role.get("RoleName", ""))
            if not has_run_prefix(name, self.run):
                continue
            if exclude_guard and is_guard_role(name, self.run):
                continue
            try:
                raw_tags = _paginate_next_token(
                    iam.list_role_tags,
                    "Tags",
                    token_param="Marker",
                    response_token_key="Marker",
                    RoleName=name,
                )
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            if tags_to_dict(raw_tags).get(RUN_TAG_KEY) == self.run:
                owned_roles.append(role)

        policies = _paginate_next_token(
            iam.list_policies,
            "Policies",
            token_param="Marker",
            response_token_key="Marker",
            Scope="Local",
        )
        owned_policies: list[dict[str, Any]] = []
        for policy in policies:
            name = str(policy.get("PolicyName", ""))
            if not has_run_prefix(name, self.run):
                continue
            if exclude_guard and is_guard_policy(name, self.run):
                continue
            if is_guard_policy(name, self.run):
                owned_policies.append(policy)
                continue
            try:
                detail = iam.get_policy(PolicyArn=policy["Arn"]).get("Policy", {})
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                raise
            if tags_to_dict(detail.get("Tags", [])).get(RUN_TAG_KEY) == self.run:
                owned_policies.append(policy)
        return owned_roles, owned_policies

    def _list_rehearsal_stacks(self, *, rehearsal_id: str) -> list[dict[str, Any]]:
        cfn = self.client("cloudformation")
        rstack = rehearsal_stack_name(self.run)
        try:
            stacks = cfn.describe_stacks(StackName=rstack).get("Stacks", [])
        except ClientError as exc:
            if is_not_found(exc):
                return []
            raise
        matched: list[dict[str, Any]] = []
        for stack in stacks:
            if str(stack.get("StackStatus", "")) == "DELETE_COMPLETE":
                continue
            tags = tags_to_dict(stack.get("Tags", []))
            if (
                tags.get(RUN_TAG_KEY) == self.run
                and tags.get(PURPOSE_TAG_KEY) == REHEARSAL_PURPOSE
                and tags.get(REHEARSAL_ID_TAG_KEY) == rehearsal_id
            ):
                matched.append(stack)
        return matched

    def _list_rehearsal_network_resources(
        self, *, rehearsal_id: str
    ) -> dict[str, list[dict[str, Any]]]:
        ec2 = self.client("ec2")
        tag_filter = [
            {"Name": f"tag:{RUN_TAG_KEY}", "Values": [self.run]},
            {"Name": f"tag:{PURPOSE_TAG_KEY}", "Values": [REHEARSAL_PURPOSE]},
        ]
        rehearsal_prefix = f"{self.run}-rehearsal"

        def filter_rehearsal(
            items: list[dict[str, Any]],
            *,
            tags_field: str = "Tags",
            require_rehearsal_id: bool,
            skip_predicate: Callable[[dict[str, Any]], bool] | None = None,
        ) -> list[dict[str, Any]]:
            matched: list[dict[str, Any]] = []
            for item in items:
                if skip_predicate and skip_predicate(item):
                    continue
                tags = tags_to_dict(item.get(tags_field, []))
                name = tags.get("Name", "")
                if not is_owned_named(name, tags, self.run):
                    continue
                if not name.startswith(rehearsal_prefix):
                    continue
                if tags.get(PURPOSE_TAG_KEY) != REHEARSAL_PURPOSE:
                    continue
                if is_host_reservation_eni(tags, self.run):
                    continue
                tag_reh_id = tags.get(REHEARSAL_ID_TAG_KEY)
                if require_rehearsal_id:
                    if tag_reh_id != rehearsal_id:
                        continue
                elif tag_reh_id is not None and tag_reh_id != rehearsal_id:
                    continue
                matched.append(item)
            return matched

        enis = filter_rehearsal(
            _paginate_next_token(
                ec2.describe_network_interfaces,
                "NetworkInterfaces",
                Filters=tag_filter,
            ),
            tags_field="TagSet",
            require_rehearsal_id=True,
        )
        subnets = filter_rehearsal(
            _paginate_next_token(ec2.describe_subnets, "Subnets", Filters=tag_filter),
            require_rehearsal_id=False,
        )
        security_groups = filter_rehearsal(
            _paginate_next_token(
                ec2.describe_security_groups, "SecurityGroups", Filters=tag_filter
            ),
            require_rehearsal_id=False,
            skip_predicate=lambda sg: sg.get("GroupName") == "default",
        )
        vpcs = filter_rehearsal(
            _paginate_next_token(ec2.describe_vpcs, "Vpcs", Filters=tag_filter),
            require_rehearsal_id=False,
        )
        return {
            "network_interfaces": enis,
            "subnets": subnets,
            "security_groups": security_groups,
            "vpcs": vpcs,
        }

    def _list_owned_network_resources(self) -> dict[str, list[dict[str, Any]]]:
        ec2 = self.client("ec2")
        tag_filter = [{"Name": f"tag:{RUN_TAG_KEY}", "Values": [self.run]}]

        def filter_named(
            items: list[dict[str, Any]],
            *,
            tags_field: str = "Tags",
            skip_predicate: Callable[[dict[str, Any]], bool] | None = None,
        ) -> list[dict[str, Any]]:
            matched: list[dict[str, Any]] = []
            for item in items:
                if skip_predicate and skip_predicate(item):
                    continue
                tags = tags_to_dict(item.get(tags_field, []))
                if is_owned_named(tags.get("Name", ""), tags, self.run):
                    matched.append(item)
            return matched

        nat_gateways = filter_named(
            _paginate_next_token(
                ec2.describe_nat_gateways, "NatGateways", Filter=tag_filter
            ),
            skip_predicate=lambda item: item.get("State") == "deleted",
        )
        vpc_endpoints = filter_named(
            _paginate_next_token(
                ec2.describe_vpc_endpoints, "VpcEndpoints", Filters=tag_filter
            ),
            skip_predicate=lambda item: item.get("State") == "deleted",
        )
        enis = filter_named(
            _paginate_next_token(
                ec2.describe_network_interfaces,
                "NetworkInterfaces",
                Filters=tag_filter,
                IncludeManagedResources=True,
            ),
            tags_field="TagSet",
        )
        eips = filter_named(
            ec2.describe_addresses(Filters=tag_filter).get("Addresses", [])
        )
        igws = filter_named(
            _paginate_next_token(
                ec2.describe_internet_gateways,
                "InternetGateways",
                Filters=tag_filter,
            )
        )
        route_tables = filter_named(
            _paginate_next_token(
                ec2.describe_route_tables, "RouteTables", Filters=tag_filter
            ),
            skip_predicate=lambda rt: any(
                assoc.get("Main") for assoc in rt.get("Associations", [])
            ),
        )
        subnets = filter_named(
            _paginate_next_token(ec2.describe_subnets, "Subnets", Filters=tag_filter)
        )
        security_groups = filter_named(
            _paginate_next_token(
                ec2.describe_security_groups, "SecurityGroups", Filters=tag_filter
            ),
            skip_predicate=lambda sg: sg.get("GroupName") == "default",
        )
        vpcs = filter_named(
            _paginate_next_token(ec2.describe_vpcs, "Vpcs", Filters=tag_filter)
        )
        launch_templates = filter_named(
            _paginate_next_token(
                ec2.describe_launch_templates, "LaunchTemplates", Filters=tag_filter, IncludeManagedResources=True
            )
        )
        key_pairs = filter_named(
            ec2.describe_key_pairs(Filters=tag_filter).get("KeyPairs", [])
        )
        return {
            "nat_gateways": nat_gateways,
            "vpc_endpoints": vpc_endpoints,
            "network_interfaces": enis,
            "addresses": eips,
            "internet_gateways": igws,
            "route_tables": route_tables,
            "subnets": subnets,
            "security_groups": security_groups,
            "vpcs": vpcs,
            "launch_templates": launch_templates,
            "key_pairs": key_pairs,
        }

    def collect_inventory(self, *, exclude_guard: bool = False) -> InventoryReport:
        self.verify()
        residual: list[ResidualResource] = []
        pending: list[PendingDeletion] = []

        for stack in self._list_owned_stacks(exclude_guard=exclude_guard):
            residual.append(
                ResidualResource(
                    service="cloudformation",
                    kind="stack",
                    identifier=str(stack["StackName"]),
                    state=str(stack.get("StackStatus", "")),
                )
            )

        ecs = self.client("ecs")
        owned_clusters = self._list_owned_ecs_clusters()
        cluster_names = [str(c["clusterName"]) for c in owned_clusters]
        for cluster in owned_clusters:
            cname = str(cluster["clusterName"])
            residual.append(
                ResidualResource(
                    service="ecs",
                    kind="cluster",
                    identifier=cname,
                    state=str(cluster.get("status", "")),
                )
            )
            for svc_arn in _paginate_next_token(
                ecs.list_services,
                "serviceArns",
                token_param="nextToken",
                response_token_key="nextToken",
                cluster=cname,
            ):
                residual.append(
                    ResidualResource(
                        service="ecs",
                        kind="service",
                        identifier=str(svc_arn),
                        detail=f"cluster={cname}",
                    )
                )
            for task_arn in _paginate_next_token(
                ecs.list_tasks,
                "taskArns",
                token_param="nextToken",
                response_token_key="nextToken",
                cluster=cname,
            ):
                residual.append(
                    ResidualResource(
                        service="ecs",
                        kind="task",
                        identifier=str(task_arn),
                        detail=f"cluster={cname}",
                    )
                )

        for cp in self._list_owned_capacity_providers(cluster_names):
            residual.append(
                ResidualResource(
                    service="ecs",
                    kind="capacity-provider",
                    identifier=str(cp["name"]),
                    state=str(cp.get("status", "")),
                )
            )

        for td_arn, td_status in self._list_owned_task_definitions():
            residual.append(
                ResidualResource(
                    service="ecs",
                    kind="task-definition",
                    identifier=td_arn,
                    state=td_status,
                    detail="delete-in-progress"
                    if td_status == "DELETE_IN_PROGRESS"
                    else "",
                )
            )

        residual.extend(self._remaining_fleets())
        direct_instances, ecs_managed_instances = self._list_owned_ec2_instances()
        for inst in direct_instances:
            residual.append(
                ResidualResource(
                    service="ec2",
                    kind="direct-instance",
                    identifier=str(inst["InstanceId"]),
                    state=str(inst.get("State", {}).get("Name", "")),
                )
            )
        for inst in ecs_managed_instances:
            residual.append(
                ResidualResource(
                    service="ec2",
                    kind="ecs-managed-instance",
                    identifier=str(inst["InstanceId"]),
                    state=str(inst.get("State", {}).get("Name", "")),
                    detail="managed-by-ecs",
                )
            )

        for repo in self._list_owned_ecr_repositories():
            residual.append(
                ResidualResource(
                    service="ecr",
                    kind="repository",
                    identifier=str(repo["repositoryName"]),
                )
            )

        for bucket_name in self._list_owned_buckets():
            residual.append(
                ResidualResource(
                    service="s3",
                    kind="bucket",
                    identifier=bucket_name,
                )
            )

        owned_keys, owned_aliases = self._list_owned_kms_keys_and_aliases()
        for meta in owned_keys:
            key_id = str(meta["KeyId"])
            key_arn = str(meta.get("Arn", ""))
            state = str(meta.get("KeyState", ""))
            if state == "PendingDeletion":
                pending.append(
                    PendingDeletion(
                        service="kms",
                        kind="key",
                        identifier=key_id,
                        arn=key_arn,
                        state=state,
                        deletion_date=_format_deletion_date(
                            meta.get("DeletionDate", "")
                        ),
                    )
                )
            else:
                residual.append(
                    ResidualResource(
                        service="kms",
                        kind="key",
                        identifier=key_id,
                        state=state,
                        detail=key_arn,
                    )
                )
        for alias in owned_aliases:
            residual.append(
                ResidualResource(
                    service="kms",
                    kind="alias",
                    identifier=str(alias["AliasName"]),
                )
            )

        net = self._list_owned_network_resources()
        net_specs = (
            ("nat_gateways", "nat-gateway", "NatGatewayId", "State"),
            ("vpc_endpoints", "vpc-endpoint", "VpcEndpointId", "State"),
            ("network_interfaces", "network-interface", "NetworkInterfaceId", "Status"),
            ("addresses", "elastic-ip", "AllocationId", ""),
            ("internet_gateways", "internet-gateway", "InternetGatewayId", ""),
            ("route_tables", "route-table", "RouteTableId", ""),
            ("subnets", "subnet", "SubnetId", "State"),
            ("security_groups", "security-group", "GroupId", ""),
            ("vpcs", "vpc", "VpcId", "State"),
            ("launch_templates", "launch-template", "LaunchTemplateId", ""),
            ("key_pairs", "key-pair", "KeyName", ""),
        )
        for key, kind, id_field, state_field in net_specs:
            for item in net[key]:
                residual.append(
                    ResidualResource(
                        service="ec2",
                        kind=kind,
                        identifier=str(item.get(id_field, "")),
                        state=str(item.get(state_field, "")) if state_field else "",
                    )
                )

        owned_lambdas, ambiguous_lambdas = self._inspect_run_lambdas(
            exclude_guard=exclude_guard
        )
        for fn in owned_lambdas:
            residual.append(
                ResidualResource(
                    service="lambda",
                    kind="function",
                    identifier=str(fn["FunctionName"]),
                )
            )
        for name, detail in ambiguous_lambdas:
            residual.append(
                ResidualResource(
                    service="lambda",
                    kind="function",
                    identifier=name,
                    state="ambiguous-ownership",
                    detail=detail,
                )
            )

        owned_schedules, ambiguous_schedules = self._inspect_run_schedules(
            exclude_guard=exclude_guard
        )
        for sched in owned_schedules:
            residual.append(
                ResidualResource(
                    service="scheduler",
                    kind="schedule",
                    identifier=str(sched["Name"]),
                    state=str(sched.get("State", "")),
                )
            )
        for name, detail in ambiguous_schedules:
            residual.append(
                ResidualResource(
                    service="scheduler",
                    kind="schedule",
                    identifier=name,
                    state="ambiguous-ownership",
                    detail=detail,
                )
            )

        for group in self._list_owned_log_groups(exclude_guard=exclude_guard):
            residual.append(
                ResidualResource(
                    service="logs",
                    kind="log-group",
                    identifier=str(group["logGroupName"]),
                )
            )

        roles, policies = self._list_owned_iam_roles_and_policies(
            exclude_guard=exclude_guard
        )
        for role in roles:
            residual.append(
                ResidualResource(
                    service="iam",
                    kind="role",
                    identifier=str(role["RoleName"]),
                )
            )
        for policy in policies:
            residual.append(
                ResidualResource(
                    service="iam",
                    kind="policy",
                    identifier=str(policy["PolicyName"]),
                )
            )

        for pool in self._list_owned_cognito_pools():
            residual.append(
                ResidualResource(
                    service="cognito-idp",
                    kind="user-pool",
                    identifier=str(pool["Id"]),
                    detail=str(pool.get("Name", "")),
                )
            )

        for store in self._list_owned_policy_stores():
            residual.append(
                ResidualResource(
                    service="verifiedpermissions",
                    kind="policy-store",
                    identifier=str(store["policyStoreId"]),
                )
            )

        return InventoryReport(
            run=self.run,
            account=self.account,
            region=REGION,
            checked_at=format_utc(self.clock()),
            exclude_guard=exclude_guard,
            residual=tuple(residual),
            pending_deletions=tuple(pending),
        )

    def collect_rehearsal_inventory(self, *, rehearsal_id: str) -> InventoryReport:
        self.verify()
        validate_rehearsal_id(rehearsal_id)
        residual: list[ResidualResource] = []
        pending: list[PendingDeletion] = []

        for stack in self._list_rehearsal_stacks(rehearsal_id=rehearsal_id):
            residual.append(
                ResidualResource(
                    service="cloudformation",
                    kind="stack",
                    identifier=str(stack["StackName"]),
                    state=str(stack.get("StackStatus", "")),
                )
            )

        for bucket_name in self._list_owned_buckets(
            rehearsal_only=True, rehearsal_id=rehearsal_id
        ):
            residual.append(
                ResidualResource(
                    service="s3",
                    kind="bucket",
                    identifier=bucket_name,
                )
            )

        owned_keys, owned_aliases = self._list_owned_kms_keys_and_aliases(
            rehearsal_only=True, rehearsal_id=rehearsal_id
        )
        for meta in owned_keys:
            key_id = str(meta["KeyId"])
            key_arn = str(meta.get("Arn", ""))
            state = str(meta.get("KeyState", ""))
            if state == "PendingDeletion":
                pending.append(
                    PendingDeletion(
                        service="kms",
                        kind="key",
                        identifier=key_id,
                        arn=key_arn,
                        state=state,
                        deletion_date=_format_deletion_date(
                            meta.get("DeletionDate", "")
                        ),
                    )
                )
            else:
                residual.append(
                    ResidualResource(
                        service="kms",
                        kind="key",
                        identifier=key_id,
                        state=state,
                        detail=key_arn,
                    )
                )
        for alias in owned_aliases:
            residual.append(
                ResidualResource(
                    service="kms",
                    kind="alias",
                    identifier=str(alias["AliasName"]),
                )
            )

        net = self._list_rehearsal_network_resources(rehearsal_id=rehearsal_id)
        for key, kind, id_field, state_field in (
            ("network_interfaces", "network-interface", "NetworkInterfaceId", "Status"),
            ("subnets", "subnet", "SubnetId", "State"),
            ("security_groups", "security-group", "GroupId", ""),
            ("vpcs", "vpc", "VpcId", "State"),
        ):
            for item in net[key]:
                residual.append(
                    ResidualResource(
                        service="ec2",
                        kind=kind,
                        identifier=str(item.get(id_field, "")),
                        state=str(item.get(state_field, "")) if state_field else "",
                    )
                )

        rsched = rehearsal_schedule_name(self.run)
        sched_status, sched_cfg, sched_reason = self.inspect_schedule_ownership(
            rsched,
            expected_reason="rehearsal",
            expected_rehearsal_id=rehearsal_id,
        )
        if sched_status == "owned" and sched_cfg is not None:
            residual.append(
                ResidualResource(
                    service="scheduler",
                    kind="schedule",
                    identifier=rsched,
                    state=str(sched_cfg.get("State", "")),
                )
            )
        elif sched_status == "ambiguous":
            base_status, _, _ = self.inspect_schedule_ownership(
                rsched, expected_reason="rehearsal"
            )
            if base_status != "owned":
                raw_input = (
                    sched_cfg.get("Target", {}).get("Input")
                    if isinstance(sched_cfg, dict)
                    and isinstance(sched_cfg.get("Target"), dict)
                    else None
                )
                matches_this_rehearsal = False
                if isinstance(raw_input, str):
                    try:
                        parsed = json.loads(raw_input)
                        matches_this_rehearsal = (
                            isinstance(parsed, dict)
                            and parsed.get("rehearsal_id") == rehearsal_id
                        )
                    except json.JSONDecodeError:
                        matches_this_rehearsal = False
                if matches_this_rehearsal:
                    residual.append(
                        ResidualResource(
                            service="scheduler",
                            kind="schedule",
                            identifier=rsched,
                            state="ambiguous-ownership",
                            detail=sched_reason,
                        )
                    )

        return InventoryReport(
            run=self.run,
            account=self.account,
            region=REGION,
            checked_at=format_utc(self.clock()),
            exclude_guard=True,
            residual=tuple(residual),
            pending_deletions=tuple(pending),
        )

    def _drain_and_delete_ecs(
        self, actions: list[str], errors: list[str]
    ) -> None:
        ecs = self.client("ecs")
        owned_clusters = self._list_owned_ecs_clusters()
        cluster_names = [str(c["clusterName"]) for c in owned_clusters]

        for cluster in owned_clusters:
            cname = str(cluster["clusterName"])
            services = _paginate_next_token(
                ecs.list_services,
                "serviceArns",
                token_param="nextToken",
                response_token_key="nextToken",
                cluster=cname,
            )
            for svc_arn in services:
                try:
                    ecs.update_service(
                        cluster=cname, service=svc_arn, desiredCount=0
                    )
                    actions.append(f"ecs:update_service desired=0 {svc_arn}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"ecs:update_service {svc_arn}: {exc}")

            tasks = _paginate_next_token(
                ecs.list_tasks,
                "taskArns",
                token_param="nextToken",
                response_token_key="nextToken",
                cluster=cname,
            )
            for task_arn in tasks:
                try:
                    ecs.stop_task(
                        cluster=cname,
                        task=task_arn,
                        reason=f"rhizome guard cleanup {self.run}",
                    )
                    actions.append(f"ecs:stop_task {task_arn}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"ecs:stop_task {task_arn}: {exc}")

            if errors:
                return
            if tasks or services:
                drained = self._wait_until(
                    lambda cn=cname: len(
                        _paginate_next_token(
                            ecs.list_tasks,
                            "taskArns",
                            token_param="nextToken",
                            response_token_key="nextToken",
                            cluster=cn,
                        )
                    )
                    == 0,
                    description=f"ECS tasks drain in {cname}",
                )
                if not drained:
                    errors.append(f"ecs:tasks did not drain in cluster {cname}")
                    return

            for svc_arn in services:
                try:
                    ecs.delete_service(cluster=cname, service=svc_arn, force=True)
                    actions.append(f"ecs:delete_service {svc_arn}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"ecs:delete_service {svc_arn}: {exc}")

        if errors:
            return

        def retired():
            for name in cluster_names:
                for status in ("ACTIVE", "DRAINING", "REGISTERING", "DEREGISTERING"):
                    if ecs.list_container_instances(cluster=name, status=status).get("containerInstanceArns"):
                        return False
            return not self._list_owned_ec2_instances()[1]

        if not self._wait_until(retired, description="ECS-managed host retirement"):
            errors.append("ecs:hosts still present, retaining capacity provider")
            return

        capacity_providers = self._list_owned_capacity_providers(cluster_names)
        for cp in capacity_providers:
            cp_name = str(cp["name"])
            cp_cluster = cp.get("cluster") or (
                cp.get("_cluster")
                if (
                    cp.get("managedInstancesProvider") is not None
                    or cp.get("type") == "MANAGED_INSTANCES"
                )
                else None
            )
            kwargs: dict[str, Any] = {"capacityProvider": cp_name}
            if cp_cluster:
                kwargs["cluster"] = str(cp_cluster)
            try:
                ecs.delete_capacity_provider(**kwargs)
                actions.append(f"ecs:delete_capacity_provider {cp_name}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ecs:delete_capacity_provider {cp_name}: {exc}")

        if capacity_providers:
            retired = self._wait_until(
                lambda: len(self._list_owned_capacity_providers(cluster_names)) == 0,
                description="ECS capacity providers deletion",
            )
            if not retired:
                errors.append("ecs:capacity_providers did not finish deleting")

        if errors:
            return

        for cname in cluster_names:
            try:
                ecs.delete_cluster(cluster=cname)
                actions.append(f"ecs:delete_cluster {cname}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ecs:delete_cluster {cname}: {exc}")

    def _retire_task_definitions(
        self, actions: list[str], errors: list[str], *, invoked_in_lambda: bool
    ) -> None:
        ecs = self.client("ecs")
        active_tds = [
            td_arn
            for td_arn, _ in self._list_owned_task_definitions(statuses=("ACTIVE",))
        ]
        for td_arn in active_tds:
            # ECS requires regional wildcard authority to deregister a revision.
            if invoked_in_lambda:
                actions.append(f"ecs:operator_deregistration_required {td_arn}")
                continue
            try:
                ecs.deregister_task_definition(taskDefinition=td_arn)
                actions.append(f"ecs:deregister_task_definition {td_arn}")
            except ClientError as exc:
                if not self._is_task_definition_not_found(exc):
                    errors.append(f"ecs:deregister_task_definition {td_arn}: {exc}")

        inactive_tds = [
            td_arn
            for td_arn, _ in self._list_owned_task_definitions(statuses=("INACTIVE",))
        ]
        recorded_dip: set[str] = set()
        for batch in _chunks(inactive_tds, 10):
            try:
                resp = ecs.delete_task_definitions(taskDefinitions=batch)
                actions.append(f"ecs:delete_task_definitions ({len(batch)})")
            except ClientError as exc:
                if not self._is_task_definition_not_found(exc):
                    errors.append(f"ecs:delete_task_definitions: {exc}")
                continue
            for failure in resp.get("failures", []):
                failed_arn = str(failure.get("arn", ""))
                reason = str(failure.get("reason", ""))
                detail = str(failure.get("detail", ""))
                suffix = f" ({detail})" if detail else ""
                errors.append(
                    f"ecs:delete_task_definitions failure {failed_arn}: {reason}{suffix}"
                )
            for deleted_td in resp.get("taskDefinitions", []):
                td_arn = str(deleted_td.get("taskDefinitionArn", ""))
                if (
                    deleted_td.get("status") == "DELETE_IN_PROGRESS"
                    and td_arn
                    and td_arn not in recorded_dip
                ):
                    recorded_dip.add(td_arn)
                    actions.append(f"ecs:task_definition_delete_in_progress {td_arn}")

        def _current_dip_arns() -> list[str]:
            dip_arns = [
                td_arn
                for td_arn, _ in self._list_owned_task_definitions(
                    statuses=("DELETE_IN_PROGRESS",)
                )
            ]
            for td_arn in dip_arns:
                if td_arn not in recorded_dip:
                    recorded_dip.add(td_arn)
                    actions.append(f"ecs:task_definition_delete_in_progress {td_arn}")
            return dip_arns

        remaining_dip = _current_dip_arns()
        if remaining_dip and not invoked_in_lambda:
            drained_dip = self._wait_until(
                lambda: len(_current_dip_arns()) == 0,
                description="ECS task definitions DELETE_IN_PROGRESS completion",
            )
            if not drained_dip:
                still_dip = _current_dip_arns()
                if still_dip:
                    errors.append(
                        f"ecs:task_definitions still DELETE_IN_PROGRESS: {', '.join(still_dip)}"
                    )

    def _terminate_direct_ec2_instances(
        self, actions: list[str], errors: list[str]
    ) -> None:
        ec2 = self.client("ec2")
        direct_instances, _ = self._list_owned_ec2_instances()
        ids = [str(inst["InstanceId"]) for inst in direct_instances]
        if not ids:
            return
        try:
            ec2.terminate_instances(InstanceIds=ids)
            actions.append(f"ec2:terminate_instances {','.join(sorted(ids))}")
        except ClientError as exc:
            if not is_not_found(exc):
                errors.append(f"ec2:terminate_instances {ids}: {exc}")
            return

        terminated = self._wait_until(
            lambda: len(self._list_owned_ec2_instances()[0]) == 0,
            description="direct EC2 instance termination",
        )
        if not terminated:
            errors.append(f"ec2:direct instances did not terminate: {sorted(ids)}")

    def _empty_ecr_repositories(
        self, actions: list[str], errors: list[str], *, delete_repos: bool
    ) -> None:
        ecr = self.client("ecr")
        for repo in self._list_owned_ecr_repositories():
            name = str(repo["repositoryName"])
            try:
                images = _paginate_next_token(
                    ecr.list_images,
                    "imageIds",
                    token_param="nextToken",
                    response_token_key="nextToken",
                    repositoryName=name,
                )
            except ClientError as exc:
                if is_not_found(exc):
                    continue
                errors.append(f"ecr:list_images {name}: {exc}")
                continue
            for batch in _chunks(images, 100):
                try:
                    resp = ecr.batch_delete_image(repositoryName=name, imageIds=batch)
                    actions.append(f"ecr:batch_delete_image {name} ({len(batch)})")
                    for failure in resp.get("failures", []):
                        code = str(failure.get("failureCode", ""))
                        if code != "ImageNotFound":
                            errors.append(
                                f"ecr:batch_delete_image {name}: {code} {failure.get('failureReason', '')}"
                            )
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"ecr:batch_delete_image {name}: {exc}")
            if delete_repos:
                try:
                    ecr.delete_repository(repositoryName=name, force=True)
                    actions.append(f"ecr:delete_repository {name}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"ecr:delete_repository {name}: {exc}")

    def _empty_s3_bucket(
        self, bucket_name: str, actions: list[str], errors: list[str]
    ) -> None:
        s3 = self.client("s3")
        try:
            key_marker: str | None = None
            upload_id_marker: str | None = None
            while True:
                params: dict[str, Any] = {
                    "Bucket": bucket_name,
                    "ExpectedBucketOwner": self.account,
                }
                if key_marker is not None:
                    params["KeyMarker"] = key_marker
                if upload_id_marker is not None:
                    params["UploadIdMarker"] = upload_id_marker
                resp = s3.list_multipart_uploads(**params)
                for upload in resp.get("Uploads", []):
                    try:
                        s3.abort_multipart_upload(
                            Bucket=bucket_name,
                            Key=upload["Key"],
                            UploadId=upload["UploadId"],
                            ExpectedBucketOwner=self.account,
                        )
                        actions.append(
                            f"s3:abort_multipart_upload {bucket_name}/{upload['Key']}"
                        )
                    except ClientError as exc:
                        if not is_not_found(exc):
                            errors.append(
                                f"s3:abort_multipart_upload {bucket_name}: {exc}"
                            )
                if not resp.get("IsTruncated"):
                    break
                key_marker = resp.get("NextKeyMarker")
                upload_id_marker = resp.get("NextUploadIdMarker")
        except ClientError as exc:
            if is_not_found(exc):
                return
            errors.append(f"s3:list_multipart_uploads {bucket_name}: {exc}")

        try:
            key_marker = None
            version_marker: str | None = None
            while True:
                params = {
                    "Bucket": bucket_name,
                    "ExpectedBucketOwner": self.account,
                }
                if key_marker is not None:
                    params["KeyMarker"] = key_marker
                if version_marker is not None:
                    params["VersionIdMarker"] = version_marker
                resp = s3.list_object_versions(**params)
                to_delete: list[dict[str, str]] = []
                for item in resp.get("Versions", []):
                    entry = {"Key": str(item["Key"])}
                    if item.get("VersionId") is not None:
                        entry["VersionId"] = str(item["VersionId"])
                    to_delete.append(entry)
                for item in resp.get("DeleteMarkers", []):
                    entry = {"Key": str(item["Key"])}
                    if item.get("VersionId") is not None:
                        entry["VersionId"] = str(item["VersionId"])
                    to_delete.append(entry)
                for batch in _chunks(to_delete, 1000):
                    del_resp = s3.delete_objects(
                        Bucket=bucket_name,
                        Delete={"Objects": batch, "Quiet": True},
                        ExpectedBucketOwner=self.account,
                    )
                    actions.append(
                        f"s3:delete_object_versions {bucket_name} ({len(batch)})"
                    )
                    for err in del_resp.get("Errors", []):
                        errors.append(
                            f"s3:delete_objects {bucket_name}/{err.get('Key')}: {err.get('Code')}"
                        )
                if not resp.get("IsTruncated"):
                    break
                key_marker = resp.get("NextKeyMarker")
                version_marker = resp.get("NextVersionIdMarker")
        except ClientError as exc:
            if is_not_found(exc):
                return
            errors.append(f"s3:list_object_versions {bucket_name}: {exc}")

        try:
            continuation: str | None = None
            while True:
                params = {
                    "Bucket": bucket_name,
                    "ExpectedBucketOwner": self.account,
                }
                if continuation is not None:
                    params["ContinuationToken"] = continuation
                resp = s3.list_objects_v2(**params)
                contents = resp.get("Contents", [])
                if contents:
                    batch = [{"Key": str(obj["Key"])} for obj in contents]
                    for chunk in _chunks(batch, 1000):
                        del_resp = s3.delete_objects(
                            Bucket=bucket_name,
                            Delete={"Objects": chunk, "Quiet": True},
                            ExpectedBucketOwner=self.account,
                        )
                        actions.append(
                            f"s3:delete_objects {bucket_name} ({len(chunk)})"
                        )
                        for err in del_resp.get("Errors", []):
                            errors.append(
                                f"s3:delete_objects {bucket_name}/{err.get('Key')}: {err.get('Code')}"
                            )
                if not resp.get("IsTruncated"):
                    break
                continuation = resp.get("NextContinuationToken")
        except ClientError as exc:
            if not is_not_found(exc):
                errors.append(f"s3:list_objects_v2 {bucket_name}: {exc}")

    def _empty_all_owned_buckets(
        self, actions: list[str], errors: list[str], *, delete_buckets: bool
    ) -> None:
        s3 = self.client("s3")
        for bucket_name in self._list_owned_buckets():
            self._empty_s3_bucket(bucket_name, actions, errors)
            if delete_buckets:
                try:
                    s3.delete_bucket(
                        Bucket=bucket_name, ExpectedBucketOwner=self.account
                    )
                    actions.append(f"s3:delete_bucket {bucket_name}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"s3:delete_bucket {bucket_name}: {exc}")

    def _delete_detached_enis(
        self,
        actions: list[str],
        errors: list[str],
        *,
        include_host_reservations: bool = False,
    ) -> None:
        ec2 = self.client("ec2")
        enis = self._list_owned_network_resources()["network_interfaces"]
        for eni in enis:
            tags = tags_to_dict(eni.get("TagSet", []))
            if not include_host_reservations and is_host_reservation_eni(
                tags, self.run
            ):
                continue
            if eni.get("Status") != "available":
                continue
            eni_id = str(eni["NetworkInterfaceId"])
            try:
                ec2.delete_network_interface(NetworkInterfaceId=eni_id)
                actions.append(f"ec2:delete_network_interface {eni_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_network_interface {eni_id}: {exc}")

    def _delete_stack_and_wait(
        self, stack_name: str, actions: list[str], errors: list[str]
    ) -> bool:
        cfn = self.client("cloudformation")
        try:
            cfn.delete_stack(StackName=stack_name)
            actions.append(f"cloudformation:delete_stack {stack_name}")
        except ClientError as exc:
            if is_not_found(exc):
                return True
            errors.append(f"cloudformation:delete_stack {stack_name}: {exc}")
            return False

        final_status = {"value": ""}

        def is_done() -> bool:
            try:
                stacks = cfn.describe_stacks(StackName=stack_name).get("Stacks", [])
            except ClientError as exc:
                if is_not_found(exc):
                    final_status["value"] = "DELETE_COMPLETE"
                    return True
                raise
            if not stacks:
                final_status["value"] = "DELETE_COMPLETE"
                return True
            status = str(stacks[0].get("StackStatus", ""))
            final_status["value"] = status
            return status in ("DELETE_COMPLETE", "DELETE_FAILED")

        completed = self._wait_until(
            is_done, description=f"CloudFormation delete {stack_name}"
        )
        if not completed:
            errors.append(f"cloudformation:delete timeout for {stack_name}")
            return False
        return final_status["value"] != "DELETE_FAILED"

    def _delete_stack_wave(
        self,
        stack_names: list[str],
        actions: list[str],
        errors: list[str],
        *,
        include_host_reservations: bool = False,
    ) -> None:
        for stack_name in stack_names:
            ok = self._delete_stack_and_wait(stack_name, actions, errors)
            if ok:
                continue
            # Retry once after sweeping detached ENIs, ECR images, and S3 objects
            # that commonly block CloudFormation teardown on interrupted runs.
            self._delete_detached_enis(
                actions,
                errors,
                include_host_reservations=include_host_reservations,
            )
            self._empty_ecr_repositories(actions, errors, delete_repos=False)
            self._empty_all_owned_buckets(actions, errors, delete_buckets=False)
            retry_ok = self._delete_stack_and_wait(stack_name, actions, errors)
            if not retry_ok:
                errors.append(f"cloudformation:stack {stack_name} failed deletion")

    def _delete_workload_stacks(
        self, actions: list[str], errors: list[str], *, retain_managed: bool
    ) -> None:
        owned = self._list_owned_stacks(exclude_guard=True)
        names = {str(stack["StackName"]) for stack in owned}
        net_name = network_stack_name(self.run)
        names.discard(net_name)
        if retain_managed:
            names.discard(f"{self.run}-managed")

        wave1: list[str] = []
        for suffix in PRIMARY_WORKLOAD_SUFFIXES:
            candidate = f"{self.run}-{suffix}"
            if candidate in names:
                wave1.append(candidate)
                names.discard(candidate)
        wave2: list[str] = []
        for suffix in SECONDARY_WORKLOAD_SUFFIXES:
            candidate = f"{self.run}-{suffix}"
            if candidate in names:
                wave2.append(candidate)
                names.discard(candidate)
        extra_workloads = sorted(names)

        self._delete_detached_enis(
            actions, errors, include_host_reservations=False
        )
        self._delete_stack_wave(wave1 + extra_workloads, actions, errors)
        self._delete_stack_wave(wave2, actions, errors)

    def _schedule_owned_kms_deletions(
        self,
        actions: list[str],
        errors: list[str],
        *,
        rehearsal_only: bool = False,
        rehearsal_id: str | None = None,
    ) -> None:
        kms = self.client("kms")
        owned_keys, owned_aliases = self._list_owned_kms_keys_and_aliases(
            rehearsal_only=rehearsal_only, rehearsal_id=rehearsal_id
        )
        owned_key_ids = {str(meta["KeyId"]) for meta in owned_keys}
        for alias in owned_aliases:
            alias_name = str(alias["AliasName"])
            target_key_id = str(alias.get("TargetKeyId", ""))
            if not target_key_id or target_key_id not in owned_key_ids:
                continue
            try:
                kms.delete_alias(AliasName=alias_name)
                actions.append(f"kms:delete_alias {alias_name}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"kms:delete_alias {alias_name}: {exc}")

        for meta in owned_keys:
            key_id = str(meta["KeyId"])
            state = str(meta.get("KeyState", ""))
            if state == "PendingDeletion":
                continue
            if state == "Enabled":
                try:
                    kms.disable_key(KeyId=key_id)
                    actions.append(f"kms:disable_key {key_id}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"kms:disable_key {key_id}: {exc}")
                        continue
            try:
                resp = kms.schedule_key_deletion(
                    KeyId=key_id, PendingWindowInDays=KMS_PENDING_WINDOW_DAYS
                )
                deletion_date = _format_deletion_date(resp.get("DeletionDate", ""))
                actions.append(
                    f"kms:schedule_key_deletion {key_id} pending={KMS_PENDING_WINDOW_DAYS}d deletion_date={deletion_date}"
                )
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"kms:schedule_key_deletion {key_id}: {exc}")

    def _delete_non_guard_lambdas_schedules_logs_iam(
        self, actions: list[str], errors: list[str], *, retain_managed: bool
    ) -> None:
        lam = self.client("lambda")
        owned_lambdas, ambiguous_lambdas = self._inspect_run_lambdas(exclude_guard=True)
        for name, reason in ambiguous_lambdas:
            errors.append(
                f"lambda:refusing to delete function {name} with ambiguous ownership: {reason}"
            )
        for fn in owned_lambdas:
            name = str(fn["FunctionName"])
            try:
                lam.delete_function(FunctionName=name)
                actions.append(f"lambda:delete_function {name}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"lambda:delete_function {name}: {exc}")

        sched = self.client("scheduler")
        owned_schedules, ambiguous_schedules = self._inspect_run_schedules(
            exclude_guard=True
        )
        for name, reason in ambiguous_schedules:
            errors.append(
                f"scheduler:refusing to delete schedule {name} with ambiguous ownership: {reason}"
            )
        for item in owned_schedules:
            name = str(item["Name"])
            try:
                sched.delete_schedule(Name=name, GroupName=DEFAULT_SCHEDULE_GROUP)
                actions.append(f"scheduler:delete_schedule {name}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"scheduler:delete_schedule {name}: {exc}")

        logs = self.client("logs")
        for group in self._list_owned_log_groups(exclude_guard=True):
            name = str(group["logGroupName"])
            try:
                logs.delete_log_group(logGroupName=name)
                actions.append(f"logs:delete_log_group {name}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"logs:delete_log_group {name}: {exc}")

        if retain_managed:
            # The provider may still need its infrastructure role to finish retiring hosts.
            return

        iam = self.client("iam")
        roles, policies = self._list_owned_iam_roles_and_policies(exclude_guard=True)
        for role in roles:
            rname = str(role["RoleName"])
            try:
                for pname in _paginate_next_token(
                    iam.list_role_policies,
                    "PolicyNames",
                    token_param="Marker",
                    response_token_key="Marker",
                    RoleName=rname,
                ):
                    iam.delete_role_policy(RoleName=rname, PolicyName=pname)
                for attached in _paginate_next_token(
                    iam.list_attached_role_policies,
                    "AttachedPolicies",
                    token_param="Marker",
                    response_token_key="Marker",
                    RoleName=rname,
                ):
                    iam.detach_role_policy(
                        RoleName=rname, PolicyArn=attached["PolicyArn"]
                    )
                for profile in _paginate_next_token(
                    iam.list_instance_profiles_for_role,
                    "InstanceProfiles",
                    token_param="Marker",
                    response_token_key="Marker",
                    RoleName=rname,
                ):
                    profile_name = str(profile["InstanceProfileName"])
                    iam.remove_role_from_instance_profile(
                        InstanceProfileName=profile_name, RoleName=rname
                    )
                    if has_run_prefix(profile_name, self.run):
                        iam.delete_instance_profile(InstanceProfileName=profile_name)
                iam.delete_role(RoleName=rname)
                actions.append(f"iam:delete_role {rname}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"iam:delete_role {rname}: {exc}")

        for policy in policies:
            arn = str(policy["Arn"])
            try:
                versions = _paginate_next_token(
                    iam.list_policy_versions,
                    "Versions",
                    token_param="Marker",
                    response_token_key="Marker",
                    PolicyArn=arn,
                )
                for version in versions:
                    if not version.get("IsDefaultVersion"):
                        iam.delete_policy_version(
                            PolicyArn=arn, VersionId=version["VersionId"]
                        )
                iam.delete_policy(PolicyArn=arn)
                actions.append(f"iam:delete_policy {policy['PolicyName']}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"iam:delete_policy {policy['PolicyName']}: {exc}")

        cognito = self.client("cognito-idp")
        for pool in self._list_owned_cognito_pools():
            pool_id = str(pool["Id"])
            domain = str(pool.get("Domain", ""))
            if domain:
                try:
                    cognito.delete_user_pool_domain(
                        Domain=domain, UserPoolId=pool_id
                    )
                    actions.append(f"cognito-idp:delete_user_pool_domain {domain}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(
                            f"cognito-idp:delete_user_pool_domain {domain}: {exc}"
                        )
            try:
                cognito.delete_user_pool(UserPoolId=pool_id)
                actions.append(f"cognito-idp:delete_user_pool {pool_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"cognito-idp:delete_user_pool {pool_id}: {exc}")

        avp = self.client("verifiedpermissions")
        for store in self._list_owned_policy_stores():
            store_id = str(store["policyStoreId"])
            try:
                avp.delete_policy_store(policyStoreId=store_id)
                actions.append(f"verifiedpermissions:delete_policy_store {store_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(
                        f"verifiedpermissions:delete_policy_store {store_id}: {exc}"
                    )

    def _sweep_orphaned_network(
        self, actions: list[str], errors: list[str]
    ) -> None:
        ec2 = self.client("ec2")
        net = self._list_owned_network_resources()

        for nat in net["nat_gateways"]:
            nat_id = str(nat["NatGatewayId"])
            try:
                ec2.delete_nat_gateway(NatGatewayId=nat_id)
                actions.append(f"ec2:delete_nat_gateway {nat_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_nat_gateway {nat_id}: {exc}")
        if net["nat_gateways"]:
            deleted = self._wait_until(
                lambda: len(self._list_owned_network_resources()["nat_gateways"]) == 0,
                description="NAT gateway deletion",
            )
            if not deleted:
                errors.append("ec2:NAT gateways did not finish deleting")

        if net["vpc_endpoints"]:
            ep_ids = [str(ep["VpcEndpointId"]) for ep in net["vpc_endpoints"]]
            try:
                resp = ec2.delete_vpc_endpoints(VpcEndpointIds=ep_ids)
                actions.append(f"ec2:delete_vpc_endpoints {','.join(ep_ids)}")
                for item in resp.get("Unsuccessful", []):
                    err = item.get("Error", {})
                    if err.get("Code") not in NOT_FOUND_ERROR_CODES:
                        errors.append(
                            f"ec2:delete_vpc_endpoints {item.get('ResourceId')}: {err.get('Code')} {err.get('Message', '')}"
                        )
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_vpc_endpoints {ep_ids}: {exc}")

        for eni in self._list_owned_network_resources()["network_interfaces"]:
            if eni.get("Status") != "available":
                continue
            eni_id = str(eni["NetworkInterfaceId"])
            try:
                ec2.delete_network_interface(NetworkInterfaceId=eni_id)
                actions.append(f"ec2:delete_network_interface {eni_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_network_interface {eni_id}: {exc}")

        for eip in self._list_owned_network_resources()["addresses"]:
            alloc_id = str(eip["AllocationId"])
            assoc_id = eip.get("AssociationId")
            if assoc_id:
                try:
                    ec2.disassociate_address(AssociationId=str(assoc_id))
                    actions.append(f"ec2:disassociate_address {assoc_id}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"ec2:disassociate_address {assoc_id}: {exc}")
            try:
                ec2.release_address(AllocationId=alloc_id)
                actions.append(f"ec2:release_address {alloc_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:release_address {alloc_id}: {exc}")

        for igw in self._list_owned_network_resources()["internet_gateways"]:
            igw_id = str(igw["InternetGatewayId"])
            for attachment in igw.get("Attachments", []):
                vpc_id = attachment.get("VpcId")
                if vpc_id:
                    try:
                        ec2.detach_internet_gateway(
                            InternetGatewayId=igw_id, VpcId=str(vpc_id)
                        )
                        actions.append(
                            f"ec2:detach_internet_gateway {igw_id} {vpc_id}"
                        )
                    except ClientError as exc:
                        if not is_not_found(exc):
                            errors.append(
                                f"ec2:detach_internet_gateway {igw_id}: {exc}"
                            )
            try:
                ec2.delete_internet_gateway(InternetGatewayId=igw_id)
                actions.append(f"ec2:delete_internet_gateway {igw_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_internet_gateway {igw_id}: {exc}")

        for rt in self._list_owned_network_resources()["route_tables"]:
            rt_id = str(rt["RouteTableId"])
            for assoc in rt.get("Associations", []):
                if assoc.get("Main"):
                    continue
                assoc_id = assoc.get("RouteTableAssociationId")
                if assoc_id:
                    try:
                        ec2.disassociate_route_table(AssociationId=str(assoc_id))
                        actions.append(f"ec2:disassociate_route_table {assoc_id}")
                    except ClientError as exc:
                        if not is_not_found(exc):
                            errors.append(
                                f"ec2:disassociate_route_table {assoc_id}: {exc}"
                            )
            try:
                ec2.delete_route_table(RouteTableId=rt_id)
                actions.append(f"ec2:delete_route_table {rt_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_route_table {rt_id}: {exc}")

        for subnet in self._list_owned_network_resources()["subnets"]:
            subnet_id = str(subnet["SubnetId"])
            try:
                ec2.delete_subnet(SubnetId=subnet_id)
                actions.append(f"ec2:delete_subnet {subnet_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_subnet {subnet_id}: {exc}")

        owned_sgs = self._list_owned_network_resources()["security_groups"]
        for sg in owned_sgs:
            sg_id = str(sg["GroupId"])
            if sg.get("IpPermissions"):
                try:
                    ec2.revoke_security_group_ingress(
                        GroupId=sg_id, IpPermissions=sg["IpPermissions"]
                    )
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(
                            f"ec2:revoke_security_group_ingress {sg_id}: {exc}"
                        )
            sg_ref_egress = [
                perm
                for perm in sg.get("IpPermissionsEgress", [])
                if perm.get("UserIdGroupPairs")
            ]
            if sg_ref_egress:
                try:
                    ec2.revoke_security_group_egress(
                        GroupId=sg_id, IpPermissions=sg_ref_egress
                    )
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(
                            f"ec2:revoke_security_group_egress {sg_id}: {exc}"
                        )
        for sg in owned_sgs:
            sg_id = str(sg["GroupId"])
            try:
                ec2.delete_security_group(GroupId=sg_id)
                actions.append(f"ec2:delete_security_group {sg_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_security_group {sg_id}: {exc}")

        for vpc in self._list_owned_network_resources()["vpcs"]:
            vpc_id = str(vpc["VpcId"])
            try:
                ec2.delete_vpc(VpcId=vpc_id)
                actions.append(f"ec2:delete_vpc {vpc_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_vpc {vpc_id}: {exc}")

        for lt in self._list_owned_network_resources()["launch_templates"]:
            lt_id = str(lt["LaunchTemplateId"])
            try:
                ec2.delete_launch_template(LaunchTemplateId=lt_id)
                actions.append(f"ec2:delete_launch_template {lt_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_launch_template {lt_id}: {exc}")

        for kp in self._list_owned_network_resources()["key_pairs"]:
            kp_name = str(kp["KeyName"])
            try:
                ec2.delete_key_pair(KeyName=kp_name)
                actions.append(f"ec2:delete_key_pair {kp_name}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_key_pair {kp_name}: {exc}")

    def _delete_network_and_storage(
        self, actions: list[str], errors: list[str]
    ) -> None:
        self._empty_all_owned_buckets(actions, errors, delete_buckets=False)
        net_stack = network_stack_name(self.run)
        existing_names = {
            str(s["StackName"])
            for s in self._list_owned_stacks(exclude_guard=True)
        }
        if existing_names - {net_stack} or errors:
            errors.append("refusing network removal until workload cleanup completes")
            return
        if net_stack in existing_names:
            self._delete_stack_wave(
                [net_stack], actions, errors, include_host_reservations=True
            )
        self._empty_all_owned_buckets(actions, errors, delete_buckets=True)
        self._sweep_orphaned_network(actions, errors)

    def _remove_guard_resources(
        self,
        actions: list[str],
        errors: list[str],
        *,
        invoked_in_lambda: bool,
    ) -> None:
        cleanup_role_status, _, _ = self.inspect_guard_role_ownership(
            cleanup_role_name(self.run)
        )
        scheduler_role_status, _, _ = self.inspect_guard_role_ownership(
            scheduler_role_name(self.run)
        )
        if "ambiguous" in (cleanup_role_status, scheduler_role_status):
            errors.append("iam:ambiguous guard role ownership, retaining guard stack")
            return
        lambda_status, _, lambda_reason = self.inspect_cleanup_lambda_ownership(
            cleanup_role_status=cleanup_role_status
        )

        sched = self.client("scheduler")
        for sname, expected_reason in (
            (rehearsal_schedule_name(self.run), "rehearsal"),
            (expiry_schedule_name(self.run), "expiry"),
        ):
            status, _, reason = self.inspect_schedule_ownership(
                sname,
                expected_reason=expected_reason,
                lambda_status=lambda_status,
                scheduler_role_status=scheduler_role_status,
            )
            if status in ("missing", "foreign"):
                continue
            if status != "owned":
                errors.append(
                    f"scheduler:refusing to delete guard schedule {sname}: {reason}"
                )
                continue
            try:
                sched.delete_schedule(Name=sname, GroupName=DEFAULT_SCHEDULE_GROUP)
                actions.append(f"scheduler:delete_schedule {sname}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"scheduler:delete_schedule {sname}: {exc}")

        lam = self.client("lambda")
        fn_name = cleanup_lambda_name(self.run)
        if lambda_status == "owned":
            try:
                lam.delete_function(FunctionName=fn_name)
                actions.append(f"lambda:delete_function {fn_name}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"lambda:delete_function {fn_name}: {exc}")
        elif lambda_status == "ambiguous":
            errors.append(
                f"lambda:refusing to delete cleanup function {fn_name}: {lambda_reason}"
            )

        gstack = guard_stack_name(self.run)
        existing_guard_stacks = [
            s
            for s in self._list_owned_stacks(exclude_guard=False)
            if str(s["StackName"]) == gstack
        ]
        if existing_guard_stacks:
            gtags = tags_to_dict(existing_guard_stacks[0].get("Tags", []))
            if (
                MANAGED_BY_TAG_KEY in gtags
                and gtags.get(MANAGED_BY_TAG_KEY) != MANAGED_BY_TAG_VALUE
            ):
                errors.append(
                    f"cloudformation:refusing to delete guard stack {gstack} with conflicting {MANAGED_BY_TAG_KEY}={gtags.get(MANAGED_BY_TAG_KEY)!r}"
                )
            elif not invoked_in_lambda and not errors:
                self._delete_stack_wave([gstack], actions, errors)

        if not invoked_in_lambda:
            logs = self.client("logs")
            lg_name = cleanup_log_group_name(self.run)
            for group in self._list_owned_log_groups(exclude_guard=False):
                if str(group["logGroupName"]) == lg_name:
                    try:
                        logs.delete_log_group(logGroupName=lg_name)
                        actions.append(f"logs:delete_log_group {lg_name}")
                    except ClientError as exc:
                        if not is_not_found(exc):
                            errors.append(f"logs:delete_log_group {lg_name}: {exc}")

    def cleanup_rehearsal(
        self,
        *,
        rehearsal_id: str,
        invoked_in_lambda: bool = False,
    ) -> CleanupReport:
        """Clean ONLY resources tagged for the specific rehearsal; never touch active workloads."""
        identity = self.verify()
        validate_rehearsal_id(rehearsal_id)
        actions: list[str] = []
        errors: list[str] = []

        s3 = self.client("s3")
        ec2 = self.client("ec2")

        for bucket_name in self._list_owned_buckets(
            rehearsal_only=True, rehearsal_id=rehearsal_id
        ):
            self._empty_s3_bucket(bucket_name, actions, errors)

        def delete_rehearsal_enis() -> None:
            for eni in self._list_rehearsal_network_resources(
                rehearsal_id=rehearsal_id
            )["network_interfaces"]:
                if eni.get("Status") != "available":
                    continue
                eni_id = str(eni["NetworkInterfaceId"])
                try:
                    ec2.delete_network_interface(NetworkInterfaceId=eni_id)
                    actions.append(f"ec2:delete_network_interface {eni_id}")
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(f"ec2:delete_network_interface {eni_id}: {exc}")

        delete_rehearsal_enis()

        for stack in self._list_rehearsal_stacks(rehearsal_id=rehearsal_id):
            sname = str(stack["StackName"])
            ok = self._delete_stack_and_wait(sname, actions, errors)
            if not ok:
                delete_rehearsal_enis()
                for bucket_name in self._list_owned_buckets(
                    rehearsal_only=True, rehearsal_id=rehearsal_id
                ):
                    self._empty_s3_bucket(bucket_name, actions, errors)
                retry_ok = self._delete_stack_and_wait(sname, actions, errors)
                if not retry_ok:
                    errors.append(f"cloudformation:stack {sname} failed deletion")

        for bucket_name in self._list_owned_buckets(
            rehearsal_only=True, rehearsal_id=rehearsal_id
        ):
            self._empty_s3_bucket(bucket_name, actions, errors)
            try:
                s3.delete_bucket(Bucket=bucket_name, ExpectedBucketOwner=self.account)
                actions.append(f"s3:delete_bucket {bucket_name}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"s3:delete_bucket {bucket_name}: {exc}")

        delete_rehearsal_enis()
        rehearsal_net = self._list_rehearsal_network_resources(
            rehearsal_id=rehearsal_id
        )
        for subnet in rehearsal_net["subnets"]:
            subnet_id = str(subnet["SubnetId"])
            try:
                ec2.delete_subnet(SubnetId=subnet_id)
                actions.append(f"ec2:delete_subnet {subnet_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_subnet {subnet_id}: {exc}")

        rehearsal_sgs = self._list_rehearsal_network_resources(
            rehearsal_id=rehearsal_id
        )["security_groups"]
        for sg in rehearsal_sgs:
            sg_id = str(sg["GroupId"])
            if sg.get("IpPermissions"):
                try:
                    ec2.revoke_security_group_ingress(
                        GroupId=sg_id, IpPermissions=sg["IpPermissions"]
                    )
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(
                            f"ec2:revoke_security_group_ingress {sg_id}: {exc}"
                        )
            sg_ref_egress = [
                perm
                for perm in sg.get("IpPermissionsEgress", [])
                if perm.get("UserIdGroupPairs")
            ]
            if sg_ref_egress:
                try:
                    ec2.revoke_security_group_egress(
                        GroupId=sg_id, IpPermissions=sg_ref_egress
                    )
                except ClientError as exc:
                    if not is_not_found(exc):
                        errors.append(
                            f"ec2:revoke_security_group_egress {sg_id}: {exc}"
                        )
        for sg in rehearsal_sgs:
            sg_id = str(sg["GroupId"])
            try:
                ec2.delete_security_group(GroupId=sg_id)
                actions.append(f"ec2:delete_security_group {sg_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_security_group {sg_id}: {exc}")

        for vpc in self._list_rehearsal_network_resources(rehearsal_id=rehearsal_id)[
            "vpcs"
        ]:
            vpc_id = str(vpc["VpcId"])
            try:
                ec2.delete_vpc(VpcId=vpc_id)
                actions.append(f"ec2:delete_vpc {vpc_id}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"ec2:delete_vpc {vpc_id}: {exc}")

        self._schedule_owned_kms_deletions(
            actions, errors, rehearsal_only=True, rehearsal_id=rehearsal_id
        )

        rsched = rehearsal_schedule_name(self.run)
        sched_status, _, _ = self.inspect_schedule_ownership(
            rsched,
            expected_reason="rehearsal",
            expected_rehearsal_id=rehearsal_id,
        )
        if sched_status == "owned":
            sched = self.client("scheduler")
            try:
                sched.delete_schedule(Name=rsched, GroupName=DEFAULT_SCHEDULE_GROUP)
                actions.append(f"scheduler:delete_schedule {rsched}")
            except ClientError as exc:
                if not is_not_found(exc):
                    errors.append(f"scheduler:delete_schedule {rsched}: {exc}")

        inventory = self.collect_rehearsal_inventory(rehearsal_id=rehearsal_id)
        report = CleanupReport(
            run=self.run,
            account=self.account,
            region=REGION,
            verified_account=identity.account,
            keep_guard=True,
            guard_removed=False,
            actions=tuple(actions),
            errors=tuple(errors),
            inventory=inventory,
        )
        if not report.is_clean:
            raise ResidualResourcesError(_format_residual_error(report), report)
        return report

    def cleanup(
        self,
        *,
        keep_guard: bool = False,
        invoked_in_lambda: bool = False,
    ) -> CleanupReport:
        identity = self.verify()
        actions: list[str] = []
        errors: list[str] = []

        self._drain_and_delete_ecs(actions, errors)
        retain_managed = bool(errors)
        self._terminate_direct_ec2_instances(actions, errors)

        self._empty_ecr_repositories(actions, errors, delete_repos=False)
        self._empty_all_owned_buckets(actions, errors, delete_buckets=False)

        self._delete_workload_stacks(actions, errors, retain_managed=retain_managed)

        if not retain_managed:
            self._empty_ecr_repositories(actions, errors, delete_repos=True)
        self._terminate_direct_ec2_instances(actions, errors)
        self._delete_non_guard_lambdas_schedules_logs_iam(actions, errors, retain_managed=retain_managed)
        self._schedule_owned_kms_deletions(actions, errors)

        # Keep the 9 host-subnet reservation ENIs until after ECS and <run>-managed delete (AWS-01).
        self._delete_network_and_storage(actions, errors)
        self._retire_task_definitions(actions, errors, invoked_in_lambda=invoked_in_lambda)

        pre_guard_inventory = self.collect_inventory(exclude_guard=True)
        if keep_guard:
            report = CleanupReport(
                run=self.run,
                account=self.account,
                region=REGION,
                verified_account=identity.account,
                keep_guard=True,
                guard_removed=False,
                actions=tuple(actions),
                errors=tuple(errors),
                inventory=pre_guard_inventory,
            )
            if not report.is_clean:
                raise ResidualResourcesError(
                    _format_residual_error(report), report
                )
            return report

        if not pre_guard_inventory.is_clean or errors:
            report = CleanupReport(
                run=self.run,
                account=self.account,
                region=REGION,
                verified_account=identity.account,
                keep_guard=False,
                guard_removed=False,
                actions=tuple(actions),
                errors=tuple(errors),
                inventory=pre_guard_inventory,
            )
            raise ResidualResourcesError(
                f"Keeping expiry guard armed because non-guard cleanup is unclean: {_format_residual_error(report)}",
                report,
            )

        self._remove_guard_resources(
            actions, errors, invoked_in_lambda=invoked_in_lambda
        )
        final_inventory = (
            pre_guard_inventory
            if invoked_in_lambda
            else self.collect_inventory(exclude_guard=False)
        )
        guard_removed = not invoked_in_lambda and not errors and final_inventory.is_clean
        report = CleanupReport(
            run=self.run,
            account=self.account,
            region=REGION,
            verified_account=identity.account,
            keep_guard=False,
            guard_removed=guard_removed,
            actions=tuple(actions),
            errors=tuple(errors),
            inventory=final_inventory,
        )
        if not report.is_clean:
            raise ResidualResourcesError(_format_residual_error(report), report)
        return report


def _format_residual_error(report: CleanupReport) -> str:
    parts: list[str] = []
    if report.errors:
        parts.append(f"{len(report.errors)} error(s): {'; '.join(report.errors[:5])}")
    if report.residual:
        items = [
            f"{r.service}:{r.kind}:{r.identifier}({r.state})" if r.state else f"{r.service}:{r.kind}:{r.identifier}"
            for r in report.residual[:10]
        ]
        parts.append(f"{len(report.residual)} residual resource(s): {', '.join(items)}")
    if report.pending_deletions:
        parts.append(
            f"{len(report.pending_deletions)} KMS key(s) pending deletion"
        )
    return " | ".join(parts) or "cleanup verification failed"


def run_cleanup(
    session: boto3.Session,
    run: str,
    account: str,
    *,
    keep_guard: bool = False,
    invoked_in_lambda: bool = False,
    poll_interval_seconds: float = DEFAULT_POLL_INTERVAL_SECONDS,
    wait_timeout_seconds: float = DEFAULT_WAIT_TIMEOUT_SECONDS,
    clock: Callable[[], datetime] | None = None,
    sleep: Callable[[float], None] | None = None,
) -> CleanupReport:
    cleaner = RunCleaner(
        session,
        run,
        account,
        poll_interval_seconds=poll_interval_seconds,
        wait_timeout_seconds=wait_timeout_seconds,
        clock=clock,
        sleep=sleep,
    )
    return cleaner.cleanup(
        keep_guard=keep_guard, invoked_in_lambda=invoked_in_lambda
    )


def run_rehearsal_cleanup(
    session: boto3.Session,
    run: str,
    account: str,
    *,
    rehearsal_id: str,
    invoked_in_lambda: bool = False,
    poll_interval_seconds: float = DEFAULT_POLL_INTERVAL_SECONDS,
    wait_timeout_seconds: float = DEFAULT_WAIT_TIMEOUT_SECONDS,
    clock: Callable[[], datetime] | None = None,
    sleep: Callable[[float], None] | None = None,
) -> CleanupReport:
    cleaner = RunCleaner(
        session,
        run,
        account,
        poll_interval_seconds=poll_interval_seconds,
        wait_timeout_seconds=wait_timeout_seconds,
        clock=clock,
        sleep=sleep,
    )
    return cleaner.cleanup_rehearsal(
        rehearsal_id=rehearsal_id, invoked_in_lambda=invoked_in_lambda
    )


def collect_inventory(
    session: boto3.Session,
    run: str,
    account: str,
    *,
    exclude_guard: bool = False,
    clock: Callable[[], datetime] | None = None,
) -> InventoryReport:
    cleaner = RunCleaner(session, run, account, clock=clock)
    return cleaner.collect_inventory(exclude_guard=exclude_guard)


def retire_reservation(ecs, run, account, arn):
    prefix = f"arn:aws:ecs:{REGION}:{account}:"
    if not isinstance(arn, str) or not re.fullmatch(
        re.escape(f"{prefix}task/{run}/") + "[0-9a-f]{32}", arn
    ):
        raise GuardError("invalid reservation ARN")
    result = ecs.describe_tasks(cluster=run, tasks=[arn], include=["TAGS"])
    if result.get("failures") or len(result.get("tasks", [])) != 1:
        raise GuardError("missing reservation")
    task = result["tasks"][0]
    tags = tags_to_dict(task.get("tags", []))
    if not (
        task.get("taskArn") == arn
        and task.get("clusterArn") == prefix + "cluster/" + run
        and task.get("startedBy") == run
        and task.get("group") == run + ":reserve"
        and tags.get("RunId") == run
        and tags.get("Role") == "reservation"
        and re.fullmatch(
            re.escape(f"{prefix}task-definition/{run}-reserve:") + "[0-9]+",
            task.get("taskDefinitionArn", ""),
        )
    ):
        raise GuardError("unowned reservation")
    if task.get("desiredStatus") != "STOPPED":
        ecs.stop_task(cluster=run, task=arn, reason="reservation cleanup rehearsal")
    return {"retired": arn}


def lambda_handler(
    event: dict[str, Any] | None,
    context: Any,
    *,
    session: boto3.Session | None = None,
    poll_interval_seconds: float = DEFAULT_POLL_INTERVAL_SECONDS,
    wait_timeout_seconds: float = 780.0,
    clock: Callable[[], datetime] | None = None,
    sleep: Callable[[float], None] | None = None,
) -> dict[str, Any]:
    env_run = os.environ.get("RUN_ID", "")
    env_account = os.environ.get("EXPECTED_ACCOUNT", "")
    env_region = os.environ.get("EXPECTED_REGION", "")
    env_deadline_raw = os.environ.get("DEADLINE_UTC", "")
    auth_secret = validate_event_auth_secret(os.environ.get(EVENT_AUTH_SECRET_ENV, ""))

    run = validate_run_id(env_run)
    account = validate_account_id(env_account)
    if env_region != REGION:
        raise AccountVerificationError(
            f"Lambda EXPECTED_REGION must be {REGION!r}, got {env_region!r}."
        )
    env_deadline = parse_utc(env_deadline_raw, field_name="DEADLINE_UTC")

    if not isinstance(event, dict):
        raise GuardStateError("Lambda event must be a JSON object.")
    payload = event

    event_run = payload.get("run")
    if event_run != run:
        raise GuardError(
            f"Event run {event_run!r} does not match pinned RUN_ID {run!r}."
        )
    event_account = payload.get("account")
    if event_account != account:
        raise AccountVerificationError(
            f"Event account {event_account!r} does not match pinned EXPECTED_ACCOUNT {account!r}."
        )
    event_region = payload.get("region")
    if event_region != REGION:
        raise AccountVerificationError(
            f"Event region {event_region!r} does not match pinned region {REGION!r}."
        )
    if not verify_event_auth_mac(auth_secret, payload):
        raise GuardStateError(
            "Event authentication failed: missing or invalid auth_mac."
        )

    reason = payload.get("reason")
    keep_guard = payload.get("keep_guard")
    if not isinstance(keep_guard, bool):
        raise GuardStateError(
            f"Event keep_guard must be a boolean, got {keep_guard!r}."
        )

    now = (clock or utc_now)()
    if now.tzinfo is None:
        now = now.replace(tzinfo=UTC)
    else:
        now = now.astimezone(UTC)

    boto_session = session or boto3.Session(region_name=REGION)
    if reason == "reservation":
        not_after = parse_utc(payload.get("not_after_utc"), field_name="not_after_utc")
        if not keep_guard or now >= min(not_after, env_deadline):
            raise GuardStateError("Invalid or expired reservation rehearsal")
        verify_account(boto_session, account)
        return retire_reservation(
            boto_session.client("ecs", region_name=REGION), run, account, payload.get("task")
        )

    if reason == "expiry":
        if keep_guard is not False:
            raise GuardStateError("Expiry event must set keep_guard=False.")
        event_deadline_raw = payload.get("deadline_utc")
        if event_deadline_raw != env_deadline_raw:
            raise GuardStateError(
                f"Event deadline_utc {event_deadline_raw!r} does not match pinned DEADLINE_UTC {env_deadline_raw!r}."
            )
        if now < env_deadline:
            raise GuardStateError(
                f"Refusing premature expiry cleanup before {env_deadline_raw} (now={format_utc(now)})."
            )
        report = run_cleanup(
            boto_session,
            run,
            account,
            keep_guard=False,
            invoked_in_lambda=True,
            poll_interval_seconds=poll_interval_seconds,
            wait_timeout_seconds=wait_timeout_seconds,
            clock=clock,
            sleep=sleep,
        )
        return report.to_dict()

    if reason == "rehearsal":
        if keep_guard is not True:
            raise GuardStateError("Rehearsal event must set keep_guard=True.")
        rehearsal_id = validate_rehearsal_id(payload.get("rehearsal_id"))
        not_after_raw = payload.get("not_after_utc")
        not_after = parse_utc(not_after_raw, field_name="not_after_utc")
        if now > not_after:
            raise GuardStateError(
                f"Refusing expired rehearsal event {rehearsal_id} after {not_after_raw} (now={format_utc(now)})."
            )
        # Exercise the deployed SDK and discovery permissions before deleting the rehearsal markers.
        collect_inventory(boto_session, run, account, exclude_guard=True)
        report = run_rehearsal_cleanup(
            boto_session,
            run,
            account,
            rehearsal_id=rehearsal_id,
            invoked_in_lambda=True,
            poll_interval_seconds=poll_interval_seconds,
            wait_timeout_seconds=wait_timeout_seconds,
            clock=clock,
            sleep=sleep,
        )
        return report.to_dict()

    raise GuardStateError(
        f"Unsupported cleanup event reason {reason!r}; expected 'expiry', 'reservation' or 'rehearsal'."
    )


def main(
    argv: list[str] | None = None, *, session: boto3.Session | None = None
) -> int:
    parser = argparse.ArgumentParser(
        description="Run-scoped AWS cleanup and residue inventory for SPEC-0149."
    )
    parser.add_argument("--run", required=True, help="Run ID (rzm-<12 lower hex>).")
    parser.add_argument(
        "--account", required=True, help="Verified 12-digit AWS account ID."
    )
    parser.add_argument(
        "--inventory-only",
        action="store_true",
        help="Enumerate owned residual resources and pending KMS deletions without mutating.",
    )
    parser.add_argument(
        "--keep-guard",
        action="store_true",
        help="Leave the expiry cleanup Lambda and EventBridge schedule installed.",
    )
    args = parser.parse_args(argv)

    boto_session = session or boto3.Session(region_name=REGION)
    try:
        if args.inventory_only:
            inv = collect_inventory(boto_session, args.run, args.account)
            print(json.dumps(inv.to_dict(), indent=2, sort_keys=True))
            return 0 if inv.is_clean else 1
        report = run_cleanup(
            boto_session, args.run, args.account, keep_guard=args.keep_guard
        )
        print(json.dumps(report.to_dict(), indent=2, sort_keys=True))
        return 0
    except ResidualResourcesError as exc:
        print(json.dumps(exc.report.to_dict(), indent=2, sort_keys=True))
        print(f"ERROR: {exc}", file=sys.stderr)
        return 1
    except GuardError as exc:
        print(f"ERROR: {exc}", file=sys.stderr)
        return 2


if __name__ == "__main__":
    raise SystemExit(main())
