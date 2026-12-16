"""Temporary AWS infrastructure safety guard for Rhizome SPEC-0149 trials.

Provides Guard(session, run, account) with independent EventBridge-scheduled
expiry cleanup, partial-failure rehearsal, AWS-01 capacity-capped private
networking, and idempotent dependency-ordered teardown with residue inventory.
"""

from __future__ import annotations

import importlib.util
import io
import json
import re
import secrets
import sys
import time
import zipfile
from collections.abc import Callable, Sequence
from dataclasses import dataclass
from datetime import UTC, datetime, timedelta
from pathlib import Path
from types import ModuleType
from typing import Any, Self

import boto3
from botocore.exceptions import ClientError

ASSETS_DIR = Path(__file__).resolve().parent / "guard_assets"
_CLEANUP_MODULE_NAME = "rhizome_cloudproto_aws_cleanup_lambda"


def _load_cleanup_module() -> ModuleType:
    existing = sys.modules.get(_CLEANUP_MODULE_NAME)
    if existing is not None:
        return existing
    path = ASSETS_DIR / "cleanup_lambda.py"
    spec = importlib.util.spec_from_file_location(_CLEANUP_MODULE_NAME, path)
    if spec is None or spec.loader is None:
        raise ImportError(f"Cannot load cleanup engine from {path}")
    module = importlib.util.module_from_spec(spec)
    sys.modules[_CLEANUP_MODULE_NAME] = module
    spec.loader.exec_module(module)
    return module


_cleanup = _load_cleanup_module()

REGION: str = _cleanup.REGION
DEFAULT_SCHEDULE_GROUP: str = _cleanup.DEFAULT_SCHEDULE_GROUP
RUN_TAG_KEY: str = _cleanup.RUN_TAG_KEY
MANAGED_BY_TAG_KEY: str = _cleanup.MANAGED_BY_TAG_KEY
MANAGED_BY_TAG_VALUE: str = _cleanup.MANAGED_BY_TAG_VALUE
EXPIRES_AT_TAG_KEY: str = _cleanup.EXPIRES_AT_TAG_KEY
PURPOSE_TAG_KEY: str = _cleanup.PURPOSE_TAG_KEY
REHEARSAL_ID_TAG_KEY: str = _cleanup.REHEARSAL_ID_TAG_KEY
HOST_RESERVE_PURPOSE: str = _cleanup.HOST_RESERVE_PURPOSE
REHEARSAL_PURPOSE: str = _cleanup.REHEARSAL_PURPOSE
EVENT_AUTH_SECRET_ENV: str = _cleanup.EVENT_AUTH_SECRET_ENV
KMS_PENDING_WINDOW_DAYS: int = _cleanup.KMS_PENDING_WINDOW_DAYS

MAX_TTL_SECONDS = 7200
MIN_TTL_SECONDS = 60
HOST_SUBNET_CIDR = "10.99.0.0/28"
TASK_SUBNET_CIDR = "10.99.1.0/24"
PUBLIC_SUBNET_CIDR = "10.99.2.0/28"
VPC_CIDR = "10.99.0.0/22"
HOST_SUBNET_RESERVED_IPS = 9
HOST_SUBNET_FREE_IPS = 2
NETWORK_KEYS = ("HostSubnet", "TaskSubnet", "SecurityGroup", "VpcId")
DEFAULT_SERVICE_LINKED_ROLES = ("AWSServiceRoleForECS",)
AZ_RE = re.compile(r"\Aus-east-1[a-z]\Z")

GuardError = _cleanup.GuardError
AccountVerificationError = _cleanup.AccountVerificationError
GuardStateError = _cleanup.GuardStateError
PrerequisiteError = _cleanup.PrerequisiteError
NetworkInvariantError = _cleanup.NetworkInvariantError
RehearsalError = _cleanup.RehearsalError
ResidualResourcesError = _cleanup.ResidualResourcesError

CallerIdentity = _cleanup.CallerIdentity
ResidualResource = _cleanup.ResidualResource
PendingDeletion = _cleanup.PendingDeletion
InventoryReport = _cleanup.InventoryReport
CleanupReport = _cleanup.CleanupReport
RunCleaner = _cleanup.RunCleaner

validate_run_id = _cleanup.validate_run_id
validate_account_id = _cleanup.validate_account_id
validate_session = _cleanup.validate_session
verify_account = _cleanup.verify_account
collect_inventory = _cleanup.collect_inventory
run_cleanup = _cleanup.run_cleanup
run_rehearsal_cleanup = _cleanup.run_rehearsal_cleanup
format_utc = _cleanup.format_utc
parse_utc = _cleanup.parse_utc
utc_now = _cleanup.utc_now
sign_event_payload = _cleanup.sign_event_payload
verify_event_auth_mac = _cleanup.verify_event_auth_mac
validate_event_auth_secret = _cleanup.validate_event_auth_secret


@dataclass(frozen=True)
class GuardInstallation:
    run: str
    account: str
    region: str
    stack_name: str
    lambda_name: str
    lambda_arn: str
    schedule_name: str
    schedule_expression: str
    deadline_utc: str
    cleanup_role_arn: str
    scheduler_role_arn: str
    boundary_arn: str
    log_group_name: str


@dataclass(frozen=True)
class NetworkDetails:
    stack_name: str
    availability_zone: str
    vpc_cidr: str
    host_subnet_cidr: str
    task_subnet_cidr: str
    public_subnet_id: str
    nat_gateway_id: str
    nat_eip_allocation_id: str
    s3_endpoint_id: str
    reserved_eni_ids: tuple[str, ...]
    host_subnet_free_ips: int


@dataclass(frozen=True)
class CreatedInfrastructure:
    bucket: str
    network: dict[str, str]
    details: NetworkDetails


@dataclass(frozen=True)
class RehearsalReport:
    run: str
    account: str
    region: str
    rehearsal_stack: str
    rehearsal_bucket: str
    rehearsal_key_id: str
    rehearsal_eni_id: str
    rehearsal_schedule: str
    first_inventory: InventoryReport
    repeat_cleanup: CleanupReport
    guard_still_armed: bool

    @property
    def pending_deletions(self) -> tuple[PendingDeletion, ...]:
        return self.repeat_cleanup.pending_deletions


def load_asset_text(filename: str) -> str:
    return (ASSETS_DIR / filename).read_text(encoding="utf-8")


def package_cleanup_lambda() -> bytes:
    """Build a deterministic zip archive containing cleanup_lambda.py."""
    source = (ASSETS_DIR / "cleanup_lambda.py").read_bytes()
    buf = io.BytesIO()
    with zipfile.ZipFile(buf, mode="w", compression=zipfile.ZIP_DEFLATED) as zf:
        info = zipfile.ZipInfo(
            filename="cleanup_lambda.py",
            date_time=(2026, 1, 1, 0, 0, 0),
        )
        info.external_attr = 0o100644 << 16
        zf.writestr(info, source)
    return buf.getvalue()


def _scheduler_at_expression(dt: datetime) -> str:
    if dt.tzinfo is None:
        dt = dt.replace(tzinfo=UTC)
    return f"at({dt.astimezone(UTC).strftime('%Y-%m-%dT%H:%M:%S')})"


def _is_role_propagation_error(exc: ClientError) -> bool:
    code = _cleanup.error_code(exc)
    msg = _cleanup.error_message(exc).lower()
    if code in ("InvalidParameterValueException", "ValidationException"):
        return (
            "cannot be assumed" in msg
            or "role" in msg
            and ("assume" in msg or "valid" in msg or "permission" in msg)
        )
    return False


class Guard:
    """Run-scoped AWS safety guard for SPEC-0149 temporary infrastructure."""

    def __init__(
        self,
        session: boto3.Session,
        run: str,
        account: str,
        *,
        ttl_seconds: int = MAX_TTL_SECONDS,
        availability_zone: str | None = None,
        rehearsal_delay_seconds: int = 60,
        poll_interval_seconds: float = _cleanup.DEFAULT_POLL_INTERVAL_SECONDS,
        wait_timeout_seconds: float = _cleanup.DEFAULT_WAIT_TIMEOUT_SECONDS,
        clock: Callable[[], datetime] | None = None,
        sleep: Callable[[float], None] | None = None,
    ) -> None:
        self.session = validate_session(session)
        self.run = validate_run_id(run)
        self.account = validate_account_id(account)
        self.region = REGION

        if not isinstance(ttl_seconds, int) or not (
            MIN_TTL_SECONDS <= ttl_seconds <= MAX_TTL_SECONDS
        ):
            raise GuardError(
                f"ttl_seconds must be an integer between {MIN_TTL_SECONDS} and {MAX_TTL_SECONDS}, got {ttl_seconds!r}."
            )
        if availability_zone is not None and not AZ_RE.fullmatch(availability_zone):
            raise GuardError(
                f"Invalid availability_zone {availability_zone!r}: expected us-east-1[a-z]."
            )
        if not isinstance(rehearsal_delay_seconds, int) or rehearsal_delay_seconds < 0:
            raise GuardError(
                f"rehearsal_delay_seconds must be a non-negative integer, got {rehearsal_delay_seconds!r}."
            )

        self.ttl_seconds = ttl_seconds
        self.availability_zone = availability_zone
        self.rehearsal_delay_seconds = rehearsal_delay_seconds
        self.poll_interval_seconds = max(0.0, float(poll_interval_seconds))
        self.wait_timeout_seconds = max(0.1, float(wait_timeout_seconds))
        self.clock = clock or utc_now
        self.sleep = sleep or time.sleep

        self._clients: dict[str, Any] = {}
        self.caller = self.verify_account()
        self.bucket: str | None = None
        self.network: dict[str, str] = {}
        self.network_details: NetworkDetails | None = None
        self.guard_info: GuardInstallation | None = None
        self.deadline: datetime | None = None
        self.rehearsed: bool = False
        self._event_auth_secret: str | None = None

    def __enter__(self) -> Self:
        return self

    def __exit__(self, exc_type: object, exc: object, tb: object) -> None:
        self.close()

    def _client(self, service: str) -> Any:
        cached = self._clients.get(service)
        if cached is None:
            cached = self.session.client(service, region_name=REGION)
            self._clients[service] = cached
        return cached

    def _cleaner(self) -> RunCleaner:
        return RunCleaner(
            self.session,
            self.run,
            self.account,
            poll_interval_seconds=self.poll_interval_seconds,
            wait_timeout_seconds=self.wait_timeout_seconds,
            clock=self.clock,
            sleep=self.sleep,
        )

    def _wait_until(
        self,
        predicate: Callable[[], bool],
        *,
        timeout_seconds: float | None = None,
    ) -> bool:
        timeout = (
            self.wait_timeout_seconds
            if timeout_seconds is None
            else float(timeout_seconds)
        )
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

    def verify_account(self) -> CallerIdentity:
        """Verify STS caller account and us-east-1 region before any operation."""
        self.caller = verify_account(self.session, self.account)
        return self.caller

    def verify_service_linked_roles(
        self, role_names: Sequence[str] = DEFAULT_SERVICE_LINKED_ROLES
    ) -> dict[str, str]:
        """Read-only check that required AWS service-linked roles already exist."""
        self.verify_account()
        iam = self._client("iam")
        found: dict[str, str] = {}
        missing: list[str] = []
        for role_name in role_names:
            try:
                role = iam.get_role(RoleName=role_name).get("Role", {})
                found[role_name] = str(role.get("Arn", ""))
            except ClientError as exc:
                if _cleanup.is_not_found(exc):
                    missing.append(role_name)
                else:
                    raise PrerequisiteError(
                        f"Unable to verify service-linked role {role_name}: {exc}"
                    ) from exc
        if missing:
            raise PrerequisiteError(
                f"Required service-linked role(s) missing (will not create or modify shared roles): {', '.join(missing)}"
            )
        return found

    def _base_tags(
        self,
        name: str,
        *,
        expires_at: str,
        purpose: str | None = None,
        rehearsal_id: str | None = None,
    ) -> list[dict[str, str]]:
        tags = [
            {"Key": RUN_TAG_KEY, "Value": self.run},
            {"Key": "Name", "Value": name},
            {"Key": MANAGED_BY_TAG_KEY, "Value": MANAGED_BY_TAG_VALUE},
            {"Key": EXPIRES_AT_TAG_KEY, "Value": expires_at},
        ]
        if purpose is not None:
            tags.append({"Key": PURPOSE_TAG_KEY, "Value": purpose})
        if rehearsal_id is not None:
            tags.append({"Key": REHEARSAL_ID_TAG_KEY, "Value": rehearsal_id})
        return tags

    def _describe_stack(self, stack_name: str) -> dict[str, Any] | None:
        cfn = self._client("cloudformation")
        try:
            stacks = cfn.describe_stacks(StackName=stack_name).get("Stacks", [])
        except ClientError as exc:
            if _cleanup.is_not_found(exc):
                return None
            raise
        if not stacks:
            return None
        stack = stacks[0]
        if stack.get("StackStatus") == "DELETE_COMPLETE":
            return None
        return stack

    def _stack_outputs(self, stack: dict[str, Any]) -> dict[str, str]:
        return {
            str(item["OutputKey"]): str(item["OutputValue"])
            for item in stack.get("Outputs", [])
            if "OutputKey" in item and "OutputValue" in item
        }

    def _ensure_stack(
        self,
        stack_name: str,
        template_filename: str,
        parameters: dict[str, str],
        tags: list[dict[str, str]],
        *,
        capabilities: Sequence[str] = (),
    ) -> dict[str, str]:
        cfn = self._client("cloudformation")
        existing = self._describe_stack(stack_name)
        if existing is not None:
            existing_tags = _cleanup.tags_to_dict(existing.get("Tags", []))
            if existing_tags.get(RUN_TAG_KEY) != self.run:
                raise GuardStateError(
                    f"Existing stack {stack_name} is not owned by {self.run}."
                )
            if (
                MANAGED_BY_TAG_KEY in existing_tags
                and existing_tags.get(MANAGED_BY_TAG_KEY) != MANAGED_BY_TAG_VALUE
            ):
                raise GuardStateError(
                    f"Existing stack {stack_name} has conflicting {MANAGED_BY_TAG_KEY}={existing_tags.get(MANAGED_BY_TAG_KEY)!r}."
                )
            status = str(existing.get("StackStatus", ""))
            if status in ("CREATE_COMPLETE", "UPDATE_COMPLETE"):
                return self._stack_outputs(existing)
            if status in ("ROLLBACK_COMPLETE", "CREATE_FAILED", "ROLLBACK_FAILED"):
                cfn.delete_stack(StackName=stack_name)
                deleted = self._wait_until(
                    lambda: self._describe_stack(stack_name) is None
                )
                if not deleted:
                    raise GuardError(
                        f"Timed out deleting failed stack {stack_name} before recreate."
                    )
                existing = None
            elif status == "DELETE_IN_PROGRESS":
                deleted = self._wait_until(
                    lambda: self._describe_stack(stack_name) is None
                )
                if not deleted:
                    raise GuardError(
                        f"Timed out waiting for in-progress deletion of stack {stack_name}."
                    )
                existing = None
            elif status != "CREATE_IN_PROGRESS":
                raise GuardStateError(
                    f"Stack {stack_name} is in unexpected state {status}."
                )

        if existing is None:
            kwargs: dict[str, Any] = {
                "StackName": stack_name,
                "TemplateBody": load_asset_text(template_filename),
                "Parameters": [
                    {"ParameterKey": k, "ParameterValue": v}
                    for k, v in parameters.items()
                ],
                "Tags": tags,
                "OnFailure": "ROLLBACK",
            }
            if capabilities:
                kwargs["Capabilities"] = list(capabilities)
            cfn.create_stack(**kwargs)

        final_stack: dict[str, Any] = {}

        def is_terminal() -> bool:
            stack = self._describe_stack(stack_name)
            if stack is None:
                final_stack.clear()
                return True
            status = str(stack.get("StackStatus", ""))
            if status in (
                "CREATE_COMPLETE",
                "CREATE_FAILED",
                "ROLLBACK_COMPLETE",
                "ROLLBACK_FAILED",
                "DELETE_FAILED",
            ):
                final_stack.clear()
                final_stack.update(stack)
                return True
            return False

        if not self._wait_until(is_terminal):
            raise GuardError(f"Timed out waiting for stack {stack_name} creation.")
        status = str(final_stack.get("StackStatus", "DELETED"))
        if status != "CREATE_COMPLETE":
            reason = str(final_stack.get("StackStatusReason", ""))
            raise GuardError(
                f"Stack {stack_name} did not reach CREATE_COMPLETE (status={status} {reason})."
            )
        return self._stack_outputs(final_stack)

    def _resolve_deadline(self, deadline: datetime | None) -> datetime:
        now = self.clock()
        if now.tzinfo is None:
            now = now.replace(tzinfo=UTC)
        if deadline is None:
            return now + timedelta(seconds=self.ttl_seconds)
        if deadline.tzinfo is None:
            deadline = deadline.replace(tzinfo=UTC)
        else:
            deadline = deadline.astimezone(UTC)
        delta = (deadline - now).total_seconds()
        if delta <= 0:
            raise GuardError(
                f"Deadline {format_utc(deadline)} must be in the future (now={format_utc(now)})."
            )
        if delta > MAX_TTL_SECONDS:
            raise GuardError(
                f"Deadline {format_utc(deadline)} exceeds maximum {MAX_TTL_SECONDS}s runtime bound."
            )
        return deadline.replace(microsecond=0)

    def _retry_role_propagation(self, call: Callable[[], Any]) -> Any:
        attempts = 6
        for attempt in range(attempts):
            try:
                return call()
            except ClientError as exc:
                if _is_role_propagation_error(exc) and attempt + 1 < attempts:
                    self.sleep(self.poll_interval_seconds)
                    continue
                raise

    def _wait_lambda_ready(self, fn_name: str) -> dict[str, Any]:
        lam = self._client("lambda")
        latest: dict[str, Any] = {}

        def ready() -> bool:
            cfg = lam.get_function_configuration(FunctionName=fn_name)
            latest.clear()
            latest.update(cfg)
            state = cfg.get("State", "Active")
            update_status = cfg.get("LastUpdateStatus", "Successful")
            if state == "Failed" or update_status == "Failed":
                return True
            return state == "Active" and update_status != "InProgress"

        if not self._wait_until(ready):
            raise GuardError(f"Timed out waiting for Lambda {fn_name} to become Active.")
        if latest.get("State") == "Failed" or latest.get("LastUpdateStatus") == "Failed":
            raise GuardError(
                f"Lambda {fn_name} failed activation: {latest.get('StateReason') or latest.get('LastUpdateStatusReason')}"
            )
        return latest

    def _resolve_availability_zone(self) -> str:
        if self.availability_zone is not None:
            return self.availability_zone
        ec2 = self._client("ec2")
        zones = ec2.describe_availability_zones(
            Filters=[{"Name": "state", "Values": ["available"]}]
        ).get("AvailabilityZones", [])
        names = sorted(
            str(z["ZoneName"])
            for z in zones
            if AZ_RE.fullmatch(str(z.get("ZoneName", "")))
        )
        if not names:
            raise GuardError(f"No available Availability Zones found in {REGION}.")
        self.availability_zone = names[0]
        return self.availability_zone

    def _verify_guard_stack_outputs(self, outputs: dict[str, str]) -> None:
        expected = {
            "CleanupRoleArn": _cleanup.expected_cleanup_role_arn(
                self.account, self.run
            ),
            "SchedulerRoleArn": _cleanup.expected_scheduler_role_arn(
                self.account, self.run
            ),
            "BoundaryArn": _cleanup.expected_guard_boundary_arn(
                self.account, self.run
            ),
            "LogGroupName": _cleanup.cleanup_log_group_name(self.run),
        }
        for key, expected_val in expected.items():
            actual = outputs.get(key)
            if actual != expected_val:
                raise GuardStateError(
                    f"Guard stack output {key}={actual!r} does not match expected {expected_val!r}."
                )

    def _require_installed_guard(self) -> GuardInstallation:
        """Verify that the independent expiry cleanup Lambda and schedule are armed in AWS."""
        gstack = _cleanup.guard_stack_name(self.run)
        fn_name = _cleanup.cleanup_lambda_name(self.run)
        sched_name = _cleanup.expiry_schedule_name(self.run)

        stack = self._describe_stack(gstack)
        if stack is None or stack.get("StackStatus") != "CREATE_COMPLETE":
            raise GuardStateError(
                f"Expiry guard stack {gstack} is not installed; call guard.install() first."
            )
        stack_tags = _cleanup.tags_to_dict(stack.get("Tags", []))
        if stack_tags.get(RUN_TAG_KEY) != self.run:
            raise GuardStateError(
                f"Expiry guard stack {gstack} is not owned by {self.run}."
            )
        if (
            MANAGED_BY_TAG_KEY in stack_tags
            and stack_tags.get(MANAGED_BY_TAG_KEY) != MANAGED_BY_TAG_VALUE
        ):
            raise GuardStateError(
                f"Expiry guard stack {gstack} has conflicting {MANAGED_BY_TAG_KEY}."
            )
        outputs = self._stack_outputs(stack)
        self._verify_guard_stack_outputs(outputs)

        cleaner = self._cleaner()
        for role_name in (
            _cleanup.cleanup_role_name(self.run),
            _cleanup.scheduler_role_name(self.run),
        ):
            r_status, _, r_reason = cleaner.inspect_guard_role_ownership(role_name)
            if r_status != "owned":
                raise GuardStateError(
                    f"Expiry guard role {role_name} ownership check failed: {r_reason}"
                )

        fn_status, fn_cfg, fn_reason = cleaner.inspect_cleanup_lambda_ownership(
            cleanup_role_status="owned"
        )
        if fn_status != "owned" or fn_cfg is None:
            raise GuardStateError(
                f"Expiry cleanup Lambda {fn_name} is not validly installed ({fn_reason}); call guard.install() first."
            )
        if fn_cfg.get("State", "Active") != "Active":
            raise GuardStateError(
                f"Expiry cleanup Lambda {fn_name} is not Active (state={fn_cfg.get('State')})."
            )

        env_vars = fn_cfg.get("Environment", {}).get("Variables", {})
        deadline_utc = str(env_vars.get("DEADLINE_UTC", ""))
        try:
            parse_utc(deadline_utc, field_name="DEADLINE_UTC")
        except GuardError as exc:
            raise GuardStateError(
                f"Expiry cleanup Lambda {fn_name} has invalid DEADLINE_UTC: {exc}"
            ) from exc
        auth_secret = validate_event_auth_secret(env_vars.get(EVENT_AUTH_SECRET_ENV, ""))

        sched_status, sched_cfg, sched_reason = cleaner.inspect_schedule_ownership(
            sched_name,
            expected_reason="expiry",
            lambda_status="owned",
            scheduler_role_status="owned",
        )
        if sched_status != "owned" or sched_cfg is None:
            raise GuardStateError(
                f"Expiry schedule {sched_name} is not validly installed ({sched_reason}); call guard.install() first."
            )
        if sched_cfg.get("State") != "ENABLED":
            raise GuardStateError(
                f"Expiry schedule {sched_name} is not ENABLED (state={sched_cfg.get('State')})."
            )

        raw_input = sched_cfg.get("Target", {}).get("Input", "")
        try:
            sched_payload = json.loads(raw_input) if isinstance(raw_input, str) else None
        except json.JSONDecodeError as exc:
            raise GuardStateError(
                f"Expiry schedule {sched_name} has invalid JSON payload."
            ) from exc
        if not isinstance(sched_payload, dict):
            raise GuardStateError(
                f"Expiry schedule {sched_name} payload must be a JSON object."
            )
        if sched_payload.get("deadline_utc") != deadline_utc:
            raise GuardStateError(
                f"Expiry schedule {sched_name} deadline_utc {sched_payload.get('deadline_utc')!r} does not match Lambda DEADLINE_UTC {deadline_utc!r}."
            )
        if not verify_event_auth_mac(auth_secret, sched_payload):
            raise GuardStateError(
                f"Expiry schedule {sched_name} payload failed event authentication verification."
            )

        self._event_auth_secret = auth_secret
        info = GuardInstallation(
            run=self.run,
            account=self.account,
            region=REGION,
            stack_name=gstack,
            lambda_name=fn_name,
            lambda_arn=str(fn_cfg["FunctionArn"]),
            schedule_name=sched_name,
            schedule_expression=str(sched_cfg.get("ScheduleExpression", "")),
            deadline_utc=deadline_utc,
            cleanup_role_arn=outputs["CleanupRoleArn"],
            scheduler_role_arn=outputs["SchedulerRoleArn"],
            boundary_arn=outputs["BoundaryArn"],
            log_group_name=outputs["LogGroupName"],
        )
        self.guard_info = info
        return info

    def install(self, *, deadline: datetime | None = None) -> GuardInstallation:
        """Install the independent EventBridge-scheduled expiry cleanup Lambda."""
        self.verify_account()
        resolved_deadline = self._resolve_deadline(deadline)
        expires_at = format_utc(resolved_deadline)

        gstack = _cleanup.guard_stack_name(self.run)
        cleaner = self._cleaner()
        existing_gstack = self._describe_stack(gstack)
        if existing_gstack is None or str(existing_gstack.get("StackStatus", "")) in (
            "ROLLBACK_COMPLETE",
            "CREATE_FAILED",
            "ROLLBACK_FAILED",
            "DELETE_IN_PROGRESS",
        ):
            for role_name in (
                _cleanup.cleanup_role_name(self.run),
                _cleanup.scheduler_role_name(self.run),
            ):
                r_status, _, r_reason = cleaner.inspect_guard_role_ownership(role_name)
                if r_status != "missing":
                    raise GuardStateError(
                        f"Refusing to install guard stack {gstack}: conflicting pre-existing role {role_name} ({r_reason or r_status})."
                    )

        outputs = self._ensure_stack(
            gstack,
            "guard_stack.json",
            {"RunId": self.run, "ExpiresAt": expires_at},
            self._base_tags(gstack, expires_at=expires_at),
            capabilities=("CAPABILITY_NAMED_IAM",),
        )
        self._verify_guard_stack_outputs(outputs)

        for role_name in (
            _cleanup.cleanup_role_name(self.run),
            _cleanup.scheduler_role_name(self.run),
        ):
            r_status, _, r_reason = cleaner.inspect_guard_role_ownership(role_name)
            if r_status != "owned":
                raise GuardStateError(
                    f"Guard role {role_name} failed ownership verification after stack ensure: {r_reason}"
                )

        cleanup_role_arn = outputs["CleanupRoleArn"]
        scheduler_role_arn = outputs["SchedulerRoleArn"]
        boundary_arn = outputs["BoundaryArn"]
        log_group_name = outputs["LogGroupName"]

        fn_name = _cleanup.cleanup_lambda_name(self.run)
        zip_bytes = package_cleanup_lambda()
        auth_secret = secrets.token_hex(32)
        env_vars = {
            "RUN_ID": self.run,
            "EXPECTED_ACCOUNT": self.account,
            "EXPECTED_REGION": REGION,
            "DEADLINE_UTC": expires_at,
            EVENT_AUTH_SECRET_ENV: auth_secret,
        }
        fn_tags = {
            RUN_TAG_KEY: self.run,
            "Name": fn_name,
            MANAGED_BY_TAG_KEY: MANAGED_BY_TAG_VALUE,
            EXPIRES_AT_TAG_KEY: expires_at,
        }

        lam = self._client("lambda")
        try:
            self._retry_role_propagation(
                lambda: lam.create_function(
                    FunctionName=fn_name,
                    Runtime="python3.12",
                    Role=cleanup_role_arn,
                    Handler="cleanup_lambda.lambda_handler",
                    Code={"ZipFile": zip_bytes},
                    Description=f"Run-scoped independent expiry cleanup for {self.run}",
                    Timeout=900,
                    MemorySize=256,
                    Environment={"Variables": env_vars},
                    Tags=fn_tags,
                )
            )
        except ClientError as exc:
            if _cleanup.error_code(exc) != "ResourceConflictException":
                raise
            fn_status, _, fn_reason = cleaner.inspect_cleanup_lambda_ownership(
                cleanup_role_status="owned"
            )
            if fn_status != "owned":
                raise GuardStateError(
                    f"Refusing to replace an unowned or ambiguous cleanup function: {fn_reason}"
                ) from exc
            lam.update_function_code(FunctionName=fn_name, ZipFile=zip_bytes)
            self._wait_lambda_ready(fn_name)
            lam.update_function_configuration(
                FunctionName=fn_name,
                Role=cleanup_role_arn,
                Runtime="python3.12",
                Handler="cleanup_lambda.lambda_handler",
                Timeout=900,
                MemorySize=256,
                Environment={"Variables": env_vars},
            )
            cfg = self._wait_lambda_ready(fn_name)
            lam.tag_resource(Resource=str(cfg["FunctionArn"]), Tags=fn_tags)

        fn_cfg = self._wait_lambda_ready(fn_name)
        lambda_arn = str(fn_cfg["FunctionArn"])
        if lambda_arn != _cleanup.expected_cleanup_lambda_arn(self.account, self.run):
            raise GuardStateError(
                f"Cleanup Lambda ARN {lambda_arn!r} does not match expected run ARN."
            )

        sched_name = _cleanup.expiry_schedule_name(self.run)
        sched_expr = "rate(20 minutes)"
        sched_payload = json.dumps(
            sign_event_payload(
                auth_secret,
                {
                    "run": self.run,
                    "account": self.account,
                    "region": REGION,
                    "deadline_utc": expires_at,
                    "keep_guard": False,
                    "reason": "expiry",
                },
            ),
            sort_keys=True,
        )
        sched_kwargs: dict[str, Any] = {
            "Name": sched_name,
            "GroupName": DEFAULT_SCHEDULE_GROUP,
            "ScheduleExpression": sched_expr,
            "StartDate": resolved_deadline,
            "ScheduleExpressionTimezone": "UTC",
            "FlexibleTimeWindow": {"Mode": "OFF"},
            "ActionAfterCompletion": "NONE",
            "State": "ENABLED",
            "Description": f"Independent expiry cleanup schedule for {self.run}",
            "Target": {
                "Arn": lambda_arn,
                "RoleArn": scheduler_role_arn,
                "Input": sched_payload,
                "RetryPolicy": {
                    "MaximumEventAgeInSeconds": 3600,
                    "MaximumRetryAttempts": 3,
                },
            },
        }
        sched = self._client("scheduler")
        try:
            self._retry_role_propagation(lambda: sched.create_schedule(**sched_kwargs))
        except ClientError as exc:
            if _cleanup.error_code(exc) != "ConflictException":
                raise
            sched_status, _, sched_reason = cleaner.inspect_schedule_ownership(
                sched_name,
                expected_reason="expiry",
                lambda_status="owned",
                scheduler_role_status="owned",
            )
            if sched_status != "owned":
                raise GuardStateError(
                    f"Refusing to replace an unowned or ambiguous expiry schedule: {sched_reason}"
                ) from exc
            sched.update_schedule(**sched_kwargs)

        self._event_auth_secret = auth_secret
        self.deadline = resolved_deadline
        self.guard_info = GuardInstallation(
            run=self.run,
            account=self.account,
            region=REGION,
            stack_name=gstack,
            lambda_name=fn_name,
            lambda_arn=lambda_arn,
            schedule_name=sched_name,
            schedule_expression=sched_expr,
            deadline_utc=expires_at,
            cleanup_role_arn=cleanup_role_arn,
            scheduler_role_arn=scheduler_role_arn,
            boundary_arn=boundary_arn,
            log_group_name=log_group_name,
        )
        return self.guard_info

    def reservation_event(self, task: str) -> dict[str, Any]:
        self._require_installed_guard()
        return sign_event_payload(
            validate_event_auth_secret(self._event_auth_secret),
            {
                "reason": "reservation",
                "task": task,
                "run": self.run,
                "region": REGION,
                "account": self.account,
                "keep_guard": True,
                "not_after_utc": format_utc(self.clock() + timedelta(minutes=2)),
            },
        )

    def rehearse(self, *, timeout_seconds: float | None = None) -> RehearsalReport:
        """Prove independent EventBridge cleanup against partial resources, populated S3, and KMS."""
        self.verify_account()
        info = self._require_installed_guard()
        auth_secret = validate_event_auth_secret(self._event_auth_secret)

        rsched = _cleanup.rehearsal_schedule_name(self.run)
        cleaner = self._cleaner()
        rsched_status, _, rsched_reason = cleaner.inspect_schedule_ownership(
            rsched,
            expected_reason="rehearsal",
            lambda_status="owned",
            scheduler_role_status="owned",
        )
        if rsched_status not in ("missing", "owned"):
            raise GuardStateError(
                f"Refusing to rehearse over conflicting or ambiguous schedule {rsched}: {rsched_reason}"
            )

        pre_inv = self.inventory(exclude_guard=True)
        if not pre_inv.is_clean:
            raise GuardStateError(
                f"Cannot rehearse while non-guard resources exist for {self.run}: {len(pre_inv.residual)} found."
            )

        az = self._resolve_availability_zone()
        expires_at = info.deadline_utc or format_utc(
            self.clock() + timedelta(seconds=self.ttl_seconds)
        )
        rehearsal_id = f"reh-{secrets.token_hex(8)}"
        rstack = _cleanup.rehearsal_stack_name(self.run)
        rbucket = _cleanup.rehearsal_bucket_name(self.run, self.account)
        ralias = _cleanup.rehearsal_alias_name(self.run)

        rehearsal_timeout = (
            max(self.rehearsal_delay_seconds + 300.0, self.wait_timeout_seconds)
            if timeout_seconds is None
            else float(timeout_seconds)
        )

        s3 = self._client("s3")
        ec2 = self._client("ec2")
        kms = self._client("kms")
        sched = self._client("scheduler")

        rehearsal_eni_id = ""
        rehearsal_key_id = ""
        try:
            r_outputs = self._ensure_stack(
                rstack,
                "rehearsal_stack.json",
                {
                    "RunId": self.run,
                    "AvailabilityZone": az,
                    "ExpiresAt": expires_at,
                },
                self._base_tags(
                    rstack,
                    expires_at=expires_at,
                    purpose=REHEARSAL_PURPOSE,
                    rehearsal_id=rehearsal_id,
                ),
            )
            r_subnet = r_outputs["RehearsalSubnetId"]
            r_sg = r_outputs["RehearsalSecurityGroupId"]

            # Detached ENI outside CloudFormation blocks naive stack delete on partial failures.
            eni_resp = ec2.create_network_interface(
                SubnetId=r_subnet,
                Groups=[r_sg],
                Description=f"Orphaned partial-creation rehearsal ENI for {self.run}",
                TagSpecifications=[
                    {
                        "ResourceType": "network-interface",
                        "Tags": self._base_tags(
                            f"{self.run}-rehearsal-orphan-eni",
                            expires_at=expires_at,
                            purpose=REHEARSAL_PURPOSE,
                            rehearsal_id=rehearsal_id,
                        ),
                    }
                ],
            )
            rehearsal_eni_id = str(eni_resp["NetworkInterface"]["NetworkInterfaceId"])

            s3.create_bucket(
                Bucket=rbucket,
                ObjectOwnership="BucketOwnerEnforced",
            )
            s3.put_public_access_block(
                Bucket=rbucket,
                ExpectedBucketOwner=self.account,
                PublicAccessBlockConfiguration={
                    "BlockPublicAcls": True,
                    "IgnorePublicAcls": True,
                    "BlockPublicPolicy": True,
                    "RestrictPublicBuckets": True,
                },
            )
            s3.put_bucket_versioning(
                Bucket=rbucket,
                ExpectedBucketOwner=self.account,
                VersioningConfiguration={"Status": "Enabled"},
            )
            s3.put_bucket_tagging(
                Bucket=rbucket,
                ExpectedBucketOwner=self.account,
                Tagging={
                    "TagSet": self._base_tags(
                        f"{self.run}-rehearsal",
                        expires_at=expires_at,
                        purpose=REHEARSAL_PURPOSE,
                        rehearsal_id=rehearsal_id,
                    )
                },
            )
            s3.put_object(
                Bucket=rbucket,
                Key="rehearsal/object.bin",
                Body=b"v1-synthetic-rehearsal-payload",
                ExpectedBucketOwner=self.account,
            )
            s3.put_object(
                Bucket=rbucket,
                Key="rehearsal/object.bin",
                Body=b"v2-synthetic-rehearsal-payload",
                ExpectedBucketOwner=self.account,
            )
            s3.put_object(
                Bucket=rbucket,
                Key="rehearsal/deleted.bin",
                Body=b"to-become-delete-marker",
                ExpectedBucketOwner=self.account,
            )
            s3.delete_object(
                Bucket=rbucket,
                Key="rehearsal/deleted.bin",
                ExpectedBucketOwner=self.account,
            )
            s3.create_multipart_upload(
                Bucket=rbucket,
                Key="rehearsal/partial-multipart.bin",
                ExpectedBucketOwner=self.account,
            )

            key_resp = kms.create_key(
                Description=f"Disposable rehearsal key for {self.run}",
                Tags=[
                    {"TagKey": RUN_TAG_KEY, "TagValue": self.run},
                    {"TagKey": "Name", "TagValue": f"{self.run}-rehearsal-key"},
                    {"TagKey": PURPOSE_TAG_KEY, "TagValue": REHEARSAL_PURPOSE},
                    {"TagKey": REHEARSAL_ID_TAG_KEY, "TagValue": rehearsal_id},
                    {"TagKey": MANAGED_BY_TAG_KEY, "TagValue": MANAGED_BY_TAG_VALUE},
                ],
            )
            rehearsal_key_id = str(key_resp["KeyMetadata"]["KeyId"])
            kms.create_alias(AliasName=ralias, TargetKeyId=rehearsal_key_id)

            seeded_inv = self.inventory(exclude_guard=True)
            seeded_ids = {item.identifier for item in seeded_inv.residual}
            for expected_id in (rstack, rbucket, rehearsal_eni_id, rehearsal_key_id, ralias):
                if expected_id not in seeded_ids:
                    raise RehearsalError(
                        f"Inventory failed to detect seeded rehearsal resource {expected_id}."
                    )

            fire_at = self.clock() + timedelta(seconds=self.rehearsal_delay_seconds)
            not_after = fire_at + timedelta(
                seconds=max(300, min(900, int(rehearsal_timeout)))
            )
            rehearsal_payload = json.dumps(
                sign_event_payload(
                    auth_secret,
                    {
                        "run": self.run,
                        "account": self.account,
                        "region": REGION,
                        "keep_guard": True,
                        "reason": "rehearsal",
                        "rehearsal_id": rehearsal_id,
                        "not_after_utc": format_utc(not_after),
                    },
                ),
                sort_keys=True,
            )
            sched_kwargs: dict[str, Any] = {
                "Name": rsched,
                "GroupName": DEFAULT_SCHEDULE_GROUP,
                "ScheduleExpression": _scheduler_at_expression(fire_at),
                "ScheduleExpressionTimezone": "UTC",
                "FlexibleTimeWindow": {"Mode": "OFF"},
                "ActionAfterCompletion": "NONE",
                "State": "ENABLED",
                "Description": f"Rehearsal trigger for {self.run} independent cleanup Lambda",
                "Target": {
                    "Arn": info.lambda_arn,
                    "RoleArn": info.scheduler_role_arn,
                    "Input": rehearsal_payload,
                    "RetryPolicy": {
                        "MaximumEventAgeInSeconds": 300,
                        "MaximumRetryAttempts": 2,
                    },
                },
            }
            try:
                sched.create_schedule(**sched_kwargs)
            except ClientError as exc:
                if _cleanup.error_code(exc) != "ConflictException":
                    raise
                conflict_status, _, conflict_reason = cleaner.inspect_schedule_ownership(
                    rsched,
                    expected_reason="rehearsal",
                    lambda_status="owned",
                    scheduler_role_status="owned",
                )
                if conflict_status != "owned":
                    raise GuardStateError(
                        f"Refusing to replace an unowned or ambiguous rehearsal schedule: {conflict_reason}"
                    ) from exc
                sched.update_schedule(**sched_kwargs)

            observed_first: dict[str, InventoryReport] = {}

            def independent_cleanup_done() -> bool:
                inv = self.inventory(exclude_guard=True)
                observed_first["report"] = inv
                non_schedule_residual = [
                    r
                    for r in inv.residual
                    if not (r.service == "scheduler" and r.identifier == rsched)
                ]
                pending_key_ids = {p.identifier for p in inv.pending_deletions}
                return (
                    len(non_schedule_residual) == 0
                    and rehearsal_key_id in pending_key_ids
                )

            if not self._wait_until(
                independent_cleanup_done, timeout_seconds=rehearsal_timeout
            ):
                last_inv = observed_first.get("report")
                raise RehearsalError(
                    f"Independent expiry cleanup Lambda did not clean rehearsal resources within {rehearsal_timeout:.0f}s "
                    f"(remaining={len(last_inv.residual) if last_inv else 'unknown'})."
                )

            del_status, _, del_reason = cleaner.inspect_schedule_ownership(
                rsched,
                expected_reason="rehearsal",
                expected_rehearsal_id=rehearsal_id,
                lambda_status="owned",
                scheduler_role_status="owned",
            )
            if del_status == "owned":
                try:
                    sched.delete_schedule(Name=rsched, GroupName=DEFAULT_SCHEDULE_GROUP)
                except ClientError as exc:
                    if not _cleanup.is_not_found(exc):
                        raise
            elif del_status != "missing":
                raise RehearsalError(
                    f"Refusing to delete rehearsal schedule {rsched} with unexpected ownership: {del_reason}"
                )

            self.verify_account()
            repeat_report = self._cleaner().cleanup_rehearsal(
                rehearsal_id=rehearsal_id, invoked_in_lambda=False
            )
            pending_ids = {
                p.identifier: p for p in repeat_report.pending_deletions
            }
            if rehearsal_key_id not in pending_ids:
                raise RehearsalError(
                    f"Rehearsal KMS key {rehearsal_key_id} missing from pending_deletions after repeat cleanup."
                )
            if not pending_ids[rehearsal_key_id].deletion_date:
                raise RehearsalError(
                    f"Rehearsal KMS key {rehearsal_key_id} is missing its scheduled deletion date."
                )

            post_inv = self.inventory(exclude_guard=True)
            if not post_inv.is_clean:
                raise RehearsalError(
                    f"Non-guard residue remained after rehearsal cleanup: {len(post_inv.residual)} found."
                )

            self._require_installed_guard()
            self.rehearsed = True
            return RehearsalReport(
                run=self.run,
                account=self.account,
                region=REGION,
                rehearsal_stack=rstack,
                rehearsal_bucket=rbucket,
                rehearsal_key_id=rehearsal_key_id,
                rehearsal_eni_id=rehearsal_eni_id,
                rehearsal_schedule=rsched,
                first_inventory=observed_first["report"],
                repeat_cleanup=repeat_report,
                guard_still_armed=True,
            )
        except Exception as exc:
            try:
                self._cleaner().cleanup_rehearsal(
                    rehearsal_id=rehearsal_id, invoked_in_lambda=False
                )
            except (GuardError, ClientError) as cleanup_error:
                raise RehearsalError("Rehearsal and recovery both failed") from cleanup_error
            if isinstance(exc, (RehearsalError, GuardStateError)):
                raise
            raise RehearsalError(f"Guard rehearsal failed: {exc}") from exc

    def _verify_bucket_invariants(self, bucket_name: str) -> None:
        s3 = self._client("s3")
        try:
            pab = s3.get_public_access_block(
                Bucket=bucket_name, ExpectedBucketOwner=self.account
            ).get("PublicAccessBlockConfiguration", {})
        except ClientError as exc:
            raise NetworkInvariantError(
                f"Failed to verify PublicAccessBlock on bucket {bucket_name}: {exc}"
            ) from exc
        required_flags = (
            "BlockPublicAcls",
            "IgnorePublicAcls",
            "BlockPublicPolicy",
            "RestrictPublicBuckets",
        )
        missing = [flag for flag in required_flags if pab.get(flag) is not True]
        if missing:
            raise NetworkInvariantError(
                f"Bucket {bucket_name} must block all public access; disabled: {', '.join(missing)}"
            )
        tags = _cleanup.tags_to_dict(
            s3.get_bucket_tagging(
                Bucket=bucket_name, ExpectedBucketOwner=self.account
            ).get("TagSet", [])
        )
        if tags.get(RUN_TAG_KEY) != self.run:
            raise NetworkInvariantError(
                f"Bucket {bucket_name} missing tag {RUN_TAG_KEY}={self.run}."
            )

    def _verify_network_invariants(
        self, outputs: dict[str, str]
    ) -> tuple[dict[str, str], NetworkDetails]:
        ec2 = self._client("ec2")
        vpc_id = outputs["VpcId"]
        host_subnet_id = outputs["HostSubnet"]
        task_subnet_id = outputs["TaskSubnet"]
        public_subnet_id = outputs["PublicSubnet"]
        sg_id = outputs["SecurityGroup"]
        nat_gw_id = outputs["NatGatewayId"]
        nat_eip_id = outputs["NatEipAllocationId"]
        s3_ep_id = outputs["S3EndpointId"]
        az = outputs["AvailabilityZone"]

        if host_subnet_id == task_subnet_id:
            raise NetworkInvariantError(
                "HostSubnet and TaskSubnet must be distinct private subnets."
            )

        vpcs = ec2.describe_vpcs(VpcIds=[vpc_id]).get("Vpcs", [])
        if not vpcs:
            raise NetworkInvariantError(f"VPC {vpc_id} not found.")
        vpc_tags = _cleanup.tags_to_dict(vpcs[0].get("Tags", []))
        if vpc_tags.get(RUN_TAG_KEY) != self.run:
            raise NetworkInvariantError(f"VPC {vpc_id} missing tag {RUN_TAG_KEY}={self.run}.")

        vpc_subnets = ec2.describe_subnets(
            Filters=[{"Name": "vpc-id", "Values": [vpc_id]}]
        ).get("Subnets", [])
        expected_subnet_ids = {host_subnet_id, task_subnet_id, public_subnet_id}
        actual_subnet_ids = {str(s["SubnetId"]) for s in vpc_subnets}
        if actual_subnet_ids != expected_subnet_ids:
            raise NetworkInvariantError(
                f"VPC {vpc_id} must contain only HostSubnet, TaskSubnet, and PublicSubnet; "
                f"expected {sorted(expected_subnet_ids)}, found {sorted(actual_subnet_ids)}."
            )
        subnets_by_id = {str(s["SubnetId"]): s for s in vpc_subnets}
        host_sub = subnets_by_id[host_subnet_id]
        task_sub = subnets_by_id[task_subnet_id]
        pub_sub = subnets_by_id[public_subnet_id]

        for label, sub in (
            ("HostSubnet", host_sub),
            ("TaskSubnet", task_sub),
            ("PublicSubnet", pub_sub),
        ):
            if sub.get("AvailabilityZone") != az:
                raise NetworkInvariantError(
                    f"{label} AZ {sub.get('AvailabilityZone')!r} does not match single AZ {az!r}."
                )
            if sub.get("MapPublicIpOnLaunch"):
                raise NetworkInvariantError(
                    f"{label} must have MapPublicIpOnLaunch=False."
                )

        if not str(host_sub.get("CidrBlock", "")).endswith("/28"):
            raise NetworkInvariantError(
                f"HostSubnet CIDR must be /28, got {host_sub.get('CidrBlock')!r}."
            )
        if host_sub.get("AssignIpv6AddressOnCreation") or host_sub.get(
            "Ipv6CidrBlockAssociationSet"
        ):
            raise NetworkInvariantError("HostSubnet must be IPv4-only.")

        host_enis = ec2.describe_network_interfaces(
            IncludeManagedResources=True,
            Filters=[{"Name": "subnet-id", "Values": [host_subnet_id]}]
        ).get("NetworkInterfaces", [])
        reserved_eni_ids: list[str] = []
        for eni in host_enis:
            tags = _cleanup.tags_to_dict(eni.get("TagSet", []))
            if not _cleanup.is_host_reservation_eni(tags, self.run):
                raise NetworkInvariantError(
                    f"Unexpected non-reservation ENI {eni.get('NetworkInterfaceId')} in HostSubnet."
                )
            if eni.get("Status") != "available":
                raise NetworkInvariantError(
                    f"Reservation ENI {eni.get('NetworkInterfaceId')} must be detached (available), got {eni.get('Status')!r}."
                )
            reserved_eni_ids.append(str(eni["NetworkInterfaceId"]))

        if len(reserved_eni_ids) != HOST_SUBNET_RESERVED_IPS:
            raise NetworkInvariantError(
                f"HostSubnet must hold exactly {HOST_SUBNET_RESERVED_IPS} detached reservation ENIs, found {len(reserved_eni_ids)}."
            )
        free_ips = int(host_sub.get("AvailableIpAddressCount", -1))
        if free_ips != HOST_SUBNET_FREE_IPS:
            raise NetworkInvariantError(
                f"HostSubnet must leave exactly {HOST_SUBNET_FREE_IPS} free IPv4 addresses, found {free_ips}."
            )

        sgs = ec2.describe_security_groups(GroupIds=[sg_id]).get("SecurityGroups", [])
        if not sgs:
            raise NetworkInvariantError(f"SecurityGroup {sg_id} not found.")
        sg = sgs[0]
        if sg.get("VpcId") != vpc_id:
            raise NetworkInvariantError(
                f"SecurityGroup {sg_id} belongs to VPC {sg.get('VpcId')}, expected {vpc_id}."
            )
        if sg.get("IpPermissions"):
            raise NetworkInvariantError(
                f"SecurityGroup {sg_id} must allow no incoming traffic, found {len(sg['IpPermissions'])} ingress rule(s)."
            )

        nats = ec2.describe_nat_gateways(NatGatewayIds=[nat_gw_id]).get(
            "NatGateways", []
        )
        if not nats or nats[0].get("State") != "available":
            raise NetworkInvariantError(
                f"NAT Gateway {nat_gw_id} is not available."
            )
        if nats[0].get("SubnetId") != public_subnet_id:
            raise NetworkInvariantError(
                f"NAT Gateway {nat_gw_id} must reside in PublicSubnet {public_subnet_id}, not HostSubnet or TaskSubnet."
            )

        endpoints = ec2.describe_vpc_endpoints(VpcEndpointIds=[s3_ep_id]).get(
            "VpcEndpoints", []
        )
        if not endpoints:
            raise NetworkInvariantError(f"S3 Gateway Endpoint {s3_ep_id} not found.")
        ep = endpoints[0]
        if (
            ep.get("VpcEndpointType") != "Gateway"
            or ep.get("ServiceName") != f"com.amazonaws.{REGION}.s3"
            or ep.get("VpcId") != vpc_id
        ):
            raise NetworkInvariantError(
                f"VPC endpoint {s3_ep_id} is not an S3 Gateway endpoint in {vpc_id}."
            )
        ep_rt_ids = set(ep.get("RouteTableIds", []))
        if not ep_rt_ids:
            raise NetworkInvariantError(
                f"S3 Gateway Endpoint {s3_ep_id} is not attached to any route table."
            )

        route_tables = ec2.describe_route_tables(
            Filters=[{"Name": "vpc-id", "Values": [vpc_id]}]
        ).get("RouteTables", [])
        rt_by_subnet: dict[str, dict[str, Any]] = {}
        for rt in route_tables:
            for assoc in rt.get("Associations", []):
                sub_id = assoc.get("SubnetId")
                if sub_id:
                    rt_by_subnet[str(sub_id)] = rt
        for label, sub_id in (("HostSubnet", host_subnet_id), ("TaskSubnet", task_subnet_id)):
            rt = rt_by_subnet.get(sub_id)
            if rt is None:
                raise NetworkInvariantError(
                    f"{label} {sub_id} has no explicit private route table association."
                )
            rt_id = str(rt["RouteTableId"])
            if rt_id not in ep_rt_ids:
                raise NetworkInvariantError(
                    f"{label} route table {rt_id} is not attached to S3 Gateway Endpoint {s3_ep_id}."
                )
            has_nat_route = any(
                route.get("DestinationCidrBlock") == "0.0.0.0/0"
                and route.get("NatGatewayId") == nat_gw_id
                for route in rt.get("Routes", [])
            )
            if not has_nat_route:
                raise NetworkInvariantError(
                    f"{label} route table {rt_id} does not route 0.0.0.0/0 through NAT Gateway {nat_gw_id}."
                )

        network_dict = {
            "HostSubnet": host_subnet_id,
            "TaskSubnet": task_subnet_id,
            "SecurityGroup": sg_id,
            "VpcId": vpc_id,
        }
        details = NetworkDetails(
            stack_name=_cleanup.network_stack_name(self.run),
            availability_zone=az,
            vpc_cidr=str(vpcs[0].get("CidrBlock", VPC_CIDR)),
            host_subnet_cidr=str(host_sub.get("CidrBlock", HOST_SUBNET_CIDR)),
            task_subnet_cidr=str(task_sub.get("CidrBlock", TASK_SUBNET_CIDR)),
            public_subnet_id=public_subnet_id,
            nat_gateway_id=nat_gw_id,
            nat_eip_allocation_id=nat_eip_id,
            s3_endpoint_id=s3_ep_id,
            reserved_eni_ids=tuple(sorted(reserved_eni_ids)),
            host_subnet_free_ips=free_ips,
        )
        return network_dict, details

    def create(self) -> CreatedInfrastructure:
        """Provision the run's temporary private bucket and capacity-capped private network."""
        self.verify_account()
        info = self._require_installed_guard()
        az = self._resolve_availability_zone()
        expires_at = info.deadline_utc or format_utc(
            self.clock() + timedelta(seconds=self.ttl_seconds)
        )
        nstack = _cleanup.network_stack_name(self.run)
        outputs = self._ensure_stack(
            nstack,
            "network_stack.json",
            {
                "RunId": self.run,
                "AccountId": self.account,
                "AvailabilityZone": az,
                "ExpiresAt": expires_at,
            },
            self._base_tags(nstack, expires_at=expires_at),
        )

        bucket_name = outputs["BucketName"]
        self._verify_bucket_invariants(bucket_name)
        network_dict, details = self._verify_network_invariants(outputs)

        self.bucket = bucket_name
        self.network = network_dict
        self.network_details = details
        return CreatedInfrastructure(
            bucket=bucket_name,
            network=dict(network_dict),
            details=details,
        )

    def inventory(self, *, exclude_guard: bool = False) -> InventoryReport:
        """Enumerate residual run-owned resources and pending KMS deletions."""
        self.verify_account()
        return self._cleaner().collect_inventory(exclude_guard=exclude_guard)

    def close(self) -> CleanupReport:
        """Clean all run-owned resources in dependency order and verify zero residue."""
        self.verify_account()
        report = self._cleaner().cleanup(keep_guard=False, invoked_in_lambda=False)
        self.bucket = None
        self.network = {}
        self.network_details = None
        self.guard_info = None
        self._event_auth_secret = None
        return report
