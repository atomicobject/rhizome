from __future__ import annotations

import base64
import contextlib
import hashlib
import ipaddress
import json
import os
import platform
import re
import shutil
import struct
import subprocess
import tarfile
import tempfile
import time
import urllib.parse
from collections.abc import Callable, Mapping, Sequence
from dataclasses import dataclass
from pathlib import Path
from typing import Any, Protocol

import boto3
from botocore.exceptions import ClientError

if __package__:
    from .safety import physical_host_count
else:
    from safety import physical_host_count

MANAGED_DIR = Path(__file__).resolve().parent / "managed"
STACK_TEMPLATE_PATH = MANAGED_DIR / "stack.yaml"
READER_DOCKERFILE_PATH = MANAGED_DIR / "Dockerfile.reader"
PAUSE_DOCKERFILE_PATH = MANAGED_DIR / "Dockerfile.pause"
PAUSE_SOURCE_PATH = MANAGED_DIR / "pause.go"
GENPOLICY_DOCKERFILE_PATH = MANAGED_DIR / "Dockerfile.genpolicy"
GENPOLICY_PUBKEY_PATH = MANAGED_DIR / "nitro-sandboxes-runtime-v1.pub"

RUN_ID_RE = re.compile(r"^rzm-[0-9a-f]{12}$")
BUCKET_RE = re.compile(r"^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$")
VAULT_ID_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$")
HEX64_RE = re.compile(r"^[0-9a-fA-F]{64}$")
HEX96_RE = re.compile(r"^[0-9a-fA-F]{96}$")
DIGEST_RE = re.compile(r"^sha256:[0-9a-f]{64}$")
SUBNET_ID_RE = re.compile(r"^subnet-[0-9a-f]{8,}$")
SG_ID_RE = re.compile(r"^sg-[0-9a-f]{8,}$")
VPC_ID_RE = re.compile(r"^vpc-[0-9a-f]{8,}$")
SHA256_LINE_RE = re.compile(r"^([0-9a-fA-F]{64})\s+\*?(\./)?(\S+)$")
TASK_DEF_ARN_RE = re.compile(r"^arn:aws:ecs:([a-z0-9-]+):([0-9]{12}):task-definition/([^:/]+):([0-9]+)$")

IAM_MANAGED_POLICY_MAX_CHARS = 6144
TASK_DEFINITION_STATUSES: tuple[str, ...] = ("ACTIVE", "INACTIVE", "DELETE_IN_PROGRESS")

REQUIRED_ARTIFACTS = ("relay", "cloudguest", "recipient", "ca-certificates.crt")
REQUIRED_ELF_BINARIES = ("relay", "cloudguest", "recipient")
REQUIRED_SLRS = ("AWSServiceRoleForECS", "AWSServiceRoleForECSCompute")

HOST_CAP_MAX_HOSTS = 2
HOST_CAP_PREFIXLEN = 28
HOST_CAP_RESERVATION_COUNT = 9
HOST_CAP_PURPOSE_TAG = "host-subnet-ip-reservation"
MIN_TASK_SUBNET_IPS = 4
MIN_TMPFS_MIB = 128
MAX_SCALE_IN_AFTER = 60

DEFAULT_GRAVITON_INSTANCE_TYPES: tuple[str, ...] = (
    "m6g.large",
    "c6g.large",
    "m7g.large",
    "c7g.large",
    "m6g.xlarge",
    "c6g.xlarge",
    "m7g.xlarge",
    "c7g.xlarge",
)

EXPECTED_PCR8_SERVICE_NAME = "ecs.amazonaws.com"
EXPECTED_ISOLATION_MODE = "CONFIDENTIAL_SANDBOX"
EXPECTED_ATTESTATION_STATUS = "CONFIGURED"

ELF_MAGIC = b"\x7fELF"
ELFCLASS64 = 2
ELFDATA2LSB = 1
EM_X86_64 = 62
EM_AARCH64 = 183
PT_INTERP = 3


class ManagedError(RuntimeError):
    """Base error for ECS Managed Instances confidential sandbox operations."""


class ValidationError(ManagedError):
    """Invalid input or boundary invariant failure."""


class PrerequisiteError(ManagedError):
    """Missing account prerequisite such as a service-linked role or eligible instance type."""


class HostCapError(ManagedError):
    """Violation of the R2 host subnet capacity cap or host count limit."""


class GenpolicyError(ManagedError):
    """Official ecs-nitro-sandbox-genpolicy verification or execution error."""


class LaunchError(ManagedError):
    """Failure to prepare, launch, or verify a CONFIDENTIAL_SANDBOX task."""


class CleanupError(ManagedError):
    """One or more teardown steps failed during close."""


@dataclass(frozen=True)
class NetworkSpec:
    vpc_id: str
    host_subnet: str
    task_subnet: str
    security_group: str


@dataclass(frozen=True)
class HostCapState:
    host_subnet_id: str
    availability_zone: str
    cidr_block: str
    reservation_eni_ids: tuple[str, ...]
    available_ips: int


@dataclass(frozen=True)
class SelectedInstanceType:
    instance_type: str
    vcpus: int
    memory_mib: int


@dataclass(frozen=True)
class PreparedVault:
    vault: str
    issuer_hex: str
    task_role_name: str
    task_role_arn: str
    task_definition_family: str
    task_definition_arn: str
    image_ref: str
    pcr17: str
    attestation_policy_b64: str
    task_boundary_name: str = ""
    task_boundary_arn: str = ""


@dataclass(frozen=True)
class TaskDefinitionCleanupEvidence:
    families_checked: tuple[str, ...] = ()
    deregistered: tuple[str, ...] = ()
    delete_requested: tuple[str, ...] = ()
    delete_in_progress_seen: tuple[str, ...] = ()
    delete_in_progress_remaining: tuple[str, ...] = ()
    remaining_active: tuple[str, ...] = ()
    remaining_inactive: tuple[str, ...] = ()
    failures: tuple[dict[str, str], ...] = ()

    def to_dict(self) -> dict[str, Any]:
        return {
            "families_checked": list(self.families_checked),
            "deregistered": list(self.deregistered),
            "delete_requested": list(self.delete_requested),
            "delete_in_progress_seen": list(self.delete_in_progress_seen),
            "delete_in_progress_remaining": list(self.delete_in_progress_remaining),
            "remaining_active": list(self.remaining_active),
            "remaining_inactive": list(self.remaining_inactive),
            "failures": [dict(item) for item in self.failures],
        }


@dataclass(frozen=True)
class CommandResult:
    returncode: int
    stdout: str
    stderr: str


class CommandRunner(Protocol):
    def run(
        self,
        argv: Sequence[str],
        *,
        cwd: Path | None = None,
        env: Mapping[str, str] | None = None,
        input_text: str | None = None,
    ) -> CommandResult: ...


class SubprocessRunner:
    def run(
        self,
        argv: Sequence[str],
        *,
        cwd: Path | None = None,
        env: Mapping[str, str] | None = None,
        input_text: str | None = None,
    ) -> CommandResult:
        merged_env = os.environ.copy()
        if env:
            merged_env.update(env)
        proc = subprocess.run(
            list(argv),
            cwd=str(cwd) if cwd is not None else None,
            env=merged_env,
            input=input_text,
            text=True,
            capture_output=True,
            check=False,
        )
        return CommandResult(proc.returncode, proc.stdout, proc.stderr)


def validate_run_id(run: str) -> str:
    if not isinstance(run, str) or not RUN_ID_RE.match(run):
        raise ValidationError(f"run must match rzm-<12 lowercase hex>, got {run!r}")
    return run


def validate_bucket_name(bucket: str) -> str:
    if not isinstance(bucket, str) or not BUCKET_RE.match(bucket) or ".." in bucket:
        raise ValidationError(f"invalid S3 bucket name: {bucket!r}")
    try:
        ipaddress.IPv4Address(bucket)
    except ValueError:
        return bucket
    raise ValidationError(f"S3 bucket name cannot be an IP address: {bucket!r}")


def parse_network(network: Mapping[str, Any]) -> NetworkSpec:
    if not isinstance(network, Mapping):
        raise ValidationError("network must be a mapping")
    required = ("HostSubnet", "TaskSubnet", "SecurityGroup", "VpcId")
    missing = [k for k in required if k not in network or not isinstance(network[k], str) or not network[k]]
    if missing:
        raise ValidationError(f"network missing required keys: {', '.join(missing)}")
    host_subnet = network["HostSubnet"]
    task_subnet = network["TaskSubnet"]
    security_group = network["SecurityGroup"]
    vpc_id = network["VpcId"]
    if not SUBNET_ID_RE.match(host_subnet):
        raise ValidationError(f"invalid HostSubnet id: {host_subnet!r}")
    if not SUBNET_ID_RE.match(task_subnet):
        raise ValidationError(f"invalid TaskSubnet id: {task_subnet!r}")
    if host_subnet == task_subnet:
        raise ValidationError("HostSubnet and TaskSubnet must be separate subnets")
    if not SG_ID_RE.match(security_group):
        raise ValidationError(f"invalid SecurityGroup id: {security_group!r}")
    if not VPC_ID_RE.match(vpc_id):
        raise ValidationError(f"invalid VpcId: {vpc_id!r}")
    return NetworkSpec(
        vpc_id=vpc_id,
        host_subnet=host_subnet,
        task_subnet=task_subnet,
        security_group=security_group,
    )


def validate_vault_id(vault: str) -> str:
    if not isinstance(vault, str) or not VAULT_ID_RE.match(vault) or ".." in vault:
        raise ValidationError(f"invalid vault id: {vault!r}")
    return vault


def validate_issuer_hex(issuer_hex: str) -> str:
    if not isinstance(issuer_hex, str) or not HEX64_RE.match(issuer_hex):
        raise ValidationError("issuer_hex must be a 64-character hex Ed25519 public key")
    return issuer_hex.lower()


def vault_slug(vault: str) -> str:
    cleaned = re.sub(r"[^a-zA-Z0-9-]", "-", vault).strip("-")[:20] or "vault"
    suffix = hashlib.sha256(vault.encode("utf-8")).hexdigest()[:8]
    return f"{cleaned}-{suffix}"


def has_run_prefix(name: str, run: str) -> bool:
    return bool(name) and (name == run or name.startswith(f"{run}-"))


def parse_task_definition_arn(arn: str) -> tuple[str, str, str, str] | None:
    if not isinstance(arn, str):
        return None
    match = TASK_DEF_ARN_RE.match(arn)
    if not match:
        return None
    region, account_id, family, revision = match.groups()
    return region, account_id, family, revision


def inspect_elf_header(path: Path) -> tuple[int, bool]:
    """Return (e_machine, is_static) for a 64-bit little-endian Linux ELF binary."""
    if not path.is_file():
        raise ValidationError(f"missing binary file: {path}")
    data = path.read_bytes()
    if len(data) < 64:
        raise ValidationError(f"file too small to be ELF64: {path}")
    if data[:4] != ELF_MAGIC or data[4] != ELFCLASS64 or data[5] != ELFDATA2LSB:
        raise ValidationError(f"not a 64-bit little-endian ELF binary: {path}")
    e_machine = struct.unpack_from("<H", data, 18)[0]
    e_phoff = struct.unpack_from("<Q", data, 32)[0]
    e_phentsize = struct.unpack_from("<H", data, 54)[0]
    e_phnum = struct.unpack_from("<H", data, 56)[0]
    if e_phnum > 0 and (e_phentsize < 56 or e_phoff + e_phentsize * e_phnum > len(data)):
        raise ValidationError(f"truncated ELF program headers: {path}")
    has_interp = False
    for idx in range(e_phnum):
        p_type = struct.unpack_from("<I", data, e_phoff + idx * e_phentsize)[0]
        if p_type == PT_INTERP:
            has_interp = True
            break
    return e_machine, not has_interp


def validate_artifacts_dir(artifacts: Path) -> dict[str, Path]:
    if not isinstance(artifacts, Path):
        artifacts = Path(artifacts)
    if not artifacts.is_dir():
        raise ValidationError(f"artifacts directory does not exist: {artifacts}")
    paths: dict[str, Path] = {}
    for name in REQUIRED_ARTIFACTS:
        p = artifacts / name
        if not p.is_file() or p.stat().st_size == 0:
            raise ValidationError(f"missing or empty artifact {name!r} in {artifacts}")
        paths[name] = p
    for name in REQUIRED_ELF_BINARIES:
        e_machine, is_static = inspect_elf_header(paths[name])
        if e_machine != EM_AARCH64:
            raise ValidationError(f"artifact {name!r} must be Linux ARM64 (EM_AARCH64), got e_machine={e_machine}")
        if not is_static:
            raise ValidationError(f"artifact {name!r} must be statically linked (found PT_INTERP)")
    ca_text = paths["ca-certificates.crt"].read_text(encoding="utf-8", errors="strict")
    if "-----BEGIN CERTIFICATE-----" not in ca_text or "-----END CERTIFICATE-----" not in ca_text:
        raise ValidationError("ca-certificates.crt must contain at least one PEM certificate")
    return paths


def build_vault_task_policy(bucket: str, vault: str) -> dict[str, Any]:
    return {
        "Version": "2012-10-17",
        "Statement": [
            {
                "Sid": "ReadVaultObjectsAndInbox",
                "Effect": "Allow",
                "Action": ["s3:GetObject"],
                "Resource": [
                    f"arn:aws:s3:::{bucket}/objects/{vault}/*",
                    f"arn:aws:s3:::{bucket}/mail/{vault}/in/*",
                ],
            },
            {
                "Sid": "WriteVaultOutbox",
                "Effect": "Allow",
                "Action": ["s3:PutObject"],
                "Resource": [f"arn:aws:s3:::{bucket}/mail/{vault}/out/*"],
            },
        ],
    }


def build_vault_task_permissions_boundary(bucket: str, vault: str) -> dict[str, Any]:
    """Build a vault-scoped IAM permissions boundary capping the task role to one vault's S3 paths."""
    return build_vault_task_policy(bucket, vault)


def _decode_iam_policy_document(raw: Any) -> dict[str, Any] | None:
    if isinstance(raw, Mapping):
        return dict(raw)
    if isinstance(raw, str):
        try:
            decoded = json.loads(urllib.parse.unquote(raw))
        except (json.JSONDecodeError, TypeError, ValueError):
            return None
        if isinstance(decoded, Mapping):
            return dict(decoded)
    return None


def _is_task_definition_not_found(exc: ClientError) -> bool:
    code = _client_error_code(exc)
    if code == "ResourceNotFoundException":
        return True
    msg = _client_error_message(exc).lower()
    return code in ("ClientException", "InvalidParameterException") and any(
        needle in msg for needle in ("not found", "does not exist", "unable to describe", "cannot find")
    )


def build_task_trust_policy(account_id: str, region: str) -> dict[str, Any]:
    return {
        "Version": "2012-10-17",
        "Statement": [
            {
                "Effect": "Allow",
                "Principal": {"Service": "ecs-tasks.amazonaws.com"},
                "Action": "sts:AssumeRole",
                "Condition": {
                    "StringEquals": {"aws:SourceAccount": account_id},
                    "ArnLike": {"aws:SourceArn": f"arn:aws:ecs:{region}:{account_id}:*"},
                },
            }
        ],
    }


def build_reader_task_definition(
    *,
    run: str,
    vault: str,
    issuer_hex: str,
    bucket: str,
    region: str,
    image_ref: str,
    execution_role_arn: str,
    task_role_arn: str,
    cpu: str,
    memory: str,
    tmpfs_size_mib: int,
    attestation_policy_b64: str | None = None,
) -> dict[str, Any]:
    task_def: dict[str, Any] = {
        "family": f"{run}-reader-{vault_slug(vault)}",
        "networkMode": "awsvpc",
        "requiresCompatibilities": ["MANAGED_INSTANCES"],
        "cpu": cpu,
        "memory": memory,
        "executionRoleArn": execution_role_arn,
        "taskRoleArn": task_role_arn,
        "runtimePlatform": {
            "cpuArchitecture": "ARM64",
            "operatingSystemFamily": "LINUX",
        },
        "containerDefinitions": [
            {
                "name": "reader",
                "image": image_ref,
                "essential": True,
                "entryPoint": ["/relay"],
                "command": [
                    "--vault",
                    vault,
                    "--issuer",
                    issuer_hex,
                    "--bucket",
                    bucket,
                    "--region",
                    region,
                ],
                "user": "0:0",
                "privileged": False,
                "readonlyRootFilesystem": True,
                "environment": [
                    {"name": "TMPDIR", "value": "/tmp"},
                    {"name": "SSL_CERT_FILE", "value": "/etc/ssl/certs/ca-certificates.crt"},
                ],
                "linuxParameters": {
                    "capabilities": {"drop": ["ALL"]},
                    "tmpfs": [
                        {
                            "containerPath": "/tmp",
                            "size": tmpfs_size_mib,
                            "mountOptions": ["rw", "nosuid", "nodev", "noexec"],
                        }
                    ],
                },
            }
        ],
    }
    if attestation_policy_b64 is not None:
        task_def["trustedExecutionConfiguration"] = {
            "isolationMode": EXPECTED_ISOLATION_MODE,
            "attestationPolicy": attestation_policy_b64,
        }
    return task_def


def build_reservation_task_definition(
    *,
    run: str,
    image_ref: str,
    execution_role_arn: str,
    cpu: str,
    memory: str,
    attestation_policy_b64: str | None = None,
) -> dict[str, Any]:
    task_def: dict[str, Any] = {
        "family": f"{run}-reserve",
        "networkMode": "awsvpc",
        "requiresCompatibilities": ["MANAGED_INSTANCES"],
        "cpu": cpu,
        "memory": memory,
        "executionRoleArn": execution_role_arn,
        "runtimePlatform": {
            "cpuArchitecture": "ARM64",
            "operatingSystemFamily": "LINUX",
        },
        "containerDefinitions": [
            {
                "name": "pause",
                "image": image_ref,
                "essential": True,
                "entryPoint": ["/pause"],
                "command": [],
                "user": "65532:65532",
                "privileged": False,
                "readonlyRootFilesystem": True,
                "linuxParameters": {
                    "capabilities": {"drop": ["ALL"]},
                },
            }
        ],
    }
    if attestation_policy_b64 is not None:
        task_def["trustedExecutionConfiguration"] = {
            "isolationMode": EXPECTED_ISOLATION_MODE,
            "attestationPolicy": attestation_policy_b64,
        }
    return task_def


def _validate_base64_nonempty(value: Any, label: str) -> str:
    if not isinstance(value, str) or not value.strip():
        raise GenpolicyError(f"{label} must be a non-empty base64 string")
    cleaned = "".join(value.split())
    try:
        decoded = base64.b64decode(cleaned, validate=True)
    except Exception as exc:
        raise GenpolicyError(f"{label} is not valid base64: {exc}") from exc
    if not decoded:
        raise GenpolicyError(f"{label} decoded to empty bytes")
    return cleaned


def verify_reader_task_definition(
    task_def: Mapping[str, Any],
    *,
    vault: str,
    issuer_hex: str,
    bucket: str,
    region: str,
    min_tmpfs_mib: int = MIN_TMPFS_MIB,
    require_attestation_policy: bool = True,
) -> None:
    if task_def.get("networkMode") != "awsvpc":
        raise LaunchError("reader task definition must use awsvpc networkMode")
    compat = task_def.get("requiresCompatibilities") or []
    if "MANAGED_INSTANCES" not in compat:
        raise LaunchError("reader task definition must require MANAGED_INSTANCES")
    rp = task_def.get("runtimePlatform") or {}
    if rp.get("cpuArchitecture") != "ARM64" or rp.get("operatingSystemFamily") != "LINUX":
        raise LaunchError("reader task definition must target LINUX/ARM64")
    if task_def.get("volumes"):
        raise LaunchError("reader task definition must not mount host or persistent volumes")
    containers = task_def.get("containerDefinitions") or []
    if len(containers) != 1:
        raise LaunchError(f"reader task definition must have exactly 1 container, got {len(containers)}")
    c = containers[0]
    image = c.get("image", "")
    if "@sha256:" not in image or not DIGEST_RE.match("sha256:" + image.rsplit("@sha256:", 1)[1]):
        raise LaunchError(f"reader container image must be pinned by sha256 digest, got {image!r}")
    if c.get("entryPoint") != ["/relay"]:
        raise LaunchError(f"reader container entryPoint must be ['/relay'], got {c.get('entryPoint')!r}")
    expected_cmd = ["--vault", vault, "--issuer", issuer_hex, "--bucket", bucket, "--region", region]
    if c.get("command") != expected_cmd:
        raise LaunchError(f"reader container command mismatch: expected {expected_cmd!r}, got {c.get('command')!r}")
    if c.get("readonlyRootFilesystem") is not True:
        raise LaunchError("reader container must enforce readonlyRootFilesystem=True")
    if c.get("privileged") is True:
        raise LaunchError("reader container cannot be privileged")
    if c.get("logConfiguration"):
        raise LaunchError("reader container must not configure parent logConfiguration")

    env_map = {item["name"]: item["value"] for item in (c.get("environment") or []) if "name" in item and "value" in item}
    tmpdir = env_map.get("TMPDIR", "")
    if not tmpdir.startswith("/"):
        raise LaunchError(f"guest TMPDIR must be an absolute path, got {tmpdir!r}")
    normalized_tmpdir = os.path.normpath(tmpdir)
    tmpfs_mounts = (c.get("linuxParameters") or {}).get("tmpfs") or []
    matching_tmpfs = [
        m for m in tmpfs_mounts if os.path.normpath(str(m.get("containerPath", ""))) == normalized_tmpdir
    ]
    if not matching_tmpfs:
        raise LaunchError(f"guest TMPDIR {normalized_tmpdir!r} has no matching tmpfs mount")
    mount = matching_tmpfs[0]
    size = mount.get("size")
    if not isinstance(size, int) or isinstance(size, bool) or size < min_tmpfs_mib:
        raise LaunchError(f"guest TMPDIR tmpfs size must be >= {min_tmpfs_mib} MiB, got {size!r}")
    opts = set(mount.get("mountOptions") or [])
    if "ro" in opts:
        raise LaunchError("guest TMPDIR tmpfs cannot be read-only")
    missing_opts = {"noexec", "nosuid", "nodev"} - opts
    if missing_opts:
        raise LaunchError(f"guest TMPDIR tmpfs missing required mountOptions: {sorted(missing_opts)}")

    if require_attestation_policy:
        tec = task_def.get("trustedExecutionConfiguration") or {}
        if tec.get("isolationMode") != EXPECTED_ISOLATION_MODE:
            raise LaunchError(
                f"reader task definition must use {EXPECTED_ISOLATION_MODE}, got {tec.get('isolationMode')!r}"
            )
        _validate_base64_nonempty(tec.get("attestationPolicy"), "attestationPolicy")


def parse_sha256sum_manifest(text: str) -> dict[str, str]:
    entries: dict[str, str] = {}
    for raw_line in text.splitlines():
        line = raw_line.strip()
        if not line:
            continue
        match = SHA256_LINE_RE.match(line)
        if not match:
            raise GenpolicyError(f"malformed SHA256SUM entry: {line!r}")
        digest, _, filename = match.groups()
        entries[filename] = digest.lower()
    if not entries:
        raise GenpolicyError("SHA256SUM manifest is empty")
    return entries


def _sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as fh:
        for chunk in iter(lambda: fh.read(65536), b""):
            h.update(chunk)
    return h.hexdigest().lower()


def verify_genpolicy_bundle(
    bundle_dir: Path,
    pubkey_path: Path,
    runner: CommandRunner,
) -> tuple[Path, str]:
    """Verify official AWS Nitro Sandboxes signature and SHA-256 manifest, then extract genpolicy."""
    if not pubkey_path.is_file():
        raise GenpolicyError(f"missing official AWS public key: {pubkey_path}")
    tar_path = bundle_dir / "nitro-sandboxes-runtime.tar.gz"
    manifest_path = bundle_dir / "SHA256SUM"
    sig_path = bundle_dir / "SHA256SUM.sig"
    for p in (tar_path, manifest_path, sig_path):
        if not p.is_file():
            raise GenpolicyError(f"missing genpolicy bundle file: {p}")

    sig_res = runner.run(
        [
            "openssl",
            "dgst",
            "-sha384",
            "-verify",
            str(pubkey_path),
            "-signature",
            str(sig_path),
            str(manifest_path),
        ]
    )
    if sig_res.returncode != 0 or "Verified OK" not in sig_res.stdout:
        raise GenpolicyError(
            f"AWS signature verification failed for {manifest_path}: rc={sig_res.returncode} "
            f"stdout={sig_res.stdout.strip()!r} stderr={sig_res.stderr.strip()!r}"
        )

    manifest = parse_sha256sum_manifest(manifest_path.read_text(encoding="utf-8", errors="strict"))
    expected_tar = manifest.get("nitro-sandboxes-runtime.tar.gz")
    if not expected_tar:
        raise GenpolicyError("SHA256SUM manifest does not include nitro-sandboxes-runtime.tar.gz")
    actual_tar = _sha256_file(tar_path)
    if actual_tar != expected_tar:
        raise GenpolicyError(
            f"nitro-sandboxes-runtime.tar.gz SHA-256 mismatch: expected {expected_tar}, got {actual_tar}"
        )

    verified_dir = bundle_dir / ".verified"
    verified_dir.mkdir(parents=True, exist_ok=True)
    target_bin = verified_dir / "ecs-nitro-sandbox-genpolicy"

    with tarfile.open(tar_path, mode="r:gz") as tf:
        matched: tarfile.TarInfo | None = None
        for member in tf.getmembers():
            norm = os.path.normpath(member.name)
            if norm.startswith("..") or os.path.isabs(member.name):
                raise GenpolicyError(f"unsafe path in runtime archive: {member.name!r}")
            if norm == "ecs-nitro-sandbox-genpolicy":
                if not member.isfile():
                    raise GenpolicyError("ecs-nitro-sandbox-genpolicy archive entry is not a regular file")
                matched = member
                break
        if matched is None:
            raise GenpolicyError("ecs-nitro-sandbox-genpolicy not found in nitro-sandboxes-runtime.tar.gz")
        extracted = tf.extractfile(matched)
        if extracted is None:
            raise GenpolicyError("failed to read ecs-nitro-sandbox-genpolicy from archive")
        tmp_out = verified_dir / f".ecs-nitro-sandbox-genpolicy.{os.getpid()}.tmp"
        try:
            with tmp_out.open("wb") as out_fh:
                shutil.copyfileobj(extracted, out_fh)
            os.chmod(tmp_out, 0o555)
            actual_bin = _sha256_file(tmp_out)
            expected_bin = manifest.get("ecs-nitro-sandbox-genpolicy")
            if expected_bin and actual_bin != expected_bin:
                raise GenpolicyError(
                    f"ecs-nitro-sandbox-genpolicy SHA-256 mismatch: expected {expected_bin}, got {actual_bin}"
                )
            e_machine, _ = inspect_elf_header(tmp_out)
            if e_machine not in (EM_AARCH64, EM_X86_64):
                raise GenpolicyError(f"unexpected genpolicy ELF architecture: e_machine={e_machine}")
            os.replace(tmp_out, target_bin)
        finally:
            if tmp_out.exists():
                tmp_out.unlink(missing_ok=True)

    return target_bin, actual_bin


def parse_genpolicy_envelope(output: str) -> str:
    return _validate_base64_nonempty(output, "ecs-nitro-sandbox-genpolicy envelope")


def parse_genpolicy_pcrs(output: str) -> str:
    raw = output.strip()
    if not raw:
        raise GenpolicyError("ecs-nitro-sandbox-genpolicy --output pcrs returned empty output")
    try:
        parsed: Any = json.loads(raw)
    except json.JSONDecodeError:
        try:
            parsed = json.loads("{" + raw.rstrip(",") + "}")
        except json.JSONDecodeError as exc:
            raise GenpolicyError(f"failed to parse genpolicy PCR output as JSON: {exc}") from exc

    if not isinstance(parsed, Mapping):
        raise GenpolicyError("genpolicy PCR output must be a JSON object")

    flat: dict[str, Any] = {}

    def _collect(node: Mapping[str, Any]) -> None:
        for k, v in node.items():
            if isinstance(v, Mapping):
                _collect(v)
            else:
                flat[k] = v

    _collect(parsed)

    for key in ("kms:RecipientAttestation:PCR8:ServiceName", "kms:RecipientAttestation:PCR8.ServiceName", "PCR8:ServiceName"):
        if key in flat:
            svc = flat[key]
            if svc != EXPECTED_PCR8_SERVICE_NAME:
                raise GenpolicyError(
                    f"unexpected PCR8 service name {svc!r}; stock ECS trusted image requires {EXPECTED_PCR8_SERVICE_NAME!r}"
                )

    pcr17_val: Any = None
    for key in ("kms:RecipientAttestation:PCR17", "PCR17", "pcr17"):
        if key in flat:
            pcr17_val = flat[key]
            break

    if not isinstance(pcr17_val, str) or not HEX96_RE.match(pcr17_val):
        raise GenpolicyError(f"invalid or missing SHA-384 PCR17 value in genpolicy output: {pcr17_val!r}")
    return pcr17_val.lower()


def _tags_to_dict(tags: Sequence[Mapping[str, str]] | None) -> dict[str, str]:
    out: dict[str, str] = {}
    for item in tags or ():
        key = item.get("Key") or item.get("key")
        val = item.get("Value") or item.get("value")
        if key is not None and val is not None:
            out[key] = val
    return out


def _client_error_code(exc: ClientError) -> str:
    return str(exc.response.get("Error", {}).get("Code", ""))


def _client_error_message(exc: ClientError) -> str:
    return str(exc.response.get("Error", {}).get("Message", ""))


def _hash_files(paths: Sequence[tuple[str, Path]]) -> str:
    h = hashlib.sha256()
    for name, path in sorted(paths, key=lambda pair: pair[0]):
        h.update(name.encode("utf-8"))
        h.update(b"\x00")
        h.update(path.read_bytes())
        h.update(b"\x00")
    return h.hexdigest()[:12]


class Managed:
    """Amazon ECS Managed Instances CONFIDENTIAL_SANDBOX launch and scaling adapter."""

    def __init__(
        self,
        session: boto3.Session,
        run: str,
        bucket: str,
        network: dict[str, str],
        *,
        allow_ecs_compute_role: bool = False,
        scale_in_after: int = 30,
        tmpfs_size_mib: int = MIN_TMPFS_MIB,
        reader_cpu: str = "512",
        reader_memory: str = "1024",
        reserve_cpu: str = "256",
        reserve_memory: str = "512",
        preferred_instance_types: Sequence[str] = DEFAULT_GRAVITON_INSTANCE_TYPES,
        genpolicy_bundle_dir: Path | None = None,
        runner: CommandRunner | None = None,
        sleep_fn: Callable[[float], None] = time.sleep,
        monotonic_fn: Callable[[], float] = time.monotonic,
        stack_timeout_s: float = 900.0,
        drain_timeout_s: float = 300.0,
        poll_interval_s: float = 5.0,
    ) -> None:
        if session is None or not hasattr(session, "client"):
            raise ValidationError("session must be a boto3.Session")
        region = getattr(session, "region_name", None)
        if not isinstance(region, str) or not region.strip():
            raise ValidationError("boto3.Session must configure an explicit AWS region")
        if not isinstance(scale_in_after, int) or isinstance(scale_in_after, bool) or not (0 <= scale_in_after <= MAX_SCALE_IN_AFTER):
            raise ValidationError(f"scale_in_after must be an integer between 0 and {MAX_SCALE_IN_AFTER}")
        if not isinstance(tmpfs_size_mib, int) or isinstance(tmpfs_size_mib, bool) or tmpfs_size_mib < MIN_TMPFS_MIB:
            raise ValidationError(f"tmpfs_size_mib must be an integer >= {MIN_TMPFS_MIB}")
        if not preferred_instance_types:
            raise ValidationError("preferred_instance_types cannot be empty")

        self.session = session
        self.region = region
        self.run = validate_run_id(run)
        self.bucket = validate_bucket_name(bucket)
        self.network = parse_network(network)

        self.stack_name = f"{self.run}-managed"
        self.cluster_name = self.run
        self.capacity_provider_name = f"{self.run}-managed-cp"
        self.repository_name = self.run
        self.reserve_family = f"{self.run}-reserve"

        self._allow_ecs_compute_role = allow_ecs_compute_role
        self._scale_in_after = scale_in_after
        self._tmpfs_size_mib = tmpfs_size_mib
        self._reader_cpu = reader_cpu
        self._reader_memory = reader_memory
        self._reserve_cpu = reserve_cpu
        self._reserve_memory = reserve_memory
        self._preferred_instance_types = tuple(preferred_instance_types)
        self._genpolicy_bundle_dir = Path(genpolicy_bundle_dir) if genpolicy_bundle_dir is not None else None
        self._runner: CommandRunner = runner if runner is not None else SubprocessRunner()
        self._sleep = sleep_fn
        self._monotonic = monotonic_fn
        self._stack_timeout_s = stack_timeout_s
        self._drain_timeout_s = drain_timeout_s
        self._poll_interval_s = poll_interval_s

        self._sts = session.client("sts", region_name=self.region)
        self._iam = session.client("iam", region_name=self.region)
        self._ec2 = session.client("ec2", region_name=self.region)
        self._cfn = session.client("cloudformation", region_name=self.region)
        self._ecr = session.client("ecr", region_name=self.region)
        self._ecs = session.client("ecs", region_name=self.region)

        self._account_id: str | None = None
        self._stack_outputs: dict[str, str] | None = None
        self._reader_image_ref: str | None = None
        self._pause_image_ref: str | None = None
        self._reserve_task_def_arn: str | None = None
        self._prepared: dict[str, PreparedVault] = {}
        self._verified_genpolicy: tuple[Path, str] | None = None
        self._genpolicy_docker_image: str | None = None
        self.last_task_definition_cleanup: TaskDefinitionCleanupEvidence | None = None

    def create(self, artifacts: Path) -> dict[str, Any]:
        artifact_paths = validate_artifacts_dir(Path(artifacts))
        account_id = self._get_account_id()
        self._verify_service_linked_roles()

        existing_stack = self._describe_stack_if_exists()
        cap_state = self._reconcile_host_subnet_cap(allow_existing_hosts=existing_stack is not None)
        selected = self._select_eligible_instance_type(cap_state.availability_zone)

        outputs = self._ensure_stack(existing_stack, selected)
        self._verify_capacity_provider()
        self._verify_stack_role_boundaries(outputs)

        repo_uri = outputs["RepositoryUri"]
        self._docker_login_ecr(account_id, repo_uri)

        self._reader_image_ref = self._build_and_push_reader_image(artifact_paths, repo_uri)
        self._pause_image_ref = self._build_and_push_pause_image(repo_uri)

        return {
            "account_id": account_id,
            "region": self.region,
            "stack_name": self.stack_name,
            "cluster": self.cluster_name,
            "capacity_provider": self.capacity_provider_name,
            "repository_uri": repo_uri,
            "reader_image": self._reader_image_ref,
            "pause_image": self._pause_image_ref,
            "instance_type": selected.instance_type,
            "availability_zone": cap_state.availability_zone,
            "reservation_enis": list(cap_state.reservation_eni_ids),
        }

    def prepare(self, vault: str, issuer_hex: str) -> dict[str, str]:
        vault_id = validate_vault_id(vault)
        normalized_issuer = validate_issuer_hex(issuer_hex)
        outputs = self._ensure_stack_outputs()
        reader_image = self._resolve_reader_image(outputs["RepositoryUri"])

        role_name, role_arn, boundary_name, boundary_arn = self._ensure_vault_task_role(vault_id)
        unsigned_td = build_reader_task_definition(
            run=self.run,
            vault=vault_id,
            issuer_hex=normalized_issuer,
            bucket=self.bucket,
            region=self.region,
            image_ref=reader_image,
            execution_role_arn=outputs["TaskExecutionRoleArn"],
            task_role_arn=role_arn,
            cpu=self._reader_cpu,
            memory=self._reader_memory,
            tmpfs_size_mib=self._tmpfs_size_mib,
        )
        verify_reader_task_definition(
            unsigned_td,
            vault=vault_id,
            issuer_hex=normalized_issuer,
            bucket=self.bucket,
            region=self.region,
            min_tmpfs_mib=self._tmpfs_size_mib,
            require_attestation_policy=False,
        )

        attestation_b64, pcr17 = self._generate_attestation(unsigned_td)
        signed_td = build_reader_task_definition(
            run=self.run,
            vault=vault_id,
            issuer_hex=normalized_issuer,
            bucket=self.bucket,
            region=self.region,
            image_ref=reader_image,
            execution_role_arn=outputs["TaskExecutionRoleArn"],
            task_role_arn=role_arn,
            cpu=self._reader_cpu,
            memory=self._reader_memory,
            tmpfs_size_mib=self._tmpfs_size_mib,
            attestation_policy_b64=attestation_b64,
        )
        verify_reader_task_definition(
            signed_td,
            vault=vault_id,
            issuer_hex=normalized_issuer,
            bucket=self.bucket,
            region=self.region,
            min_tmpfs_mib=self._tmpfs_size_mib,
            require_attestation_policy=True,
        )

        resp = self._ecs.register_task_definition(
            **signed_td,
            tags=[
                {"key": "RunId", "value": self.run},
                {"key": "Vault", "value": vault_id},
                {"key": "Role", "value": "reader"},
            ],
        )
        registered = resp.get("taskDefinition") or {}
        td_arn = registered.get("taskDefinitionArn", "")
        if not td_arn:
            raise LaunchError("register_task_definition returned no taskDefinitionArn")
        verify_reader_task_definition(
            registered,
            vault=vault_id,
            issuer_hex=normalized_issuer,
            bucket=self.bucket,
            region=self.region,
            min_tmpfs_mib=self._tmpfs_size_mib,
            require_attestation_policy=True,
        )

        self._prepared[vault_id] = PreparedVault(
            vault=vault_id,
            issuer_hex=normalized_issuer,
            task_role_name=role_name,
            task_role_arn=role_arn,
            task_definition_family=signed_td["family"],
            task_definition_arn=td_arn,
            image_ref=reader_image,
            pcr17=pcr17,
            attestation_policy_b64=attestation_b64,
            task_boundary_name=boundary_name,
            task_boundary_arn=boundary_arn,
        )
        return {"pcr17": pcr17, "pcr8_service_name": EXPECTED_PCR8_SERVICE_NAME}

    def start(self, vault: str) -> str:
        vault_id = validate_vault_id(vault)
        prepared = self._prepared.get(vault_id)
        if prepared is None:
            raise LaunchError(f"vault {vault_id!r} must be prepared before start()")

        self._assert_host_limits()
        resp = self._ecs.run_task(
            cluster=self.cluster_name,
            taskDefinition=prepared.task_definition_arn,
            count=1,
            capacityProviderStrategy=[{"capacityProvider": self.capacity_provider_name, "weight": 1}],
            networkConfiguration={
                "awsvpcConfiguration": {
                    "subnets": [self.network.task_subnet],
                    "securityGroups": [self.network.security_group],
                    "assignPublicIp": "DISABLED",
                }
            },
            enableExecuteCommand=False,
            propagateTags="TASK_DEFINITION",
            group=f"{self.run}:reader:{vault_id}",
            startedBy=self.run,
            tags=[
                {"key": "RunId", "value": self.run},
                {"key": "Vault", "value": vault_id},
                {"key": "Role", "value": "reader"},
            ],
        )
        failures = resp.get("failures") or []
        tasks = resp.get("tasks") or []
        if failures or len(tasks) != 1 or not tasks[0].get("taskArn"):
            raise LaunchError(f"run_task failed for vault {vault_id!r}: failures={failures!r}")
        task = tasks[0]
        task_arn = str(task["taskArn"])
        try:
            self._verify_launched_task_confidential(task)
            self._assert_host_limits()
        except Exception:
            self._best_effort_stop_task(task_arn, f"{self.run} failed confidentiality or host-cap verification")
            raise
        return task_arn

    def stop(self, handle: str) -> None:
        self._validate_task_handle(handle)
        try:
            self._ecs.stop_task(
                cluster=self.cluster_name,
                task=handle,
                reason=f"{self.run} stop requested",
            )
        except ClientError as exc:
            code = _client_error_code(exc)
            msg = _client_error_message(exc).lower()
            if code in ("TaskNotFoundException", "ClusterNotFoundException") or (
                code == "ClientException" and ("not found" in msg or "already stopped" in msg)
            ):
                return
            raise ManagedError(f"stop_task failed for {handle}: {exc}") from exc

    def floor(self, count: int) -> list[str]:
        if not isinstance(count, int) or isinstance(count, bool):
            raise ValidationError(f"floor count must be an int, got {count!r}")
        if count < 0:
            raise ValidationError(f"floor count cannot be negative: {count}")
        if count > HOST_CAP_MAX_HOSTS:
            raise HostCapError(
                f"requested host floor {count} exceeds R2 host cap of {HOST_CAP_MAX_HOSTS}"
            )

        active = self._list_active_reservation_tasks()
        if len(active) > count:
            to_stop = active[count:]
            for arn in to_stop:
                self.stop(arn)
            return active[:count]

        if len(active) < count:
            self._assert_host_limits()
            td_arn = self._ensure_reservation_task_definition()
            needed = count - len(active)
            launched: list[str] = []
            try:
                resp = self._ecs.run_task(
                    cluster=self.cluster_name,
                    taskDefinition=td_arn,
                    count=needed,
                    capacityProviderStrategy=[{"capacityProvider": self.capacity_provider_name, "weight": 1}],
                    networkConfiguration={
                        "awsvpcConfiguration": {
                            "subnets": [self.network.task_subnet],
                            "securityGroups": [self.network.security_group],
                            "assignPublicIp": "DISABLED",
                        }
                    },
                    placementConstraints=[{"type": "distinctInstance"}],
                    enableExecuteCommand=False,
                    propagateTags="TASK_DEFINITION",
                    group=f"{self.run}:reserve",
                    startedBy=self.run,
                    tags=[
                        {"key": "RunId", "value": self.run},
                        {"key": "Role", "value": "reservation"},
                    ],
                )
                failures = resp.get("failures") or []
                tasks = resp.get("tasks") or []
                for task in tasks:
                    if task.get("taskArn"):
                        launched.append(str(task["taskArn"]))
                if failures or len(tasks) != needed:
                    raise LaunchError(
                        f"failed to launch {needed} reservation task(s): failures={failures!r}"
                    )
                for task in tasks:
                    self._verify_launched_task_confidential(task)
                self._assert_host_limits()
            except Exception:
                for arn in launched:
                    self._best_effort_stop_task(arn, f"{self.run} reservation launch rollback")
                raise
            return active + launched

        return active

    def hosts(self) -> list[str]:
        arns = self._list_cluster_container_instance_arns()
        if not arns:
            return []
        ids: set[str] = set()
        for start in range(0, len(arns), 100):
            batch = arns[start : start + 100]
            resp = self._ecs.describe_container_instances(
                cluster=self.cluster_name,
                containerInstances=batch,
            )
            for ci in resp.get("containerInstances") or []:
                status = ci.get("status", "")
                if status in ("INACTIVE", "REGISTRATION_FAILED"):
                    continue
                ident = ci.get("ec2InstanceId") or ci.get("containerInstanceArn")
                if ident:
                    ids.add(str(ident))
        return sorted(ids)

    def healthy(self, handle: str) -> bool:
        try:
            self._validate_task_handle(handle)
        except ValidationError:
            return False
        try:
            resp = self._ecs.describe_tasks(cluster=self.cluster_name, tasks=[handle])
        except ClientError:
            return False
        if resp.get("failures"):
            return False
        tasks = resp.get("tasks") or []
        if len(tasks) != 1:
            return False
        task = tasks[0]
        if task.get("lastStatus") != "RUNNING" or task.get("desiredStatus") != "RUNNING":
            return False
        if task.get("healthStatus") == "UNHEALTHY":
            return False
        summary = task.get("trustedExecutionSummary") or {}
        if (
            summary.get("isolationMode") != EXPECTED_ISOLATION_MODE
            or summary.get("attestationPolicyStatus") != EXPECTED_ATTESTATION_STATUS
        ):
            return False
        containers = task.get("containers") or []
        if not containers:
            return False
        for c in containers:
            if c.get("lastStatus") != "RUNNING" or c.get("exitCode") is not None:
                return False
        return True

    def close(self) -> None:
        stack = self._describe_stack_if_exists()
        errors: list[str] = []

        def run_step(label: str, fn: Callable[[], None]) -> bool:
            try:
                fn()
                return True
            except (ManagedError, ClientError, OSError) as exc:
                errors.append(f"{label}: {exc}")
                return False

        if stack is not None and not (
            run_step("stop_tasks", self._stop_all_cluster_tasks)
            and run_step("drain_hosts", self._wait_for_zero_hosts)
        ):
            raise CleanupError("; ".join(errors))
        run_step("task_definitions", self._cleanup_task_definitions)
        run_step("vault_task_roles", self._cleanup_vault_task_roles)
        if stack is not None:
            run_step("ecr_empty", self._empty_ecr_repository)
            run_step("delete_stack", self._delete_stack_and_wait)

        self._prepared.clear()
        self._stack_outputs = None
        self._reserve_task_def_arn = None

        if errors:
            raise CleanupError("; ".join(errors))

    def _get_account_id(self) -> str:
        if self._account_id is None:
            ident = self._sts.get_caller_identity()
            account = ident.get("Account", "")
            if not re.match(r"^[0-9]{12}$", str(account)):
                raise PrerequisiteError(f"unexpected STS Account id: {account!r}")
            self._account_id = str(account)
        return self._account_id

    def _verify_service_linked_roles(self) -> None:
        missing: list[str] = []
        for role_name in REQUIRED_SLRS:
            try:
                resp = self._iam.get_role(RoleName=role_name)
                role = resp.get("Role") or {}
                path = str(role.get("Path", ""))
                if not path.startswith("/aws-service-role/"):
                    raise PrerequisiteError(
                        f"role {role_name!r} exists at unexpected path {path!r}, expected /aws-service-role/"
                    )
            except ClientError as exc:
                if _client_error_code(exc) == "NoSuchEntity":
                    if self._allow_ecs_compute_role and role_name == "AWSServiceRoleForECSCompute":
                        continue
                    missing.append(role_name)
                else:
                    raise PrerequisiteError(f"failed checking service-linked role {role_name!r}: {exc}") from exc
        if missing:
            raise PrerequisiteError(
                "missing prerequisite AWS service-linked role(s): "
                + ", ".join(missing)
                + "; refusing to create or modify shared IAM roles"
            )

    def _reconcile_host_subnet_cap(self, *, allow_existing_hosts: bool) -> HostCapState:
        subnet_resp = self._ec2.describe_subnets(
            SubnetIds=[self.network.host_subnet, self.network.task_subnet]
        )
        by_id = {s["SubnetId"]: s for s in subnet_resp.get("Subnets") or []}
        if self.network.host_subnet not in by_id:
            raise HostCapError(f"HostSubnet {self.network.host_subnet} not found")
        if self.network.task_subnet not in by_id:
            raise HostCapError(f"TaskSubnet {self.network.task_subnet} not found")

        host_sub = by_id[self.network.host_subnet]
        task_sub = by_id[self.network.task_subnet]

        for label, sub in (("HostSubnet", host_sub), ("TaskSubnet", task_sub)):
            if sub.get("VpcId") != self.network.vpc_id:
                raise HostCapError(
                    f"{label} {sub['SubnetId']} belongs to VPC {sub.get('VpcId')!r}, expected {self.network.vpc_id!r}"
                )
            if sub.get("State") != "available":
                raise HostCapError(f"{label} {sub['SubnetId']} is not available (state={sub.get('State')!r})")

        if host_sub.get("Ipv6CidrBlockAssociationSet") or host_sub.get("AssignIpv6AddressOnCreation"):
            raise HostCapError(f"HostSubnet {self.network.host_subnet} must be IPv4-only")
        cidr = str(host_sub.get("CidrBlock", ""))
        try:
            net = ipaddress.IPv4Network(cidr, strict=True)
        except ValueError as exc:
            raise HostCapError(f"HostSubnet has invalid IPv4 CIDR {cidr!r}") from exc
        if net.prefixlen != HOST_CAP_PREFIXLEN:
            raise HostCapError(
                f"HostSubnet must be IPv4 /{HOST_CAP_PREFIXLEN}, got {cidr}"
            )

        host_az = str(host_sub.get("AvailabilityZone", ""))
        task_az = str(task_sub.get("AvailabilityZone", ""))
        if not host_az or host_az != task_az:
            raise HostCapError(
                f"TaskSubnet AZ ({task_az!r}) must match HostSubnet AZ ({host_az!r}) for awsvpc ENI attachment"
            )
        task_free_ips = int(task_sub.get("AvailableIpAddressCount", 0))
        if task_free_ips < MIN_TASK_SUBNET_IPS:
            raise HostCapError(
                f"TaskSubnet {self.network.task_subnet} has only {task_free_ips} free IPs; need >= {MIN_TASK_SUBNET_IPS}"
            )

        sg_resp = self._ec2.describe_security_groups(GroupIds=[self.network.security_group])
        sgs = sg_resp.get("SecurityGroups") or []
        if len(sgs) != 1 or sgs[0].get("VpcId") != self.network.vpc_id:
            raise HostCapError(
                f"SecurityGroup {self.network.security_group} missing or outside VPC {self.network.vpc_id}"
            )

        live_host_ids = set(self.hosts()) if allow_existing_hosts else set()
        return self._verify_host_subnet_cap_invariants(
            availability_zone=host_az,
            cidr_block=cidr,
            allow_existing_hosts=allow_existing_hosts,
            live_host_ids=live_host_ids,
        )

    def _classify_host_subnet_enis(
        self,
        *,
        allow_existing_hosts: bool,
        live_host_ids: set[str] | None = None,
    ) -> tuple[list[dict[str, Any]], list[dict[str, Any]]]:
        enis = self._list_subnet_enis(self.network.host_subnet)
        reservation_enis: list[dict[str, Any]] = []
        owned_host_enis: list[dict[str, Any]] = []
        unknown_attached: list[tuple[dict[str, Any], str]] = []
        known_hosts = live_host_ids if live_host_ids is not None else set()

        for eni in enis:
            tags = _tags_to_dict(eni.get("TagSet"))
            eni_id = eni.get("NetworkInterfaceId", "<unknown>")
            status = eni.get("Status", "")
            attachment = eni.get("Attachment")
            attached_instance = attachment.get("InstanceId") if isinstance(attachment, Mapping) else None

            if tags.get("RunId") == self.run and tags.get("Purpose") == HOST_CAP_PURPOSE_TAG:
                if status != "available" or attachment is not None:
                    raise HostCapError(
                        f"reservation ENI {eni_id} must remain detached/available, got status={status!r}"
                    )
                reservation_enis.append(eni)
            elif allow_existing_hosts and (
                tags.get("RunId") == self.run
                or (attached_instance is not None and str(attached_instance) in known_hosts)
            ):
                owned_host_enis.append(eni)
            elif allow_existing_hosts and attached_instance:
                unknown_attached.append((eni, str(attached_instance)))
            else:
                raise HostCapError(
                    f"unexpected ENI {eni_id} in dedicated HostSubnet {self.network.host_subnet} "
                    f"(tags={tags!r}, status={status!r})"
                )

        if unknown_attached:
            inst_ids = sorted({iid for _, iid in unknown_attached})
            owned_inst_ids = self._find_run_owned_ec2_instances(inst_ids)
            for eni, iid in unknown_attached:
                if iid in owned_inst_ids:
                    owned_host_enis.append(eni)
                else:
                    eni_id = eni.get("NetworkInterfaceId", "<unknown>")
                    raise HostCapError(
                        f"unexpected ENI {eni_id} attached to non-run instance {iid} "
                        f"in dedicated HostSubnet {self.network.host_subnet}"
                    )

        return reservation_enis, owned_host_enis

    def _find_run_owned_ec2_instances(self, instance_ids: Sequence[str]) -> set[str]:
        if not instance_ids:
            return set()
        owned: set[str] = set()
        resp = self._ec2.describe_instances(InstanceIds=list(instance_ids), IncludeManagedResources=True)
        for res in resp.get("Reservations") or []:
            for inst in res.get("Instances") or []:
                tags = _tags_to_dict(inst.get("Tags"))
                if tags.get("RunId") == self.run and inst.get("InstanceId"):
                    owned.add(str(inst["InstanceId"]))
        return owned

    def _verify_host_subnet_cap_invariants(
        self,
        *,
        availability_zone: str,
        cidr_block: str,
        allow_existing_hosts: bool,
        live_host_ids: set[str] | None = None,
    ) -> HostCapState:
        reservation_enis, owned_host_enis = self._classify_host_subnet_enis(
            allow_existing_hosts=allow_existing_hosts,
            live_host_ids=live_host_ids,
        )
        if len(reservation_enis) != HOST_CAP_RESERVATION_COUNT:
            raise HostCapError(
                f"expected exactly {HOST_CAP_RESERVATION_COUNT} detached reservation ENIs in "
                f"{self.network.host_subnet}, found {len(reservation_enis)}"
            )
        if len(owned_host_enis) > HOST_CAP_MAX_HOSTS:
            raise HostCapError(
                f"found {len(owned_host_enis)} host ENIs in {self.network.host_subnet}, "
                f"exceeding max {HOST_CAP_MAX_HOSTS}"
            )
        sub_resp = self._ec2.describe_subnets(SubnetIds=[self.network.host_subnet])
        subs = sub_resp.get("Subnets") or []
        if len(subs) != 1:
            raise HostCapError(f"failed to re-describe HostSubnet {self.network.host_subnet}")
        avail = int(subs[0].get("AvailableIpAddressCount", -1))
        total_host_slots = avail + len(owned_host_enis)
        if avail < 0 or avail > HOST_CAP_MAX_HOSTS or total_host_slots != HOST_CAP_MAX_HOSTS:
            raise HostCapError(
                f"HostSubnet {self.network.host_subnet} cap invariant unmet: "
                f"available_ips={avail}, owned_host_enis={len(owned_host_enis)}, expected sum {HOST_CAP_MAX_HOSTS}"
            )
        eni_ids = tuple(sorted(str(e["NetworkInterfaceId"]) for e in reservation_enis))
        return HostCapState(
            host_subnet_id=self.network.host_subnet,
            availability_zone=availability_zone,
            cidr_block=cidr_block,
            reservation_eni_ids=eni_ids,
            available_ips=avail,
        )

    def _assert_host_limits(self) -> None:
        live_hosts = self.hosts()
        if len(live_hosts) > HOST_CAP_MAX_HOSTS:
            raise HostCapError(
                f"observed {len(live_hosts)} managed hosts in cluster {self.cluster_name} "
                f"({live_hosts}), exceeding cap of {HOST_CAP_MAX_HOSTS}"
            )
        sub_resp = self._ec2.describe_subnets(SubnetIds=[self.network.host_subnet])
        subs = sub_resp.get("Subnets") or []
        if len(subs) != 1:
            raise HostCapError(f"HostSubnet {self.network.host_subnet} not found")
        host_sub = subs[0]
        self._verify_host_subnet_cap_invariants(
            availability_zone=str(host_sub.get("AvailabilityZone", "")),
            cidr_block=str(host_sub.get("CidrBlock", "")),
            allow_existing_hosts=True,
            live_host_ids=set(live_hosts),
        )

    def _select_eligible_instance_type(self, availability_zone: str) -> SelectedInstanceType:
        offered_set: set[str] = set()
        next_token: str | None = None
        while True:
            kwargs: dict[str, Any] = {
                "LocationType": "availability-zone",
                "Filters": [
                    {"Name": "location", "Values": [availability_zone]},
                    {"Name": "instance-type", "Values": list(self._preferred_instance_types)},
                ],
            }
            if next_token:
                kwargs["NextToken"] = next_token
            resp = self._ec2.describe_instance_type_offerings(**kwargs)
            for item in resp.get("InstanceTypeOfferings") or []:
                itype = item.get("InstanceType")
                if itype:
                    offered_set.add(str(itype))
            next_token = resp.get("NextToken")
            if not next_token:
                break

        candidates = [t for t in self._preferred_instance_types if t in offered_set]
        if not candidates:
            raise PrerequisiteError(
                f"none of preferred Graviton instance types {list(self._preferred_instance_types)} "
                f"are offered in AZ {availability_zone} ({self.region})"
            )

        info_by_type: dict[str, dict[str, Any]] = {}
        for start in range(0, len(candidates), 100):
            batch = candidates[start : start + 100]
            resp = self._ec2.describe_instance_types(InstanceTypes=batch)
            for item in resp.get("InstanceTypes") or []:
                info_by_type[str(item["InstanceType"])] = item

        for itype in candidates:
            info = info_by_type.get(itype)
            if not info:
                continue
            if info.get("NitroEnclavesSupport") != "supported":
                continue
            if info.get("BareMetal") is True:
                continue
            archs = (info.get("ProcessorInfo") or {}).get("SupportedArchitectures") or []
            if "arm64" not in archs:
                continue
            vcpus = int((info.get("VCpuInfo") or {}).get("DefaultVCpus", 0))
            mem_mib = int((info.get("MemoryInfo") or {}).get("SizeInMiB", 0))
            if vcpus < 2 or mem_mib < 4096:
                continue
            return SelectedInstanceType(instance_type=itype, vcpus=vcpus, memory_mib=mem_mib)

        raise PrerequisiteError(
            f"no offered instance type in {candidates} supports ARM64 Nitro Enclaves in AZ {availability_zone}"
        )

    def _describe_stack_if_exists(self) -> dict[str, Any] | None:
        try:
            resp = self._cfn.describe_stacks(StackName=self.stack_name)
        except ClientError as exc:
            if _client_error_code(exc) == "ValidationError" and "does not exist" in _client_error_message(exc).lower():
                return None
            raise
        stacks = resp.get("Stacks") or []
        if not stacks:
            return None
        if stacks[0].get("StackStatus") == "DELETE_COMPLETE":
            return None
        if stacks[0].get("StackName") != self.stack_name or _tags_to_dict(stacks[0].get("Tags")).get("RunId") != self.run:
            raise CleanupError("managed stack ownership mismatch")
        return stacks[0]

    def _ensure_stack(
        self, existing_stack: dict[str, Any] | None, selected: SelectedInstanceType
    ) -> dict[str, str]:
        if existing_stack is None:
            template_body = STACK_TEMPLATE_PATH.read_text(encoding="utf-8")
            self._cfn.create_stack(
                StackName=self.stack_name,
                TemplateBody=template_body,
                Capabilities=["CAPABILITY_NAMED_IAM"],
                Parameters=[
                    {"ParameterKey": "RunId", "ParameterValue": self.run},
                    {"ParameterKey": "HostSubnet", "ParameterValue": self.network.host_subnet},
                    {"ParameterKey": "SecurityGroup", "ParameterValue": self.network.security_group},
                    {"ParameterKey": "InstanceType", "ParameterValue": selected.instance_type},
                    {"ParameterKey": "InstanceVCpu", "ParameterValue": str(selected.vcpus)},
                    {"ParameterKey": "InstanceMemoryMiB", "ParameterValue": str(selected.memory_mib)},
                    {"ParameterKey": "ScaleInAfter", "ParameterValue": str(self._scale_in_after)},
                ],
                Tags=[
                    {"Key": "RunId", "Value": self.run},
                    {"Key": "Component", "Value": "managed"},
                ],
                OnFailure="ROLLBACK",
            )
            stack = self._wait_for_stack_terminal(("CREATE_COMPLETE",))
        else:
            status = str(existing_stack.get("StackStatus", ""))
            if status in ("CREATE_IN_PROGRESS", "UPDATE_IN_PROGRESS"):
                stack = self._wait_for_stack_terminal(("CREATE_COMPLETE", "UPDATE_COMPLETE"))
            elif status in ("CREATE_COMPLETE", "UPDATE_COMPLETE"):
                stack = existing_stack
            else:
                raise ManagedError(f"existing stack {self.stack_name} is in unhealthy state {status!r}")

        outputs = {o["OutputKey"]: o["OutputValue"] for o in stack.get("Outputs") or []}
        for key in ("ClusterName", "CapacityProviderName", "RepositoryUri", "TaskExecutionRoleArn"):
            if not outputs.get(key):
                raise ManagedError(f"stack {self.stack_name} missing required output {key!r}")
        self._stack_outputs = outputs
        return outputs

    def _ensure_stack_outputs(self) -> dict[str, str]:
        if self._stack_outputs is not None:
            return self._stack_outputs
        stack = self._describe_stack_if_exists()
        if stack is None or stack.get("StackStatus") not in ("CREATE_COMPLETE", "UPDATE_COMPLETE"):
            raise ManagedError(f"stack {self.stack_name} is not active; call create() first")
        outputs = {o["OutputKey"]: o["OutputValue"] for o in stack.get("Outputs") or []}
        for key in ("ClusterName", "CapacityProviderName", "RepositoryUri", "TaskExecutionRoleArn"):
            if not outputs.get(key):
                raise ManagedError(f"stack {self.stack_name} missing required output {key!r}")
        self._stack_outputs = outputs
        return outputs

    def _wait_for_stack_terminal(self, success_statuses: Sequence[str]) -> dict[str, Any]:
        deadline = self._monotonic() + self._stack_timeout_s
        while True:
            stack = self._describe_stack_if_exists()
            if stack is None:
                raise ManagedError(f"stack {self.stack_name} disappeared while waiting")
            status = str(stack.get("StackStatus", ""))
            if status in success_statuses:
                return stack
            if not status.endswith("_IN_PROGRESS"):
                reason = stack.get("StackStatusReason", "")
                raise ManagedError(f"stack {self.stack_name} entered terminal state {status!r}: {reason}")
            if self._monotonic() >= deadline:
                raise ManagedError(f"timed out waiting for stack {self.stack_name} (last status {status!r})")
            self._sleep(self._poll_interval_s)

    def _verify_capacity_provider(self) -> None:
        # ECS rejects a cluster selector combined with a provider list.
        resp = self._ecs.describe_capacity_providers(cluster=self.cluster_name)
        cps = [cp for cp in resp.get("capacityProviders", []) if cp.get("name") == self.capacity_provider_name]
        if resp.get("failures") or resp.get("nextToken") or len(cps) != 1:
            raise HostCapError(f"capacity provider {self.capacity_provider_name!r} not found")
        cp = cps[0]
        if cp.get("status") != "ACTIVE":
            raise HostCapError(f"capacity provider {self.capacity_provider_name!r} status is {cp.get('status')!r}")
        mip = cp.get("managedInstancesProvider") or {}
        lt = mip.get("instanceLaunchTemplate") or {}
        if lt.get("nitroEnclavesEnabled") is not True:
            raise HostCapError("capacity provider must have nitroEnclavesEnabled=True")
        subnets = (lt.get("networkConfiguration") or {}).get("subnets") or []
        if subnets != [self.network.host_subnet]:
            raise HostCapError(
                f"capacity provider subnets must be exactly [{self.network.host_subnet!r}], got {subnets!r}"
            )
        local_storage = lt.get("localStorageConfiguration") or {}
        if local_storage.get("useLocalStorage") is True:
            raise HostCapError("capacity provider cannot enable useLocalStorage alongside Nitro Sandboxes")

    def _verify_stack_role_boundaries(self, outputs: Mapping[str, str]) -> None:
        account_id = self._get_account_id()
        expected_roles = (
            (
                f"{self.run}-ecs-instance-role",
                outputs.get("InstancePermissionsBoundaryArn")
                or f"arn:aws:iam::{account_id}:policy/{self.run}-ecs-instance-boundary",
            ),
            (
                f"{self.run}-ecs-infra-role",
                outputs.get("InfrastructurePermissionsBoundaryArn")
                or f"arn:aws:iam::{account_id}:policy/{self.run}-ecs-infra-boundary",
            ),
            (
                f"{self.run}-ecs-exec-role",
                outputs.get("TaskExecutionPermissionsBoundaryArn")
                or f"arn:aws:iam::{account_id}:policy/{self.run}-ecs-exec-boundary",
            ),
        )
        for role_name, expected_boundary_arn in expected_roles:
            try:
                role = (self._iam.get_role(RoleName=role_name) or {}).get("Role") or {}
            except ClientError as exc:
                raise ValidationError(f"managed stack role {role_name!r} could not be verified: {exc}") from exc
            actual_boundary = (role.get("PermissionsBoundary") or {}).get("PermissionsBoundaryArn")
            if actual_boundary != expected_boundary_arn:
                raise ValidationError(
                    f"managed stack role {role_name!r} permissions boundary mismatch: "
                    f"expected {expected_boundary_arn!r}, got {actual_boundary!r}"
                )

    def _docker_login_ecr(self, account_id: str, repo_uri: str) -> None:
        resp = self._ecr.get_authorization_token(registryIds=[account_id])
        auth_data = resp.get("authorizationData") or []
        if not auth_data or not auth_data[0].get("authorizationToken"):
            raise ManagedError("ECR get_authorization_token returned no token")
        decoded = base64.b64decode(auth_data[0]["authorizationToken"]).decode("utf-8")
        username, sep, password = decoded.partition(":")
        if not sep or not username or not password:
            raise ManagedError("malformed ECR authorization token")
        registry = repo_uri.split("/", 1)[0]
        res = self._runner.run(
            ["docker", "login", "--username", username, "--password-stdin", registry],
            input_text=password + "\n",
        )
        if res.returncode != 0:
            raise ManagedError(f"docker login to {registry} failed: {res.stderr.strip()}")

    def _lookup_ecr_image_digest(self, tag: str) -> str | None:
        try:
            resp = self._ecr.describe_images(
                repositoryName=self.repository_name,
                imageIds=[{"imageTag": tag}],
            )
        except ClientError as exc:
            if _client_error_code(exc) in ("ImageNotFoundException", "RepositoryNotFoundException"):
                return None
            raise
        details = resp.get("imageDetails") or []
        if not details:
            return None
        digest = str(details[0].get("imageDigest", ""))
        if not DIGEST_RE.match(digest):
            raise ManagedError(f"unexpected ECR imageDigest for tag {tag!r}: {digest!r}")
        return digest

    def _build_and_push_reader_image(self, artifact_paths: Mapping[str, Path], repo_uri: str) -> str:
        content_hash = _hash_files(
            [
                *[(name, path) for name, path in artifact_paths.items()],
                ("Dockerfile.reader", READER_DOCKERFILE_PATH),
            ]
        )
        tag = f"reader-{content_hash}"
        existing_digest = self._lookup_ecr_image_digest(tag)
        if existing_digest:
            return f"{repo_uri}@{existing_digest}"

        with tempfile.TemporaryDirectory(prefix=f"{self.run}-reader-ctx-") as tmp_str:
            ctx = Path(tmp_str)
            for name in REQUIRED_ARTIFACTS:
                dst = ctx / name
                shutil.copy2(artifact_paths[name], dst)
                mode = 0o555 if name in REQUIRED_ELF_BINARIES else 0o444
                os.chmod(dst, mode)
            tmp_mount = ctx / "tmp"
            tmp_mount.mkdir(mode=0o755)
            os.chmod(tmp_mount, 0o1777)
            shutil.copy2(READER_DOCKERFILE_PATH, ctx / "Dockerfile")

            self._docker_build_and_push(ctx, f"{repo_uri}:{tag}")

        digest = self._lookup_ecr_image_digest(tag)
        if not digest:
            raise ManagedError(f"pushed reader image {repo_uri}:{tag} not found via ecr.describe_images")
        return f"{repo_uri}@{digest}"

    def _build_and_push_pause_image(self, repo_uri: str) -> str:
        content_hash = _hash_files(
            [
                ("pause.go", PAUSE_SOURCE_PATH),
                ("Dockerfile.pause", PAUSE_DOCKERFILE_PATH),
            ]
        )
        tag = f"pause-{content_hash}"
        existing_digest = self._lookup_ecr_image_digest(tag)
        if existing_digest:
            return f"{repo_uri}@{existing_digest}"

        with tempfile.TemporaryDirectory(prefix=f"{self.run}-pause-ctx-") as tmp_str:
            ctx = Path(tmp_str)
            pause_bin = ctx / "pause"
            go_res = self._runner.run(
                [
                    "go",
                    "build",
                    "-trimpath",
                    "-ldflags=-s -w",
                    "-o",
                    str(pause_bin),
                    str(PAUSE_SOURCE_PATH),
                ],
                env={"CGO_ENABLED": "0", "GOOS": "linux", "GOARCH": "arm64"},
            )
            if go_res.returncode != 0:
                raise ManagedError(f"failed to cross-build static ARM64 pause binary: {go_res.stderr.strip()}")
            e_machine, is_static = inspect_elf_header(pause_bin)
            if e_machine != EM_AARCH64 or not is_static:
                raise ManagedError("pause binary must be a static Linux ARM64 ELF executable")
            os.chmod(pause_bin, 0o555)
            shutil.copy2(PAUSE_DOCKERFILE_PATH, ctx / "Dockerfile")

            self._docker_build_and_push(ctx, f"{repo_uri}:{tag}")

        digest = self._lookup_ecr_image_digest(tag)
        if not digest:
            raise ManagedError(f"pushed pause image {repo_uri}:{tag} not found via ecr.describe_images")
        return f"{repo_uri}@{digest}"

    def _docker_build_and_push(self, context_dir: Path, image_tag: str) -> None:
        res = self._runner.run(
            [
                "docker",
                "buildx",
                "build",
                "--platform",
                "linux/arm64",
                "--provenance=false",
                "--sbom=false",
                "--push",
                "-t",
                image_tag,
                str(context_dir),
            ]
        )
        if res.returncode != 0:
            raise ManagedError(f"docker buildx build/push failed for {image_tag}: {res.stderr.strip()}")

    def _resolve_ecr_image(self, repo_uri: str, tag_prefix: str, label: str) -> str:
        resp = self._ecr.describe_images(repositoryName=self.repository_name)
        matches = [
            d
            for d in (resp.get("imageDetails") or [])
            if any(t.startswith(tag_prefix) for t in (d.get("imageTags") or []))
        ]
        if not matches:
            raise LaunchError(f"{label} image not found in ECR; call create(artifacts) first")
        matches.sort(key=lambda d: str(d.get("imagePushedAt", "")), reverse=True)
        digest = str(matches[0].get("imageDigest", ""))
        if not DIGEST_RE.match(digest):
            raise LaunchError(f"invalid {label} image digest in ECR: {digest!r}")
        return f"{repo_uri}@{digest}"

    def _resolve_reader_image(self, repo_uri: str) -> str:
        if self._reader_image_ref is None:
            self._reader_image_ref = self._resolve_ecr_image(repo_uri, "reader-", "reader")
        return self._reader_image_ref

    def _resolve_pause_image(self, repo_uri: str) -> str:
        if self._pause_image_ref is None:
            self._pause_image_ref = self._resolve_ecr_image(repo_uri, "pause-", "pause")
        return self._pause_image_ref

    def _ensure_vault_task_boundary_policy(self, vault: str) -> tuple[str, str]:
        account_id = self._get_account_id()
        policy_name = f"{self.run}-task-{vault_slug(vault)}-boundary"
        expected_doc = build_vault_task_permissions_boundary(self.bucket, vault)
        policy_doc = json.dumps(expected_doc, separators=(",", ":"), sort_keys=True)
        if len(policy_doc) > IAM_MANAGED_POLICY_MAX_CHARS:
            raise ValidationError(
                f"vault task permissions boundary {policy_name!r} exceeds IAM {IAM_MANAGED_POLICY_MAX_CHARS} char limit"
            )
        policy_arn = f"arn:aws:iam::{account_id}:policy/{policy_name}"
        try:
            resp = self._iam.get_policy(PolicyArn=policy_arn)
            policy = resp.get("Policy") or {}
            tags = _tags_to_dict(policy.get("Tags"))
            if tags.get("RunId") != self.run or tags.get("Vault") != vault or tags.get("Role") != "reader-task-boundary":
                raise ManagedError("refusing to change a policy outside this run")
            default_ver = str(policy.get("DefaultVersionId", ""))
            if default_ver:
                ver_resp = self._iam.get_policy_version(PolicyArn=policy_arn, VersionId=default_ver)
                current_doc = _decode_iam_policy_document((ver_resp.get("PolicyVersion") or {}).get("Document"))
                if current_doc != expected_doc:
                    versions: list[dict[str, Any]] = []
                    marker: str | None = None
                    while True:
                        v_kwargs: dict[str, Any] = {"PolicyArn": policy_arn}
                        if marker:
                            v_kwargs["Marker"] = marker
                        v_resp = self._iam.list_policy_versions(**v_kwargs)
                        versions.extend(v_resp.get("Versions") or [])
                        if v_resp.get("IsTruncated"):
                            marker = v_resp.get("Marker")
                        else:
                            break
                    if len(versions) >= 5:
                        non_default = [v for v in versions if not v.get("IsDefaultVersion")]
                        if non_default:
                            non_default.sort(key=lambda v: str(v.get("CreateDate", "")))
                            self._iam.delete_policy_version(
                                PolicyArn=policy_arn, VersionId=str(non_default[0]["VersionId"])
                            )
                    self._iam.create_policy_version(
                        PolicyArn=policy_arn,
                        PolicyDocument=policy_doc,
                        SetAsDefault=True,
                    )
            return policy_name, str(policy.get("Arn") or policy_arn)
        except ClientError as exc:
            if _client_error_code(exc) != "NoSuchEntity":
                raise
            resp = self._iam.create_policy(
                PolicyName=policy_name,
                PolicyDocument=policy_doc,
                Description=f"Scoped permissions boundary for {self.run} vault {vault} task role",
                Tags=[
                    {"Key": "RunId", "Value": self.run},
                    {"Key": "Vault", "Value": vault},
                    {"Key": "Role", "Value": "reader-task-boundary"},
                ],
            )
            created_arn = str((resp.get("Policy") or {}).get("Arn") or policy_arn)
            return policy_name, created_arn

    def _ensure_vault_task_role(self, vault: str) -> tuple[str, str, str, str]:
        account_id = self._get_account_id()
        role_name = f"{self.run}-task-{vault_slug(vault)}"
        boundary_name, boundary_arn = self._ensure_vault_task_boundary_policy(vault)
        trust_doc = json.dumps(build_task_trust_policy(account_id, self.region), sort_keys=True)
        try:
            resp = self._iam.get_role(RoleName=role_name)
            role = resp["Role"]
            tags = _tags_to_dict(role.get("Tags"))
            if tags.get("RunId") != self.run or tags.get("Vault") != vault or tags.get("Role") != "reader-task":
                raise ManagedError("refusing to change a role outside this run")
            actual_boundary = (role.get("PermissionsBoundary") or {}).get("PermissionsBoundaryArn")
            if actual_boundary != boundary_arn:
                self._iam.put_role_permissions_boundary(
                    RoleName=role_name,
                    PermissionsBoundary=boundary_arn,
                )
            role_arn = str(role["Arn"])
        except ClientError as exc:
            if _client_error_code(exc) != "NoSuchEntity":
                raise
            resp = self._iam.create_role(
                RoleName=role_name,
                AssumeRolePolicyDocument=trust_doc,
                PermissionsBoundary=boundary_arn,
                Description=f"Scoped read/mailbox task role for {self.run} vault {vault}",
                Tags=[
                    {"Key": "RunId", "Value": self.run},
                    {"Key": "Vault", "Value": vault},
                    {"Key": "Role", "Value": "reader-task"},
                ],
            )
            role_arn = str(resp["Role"]["Arn"])

        policy_doc = json.dumps(build_vault_task_policy(self.bucket, vault), sort_keys=True)
        self._iam.put_role_policy(
            RoleName=role_name,
            PolicyName="VaultMailboxReadOnly",
            PolicyDocument=policy_doc,
        )
        return role_name, role_arn, boundary_name, boundary_arn

    def _resolve_verified_genpolicy(self) -> tuple[Path, str]:
        if self._verified_genpolicy is not None:
            bin_path, expected_sha = self._verified_genpolicy
            if bin_path.is_file() and _sha256_file(bin_path) == expected_sha:
                return bin_path, expected_sha
        bundle_dir = self._genpolicy_bundle_dir
        if bundle_dir is None:
            env_dir = os.environ.get("RZM_GENPOLICY_DIR")
            if env_dir:
                bundle_dir = Path(env_dir)
        if bundle_dir is None:
            raise GenpolicyError(
                "genpolicy_bundle_dir or RZM_GENPOLICY_DIR must point to a downloaded AWS "
                "nitro-sandboxes-runtime bundle (nitro-sandboxes-runtime.tar.gz, SHA256SUM, SHA256SUM.sig)"
            )
        verified = verify_genpolicy_bundle(bundle_dir, GENPOLICY_PUBKEY_PATH, self._runner)
        self._verified_genpolicy = verified
        return verified

    def _generate_attestation(self, unsigned_task_def: Mapping[str, Any]) -> tuple[str, str]:
        bin_path, bin_sha = self._resolve_verified_genpolicy()
        e_machine, _ = inspect_elf_header(bin_path)
        host_system = platform.system().lower()
        host_arch = platform.machine().lower()
        can_run_native = host_system == "linux" and (
            (e_machine == EM_AARCH64 and host_arch in ("aarch64", "arm64"))
            or (e_machine == EM_X86_64 and host_arch in ("x86_64", "amd64"))
        )

        aws_env = self._genpolicy_aws_env()
        with tempfile.TemporaryDirectory(prefix=f"{self.run}-genpolicy-") as tmp_str:
            tmp_dir = Path(tmp_str)
            os.chmod(tmp_dir, 0o700)
            td_path = tmp_dir / "task-def.json"
            td_path.write_text(json.dumps(unsigned_task_def, indent=2, sort_keys=True), encoding="utf-8")

            if can_run_native:
                env_res = self._runner.run(
                    [str(bin_path), "--task-definition", str(td_path)],
                    env=aws_env,
                )
                pcr_res = self._runner.run(
                    [str(bin_path), "--task-definition", str(td_path), "--output", "pcrs"],
                    env=aws_env,
                )
            else:
                image_tag = self._ensure_genpolicy_docker_image(bin_path, bin_sha, e_machine)
                env_file = tmp_dir / "aws.env"
                env_file.write_text(
                    "".join(f"{k}={v}\n" for k, v in sorted(aws_env.items())),
                    encoding="utf-8",
                )
                os.chmod(env_file, 0o600)
                docker_platform = "linux/arm64" if e_machine == EM_AARCH64 else "linux/amd64"
                base_cmd = [
                    "docker",
                    "run",
                    "--rm",
                    "--platform",
                    docker_platform,
                    "--read-only",
                    "--cap-drop",
                    "ALL",
                    "--security-opt",
                    "no-new-privileges",
                    "--tmpfs",
                    "/tmp:rw,noexec,nosuid,nodev,size=64m",
                    "--env-file",
                    str(env_file),
                    "-v",
                    f"{td_path}:/work/task-def.json:ro",
                    image_tag,
                ]
                try:
                    env_res = self._runner.run([*base_cmd, "--task-definition", "/work/task-def.json"])
                    pcr_res = self._runner.run(
                        [*base_cmd, "--task-definition", "/work/task-def.json", "--output", "pcrs"]
                    )
                finally:
                    env_file.unlink(missing_ok=True)

        if env_res.returncode != 0:
            raise GenpolicyError(f"ecs-nitro-sandbox-genpolicy failed: {env_res.stderr.strip()}")
        if pcr_res.returncode != 0:
            raise GenpolicyError(f"ecs-nitro-sandbox-genpolicy --output pcrs failed: {pcr_res.stderr.strip()}")

        attestation_b64 = parse_genpolicy_envelope(env_res.stdout)
        pcr17 = parse_genpolicy_pcrs(pcr_res.stdout)
        return attestation_b64, pcr17

    def _genpolicy_aws_env(self) -> dict[str, str]:
        env: dict[str, str] = {"AWS_REGION": self.region, "AWS_DEFAULT_REGION": self.region}
        get_creds = getattr(self.session, "get_credentials", None)
        if callable(get_creds):
            creds = get_creds()
            if creds is not None:
                frozen = creds.get_frozen_credentials()
                if frozen.access_key:
                    env["AWS_ACCESS_KEY_ID"] = frozen.access_key
                if frozen.secret_key:
                    env["AWS_SECRET_ACCESS_KEY"] = frozen.secret_key
                if frozen.token:
                    env["AWS_SESSION_TOKEN"] = frozen.token
        return env

    def _ensure_genpolicy_docker_image(self, bin_path: Path, bin_sha: str, e_machine: int) -> str:
        docker_platform = "linux/arm64" if e_machine == EM_AARCH64 else "linux/amd64"
        tag = f"rzm-genpolicy:{bin_sha[:12]}-{docker_platform.split('/')[1]}"
        if self._genpolicy_docker_image == tag:
            return tag
        with tempfile.TemporaryDirectory(prefix=f"{self.run}-genpolicy-img-") as tmp_str:
            ctx = Path(tmp_str)
            shutil.copy2(bin_path, ctx / "ecs-nitro-sandbox-genpolicy")
            os.chmod(ctx / "ecs-nitro-sandbox-genpolicy", 0o555)
            shutil.copy2(GENPOLICY_DOCKERFILE_PATH, ctx / "Dockerfile")
            res = self._runner.run(
                [
                    "docker",
                    "build",
                    "--platform",
                    docker_platform,
                    "-t",
                    tag,
                    str(ctx),
                ]
            )
            if res.returncode != 0:
                raise GenpolicyError(f"failed to build genpolicy runner image: {res.stderr.strip()}")
        self._genpolicy_docker_image = tag
        return tag

    def _ensure_reservation_task_definition(self) -> str:
        if self._reserve_task_def_arn is not None:
            return self._reserve_task_def_arn
        outputs = self._ensure_stack_outputs()
        pause_image = self._resolve_pause_image(outputs["RepositoryUri"])
        unsigned_td = build_reservation_task_definition(
            run=self.run,
            image_ref=pause_image,
            execution_role_arn=outputs["TaskExecutionRoleArn"],
            cpu=self._reserve_cpu,
            memory=self._reserve_memory,
        )
        attestation_b64, _ = self._generate_attestation(unsigned_td)
        signed_td = build_reservation_task_definition(
            run=self.run,
            image_ref=pause_image,
            execution_role_arn=outputs["TaskExecutionRoleArn"],
            cpu=self._reserve_cpu,
            memory=self._reserve_memory,
            attestation_policy_b64=attestation_b64,
        )
        resp = self._ecs.register_task_definition(
            **signed_td,
            tags=[
                {"key": "RunId", "value": self.run},
                {"key": "Role", "value": "reservation"},
            ],
        )
        registered = resp.get("taskDefinition") or {}
        td_arn = str(registered.get("taskDefinitionArn", ""))
        tec = registered.get("trustedExecutionConfiguration") or {}
        if not td_arn or tec.get("isolationMode") != EXPECTED_ISOLATION_MODE:
            raise LaunchError("reservation task definition registration did not preserve CONFIDENTIAL_SANDBOX")
        if registered.get("taskRoleArn"):
            raise LaunchError("reservation task definition must be data-free with no taskRoleArn")
        self._reserve_task_def_arn = td_arn
        return td_arn

    def _verify_launched_task_confidential(self, task: Mapping[str, Any]) -> None:
        summary = task.get("trustedExecutionSummary")
        if summary is None:
            return
        iso = summary.get("isolationMode")
        status = summary.get("attestationPolicyStatus")
        if iso != EXPECTED_ISOLATION_MODE:
            raise LaunchError(f"task launched with non-confidential isolationMode={iso!r}")
        if status is not None and status != EXPECTED_ATTESTATION_STATUS:
            raise LaunchError(f"task attestationPolicyStatus is {status!r}, expected {EXPECTED_ATTESTATION_STATUS!r}")

    def _validate_task_handle(self, handle: str) -> None:
        if not isinstance(handle, str) or not handle.startswith("arn:aws:ecs:"):
            raise ValidationError(f"invalid ECS task handle: {handle!r}")
        expected_marker = f":task/{self.cluster_name}/"
        if expected_marker not in handle:
            raise ValidationError(f"task handle {handle!r} does not belong to cluster {self.cluster_name!r}")

    def _best_effort_stop_task(self, task_arn: str, reason: str) -> None:
        with contextlib.suppress(ClientError):
            self._ecs.stop_task(cluster=self.cluster_name, task=task_arn, reason=reason)

    def _list_active_reservation_tasks(self) -> list[str]:
        arns: list[str] = []
        next_token: str | None = None
        while True:
            kwargs: dict[str, Any] = {
                "cluster": self.cluster_name,
                "family": self.reserve_family,
                "desiredStatus": "RUNNING",
            }
            if next_token:
                kwargs["nextToken"] = next_token
            try:
                resp = self._ecs.list_tasks(**kwargs)
            except ClientError as exc:
                if _client_error_code(exc) == "ClusterNotFoundException":
                    return []
                raise
            arns.extend(str(a) for a in (resp.get("taskArns") or []))
            next_token = resp.get("nextToken")
            if not next_token:
                break
        return sorted(set(arns))

    def _list_cluster_container_instance_arns(self) -> list[str]:
        arns: set[str] = set()
        for status in ("ACTIVE", "REGISTERING", "DRAINING", "DEREGISTERING"):
            next_token: str | None = None
            while True:
                kwargs: dict[str, Any] = {"cluster": self.cluster_name, "status": status}
                if next_token:
                    kwargs["nextToken"] = next_token
                try:
                    resp = self._ecs.list_container_instances(**kwargs)
                except ClientError as exc:
                    if _client_error_code(exc) == "ClusterNotFoundException":
                        return []
                    raise
                for arn in resp.get("containerInstanceArns") or []:
                    arns.add(str(arn))
                next_token = resp.get("nextToken")
                if not next_token:
                    break
        return sorted(arns)

    def _list_subnet_enis(self, subnet_id: str) -> list[dict[str, Any]]:
        enis: list[dict[str, Any]] = []
        next_token: str | None = None
        while True:
            kwargs: dict[str, Any] = {
                "Filters": [{"Name": "subnet-id", "Values": [subnet_id]}],
            }
            if next_token:
                kwargs["NextToken"] = next_token
            resp = self._ec2.describe_network_interfaces(IncludeManagedResources=True, **kwargs)
            enis.extend(resp.get("NetworkInterfaces") or [])
            next_token = resp.get("NextToken")
            if not next_token:
                break
        return enis

    def _stop_all_cluster_tasks(self) -> None:
        deadline = self._monotonic() + self._drain_timeout_s
        stopped_once: set[str] = set()
        while True:
            active_arns: set[str] = set()
            for desired in ("RUNNING", "PENDING"):
                next_token: str | None = None
                while True:
                    kwargs: dict[str, Any] = {"cluster": self.cluster_name, "desiredStatus": desired}
                    if next_token:
                        kwargs["nextToken"] = next_token
                    try:
                        resp = self._ecs.list_tasks(**kwargs)
                    except ClientError as exc:
                        if _client_error_code(exc) == "ClusterNotFoundException":
                            return
                        raise
                    for arn in resp.get("taskArns") or []:
                        active_arns.add(str(arn))
                    next_token = resp.get("nextToken")
                    if not next_token:
                        break
            if not active_arns:
                return
            for arn in sorted(active_arns):
                if arn not in stopped_once:
                    self.stop(arn)
                    stopped_once.add(arn)
            if self._monotonic() >= deadline:
                raise CleanupError(f"timed out stopping tasks in cluster {self.cluster_name}: {sorted(active_arns)}")
            self._sleep(self._poll_interval_s)

    def _wait_for_zero_hosts(self) -> None:
        deadline = self._monotonic() + self._drain_timeout_s
        while True:
            remaining = self.hosts()
            physical = physical_host_count(self._ec2, self.network.host_subnet)
            if not remaining and physical == 0:
                return
            if self._monotonic() >= deadline:
                raise CleanupError(
                    f"timed out waiting for ECS Managed Instances retirement in {self.cluster_name}: {remaining}, physical={physical}"
                )
            self._sleep(self._poll_interval_s)

    def _cleanup_task_definitions(self) -> None:
        families_checked: set[str] = set()
        deregistered: list[str] = []
        delete_requested: list[str] = []
        delete_in_progress_seen: set[str] = set()
        failures: list[dict[str, str]] = []

        families = self._list_run_task_definition_families()
        families_checked.update(families)
        active = self._list_run_task_definitions("ACTIVE", families=families)
        for td_arn in active:
            try:
                self._ecs.deregister_task_definition(taskDefinition=td_arn)
                deregistered.append(td_arn)
            except ClientError as exc:
                if _is_task_definition_not_found(exc):
                    continue
                failures.append(
                    {
                        "arn": td_arn,
                        "reason": _client_error_code(exc) or "DeregisterError",
                        "detail": _client_error_message(exc),
                    }
                )

        families = self._list_run_task_definition_families()
        families_checked.update(families)
        inactive = self._list_run_task_definitions("INACTIVE", families=families)
        for start in range(0, len(inactive), 10):
            batch = inactive[start : start + 10]
            delete_requested.extend(batch)
            try:
                resp = self._ecs.delete_task_definitions(taskDefinitions=batch)
            except ClientError as exc:
                if _is_task_definition_not_found(exc):
                    continue
                failures.append(
                    {
                        "arn": ",".join(batch),
                        "reason": _client_error_code(exc) or "DeleteError",
                        "detail": _client_error_message(exc),
                    }
                )
                continue
            for item in resp.get("failures") or []:
                failures.append(
                    {
                        "arn": str(item.get("arn", "")),
                        "reason": str(item.get("reason", "")),
                        "detail": str(item.get("detail", "")),
                    }
                )
            for td in resp.get("taskDefinitions") or []:
                if td.get("status") == "DELETE_IN_PROGRESS" and td.get("taskDefinitionArn"):
                    delete_in_progress_seen.add(str(td["taskDefinitionArn"]))

        dip_remaining = self._list_run_task_definitions("DELETE_IN_PROGRESS")
        delete_in_progress_seen.update(dip_remaining)
        if dip_remaining:
            deadline = self._monotonic() + self._drain_timeout_s
            while dip_remaining and self._monotonic() < deadline:
                self._sleep(self._poll_interval_s)
                dip_remaining = self._list_run_task_definitions("DELETE_IN_PROGRESS")
                delete_in_progress_seen.update(dip_remaining)

        post_families = self._list_run_task_definition_families()
        families_checked.update(post_families)
        remaining_active = self._list_run_task_definitions("ACTIVE", families=post_families)
        remaining_inactive = self._list_run_task_definitions("INACTIVE", families=post_families)

        self.last_task_definition_cleanup = TaskDefinitionCleanupEvidence(
            families_checked=tuple(sorted(families_checked)),
            deregistered=tuple(deregistered),
            delete_requested=tuple(delete_requested),
            delete_in_progress_seen=tuple(sorted(delete_in_progress_seen)),
            delete_in_progress_remaining=tuple(sorted(dip_remaining)),
            remaining_active=tuple(sorted(remaining_active)),
            remaining_inactive=tuple(sorted(remaining_inactive)),
            failures=tuple(failures),
        )

        error_parts: list[str] = []
        if failures:
            error_parts.append(f"delete_task_definitions failures: {failures!r}")
        if dip_remaining:
            error_parts.append(f"task definitions still DELETE_IN_PROGRESS: {sorted(dip_remaining)!r}")
        if remaining_active:
            error_parts.append(f"task definitions still ACTIVE: {sorted(remaining_active)!r}")
        if remaining_inactive:
            error_parts.append(f"task definitions still INACTIVE: {sorted(remaining_inactive)!r}")
        if error_parts:
            raise CleanupError("; ".join(error_parts))

    def _list_run_task_definition_families(self) -> list[str]:
        families: set[str] = set()
        next_token: str | None = None
        while True:
            kwargs: dict[str, Any] = {"familyPrefix": self.run, "status": "ALL"}
            if next_token:
                kwargs["nextToken"] = next_token
            resp = self._ecs.list_task_definition_families(**kwargs)
            for family in resp.get("families") or []:
                fam = str(family)
                if has_run_prefix(fam, self.run):
                    families.add(fam)
            next_token = resp.get("nextToken")
            if not next_token:
                break
        return sorted(families)

    def _is_owned_task_definition_arn(self, arn: str, account_id: str) -> bool:
        parsed = parse_task_definition_arn(arn)
        if parsed is None:
            return False
        region, arn_account, family, _ = parsed
        return region == self.region and arn_account == account_id and has_run_prefix(family, self.run)

    def _list_run_task_definitions(
        self, status: str, *, families: Sequence[str] | None = None
    ) -> list[str]:
        if status not in TASK_DEFINITION_STATUSES:
            raise ValidationError(f"unsupported task definition status: {status!r}")
        account_id = self._get_account_id()
        target_families = (
            list(families) if families is not None else self._list_run_task_definition_families()
        )
        candidate_arns: list[str] = []
        seen_candidates: set[str] = set()

        for family in target_families:
            if not has_run_prefix(family, self.run):
                continue
            next_token: str | None = None
            while True:
                kwargs: dict[str, Any] = {"familyPrefix": family, "status": status}
                if next_token:
                    kwargs["nextToken"] = next_token
                resp = self._ecs.list_task_definitions(**kwargs)
                for arn in resp.get("taskDefinitionArns") or []:
                    arn_str = str(arn)
                    if arn_str not in seen_candidates and self._is_owned_task_definition_arn(
                        arn_str, account_id
                    ):
                        seen_candidates.add(arn_str)
                        candidate_arns.append(arn_str)
                next_token = resp.get("nextToken")
                if not next_token:
                    break

        if status == "DELETE_IN_PROGRESS":
            next_token = None
            while True:
                kwargs = {"status": "DELETE_IN_PROGRESS"}
                if next_token:
                    kwargs["nextToken"] = next_token
                resp = self._ecs.list_task_definitions(**kwargs)
                for arn in resp.get("taskDefinitionArns") or []:
                    arn_str = str(arn)
                    if arn_str not in seen_candidates and self._is_owned_task_definition_arn(
                        arn_str, account_id
                    ):
                        seen_candidates.add(arn_str)
                        candidate_arns.append(arn_str)
                next_token = resp.get("nextToken")
                if not next_token:
                    break

        owned: list[str] = []
        for arn in candidate_arns:
            try:
                tags = self._ecs.list_tags_for_resource(resourceArn=arn).get("tags")
            except ClientError as exc:
                if _is_task_definition_not_found(exc):
                    continue
                raise
            if _tags_to_dict(tags).get("RunId") == self.run:
                owned.append(arn)
        return owned

    def _cleanup_vault_task_roles(self) -> None:
        role_names: set[str] = {p.task_role_name for p in self._prepared.values()}
        boundary_arns: set[str] = {p.task_boundary_arn for p in self._prepared.values() if p.task_boundary_arn}
        prefix = f"{self.run}-task-"
        marker: str | None = None
        while True:
            kwargs: dict[str, Any] = {}
            if marker:
                kwargs["Marker"] = marker
            resp = self._iam.list_roles(**kwargs)
            for role in resp.get("Roles") or []:
                name = str(role.get("RoleName", ""))
                if name.startswith(prefix):
                    role_names.add(name)
            if resp.get("IsTruncated"):
                marker = resp.get("Marker")
            else:
                break

        for role_name in sorted(role_names):
            try:
                role = self._iam.get_role(RoleName=role_name)["Role"]
                tags = _tags_to_dict(role.get("Tags"))
                if tags.get("RunId") != self.run or tags.get("Role") != "reader-task":
                    continue
                pb_arn = (role.get("PermissionsBoundary") or {}).get("PermissionsBoundaryArn")
                if isinstance(pb_arn, str) and pb_arn.endswith("-boundary"):
                    policy_name = pb_arn.rsplit("/", 1)[-1]
                    if policy_name.startswith(prefix):
                        boundary_arns.add(pb_arn)
                pol_marker: str | None = None
                while True:
                    pol_kwargs: dict[str, Any] = {"RoleName": role_name}
                    if pol_marker:
                        pol_kwargs["Marker"] = pol_marker
                    pol_resp = self._iam.list_role_policies(**pol_kwargs)
                    for policy_name in pol_resp.get("PolicyNames") or []:
                        self._iam.delete_role_policy(RoleName=role_name, PolicyName=policy_name)
                    if pol_resp.get("IsTruncated"):
                        pol_marker = pol_resp.get("Marker")
                    else:
                        break
                att_marker: str | None = None
                while True:
                    att_kwargs: dict[str, Any] = {"RoleName": role_name}
                    if att_marker:
                        att_kwargs["Marker"] = att_marker
                    att_resp = self._iam.list_attached_role_policies(**att_kwargs)
                    for attached in att_resp.get("AttachedPolicies") or []:
                        self._iam.detach_role_policy(RoleName=role_name, PolicyArn=attached["PolicyArn"])
                    if att_resp.get("IsTruncated"):
                        att_marker = att_resp.get("Marker")
                    else:
                        break
                self._iam.delete_role(RoleName=role_name)
            except ClientError as exc:
                if _client_error_code(exc) == "NoSuchEntity":
                    continue
                raise

        pol_list_marker: str | None = None
        while True:
            pol_list_kwargs: dict[str, Any] = {"Scope": "Local"}
            if pol_list_marker:
                pol_list_kwargs["Marker"] = pol_list_marker
            pol_list_resp = self._iam.list_policies(**pol_list_kwargs)
            for pol in pol_list_resp.get("Policies") or []:
                pol_name = str(pol.get("PolicyName", ""))
                pol_arn = str(pol.get("Arn", ""))
                if pol_name.startswith(prefix) and pol_name.endswith("-boundary") and pol_arn:
                    boundary_arns.add(pol_arn)
            if pol_list_resp.get("IsTruncated"):
                pol_list_marker = pol_list_resp.get("Marker")
            else:
                break

        for policy_arn in sorted(boundary_arns):
            try:
                pol_detail = (self._iam.get_policy(PolicyArn=policy_arn) or {}).get("Policy") or {}
                pol_tags = _tags_to_dict(pol_detail.get("Tags"))
                if pol_tags.get("RunId") != self.run or pol_tags.get("Role") != "reader-task-boundary":
                    continue
                ver_marker: str | None = None
                while True:
                    ver_kwargs: dict[str, Any] = {"PolicyArn": policy_arn}
                    if ver_marker:
                        ver_kwargs["Marker"] = ver_marker
                    ver_resp = self._iam.list_policy_versions(**ver_kwargs)
                    for version in ver_resp.get("Versions") or []:
                        if not version.get("IsDefaultVersion") and version.get("VersionId"):
                            self._iam.delete_policy_version(
                                PolicyArn=policy_arn,
                                VersionId=str(version["VersionId"]),
                            )
                    if ver_resp.get("IsTruncated"):
                        ver_marker = ver_resp.get("Marker")
                    else:
                        break
                self._iam.delete_policy(PolicyArn=policy_arn)
            except ClientError as exc:
                if _client_error_code(exc) == "NoSuchEntity":
                    continue
                raise

    def _empty_ecr_repository(self) -> None:
        image_ids: list[dict[str, str]] = []
        next_token: str | None = None
        while True:
            kwargs: dict[str, Any] = {"repositoryName": self.repository_name}
            if next_token:
                kwargs["nextToken"] = next_token
            try:
                resp = self._ecr.list_images(**kwargs)
            except ClientError as exc:
                if _client_error_code(exc) == "RepositoryNotFoundException":
                    return
                raise
            for item in resp.get("imageIds") or []:
                if item.get("imageDigest"):
                    image_ids.append({"imageDigest": str(item["imageDigest"])})
                elif item.get("imageTag"):
                    image_ids.append({"imageTag": str(item["imageTag"])})
            next_token = resp.get("nextToken")
            if not next_token:
                break

        for start in range(0, len(image_ids), 100):
            batch = image_ids[start : start + 100]
            resp = self._ecr.batch_delete_image(repositoryName=self.repository_name, imageIds=batch)
            failures = resp.get("failures") or []
            if failures:
                raise CleanupError(f"ECR batch_delete_image failures: {failures!r}")

    def _delete_stack_and_wait(self) -> None:
        stack = self._describe_stack_if_exists()
        if stack is None:
            return
        if stack.get("StackStatus") != "DELETE_IN_PROGRESS":
            self._cfn.delete_stack(StackName=self.stack_name)

        deadline = self._monotonic() + self._stack_timeout_s
        while True:
            current = self._describe_stack_if_exists()
            if current is None:
                return
            status = str(current.get("StackStatus", ""))
            if status == "DELETE_COMPLETE":
                return
            if not status.endswith("_IN_PROGRESS"):
                reason = current.get("StackStatusReason", "")
                raise CleanupError(f"stack {self.stack_name} delete failed with {status!r}: {reason}")
            if self._monotonic() >= deadline:
                raise CleanupError(f"timed out deleting stack {self.stack_name} (status={status!r})")
            self._sleep(self._poll_interval_s)
