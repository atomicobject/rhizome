from __future__ import annotations

import base64
import importlib.util
import json
import os
import re
import secrets
import shlex
import tempfile
import time
from dataclasses import asdict, dataclass, field
from datetime import UTC, datetime
from enum import Enum
from pathlib import Path
from typing import Any

import boto3
from botocore.exceptions import BotoCoreError, ClientError

_MODULE_DIR = Path(__file__).resolve().parent
_DIRECT_DIR = _MODULE_DIR / "direct"


def _load_direct_submodule(name: str, filename: str):
    path = _DIRECT_DIR / filename
    spec = importlib.util.spec_from_file_location(f"_rhizome_direct_{name}", path)
    if spec is None or spec.loader is None:
        raise ImportError(f"cannot load {path}")
    mod = importlib.util.module_from_spec(spec)
    import sys

    sys.modules[spec.name] = mod
    spec.loader.exec_module(mod)
    return mod


_eif = _load_direct_submodule("eif", "eif.py")

MAX_HOSTS = 2
REQUIRED_NETWORK_KEYS = ("HostSubnet", "TaskSubnet", "SecurityGroup", "VpcId")
DEFAULT_CANDIDATE_INSTANCE_TYPES = ("m6g.large", "c6g.large")
CONTROL_PAGE_MIB = 2
VSOCK_DMB_MIB = 16
BASE_PCIE_SLOTS = 4

_RUN_ID_RE = re.compile(r"^rzm-[0-9a-f]{12}$")
_BUCKET_RE = re.compile(r"^[a-z0-9][a-z0-9.-]{1,61}[a-z0-9]$")
_VAULT_RE = re.compile(r"^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$")
_LOWER_HEX_RE = re.compile(r"^[0-9a-f]{2,}$")
_HEX64_RE = re.compile(r"^[0-9a-f]{64}$")

_ACTIVE_EC2_STATES = frozenset({"pending", "running"})
_CAP_EC2_STATES = frozenset({"pending", "running", "stopping", "stopped", "shutting-down"})
_TERMINAL_LAUNCH_ERROR_CODES = frozenset(
    {
        "InsufficientInstanceCapacity",
        "InsufficientFreeAddressesInSubnet",
        "Unsupported",
        "UnauthorizedOperation",
        "InvalidParameterValue",
        "InvalidParameterCombination",
        "IdempotentParameterMismatch",
        "VcpuLimitExceeded",
        "InstanceLimitExceeded",
        "AuthFailure",
        "Blocked",
        "OptInRequired",
    }
)


class DirectError(RuntimeError):
    """Base error for direct Firecracker confidential Nitro Sandbox operations."""


class DirectPreflightError(DirectError):
    """Raised when a Nitro Sandbox prerequisite is missing or unsupported."""


class DirectCapacityError(DirectError):
    """Raised when the two-host cap or host capacity cannot admit work."""


class DirectCleanupError(DirectError):
    """Raised when teardown leaves residual run resources."""


class SandboxState(str, Enum):
    STARTING = "starting"
    RUNNING = "running"
    STOPPED = "stopped"
    LOST = "lost"


@dataclass(frozen=True)
class NetworkConfig:
    vpc_id: str
    host_subnet: str
    task_subnet: str
    security_group: str

    @classmethod
    def parse(cls, raw: dict[str, Any]) -> NetworkConfig:
        if not isinstance(raw, dict):
            raise TypeError("network must be a dict")
        missing = [k for k in REQUIRED_NETWORK_KEYS if k not in raw]
        if missing:
            raise ValueError(f"network missing required keys: {', '.join(missing)}")
        values: dict[str, str] = {}
        for key in REQUIRED_NETWORK_KEYS:
            val = raw[key]
            if not isinstance(val, str) or not val.strip():
                raise ValueError(f"network[{key!r}] must be a non-empty string")
            values[key] = val.strip()
        if not values["VpcId"].startswith("vpc-"):
            raise ValueError(f"network['VpcId'] must start with 'vpc-', got {values['VpcId']!r}")
        if not values["HostSubnet"].startswith("subnet-"):
            raise ValueError(
                f"network['HostSubnet'] must start with 'subnet-', got {values['HostSubnet']!r}"
            )
        if not values["TaskSubnet"].startswith("subnet-"):
            raise ValueError(
                f"network['TaskSubnet'] must start with 'subnet-', got {values['TaskSubnet']!r}"
            )
        if not values["SecurityGroup"].startswith("sg-"):
            raise ValueError(
                f"network['SecurityGroup'] must start with 'sg-', got {values['SecurityGroup']!r}"
            )
        if values["HostSubnet"] == values["TaskSubnet"]:
            raise ValueError("network['HostSubnet'] and network['TaskSubnet'] must be distinct")
        return cls(
            vpc_id=values["VpcId"],
            host_subnet=values["HostSubnet"],
            task_subnet=values["TaskSubnet"],
            security_group=values["SecurityGroup"],
        )


@dataclass(frozen=True)
class ArtifactPaths:
    relay: Path
    cloudguest: Path
    recipient: Path
    ca_certificates: Path
    relay_sha256: str
    cloudguest_sha256: str
    recipient_sha256: str
    ca_certificates_sha256: str


@dataclass(frozen=True)
class PreflightResult:
    account_id: str
    region: str
    availability_zone: str
    host_subnet_cidr: str
    instance_type: str
    host_ami_id: str
    host_vcpus: int
    host_memory_mib: int
    mempool_mib: int
    mempool_spec: str
    firecracker_version: str
    guest_kernel_version: str


@dataclass
class PendingLaunchRecord:
    client_token: str
    availability_zone: str
    subnet_id: str
    instance_type: str
    image_id: str
    launch_template_id: str
    launch_template_version: str
    created_at_utc: str
    instance_id: str | None = None
    status: str = "dispatched"


@dataclass
class PreparedVaultRecord:
    vault: str
    issuer_hex: str
    eif_s3_key: str
    eif_sha256: str
    eif_size: int
    pcr0: str
    pcr1: str
    pcr2: str
    pcr6: str | None
    matched_flags: int
    cmdline: str
    mem_size_mib: int
    vcpu_count: int


@dataclass
class PreparedPoolRecord:
    issuer_hex: str
    eif_s3_key: str
    eif_sha256: str
    eif_size: int
    pcr0: str
    pcr1: str
    pcr2: str
    pcr6: str | None
    matched_flags: int
    cmdline: str
    mem_size_mib: int
    vcpu_count: int


@dataclass
class SandboxRecord:
    handle: str
    vault: str
    issuer_hex: str
    host_id: str
    eif_sha256: str
    pcr0: str
    mem_size_mib: int
    vcpu_count: int
    state: str = SandboxState.RUNNING.value
    pooled: bool = False


@dataclass
class HostRuntimeInfo:
    instance_id: str
    mempool_mib: int
    cpu_pool_total: int
    pcie_slots: int
    supported_flags: int
    cpu_overcommit_supported: bool


@dataclass
class DirectLedger:
    run: str
    bucket: str
    region: str
    stack_name: str
    created: bool = False
    floor_count: int = 0
    launch_seq: int = 0
    availability_zone: str = ""
    instance_type: str = ""
    host_ami_id: str = ""
    host_vcpus: int = 0
    host_memory_mib: int = 0
    mempool_mib: int = 0
    launch_template_id: str = ""
    launch_template_version: str = ""
    host_role_arn: str = ""
    launches: dict[str, PendingLaunchRecord] = field(default_factory=dict)
    prepared: dict[str, PreparedVaultRecord] = field(default_factory=dict)
    prepared_pool: PreparedPoolRecord | None = None
    sandboxes: dict[str, SandboxRecord] = field(default_factory=dict)
    host_runtime: dict[str, HostRuntimeInfo] = field(default_factory=dict)


def validate_run_id(run: str) -> str:
    if not isinstance(run, str) or not _RUN_ID_RE.fullmatch(run):
        raise ValueError(f"run must match rzm-<12 lower hex>, got {run!r}")
    return run


def validate_bucket(bucket: str) -> str:
    if not isinstance(bucket, str) or not _BUCKET_RE.fullmatch(bucket):
        raise ValueError(f"invalid S3 bucket name: {bucket!r}")
    return bucket


def validate_vault_id(vault: str) -> str:
    if not isinstance(vault, str) or not _VAULT_RE.fullmatch(vault):
        raise ValueError(f"invalid vault id: {vault!r}")
    return vault


def validate_issuer_hex(issuer_hex: str) -> str:
    if (
        not isinstance(issuer_hex, str)
        or not _LOWER_HEX_RE.fullmatch(issuer_hex)
        or len(issuer_hex) % 2 != 0
    ):
        raise ValueError("issuer_hex must be non-empty even-length lowercase hex")
    return issuer_hex


def validate_pooled_issuer_hex(issuer_hex: str) -> str:
    if not isinstance(issuer_hex, str) or not _HEX64_RE.fullmatch(issuer_hex):
        raise ValueError("pooled issuer_hex must be 64 lowercase hex characters")
    return issuer_hex


def compute_mempool_mib(host_memory_mib: int, guest_mem_mib: int) -> int:
    min_needed = guest_mem_mib + CONTROL_PAGE_MIB + VSOCK_DMB_MIB
    parent_reserve = max(1536, host_memory_mib // 4)
    available = host_memory_mib - parent_reserve
    aligned = (available // 128) * 128
    if aligned < min_needed:
        raise DirectPreflightError(
            f"host memory {host_memory_mib} MiB leaves {aligned} MiB mempool after "
            f"{parent_reserve} MiB parent reserve, below required {min_needed} MiB"
        )
    return aligned


def render_userdata(
    *,
    run: str,
    bucket: str,
    region: str,
    bootstrap_prefix: str,
    mempool_spec: str,
    min_mempool_mib: int,
    firecracker_version: str,
    firecracker_tgz_sha256: str,
    relay_sha256: str,
    host_agent_sha256: str,
    require_overcommit: bool,
) -> str:
    template = (_DIRECT_DIR / "host_userdata.sh").read_text(encoding="utf-8")
    replacements = {
        "__RUN_ID__": run,
        "__BUCKET__": bucket,
        "__REGION__": region,
        "__BOOTSTRAP_PREFIX__": bootstrap_prefix,
        "__MEMPOOL_SPEC__": mempool_spec,
        "__MIN_MEMPOOL_MIB__": str(min_mempool_mib),
        "__FIRECRACKER_VERSION__": firecracker_version,
        "__FIRECRACKER_TGZ_SHA256__": firecracker_tgz_sha256,
        "__RELAY_SHA256__": relay_sha256,
        "__HOST_AGENT_SHA256__": host_agent_sha256,
        "__REQUIRE_OVERCOMMIT__": "true" if require_overcommit else "false",
    }
    rendered = template
    for placeholder, value in replacements.items():
        rendered = rendered.replace(placeholder, value)
    return rendered


def render_stack_template(userdata_script: str) -> str:
    raw = json.loads((_DIRECT_DIR / "stack.json").read_text(encoding="utf-8"))
    b64 = base64.b64encode(userdata_script.encode("utf-8")).decode("ascii")
    raw["Resources"]["HostLaunchTemplate"]["Properties"]["LaunchTemplateData"][
        "UserData"
    ] = b64
    return json.dumps(raw, separators=(",", ":"), sort_keys=False)


def validate_local_artifacts(artifacts: Path) -> ArtifactPaths:
    root = Path(artifacts)
    if not root.is_dir():
        raise DirectPreflightError(f"artifacts directory does not exist: {root}")
    relay = root / "relay"
    cloudguest = root / "cloudguest"
    recipient = root / "recipient"
    ca_certs = root / "ca-certificates.crt"

    try:
        _eif.validate_static_arm64_elf(relay, "relay")
        _eif.validate_static_arm64_elf(cloudguest, "cloudguest")
        _eif.validate_static_arm64_elf(recipient, "recipient")
    except _eif.EifFormatError as exc:
        raise DirectPreflightError(str(exc)) from exc

    if not ca_certs.is_file():
        raise DirectPreflightError(f"ca-certificates.crt missing at {ca_certs}")
    cert_text = ca_certs.read_text(encoding="utf-8", errors="replace")
    if "-----BEGIN CERTIFICATE-----" not in cert_text:
        raise DirectPreflightError(f"ca-certificates.crt at {ca_certs} contains no PEM certificate")

    return ArtifactPaths(
        relay=relay,
        cloudguest=cloudguest,
        recipient=recipient,
        ca_certificates=ca_certs,
        relay_sha256=_eif.sha256_file(relay),
        cloudguest_sha256=_eif.sha256_file(cloudguest),
        recipient_sha256=_eif.sha256_file(recipient),
        ca_certificates_sha256=_eif.sha256_file(ca_certs),
    )


def _client_error_code(exc: ClientError) -> str:
    return str(exc.response.get("Error", {}).get("Code", ""))


def _client_error_status(exc: ClientError) -> int:
    return int(exc.response.get("ResponseMetadata", {}).get("HTTPStatusCode", 0))


class _LedgerStore:
    def __init__(self, path: Path) -> None:
        self.path = path

    def load(self, run: str, bucket: str, region: str, stack_name: str) -> DirectLedger:
        if not self.path.is_file():
            return DirectLedger(run=run, bucket=bucket, region=region, stack_name=stack_name)
        raw = json.loads(self.path.read_text(encoding="utf-8"))
        return DirectLedger(
            run=raw["run"],
            bucket=raw["bucket"],
            region=raw["region"],
            stack_name=raw["stack_name"],
            created=bool(raw.get("created", False)),
            floor_count=int(raw.get("floor_count", 0)),
            launch_seq=int(raw.get("launch_seq", 0)),
            availability_zone=raw.get("availability_zone", ""),
            instance_type=raw.get("instance_type", ""),
            host_ami_id=raw.get("host_ami_id", ""),
            host_vcpus=int(raw.get("host_vcpus", 0)),
            host_memory_mib=int(raw.get("host_memory_mib", 0)),
            mempool_mib=int(raw.get("mempool_mib", 0)),
            launch_template_id=raw.get("launch_template_id", ""),
            launch_template_version=raw.get("launch_template_version", ""),
            host_role_arn=raw.get("host_role_arn", ""),
            launches={
                k: PendingLaunchRecord(**v) for k, v in raw.get("launches", {}).items()
            },
            prepared={
                k: PreparedVaultRecord(**v) for k, v in raw.get("prepared", {}).items()
            },
            prepared_pool=(
                PreparedPoolRecord(**raw["prepared_pool"])
                if raw.get("prepared_pool") is not None
                else None
            ),
            sandboxes={
                k: SandboxRecord(**v) for k, v in raw.get("sandboxes", {}).items()
            },
            host_runtime={
                k: HostRuntimeInfo(**v) for k, v in raw.get("host_runtime", {}).items()
            },
        )

    def save(self, ledger: DirectLedger) -> None:
        self.path.parent.mkdir(parents=True, exist_ok=True)
        payload = json.dumps(asdict(ledger), indent=2, sort_keys=True) + "\n"
        tmp = self.path.with_suffix(self.path.suffix + ".tmp")
        with tmp.open("w", encoding="utf-8") as f:
            f.write(payload)
            f.flush()
            os.fsync(f.fileno())
        os.replace(tmp, self.path)

    def remove(self) -> None:
        self.path.unlink(missing_ok=True)


class Direct:
    """Direct Firecracker confidential Nitro Sandbox adapter for AWS EC2."""

    def __init__(
        self,
        session: boto3.Session,
        run: str,
        bucket: str,
        network: dict[str, str],
        *,
        state_dir: Path | None = None,
        cache_dir: Path | None = None,
        candidate_instance_types: tuple[str, ...] = DEFAULT_CANDIDATE_INSTANCE_TYPES,
        guest_mem_mib: int = 1024,
        guest_vcpu_count: int = 1,
        cpu_overcommit: bool = False,
        kernel_assets: Any | None = None,
        firecracker_tarball: Path | None = None,
        guest_init_bin: Path | None = None,
        poll_interval: float = 2.0,
        emit=None,
        host_ready_timeout: float = 420.0,
        terminate_timeout: float = 300.0,
        stack_timeout: float = 300.0,
        ssm_timeout: float = 90.0,
    ) -> None:
        if session is None or not hasattr(session, "client"):
            raise ValueError("session must be a boto3.Session")
        region = getattr(session, "region_name", None)
        if not isinstance(region, str) or not region.strip():
            raise ValueError("session must configure an explicit AWS region_name")
        if guest_mem_mib < 256 or guest_mem_mib % 2 != 0:
            raise ValueError("guest_mem_mib must be an even integer >= 256")
        if guest_vcpu_count < 1:
            raise ValueError("guest_vcpu_count must be >= 1")
        if not candidate_instance_types:
            raise ValueError("candidate_instance_types must not be empty")

        self.session = session
        self.run = validate_run_id(run)
        self.bucket = validate_bucket(bucket)
        self.network = NetworkConfig.parse(network)
        self.region = region.strip()
        self.stack_name = f"{self.run}-direct"
        self.bootstrap_root_prefix = f"direct/{self.run}"
        self.bootstrap_prefix = f"{self.bootstrap_root_prefix}/bootstrap"
        self.images_prefix = f"{self.bootstrap_root_prefix}/images"

        self.candidate_instance_types = tuple(candidate_instance_types)
        self.guest_mem_mib = guest_mem_mib
        self.guest_vcpu_count = guest_vcpu_count
        self.cpu_overcommit = bool(cpu_overcommit)

        self._poll_interval = max(0.0, float(poll_interval))
        self._emit = emit
        self._host_ready_timeout = float(host_ready_timeout)
        self._terminate_timeout = float(terminate_timeout)
        self._stack_timeout = float(stack_timeout)
        self._ssm_timeout = float(ssm_timeout)

        self._state_dir = (
            Path(state_dir)
            if state_dir is not None
            else Path(tempfile.gettempdir()) / "rhizome-cloudproto-direct"
        )
        self._cache_dir = (
            Path(cache_dir)
            if cache_dir is not None
            else Path.home() / ".cache" / "rhizome-cloudproto-direct"
        )

        self._injected_kernel_assets = kernel_assets
        self._injected_firecracker_tarball = (
            Path(firecracker_tarball) if firecracker_tarball is not None else None
        )
        self._injected_guest_init_bin = (
            Path(guest_init_bin) if guest_init_bin is not None else None
        )

        self._artifacts: ArtifactPaths | None = None
        self._kernel_assets: Any | None = None
        self._guest_init_bin: Path | None = None
        self._firecracker_tarball: Path | None = None
        self._preflight: PreflightResult | None = None

        self._sts = session.client("sts", region_name=self.region)
        self._s3 = session.client("s3", region_name=self.region)
        self._ec2 = session.client("ec2", region_name=self.region)
        self._ssm = session.client("ssm", region_name=self.region)
        self._cfn = session.client("cloudformation", region_name=self.region)

        self._ledger_store = _LedgerStore(self._state_dir / f"{self.run}-direct-state.json")
        self._ledger = self._ledger_store.load(
            self.run, self.bucket, self.region, self.stack_name
        )

    @property
    def ledger_path(self) -> Path:
        return self._ledger_store.path

    @property
    def preflight_report(self) -> PreflightResult | None:
        return self._preflight

    def prepared_info(self, vault: str) -> PreparedVaultRecord:
        validate_vault_id(vault)
        if vault not in self._ledger.prepared:
            raise KeyError(f"vault {vault!r} has not been prepared")
        return self._ledger.prepared[vault]

    def prepared_pool_info(self) -> PreparedPoolRecord:
        if self._ledger.prepared_pool is None:
            raise KeyError("pooled guest image has not been prepared")
        return self._ledger.prepared_pool

    def sandbox_info(self, handle: str) -> SandboxRecord:
        if handle not in self._ledger.sandboxes:
            raise KeyError(f"unknown sandbox handle: {handle!r}")
        return self._ledger.sandboxes[handle]

    def _resolve_build_assets(self, artifacts: Path) -> None:
        self._artifacts = validate_local_artifacts(artifacts)

        if self._injected_kernel_assets is not None:
            kernel_assets = self._injected_kernel_assets
        else:
            staged = Path(artifacts) / "guest-kernel"
            if (staged / "vmlinuz").is_file() and (staged / "modules").is_dir():
                modules = {
                    name: staged / "modules" / name
                    for name, _ in _eif.REQUIRED_GUEST_MODULES
                }
                kernel_assets = _eif.GuestKernelAssets(
                    kernel_path=staged / "vmlinuz",
                    modules=modules,
                    kernel_version=_eif.AL2023_KERNEL_VERSION,
                )
            else:
                kernel_assets = _eif.ensure_guest_kernel_assets(self._cache_dir)

        try:
            _eif.validate_guest_kernel_assets(kernel_assets)
        except _eif.EifFormatError as exc:
            raise DirectPreflightError(str(exc)) from exc
        self._kernel_assets = kernel_assets

        if self._injected_firecracker_tarball is not None:
            fc_tgz = self._injected_firecracker_tarball
        elif (Path(artifacts) / f"firecracker-{_eif.FIRECRACKER_VERSION}-aarch64.tgz").is_file():
            fc_tgz = Path(artifacts) / f"firecracker-{_eif.FIRECRACKER_VERSION}-aarch64.tgz"
        else:
            fc_tgz = _eif.ensure_firecracker_tarball(self._cache_dir)

        if not fc_tgz.is_file():
            raise DirectPreflightError(f"Firecracker tarball missing at {fc_tgz}")
        fc_sha = _eif.sha256_file(fc_tgz)
        if fc_sha != _eif.FIRECRACKER_ARM64_SHA256:
            raise DirectPreflightError(
                f"Firecracker {_eif.FIRECRACKER_VERSION} ARM64 tarball SHA-256 mismatch: "
                f"expected {_eif.FIRECRACKER_ARM64_SHA256}, got {fc_sha}"
            )
        self._firecracker_tarball = fc_tgz

        if self._injected_guest_init_bin is not None:
            guest_init = self._injected_guest_init_bin
        elif (Path(artifacts) / "guestinit").is_file():
            guest_init = Path(artifacts) / "guestinit"
        else:
            try:
                guest_init = _eif.compile_guest_init(_DIRECT_DIR / "guestinit", self._cache_dir)
            except _eif.EifFormatError as exc:
                raise DirectPreflightError(str(exc)) from exc

        try:
            _eif.validate_static_arm64_elf(guest_init, "guestinit")
        except _eif.EifFormatError as exc:
            raise DirectPreflightError(str(exc)) from exc
        self._guest_init_bin = guest_init

    def _preflight_aws(self, occupied_host_count: int) -> PreflightResult:
        try:
            identity = self._sts.get_caller_identity()
        except (ClientError, BotoCoreError) as exc:
            raise DirectPreflightError(f"STS identity check failed: {exc}") from exc
        account_id = str(identity.get("Account", ""))
        if not account_id:
            raise DirectPreflightError("STS get_caller_identity returned no Account")

        try:
            self._s3.head_bucket(Bucket=self.bucket)
        except (ClientError, BotoCoreError) as exc:
            raise DirectPreflightError(
                f"S3 bucket {self.bucket!r} is inaccessible: {exc}"
            ) from exc

        try:
            subnets_resp = self._ec2.describe_subnets(
                SubnetIds=[self.network.host_subnet, self.network.task_subnet]
            )
        except (ClientError, BotoCoreError) as exc:
            raise DirectPreflightError(f"describe_subnets failed: {exc}") from exc

        by_id = {s["SubnetId"]: s for s in subnets_resp.get("Subnets", [])}
        host_sub = by_id.get(self.network.host_subnet)
        task_sub = by_id.get(self.network.task_subnet)
        if host_sub is None:
            raise DirectPreflightError(f"HostSubnet {self.network.host_subnet} not found")
        if task_sub is None:
            raise DirectPreflightError(f"TaskSubnet {self.network.task_subnet} not found")
        if host_sub.get("VpcId") != self.network.vpc_id:
            raise DirectPreflightError(
                f"HostSubnet {self.network.host_subnet} belongs to {host_sub.get('VpcId')}, "
                f"expected {self.network.vpc_id}"
            )
        if task_sub.get("VpcId") != self.network.vpc_id:
            raise DirectPreflightError(
                f"TaskSubnet {self.network.task_subnet} belongs to {task_sub.get('VpcId')}, "
                f"expected {self.network.vpc_id}"
            )

        cidr = str(host_sub.get("CidrBlock", ""))
        if not cidr.endswith("/28"):
            raise DirectPreflightError(
                f"HostSubnet {self.network.host_subnet} CIDR {cidr!r} must be an IPv4 /28"
            )
        ipv6_assocs = [
            a
            for a in host_sub.get("Ipv6CidrBlockAssociationSet", [])
            if a.get("Ipv6CidrBlockState", {}).get("State") in (None, "associated", "associating")
        ]
        if ipv6_assocs:
            raise DirectPreflightError(
                f"HostSubnet {self.network.host_subnet} must be IPv4-only (found IPv6 CIDR association)"
            )
        if host_sub.get("MapPublicIpOnLaunch"):
            raise DirectPreflightError(
                f"HostSubnet {self.network.host_subnet} must not map public IPs on launch"
            )
        free_ips = int(host_sub.get("AvailableIpAddressCount", -1))
        expected_free = MAX_HOSTS - occupied_host_count
        if free_ips != expected_free:
            raise DirectPreflightError(
                f"HostSubnet {self.network.host_subnet} has {free_ips} free IPs; "
                f"expected exactly {expected_free} free IPs ({MAX_HOSTS} capacity minus "
                f"{occupied_host_count} owned hosts)"
            )

        az = str(host_sub.get("AvailabilityZone", ""))
        if not az:
            raise DirectPreflightError(
                f"HostSubnet {self.network.host_subnet} missing AvailabilityZone"
            )

        self._preflight_routes_and_sg()
        ami_id = self._preflight_ami()
        inst_type, vcpus, mem_mib = self._preflight_instance_type(az)
        mempool_mib = compute_mempool_mib(mem_mib, self.guest_mem_mib)

        return PreflightResult(
            account_id=account_id,
            region=self.region,
            availability_zone=az,
            host_subnet_cidr=cidr,
            instance_type=inst_type,
            host_ami_id=ami_id,
            host_vcpus=vcpus,
            host_memory_mib=mem_mib,
            mempool_mib=mempool_mib,
            mempool_spec=f"{mempool_mib}M@0",
            firecracker_version=_eif.FIRECRACKER_VERSION,
            guest_kernel_version=self._kernel_assets.kernel_version,
        )

    def _preflight_routes_and_sg(self) -> None:
        try:
            rts = self._ec2.describe_route_tables(
                Filters=[{"Name": "vpc-id", "Values": [self.network.vpc_id]}]
            ).get("RouteTables", [])
        except (ClientError, BotoCoreError) as exc:
            raise DirectPreflightError(f"describe_route_tables failed: {exc}") from exc

        explicit_rt = None
        main_rt = None
        for rt in rts:
            for assoc in rt.get("Associations", []):
                if assoc.get("SubnetId") == self.network.host_subnet:
                    explicit_rt = rt
                elif assoc.get("Main"):
                    main_rt = rt
        effective_rt = explicit_rt or main_rt
        if effective_rt is None:
            raise DirectPreflightError(
                f"no route table associated with HostSubnet {self.network.host_subnet}"
            )

        has_nat_default = False
        for route in effective_rt.get("Routes", []):
            if route.get("State", "active") != "active":
                continue
            dest = route.get("DestinationCidrBlock")
            gw = str(route.get("GatewayId", ""))
            nat = str(route.get("NatGatewayId", ""))
            if dest == "0.0.0.0/0" and gw.startswith("igw-"):
                raise DirectPreflightError(
                    f"HostSubnet {self.network.host_subnet} routes 0.0.0.0/0 to Internet Gateway {gw}; "
                    "private subnet with NAT is required"
                )
            if dest == "0.0.0.0/0" and nat.startswith("nat-"):
                has_nat_default = True
        if not has_nat_default:
            raise DirectPreflightError(
                f"HostSubnet {self.network.host_subnet} lacks an active 0.0.0.0/0 NAT gateway route"
            )

        try:
            sgs = self._ec2.describe_security_groups(
                GroupIds=[self.network.security_group]
            ).get("SecurityGroups", [])
        except (ClientError, BotoCoreError) as exc:
            raise DirectPreflightError(f"describe_security_groups failed: {exc}") from exc
        if not sgs:
            raise DirectPreflightError(f"SecurityGroup {self.network.security_group} not found")
        sg = sgs[0]
        if sg.get("VpcId") != self.network.vpc_id:
            raise DirectPreflightError(
                f"SecurityGroup {self.network.security_group} belongs to {sg.get('VpcId')}, "
                f"expected {self.network.vpc_id}"
            )
        for perm in sg.get("IpPermissions", []):
            for ip_range in perm.get("IpRanges", []):
                if ip_range.get("CidrIp") == "0.0.0.0/0":
                    raise DirectPreflightError(
                        f"SecurityGroup {self.network.security_group} allows public 0.0.0.0/0 ingress"
                    )
            for ip6_range in perm.get("Ipv6Ranges", []):
                if ip6_range.get("CidrIpv6") == "::/0":
                    raise DirectPreflightError(
                        f"SecurityGroup {self.network.security_group} allows public ::/0 ingress"
                    )

    def _preflight_ami(self) -> str:
        try:
            param = self._ssm.get_parameter(Name=_eif.AL2023_AMI_SSM_PARAMETER)
            ami_id = str(param["Parameter"]["Value"]).strip()
        except (ClientError, BotoCoreError, KeyError) as exc:
            raise DirectPreflightError(
                f"compatible AL2023 kernel 6.18 ARM64 AMI parameter "
                f"{_eif.AL2023_AMI_SSM_PARAMETER} unavailable in {self.region}: {exc}"
            ) from exc

        try:
            images = self._ec2.describe_images(ImageIds=[ami_id]).get("Images", [])
        except (ClientError, BotoCoreError) as exc:
            raise DirectPreflightError(f"describe_images({ami_id}) failed: {exc}") from exc
        if not images:
            raise DirectPreflightError(f"AMI {ami_id} does not exist in {self.region}")
        img = images[0]
        if img.get("State") != "available":
            raise DirectPreflightError(f"AMI {ami_id} state is {img.get('State')!r}, expected 'available'")
        if img.get("Architecture") != "arm64":
            raise DirectPreflightError(
                f"AMI {ami_id} architecture is {img.get('Architecture')!r}, expected 'arm64'"
            )
        if img.get("VirtualizationType", "hvm") != "hvm":
            raise DirectPreflightError(f"AMI {ami_id} must be HVM")
        name_and_desc = f"{img.get('Name', '')} {img.get('Description', '')}".lower()
        if "6.18" not in name_and_desc:
            raise DirectPreflightError(
                f"AMI {ami_id} ({img.get('Name', '')!r}) does not advertise AL2023 kernel 6.18 required for Nitro Sandboxes"
            )
        return ami_id

    def _preflight_instance_type(self, az: str) -> tuple[str, int, int]:
        try:
            offerings = self._ec2.describe_instance_type_offerings(
                LocationType="availability-zone",
                Filters=[
                    {"Name": "location", "Values": [az]},
                    {"Name": "instance-type", "Values": list(self.candidate_instance_types)},
                ],
            ).get("InstanceTypeOfferings", [])
        except (ClientError, BotoCoreError) as exc:
            raise DirectPreflightError(
                f"describe_instance_type_offerings({az}) failed: {exc}"
            ) from exc
        offered = {o["InstanceType"] for o in offerings}

        try:
            types_resp = self._ec2.describe_instance_types(
                InstanceTypes=list(self.candidate_instance_types)
            ).get("InstanceTypes", [])
        except (ClientError, BotoCoreError) as exc:
            raise DirectPreflightError(f"describe_instance_types failed: {exc}") from exc
        by_type = {t["InstanceType"]: t for t in types_resp}

        reasons: list[str] = []
        for candidate in self.candidate_instance_types:
            if candidate not in offered:
                reasons.append(f"{candidate}: not offered in {az}")
                continue
            info = by_type.get(candidate)
            if info is None:
                reasons.append(f"{candidate}: metadata unavailable")
                continue
            if info.get("NitroEnclavesSupport") != "supported":
                reasons.append(
                    f"{candidate}: NitroEnclavesSupport={info.get('NitroEnclavesSupport')!r}"
                )
                continue
            if info.get("BareMetal"):
                reasons.append(f"{candidate}: bare metal does not support Nitro Sandboxes")
                continue
            arches = info.get("ProcessorInfo", {}).get("SupportedArchitectures", [])
            if "arm64" not in arches:
                reasons.append(f"{candidate}: architectures={arches!r} lacks arm64")
                continue
            vcpus = int(info.get("VCpuInfo", {}).get("DefaultVCpus", 0))
            mem_mib = int(info.get("MemoryInfo", {}).get("SizeInMiB", 0))
            if vcpus < 2:
                reasons.append(f"{candidate}: vCPUs={vcpus} < 2")
                continue
            if mem_mib < 4096:
                reasons.append(f"{candidate}: memory={mem_mib} MiB < 4096 MiB")
                continue
            if not self.cpu_overcommit and (vcpus - 1) < self.guest_vcpu_count:
                reasons.append(
                    f"{candidate}: dedicated CPU pool ({vcpus - 1}) < guest_vcpu_count ({self.guest_vcpu_count})"
                )
                continue
            return candidate, vcpus, mem_mib

        raise DirectPreflightError(
            "no compatible ARM64 Nitro Sandbox instance type available in "
            f"{az} (checked {', '.join(self.candidate_instance_types)}: {'; '.join(reasons)})"
        )

    def _upload_bootstrap_objects(self, preflight: PreflightResult) -> tuple[str, str, str]:
        assert self._artifacts is not None
        assert self._firecracker_tarball is not None

        host_agent_path = _DIRECT_DIR / "host_agent.py"
        host_agent_bytes = host_agent_path.read_bytes()
        host_agent_sha = _eif.sha256_bytes(host_agent_bytes)
        fc_bytes = self._firecracker_tarball.read_bytes()
        fc_sha = _eif.sha256_bytes(fc_bytes)
        relay_bytes = self._artifacts.relay.read_bytes()
        relay_sha = self._artifacts.relay_sha256

        uploads = [
            (f"{self.bootstrap_prefix}/host_agent.py", host_agent_bytes),
            (f"{self.bootstrap_prefix}/relay", relay_bytes),
            (
                f"{self.bootstrap_prefix}/firecracker-{_eif.FIRECRACKER_VERSION}-aarch64.tgz",
                fc_bytes,
            ),
        ]
        manifest = {
            "run": self.run,
            "firecracker_version": _eif.FIRECRACKER_VERSION,
            "firecracker_tgz_sha256": fc_sha,
            "relay_sha256": relay_sha,
            "host_agent_sha256": host_agent_sha,
            "guest_kernel_version": preflight.guest_kernel_version,
            "mempool_spec": preflight.mempool_spec,
            "require_cpu_overcommit": self.cpu_overcommit,
        }
        uploads.append(
            (
                f"{self.bootstrap_prefix}/manifest.json",
                (json.dumps(manifest, sort_keys=True, indent=2) + "\n").encode("utf-8"),
            )
        )
        for key, body in uploads:
            self._s3.put_object(Bucket=self.bucket, Key=key, Body=body)
        return fc_sha, relay_sha, host_agent_sha

    def _ensure_stack(
        self,
        preflight: PreflightResult,
        fc_sha: str,
        relay_sha: str,
        host_agent_sha: str,
    ) -> dict[str, str]:
        userdata = render_userdata(
            run=self.run,
            bucket=self.bucket,
            region=self.region,
            bootstrap_prefix=self.bootstrap_prefix,
            mempool_spec=preflight.mempool_spec,
            min_mempool_mib=self.guest_mem_mib + CONTROL_PAGE_MIB + VSOCK_DMB_MIB,
            firecracker_version=preflight.firecracker_version,
            firecracker_tgz_sha256=fc_sha,
            relay_sha256=relay_sha,
            host_agent_sha256=host_agent_sha,
            require_overcommit=self.cpu_overcommit,
        )
        template_body = render_stack_template(userdata)
        params = [
            {"ParameterKey": "RunId", "ParameterValue": self.run},
            {"ParameterKey": "BucketName", "ParameterValue": self.bucket},
            {"ParameterKey": "HostSubnetId", "ParameterValue": self.network.host_subnet},
            {"ParameterKey": "SecurityGroupId", "ParameterValue": self.network.security_group},
            {"ParameterKey": "HostAmiId", "ParameterValue": preflight.host_ami_id},
            {"ParameterKey": "InstanceType", "ParameterValue": preflight.instance_type},
            {"ParameterKey": "BootstrapPrefix", "ParameterValue": self.bootstrap_root_prefix},
        ]
        tags = [
            {"Key": "RunId", "Value": self.run},
            {"Key": "RhizomeComponent", "Value": "direct"},
        ]

        existing = self._describe_stack_or_none()
        if existing is None:
            self._cfn.create_stack(
                StackName=self.stack_name,
                TemplateBody=template_body,
                Parameters=params,
                Capabilities=["CAPABILITY_NAMED_IAM"],
                OnFailure="DELETE",
                Tags=tags,
            )
            stack = self._wait_for_stack({"CREATE_COMPLETE"})
        elif existing.get("StackStatus") in ("CREATE_COMPLETE", "UPDATE_COMPLETE"):
            stack = existing
        elif existing.get("StackStatus") in ("CREATE_IN_PROGRESS", "UPDATE_IN_PROGRESS"):
            stack = self._wait_for_stack({"CREATE_COMPLETE", "UPDATE_COMPLETE"})
        else:
            raise DirectError(
                f"CloudFormation stack {self.stack_name} is in unexpected state "
                f"{existing.get('StackStatus')!r}"
            )
        return {
            o["OutputKey"]: o["OutputValue"]
            for o in stack.get("Outputs", [])
            if "OutputKey" in o and "OutputValue" in o
        }

    def _describe_stack_or_none(self) -> dict[str, Any] | None:
        try:
            stacks = self._cfn.describe_stacks(StackName=self.stack_name).get("Stacks", [])
            if not stacks:
                return None
            stack = stacks[0]
            tags = {tag["Key"]: tag["Value"] for tag in stack.get("Tags", [])}
            if stack.get("StackName") != self.stack_name or tags.get("RunId") != self.run:
                raise DirectError("direct stack ownership mismatch")
            return stack
        except ClientError as exc:
            msg = str(exc)
            if _client_error_code(exc) == "ValidationError" and "does not exist" in msg:
                return None
            raise

    def _wait_for_stack(self, target_states: set[str]) -> dict[str, Any]:
        deadline = time.monotonic() + self._stack_timeout
        while True:
            stack = self._describe_stack_or_none()
            if stack is None:
                if "DELETE_COMPLETE" in target_states:
                    return {}
                raise DirectError(f"stack {self.stack_name} disappeared while waiting for {target_states}")
            status = str(stack.get("StackStatus", ""))
            if status in target_states:
                return stack
            if status.endswith("_FAILED") or "ROLLBACK" in status:
                reason = stack.get("StackStatusReason", "")
                raise DirectError(
                    f"CloudFormation stack {self.stack_name} entered {status}: {reason}"
                )
            if time.monotonic() >= deadline:
                raise DirectError(
                    f"timed out waiting for stack {self.stack_name} (last status {status})"
                )
            time.sleep(self._poll_interval)

    def create(self, artifacts: Path) -> None:
        self._resolve_build_assets(artifacts)
        reconciled = self._reconcile_hosts()
        occupied = len(reconciled["cap_instances"])
        preflight = self._preflight_aws(occupied_host_count=occupied)
        fc_sha, relay_sha, host_agent_sha = self._upload_bootstrap_objects(preflight)
        outputs = self._ensure_stack(preflight, fc_sha, relay_sha, host_agent_sha)

        lt_id = outputs.get("LaunchTemplateId", "")
        lt_ver = outputs.get("LaunchTemplateVersion", "$Latest")
        if not lt_id:
            raise DirectError(f"stack {self.stack_name} missing LaunchTemplateId output")

        self._preflight = preflight
        self._ledger.created = True
        self._ledger.availability_zone = preflight.availability_zone
        self._ledger.instance_type = preflight.instance_type
        self._ledger.host_ami_id = preflight.host_ami_id
        self._ledger.host_vcpus = preflight.host_vcpus
        self._ledger.host_memory_mib = preflight.host_memory_mib
        self._ledger.mempool_mib = preflight.mempool_mib
        self._ledger.launch_template_id = lt_id
        self._ledger.launch_template_version = str(lt_ver)
        self._ledger.host_role_arn = outputs.get("HostRoleArn", "")
        self._ledger_store.save(self._ledger)

    def _require_created(self) -> None:
        if not self._ledger.created or not self._ledger.launch_template_id:
            raise DirectError("Direct.create(artifacts) must succeed before this operation")

    def prepare(self, vault: str, issuer_hex: str) -> dict[str, str]:
        self._require_created()
        vault = validate_vault_id(vault)
        issuer_hex = validate_issuer_hex(issuer_hex)
        if self._artifacts is None or self._kernel_assets is None or self._guest_init_bin is None:
            raise DirectError("local artifacts not loaded; call create(artifacts) first")

        module_bytes = {
            name: self._kernel_assets.modules[name].read_bytes()
            for name, _ in _eif.REQUIRED_GUEST_MODULES
        }
        initramfs = _eif.build_guest_initramfs(
            vault=vault,
            issuer_hex=issuer_hex,
            guest_init_bytes=self._guest_init_bin.read_bytes(),
            cloudguest_bytes=self._artifacts.cloudguest.read_bytes(),
            recipient_bytes=self._artifacts.recipient.read_bytes(),
            ca_certs_bytes=self._artifacts.ca_certificates.read_bytes(),
            kernel_modules=module_bytes,
        )
        matched_flags = _eif.matched_flags_for_sandbox(cpu_overcommit=self.cpu_overcommit)
        built = _eif.build_eif(
            kernel_bytes=self._kernel_assets.kernel_path.read_bytes(),
            cmdline=_eif.DEFAULT_GUEST_CMDLINE,
            ramdisks=(initramfs,),
            matched_flags=matched_flags,
            arm64=True,
            default_mem=self.guest_mem_mib * 1024 * 1024,
            default_cpus=self.guest_vcpu_count,
            image_name=f"{self.run}-{vault}",
            kernel_version=self._kernel_assets.kernel_version,
        )
        pcr0 = built.measurements.pcr0.lower()
        s3_key = f"{self.images_prefix}/{vault}-{pcr0[:16]}.eif"
        self._s3.put_object(Bucket=self.bucket, Key=s3_key, Body=built.data)

        record = PreparedVaultRecord(
            vault=vault,
            issuer_hex=issuer_hex,
            eif_s3_key=s3_key,
            eif_sha256=built.sha256,
            eif_size=len(built.data),
            pcr0=pcr0,
            pcr1=built.measurements.pcr1.lower(),
            pcr2=built.measurements.pcr2.lower(),
            pcr6=built.measurements.pcr6.lower() if built.measurements.pcr6 else None,
            matched_flags=matched_flags,
            cmdline=_eif.DEFAULT_GUEST_CMDLINE,
            mem_size_mib=self.guest_mem_mib,
            vcpu_count=self.guest_vcpu_count,
        )
        self._ledger.prepared[vault] = record
        self._ledger_store.save(self._ledger)
        return {"pcr0": pcr0}

    def prepare_pool(self, issuer_hex: str) -> dict[str, str]:
        """Build and upload a deterministic vault-free pooled EIF image."""
        self._require_created()
        issuer_hex = validate_pooled_issuer_hex(issuer_hex)
        if self._artifacts is None or self._kernel_assets is None or self._guest_init_bin is None:
            raise DirectError("local artifacts not loaded; call create(artifacts) first")

        module_bytes = {
            name: self._kernel_assets.modules[name].read_bytes()
            for name, _ in _eif.REQUIRED_GUEST_MODULES
        }
        initramfs = _eif.build_pooled_guest_initramfs(
            issuer_hex=issuer_hex,
            guest_init_bytes=self._guest_init_bin.read_bytes(),
            cloudguest_bytes=self._artifacts.cloudguest.read_bytes(),
            recipient_bytes=self._artifacts.recipient.read_bytes(),
            ca_certs_bytes=self._artifacts.ca_certificates.read_bytes(),
            kernel_modules=module_bytes,
        )
        matched_flags = _eif.matched_flags_for_sandbox(cpu_overcommit=self.cpu_overcommit)
        built = _eif.build_eif(
            kernel_bytes=self._kernel_assets.kernel_path.read_bytes(),
            cmdline=_eif.DEFAULT_GUEST_CMDLINE,
            ramdisks=(initramfs,),
            matched_flags=matched_flags,
            arm64=True,
            default_mem=self.guest_mem_mib * 1024 * 1024,
            default_cpus=self.guest_vcpu_count,
            image_name=f"{self.run}-pool",
            kernel_version=self._kernel_assets.kernel_version,
        )
        pcr0 = built.measurements.pcr0.lower()
        s3_key = f"{self.images_prefix}/pool-{pcr0[:16]}.eif"
        self._s3.put_object(Bucket=self.bucket, Key=s3_key, Body=built.data)

        record = PreparedPoolRecord(
            issuer_hex=issuer_hex,
            eif_s3_key=s3_key,
            eif_sha256=built.sha256,
            eif_size=len(built.data),
            pcr0=pcr0,
            pcr1=built.measurements.pcr1.lower(),
            pcr2=built.measurements.pcr2.lower(),
            pcr6=built.measurements.pcr6.lower() if built.measurements.pcr6 else None,
            matched_flags=matched_flags,
            cmdline=_eif.DEFAULT_GUEST_CMDLINE,
            mem_size_mib=self.guest_mem_mib,
            vcpu_count=self.guest_vcpu_count,
        )
        self._ledger.prepared_pool = record
        self._ledger_store.save(self._ledger)
        return {"pcr0": pcr0}

    def _describe_owned_instances(self) -> list[dict[str, Any]]:
        instances: list[dict[str, Any]] = []
        next_token: str | None = None
        while True:
            kwargs: dict[str, Any] = {
                "Filters": [{"Name": "tag:RunId", "Values": [self.run]}]
            }
            if next_token:
                kwargs["NextToken"] = next_token
            resp = self._ec2.describe_instances(**kwargs)
            for res in resp.get("Reservations", []):
                for inst in res.get("Instances", []):
                    tags = {t["Key"]: t["Value"] for t in inst.get("Tags", [])}
                    if tags.get("RunId") != self.run:
                        continue
                    is_direct = (
                        tags.get("RhizomeComponent") == "direct-host"
                        or str(tags.get("Name", "")).startswith(f"{self.run}-direct")
                        or str(inst.get("ClientToken", "")) in self._ledger.launches
                    )
                    if is_direct:
                        instances.append(inst)
            next_token = resp.get("NextToken")
            if not next_token:
                break
        return instances

    def _reconcile_hosts(self) -> dict[str, Any]:
        owned = self._describe_owned_instances()
        by_id: dict[str, dict[str, Any]] = {}
        seen_tokens: set[str] = set()
        for inst in owned:
            iid = str(inst["InstanceId"])
            by_id[iid] = inst
            state = str(inst.get("State", {}).get("Name", ""))
            token = str(inst.get("ClientToken", ""))
            if token:
                seen_tokens.add(token)
            if token in self._ledger.launches:
                rec = self._ledger.launches[token]
                rec.instance_id = iid
                rec.status = "terminated" if state == "terminated" else "confirmed"
            elif state != "terminated":
                adopted_token = token or f"adopted-{iid}"
                if adopted_token not in self._ledger.launches:
                    self._ledger.launches[adopted_token] = PendingLaunchRecord(
                        client_token=adopted_token,
                        availability_zone=str(
                            inst.get("Placement", {}).get(
                                "AvailabilityZone", self._ledger.availability_zone
                            )
                        ),
                        subnet_id=str(inst.get("SubnetId", self.network.host_subnet)),
                        instance_type=str(
                            inst.get("InstanceType", self._ledger.instance_type)
                        ),
                        image_id=str(inst.get("ImageId", self._ledger.host_ami_id)),
                        launch_template_id=self._ledger.launch_template_id,
                        launch_template_version=self._ledger.launch_template_version,
                        created_at_utc=datetime.now(UTC).isoformat(),
                        instance_id=iid,
                        status="confirmed",
                    )

        for rec in self._ledger.launches.values():
            if rec.instance_id and rec.instance_id in by_id:
                st = str(by_id[rec.instance_id].get("State", {}).get("Name", ""))
                if st == "terminated":
                    rec.status = "terminated"

        active_ids = sorted(
            iid
            for iid, inst in by_id.items()
            if str(inst.get("State", {}).get("Name", "")) in _ACTIVE_EC2_STATES
        )
        running_ids = sorted(
            iid
            for iid, inst in by_id.items()
            if str(inst.get("State", {}).get("Name", "")) == "running"
        )
        cap_ids = sorted(
            iid
            for iid, inst in by_id.items()
            if str(inst.get("State", {}).get("Name", "")) in _CAP_EC2_STATES
        )
        unresolved = [
            rec
            for rec in self._ledger.launches.values()
            if rec.status == "dispatched"
            and rec.instance_id is None
            and rec.client_token not in seen_tokens
        ]

        if len(cap_ids) > MAX_HOSTS:
            self._ledger_store.save(self._ledger)
            raise DirectCapacityError(
                f"unexpected owned direct host count {len(cap_ids)} exceeds cap {MAX_HOSTS}: {cap_ids}"
            )

        for sb in self._ledger.sandboxes.values():
            if sb.state in (SandboxState.STARTING.value, SandboxState.RUNNING.value):
                inst = by_id.get(sb.host_id)
                st = str(inst.get("State", {}).get("Name", "")) if inst else "terminated"
                if st not in _ACTIVE_EC2_STATES:
                    sb.state = SandboxState.LOST.value

        for iid in list(self._ledger.host_runtime.keys()):
            inst = by_id.get(iid)
            if inst is None or str(inst.get("State", {}).get("Name", "")) not in _ACTIVE_EC2_STATES:
                del self._ledger.host_runtime[iid]

        if self._ledger.created or self._ledger.launches or self._ledger.sandboxes:
            self._ledger_store.save(self._ledger)

        return {
            "by_id": by_id,
            "active_instances": active_ids,
            "running_instances": running_ids,
            "cap_instances": cap_ids,
            "unresolved_dispatched": unresolved,
        }

    def _run_ssm_json(self, instance_id: str, command: str) -> dict[str, Any]:
        resp = self._ssm.send_command(
            InstanceIds=[instance_id],
            DocumentName="AWS-RunShellScript",
            Parameters={"commands": [command]},
            TimeoutSeconds=max(30, int(self._ssm_timeout)),
        )
        cmd_id = resp["Command"]["CommandId"]
        deadline = time.monotonic() + self._ssm_timeout
        while True:
            try:
                inv = self._ssm.get_command_invocation(
                    CommandId=cmd_id, InstanceId=instance_id
                )
            except ClientError as exc:
                if _client_error_code(exc) == "InvocationDoesNotExist":
                    if time.monotonic() >= deadline:
                        raise DirectError(f"SSM command {cmd_id} timed out waiting for invocation")
                    time.sleep(self._poll_interval)
                    continue
                raise
            status = str(inv.get("Status", ""))
            if status in ("Pending", "InProgress", "Delayed"):
                if time.monotonic() >= deadline:
                    raise DirectError(f"SSM command {cmd_id} on {instance_id} timed out ({status})")
                time.sleep(self._poll_interval)
                continue
            stdout = str(inv.get("StandardOutputContent", "")).strip()
            stderr = str(inv.get("StandardErrorContent", "")).strip()
            parsed: dict[str, Any] = {}
            if stdout:
                last_line = stdout.splitlines()[-1]
                try:
                    parsed = json.loads(stdout)
                except json.JSONDecodeError:
                    try:
                        parsed = json.loads(last_line)
                    except json.JSONDecodeError:
                        parsed = {}
            if status != "Success":
                err_msg = parsed.get("error") or stderr or stdout or f"SSM status {status}"
                raise DirectError(f"SSM command failed on {instance_id}: {err_msg}")
            return parsed

    def _terminate_failed_host(self, instance_id: str) -> None:
        self._terminate_and_wait([instance_id])
        self._reconcile_hosts()

    def _wait_for_host_ready(self, instance_id: str) -> HostRuntimeInfo:
        deadline = time.monotonic() + self._host_ready_timeout
        visibility_delay = self._poll_interval
        while True:
            if time.monotonic() >= deadline:
                self._terminate_failed_host(instance_id)
                raise DirectPreflightError(
                    f"host {instance_id} timed out waiting for Nitro Sandbox boot-time mempool and readiness"
                )
            try:
                insts = self._ec2.describe_instances(InstanceIds=[instance_id]).get(
                    "Reservations", []
                )
            except ClientError as exc:
                if _client_error_code(exc) != "InvalidInstanceID.NotFound":
                    raise
                # RunInstances can return before the new ID is visible to DescribeInstances.
                time.sleep(min(visibility_delay, max(0, deadline - time.monotonic())))
                visibility_delay = min(10, visibility_delay * 2)
                continue
            state = ""
            for res in insts:
                for inst in res.get("Instances", []):
                    if inst.get("InstanceId") == instance_id:
                        state = str(inst.get("State", {}).get("Name", ""))
            if state in ("shutting-down", "terminated", "stopping", "stopped"):
                raise DirectPreflightError(
                    f"host {instance_id} entered unexpected state {state!r} during bootstrap"
                )
            if state != "running":
                time.sleep(self._poll_interval)
                continue

            info_list = self._ssm.describe_instance_information(
                Filters=[{"Key": "InstanceIds", "Values": [instance_id]}]
            ).get("InstanceInformationList", [])
            online = any(
                item.get("InstanceId") == instance_id and item.get("PingStatus") == "Online"
                for item in info_list
            )
            if not online:
                time.sleep(self._poll_interval)
                continue

            try:
                ready = self._run_ssm_json(
                    instance_id,
                    "if [ -f /run/rhizome-direct/ready.json ]; then cat /run/rhizome-direct/ready.json; else echo '{\"pending\":true}'; fi",
                )
            except DirectError:
                time.sleep(self._poll_interval)
                continue

            if ready.get("pending"):
                time.sleep(self._poll_interval)
                continue

            if not ready.get("ok"):
                limitation = ready.get("error") or "unknown Nitro Sandbox host preflight failure"
                self._terminate_failed_host(instance_id)
                raise DirectPreflightError(
                    f"host {instance_id} failed Nitro Sandbox runtime preflight: {limitation}"
                )

            elapsed = ready.get("reboot_to_preflight_ms")
            if self._emit and type(elapsed) is int and 0 <= elapsed <= self._host_ready_timeout * 1000:
                self._emit("host_report", reboot_to_preflight_ms=elapsed)
            supported_flags = int(ready.get("supported_flags", 0))
            if (supported_flags & _eif.SANDBOX_BASE_MATCHED_FLAGS) != _eif.SANDBOX_BASE_MATCHED_FLAGS:
                self._terminate_failed_host(instance_id)
                raise DirectPreflightError(
                    f"host {instance_id} hypervisor flags 0x{supported_flags:04x} lack Nitro Sandbox PCIe+Virtio support"
                )
            if self.cpu_overcommit and not ready.get("cpu_overcommit_supported"):
                self._terminate_failed_host(instance_id)
                raise DirectPreflightError(
                    f"host {instance_id} hypervisor does not support NE_ENCLAVE_CPU_OVERCOMMIT_MODE (0x0800)"
                )

            mempool_bytes = int(ready.get("mempool_total_bytes", 0))
            mempool_mib = mempool_bytes // (1024 * 1024)
            min_needed = self.guest_mem_mib + CONTROL_PAGE_MIB + VSOCK_DMB_MIB
            if mempool_mib < min_needed:
                self._terminate_failed_host(instance_id)
                raise DirectPreflightError(
                    f"host {instance_id} active mempool {mempool_mib} MiB is below required {min_needed} MiB"
                )

            runtime = HostRuntimeInfo(
                instance_id=instance_id,
                mempool_mib=mempool_mib,
                cpu_pool_total=int(ready.get("cpu_pool_total", max(1, self._ledger.host_vcpus - 1))),
                pcie_slots=max(1, int(ready.get("pcie_slots", BASE_PCIE_SLOTS))),
                supported_flags=supported_flags,
                cpu_overcommit_supported=bool(ready.get("cpu_overcommit_supported", False)),
            )
            self._ledger.host_runtime[instance_id] = runtime
            self._ledger_store.save(self._ledger)
            return runtime

    def _terminate_and_wait(self, instance_ids: list[str]) -> None:
        if not instance_ids:
            return
        owned_ids = {
            str(inst["InstanceId"]) for inst in self._describe_owned_instances()
        }
        unauthorized = [iid for iid in instance_ids if iid not in owned_ids]
        if unauthorized:
            raise DirectError(f"refusing to terminate non-owned instances: {unauthorized}")
        self._ec2.terminate_instances(InstanceIds=instance_ids)
        deadline = time.monotonic() + self._terminate_timeout
        pending = set(instance_ids)
        while pending:
            owned = {
                str(inst["InstanceId"]): str(inst.get("State", {}).get("Name", ""))
                for inst in self._describe_owned_instances()
            }
            for iid in list(pending):
                if owned.get(iid, "terminated") == "terminated":
                    pending.remove(iid)
            if not pending:
                break
            if time.monotonic() >= deadline:
                raise DirectCleanupError(
                    f"timed out waiting for EC2 termination of {sorted(pending)}"
                )
            time.sleep(self._poll_interval)

    def _launch_one_host(self) -> str:
        self._require_created()
        reconciled = self._reconcile_hosts()
        cap_instances = reconciled["cap_instances"]
        unresolved = reconciled["unresolved_dispatched"]

        if unresolved:
            record = unresolved[0]
            if len(cap_instances) >= MAX_HOSTS:
                raise DirectCapacityError(
                    f"direct host launch cap ({MAX_HOSTS}) already occupied by {cap_instances}"
                )
        else:
            if len(cap_instances) >= MAX_HOSTS:
                raise DirectCapacityError(
                    f"direct host launch cap ({MAX_HOSTS}) reached; active or shutting-down hosts: {cap_instances}"
                )
            self._ledger.launch_seq += 1
            token = f"{self.run}-h{self._ledger.launch_seq:03d}-{secrets.token_hex(6)}"
            record = PendingLaunchRecord(
                client_token=token,
                availability_zone=self._ledger.availability_zone,
                subnet_id=self.network.host_subnet,
                instance_type=self._ledger.instance_type,
                image_id=self._ledger.host_ami_id,
                launch_template_id=self._ledger.launch_template_id,
                launch_template_version=self._ledger.launch_template_version,
                created_at_utc=datetime.now(UTC).isoformat(),
                instance_id=None,
                status="dispatched",
            )
            self._ledger.launches[token] = record
            self._ledger_store.save(self._ledger)

        try:
            resp = self._ec2.run_instances(
                ClientToken=record.client_token,
                MinCount=1,
                MaxCount=1,
                LaunchTemplate={
                    "LaunchTemplateId": record.launch_template_id,
                    "Version": record.launch_template_version,
                },
                Placement={"AvailabilityZone": record.availability_zone},
            )
        except ClientError as exc:
            code = _client_error_code(exc)
            status = _client_error_status(exc)
            if code in _TERMINAL_LAUNCH_ERROR_CODES or (400 <= status < 500 and code != "RequestExpired"):
                self._reconcile_hosts()
                if record.instance_id is None:
                    record.status = "failed"
                    self._ledger_store.save(self._ledger)
                else:
                    return self._confirm_and_ready(record.instance_id)
                if code in ("InsufficientInstanceCapacity", "InsufficientFreeAddressesInSubnet", "InstanceLimitExceeded", "VcpuLimitExceeded"):
                    raise DirectCapacityError(f"EC2 RunInstances refused ({code}): {exc}") from exc
                raise DirectPreflightError(f"EC2 RunInstances refused ({code}): {exc}") from exc
            raise DirectError(
                f"EC2 RunInstances outcome unknown for persisted ClientToken {record.client_token}: {exc}"
            ) from exc
        except (BotoCoreError, OSError) as exc:
            raise DirectError(
                f"EC2 RunInstances response lost for persisted ClientToken {record.client_token}: {exc}"
            ) from exc

        launched = resp.get("Instances", [])
        if not launched:
            raise DirectError(
                f"EC2 RunInstances returned no instances for ClientToken {record.client_token}"
            )
        instance_id = str(launched[0]["InstanceId"])
        record.instance_id = instance_id
        record.status = "confirmed"
        self._ledger_store.save(self._ledger)
        return self._confirm_and_ready(instance_id)

    def _confirm_and_ready(self, instance_id: str) -> str:
        self._wait_for_host_ready(instance_id)
        return instance_id

    def _active_sandboxes_on_host(self, host_id: str) -> list[SandboxRecord]:
        return [
            sb
            for sb in self._ledger.sandboxes.values()
            if sb.host_id == host_id
            and sb.state in (SandboxState.STARTING.value, SandboxState.RUNNING.value)
        ]

    def _host_can_admit(self, host_id: str, mem_mib: int, vcpu_count: int) -> bool:
        runtime = self._ledger.host_runtime.get(host_id)
        if runtime is None:
            return False
        current = self._active_sandboxes_on_host(host_id)
        if len(current) + 1 > runtime.pcie_slots:
            return False
        used_mem = sum(sb.mem_size_mib + CONTROL_PAGE_MIB + VSOCK_DMB_MIB for sb in current)
        needed_mem = mem_mib + CONTROL_PAGE_MIB + VSOCK_DMB_MIB
        if used_mem + needed_mem > runtime.mempool_mib:
            return False
        used_vcpus = sum(sb.vcpu_count for sb in current)
        max_vcpus = (
            self._ledger.host_vcpus * 5
            if self.cpu_overcommit
            else runtime.cpu_pool_total
        )
        return used_vcpus + vcpu_count <= max_vcpus

    def _drain_idle_hosts_to_floor(self) -> None:
        reconciled = self._reconcile_hosts()
        active_ids = reconciled["active_instances"]
        excess = len(active_ids) - self._ledger.floor_count
        if excess <= 0:
            return
        idle_ids = [
            iid for iid in reversed(active_ids) if not self._active_sandboxes_on_host(iid)
        ]
        to_terminate = idle_ids[:excess]
        if to_terminate:
            self._terminate_and_wait(to_terminate)
            self._reconcile_hosts()

    def hosts(self) -> list[str]:
        reconciled = self._reconcile_hosts()
        return list(reconciled["active_instances"])

    def floor(self, count: int) -> None:
        self._require_created()
        if not isinstance(count, int) or isinstance(count, bool) or not (0 <= count <= MAX_HOSTS):
            raise ValueError(f"floor count must be an integer between 0 and {MAX_HOSTS}, got {count!r}")
        self._ledger.floor_count = count
        self._ledger_store.save(self._ledger)

        reconciled = self._reconcile_hosts()
        active_ids = reconciled["active_instances"]

        while len(active_ids) < count:
            self._launch_one_host()
            reconciled = self._reconcile_hosts()
            active_ids = reconciled["active_instances"]

        if len(active_ids) > count:
            self._drain_idle_hosts_to_floor()

    def start(self, vault: str) -> str:
        self._require_created()
        vault = validate_vault_id(vault)
        if vault not in self._ledger.prepared:
            raise DirectError(f"vault {vault!r} must be prepared with prepare() before start()")
        prep = self._ledger.prepared[vault]

        reconciled = self._reconcile_hosts()
        target_host: str | None = None
        for iid in reconciled["running_instances"]:
            if iid not in self._ledger.host_runtime:
                self._wait_for_host_ready(iid)
            if self._host_can_admit(iid, prep.mem_size_mib, prep.vcpu_count):
                target_host = iid
                break

        if target_host is None:
            for iid in reconciled["active_instances"]:
                if iid not in reconciled["running_instances"]:
                    self._wait_for_host_ready(iid)
                    if self._host_can_admit(iid, prep.mem_size_mib, prep.vcpu_count):
                        target_host = iid
                        break

        if target_host is None:
            target_host = self._launch_one_host()
            if not self._host_can_admit(target_host, prep.mem_size_mib, prep.vcpu_count):
                raise DirectCapacityError(
                    f"newly launched host {target_host} cannot admit vault {vault!r} "
                    f"({prep.mem_size_mib} MiB, {prep.vcpu_count} vCPU)"
                )

        handle = f"{self.run}-{secrets.token_hex(6)}"
        cmd = " ".join(
            [
                "python3",
                "/usr/local/lib/rhizome-direct/host_agent.py",
                "start",
                "--handle",
                shlex.quote(handle),
                "--vault",
                shlex.quote(prep.vault),
                "--issuer",
                shlex.quote(prep.issuer_hex),
                "--eif-s3-key",
                shlex.quote(prep.eif_s3_key),
                "--eif-sha256",
                shlex.quote(prep.eif_sha256),
                "--mem-mib",
                str(prep.mem_size_mib),
                "--vcpu-count",
                str(prep.vcpu_count),
                "--cpu-overcommit",
                "1" if self.cpu_overcommit else "0",
                "--bucket",
                shlex.quote(self.bucket),
                "--region",
                shlex.quote(self.region),
            ]
        )
        res = self._run_ssm_json(target_host, cmd)
        if not res.get("ok"):
            raise DirectError(f"failed to start Nitro Sandbox on {target_host}: {res.get('error')}")

        self._ledger.sandboxes[handle] = SandboxRecord(
            handle=handle,
            vault=prep.vault,
            issuer_hex=prep.issuer_hex,
            host_id=target_host,
            eif_sha256=prep.eif_sha256,
            pcr0=prep.pcr0,
            mem_size_mib=prep.mem_size_mib,
            vcpu_count=prep.vcpu_count,
            state=SandboxState.RUNNING.value,
        )
        self._ledger_store.save(self._ledger)
        return handle

    def start_pooled(self, *, host_id: str | None = None) -> str:
        """Start an empty, vault-free pooled Nitro Sandbox on the fullest suitable host."""
        self._require_created()
        prep = self._ledger.prepared_pool
        if prep is None:
            raise DirectError("pooled image must be prepared with prepare_pool() before start_pooled()")

        reconciled = self._reconcile_hosts()
        target_host: str | None = None

        if host_id is not None:
            if host_id not in reconciled["active_instances"]:
                raise DirectCapacityError(f"host {host_id!r} is not an active owned host")
            if host_id not in self._ledger.host_runtime:
                self._wait_for_host_ready(host_id)
            if not self._host_can_admit(host_id, prep.mem_size_mib, prep.vcpu_count):
                raise DirectCapacityError(
                    f"host {host_id} cannot admit pooled sandbox "
                    f"({prep.mem_size_mib} MiB, {prep.vcpu_count} vCPU)"
                )
            target_host = host_id
        else:
            running_candidates = sorted(
                reconciled["running_instances"],
                key=lambda iid: (-len(self._active_sandboxes_on_host(iid)), iid),
            )
            for iid in running_candidates:
                if iid not in self._ledger.host_runtime:
                    self._wait_for_host_ready(iid)
                if self._host_can_admit(iid, prep.mem_size_mib, prep.vcpu_count):
                    target_host = iid
                    break

            if target_host is None:
                for iid in reconciled["active_instances"]:
                    if iid not in reconciled["running_instances"]:
                        self._wait_for_host_ready(iid)
                        if self._host_can_admit(iid, prep.mem_size_mib, prep.vcpu_count):
                            target_host = iid
                            break

            if target_host is None:
                target_host = self._launch_one_host()
                if not self._host_can_admit(target_host, prep.mem_size_mib, prep.vcpu_count):
                    raise DirectCapacityError(
                        f"newly launched host {target_host} cannot admit pooled sandbox "
                        f"({prep.mem_size_mib} MiB, {prep.vcpu_count} vCPU)"
                    )

        handle = f"{self.run}-p-{secrets.token_hex(6)}"
        cmd = " ".join(
            [
                "python3",
                "/usr/local/lib/rhizome-direct/host_agent.py",
                "start-pooled",
                "--handle",
                shlex.quote(handle),
                "--eif-s3-key",
                shlex.quote(prep.eif_s3_key),
                "--eif-sha256",
                shlex.quote(prep.eif_sha256),
                "--mem-mib",
                str(prep.mem_size_mib),
                "--vcpu-count",
                str(prep.vcpu_count),
                "--cpu-overcommit",
                "1" if self.cpu_overcommit else "0",
                "--bucket",
                shlex.quote(self.bucket),
                "--region",
                shlex.quote(self.region),
            ]
        )
        res = self._run_ssm_json(target_host, cmd)
        if not res.get("ok"):
            raise DirectError(f"failed to start pooled Nitro Sandbox on {target_host}: {res.get('error')}")

        self._ledger.sandboxes[handle] = SandboxRecord(
            handle=handle,
            vault="",
            issuer_hex=prep.issuer_hex,
            host_id=target_host,
            eif_sha256=prep.eif_sha256,
            pcr0=prep.pcr0,
            mem_size_mib=prep.mem_size_mib,
            vcpu_count=prep.vcpu_count,
            state=SandboxState.RUNNING.value,
            pooled=True,
        )
        self._ledger_store.save(self._ledger)
        return handle

    def stop(self, handle: str) -> None:
        sb = self._ledger.sandboxes.get(handle)
        if sb is None or sb.state in (SandboxState.STOPPED.value, SandboxState.LOST.value):
            return
        reconciled = self._reconcile_hosts()
        if sb.host_id in reconciled["running_instances"]:
            cmd = (
                "python3 /usr/local/lib/rhizome-direct/host_agent.py stop "
                f"--handle {shlex.quote(handle)}"
            )
            self._run_ssm_json(sb.host_id, cmd)
        sb.state = SandboxState.STOPPED.value
        self._ledger_store.save(self._ledger)
        self._drain_idle_hosts_to_floor()

    def healthy(self, handle: str) -> bool:
        sb = self._ledger.sandboxes.get(handle)
        if sb is None or sb.state != SandboxState.RUNNING.value:
            return False
        reconciled = self._reconcile_hosts()
        if sb.host_id not in reconciled["running_instances"]:
            sb.state = SandboxState.LOST.value
            self._ledger_store.save(self._ledger)
            return False
        cmd = (
            "python3 /usr/local/lib/rhizome-direct/host_agent.py health "
            f"--handle {shlex.quote(handle)}"
        )
        try:
            res = self._run_ssm_json(sb.host_id, cmd)
        except (DirectError, ClientError, BotoCoreError):
            return False
        return bool(res.get("healthy") is True)

    def lose(self, handle: str) -> None:
        sb = self._ledger.sandboxes.get(handle)
        if sb is None:
            raise KeyError(f"unknown sandbox handle: {handle!r}")
        host_id = sb.host_id
        for other in self._ledger.sandboxes.values():
            if other.host_id == host_id and other.state in (
                SandboxState.STARTING.value,
                SandboxState.RUNNING.value,
            ):
                other.state = SandboxState.LOST.value
        self._ledger.host_runtime.pop(host_id, None)
        self._ledger_store.save(self._ledger)

        owned = {
            str(inst["InstanceId"]): str(inst.get("State", {}).get("Name", ""))
            for inst in self._describe_owned_instances()
        }
        if host_id in owned and owned[host_id] != "terminated":
            self._terminate_and_wait([host_id])
        self._reconcile_hosts()

    def _delete_run_s3_objects(self) -> list[str]:
        residual: list[str] = []
        prefix = f"{self.bootstrap_root_prefix}/"
        token: str | None = None
        keys: list[str] = []
        while True:
            kwargs: dict[str, Any] = {"Bucket": self.bucket, "Prefix": prefix}
            if token:
                kwargs["ContinuationToken"] = token
            try:
                resp = self._s3.list_objects_v2(**kwargs)
            except ClientError as exc:
                if _client_error_code(exc) == "NoSuchBucket":
                    return []
                raise
            for obj in resp.get("Contents", []):
                key = str(obj["Key"])
                if key.startswith(prefix):
                    keys.append(key)
            if not resp.get("IsTruncated"):
                break
            token = resp.get("NextContinuationToken")
        for idx in range(0, len(keys), 1000):
            batch = [{"Key": k} for k in keys[idx : idx + 1000]]
            resp = self._s3.delete_objects(Bucket=self.bucket, Delete={"Objects": batch})
            for err in resp.get("Errors", []):
                residual.append(f"s3://{self.bucket}/{err.get('Key')}: {err.get('Message')}")
        return residual

    def close(self) -> None:
        errors: list[str] = []

        try:
            owned = self._describe_owned_instances()
            to_term = sorted(
                str(inst["InstanceId"])
                for inst in owned
                if str(inst.get("State", {}).get("Name", "")) != "terminated"
            )
            if to_term:
                self._terminate_and_wait(to_term)
        except Exception as exc:  # noqa: BLE001 - attempt every independent cleanup
            errors.append(f"EC2 host cleanup failed: {exc}")

        try:
            s3_errors = self._delete_run_s3_objects()
            errors.extend(s3_errors)
        except Exception as exc:  # noqa: BLE001 - attempt every independent cleanup
            errors.append(f"S3 bootstrap cleanup failed: {exc}")

        try:
            stack = self._describe_stack_or_none()
            if stack is not None and stack.get("StackStatus") != "DELETE_COMPLETE":
                self._cfn.delete_stack(StackName=self.stack_name)
                self._wait_for_stack({"DELETE_COMPLETE"})
        except Exception as exc:  # noqa: BLE001 - attempt every independent cleanup
            errors.append(f"CloudFormation stack {self.stack_name} cleanup failed: {exc}")

        try:
            remaining_hosts = [
                str(inst["InstanceId"])
                for inst in self._describe_owned_instances()
                if str(inst.get("State", {}).get("Name", "")) != "terminated"
            ]
            if remaining_hosts:
                errors.append(f"residual EC2 hosts remain: {remaining_hosts}")
        except Exception as exc:  # noqa: BLE001 - attempt every independent cleanup
            errors.append(f"residual EC2 inventory check failed: {exc}")

        if errors:
            raise DirectCleanupError("; ".join(errors))

        self._ledger.created = False
        self._ledger.floor_count = 0
        self._ledger.launches.clear()
        self._ledger.prepared.clear()
        self._ledger.prepared_pool = None
        self._ledger.sandboxes.clear()
        self._ledger.host_runtime.clear()
        self._ledger_store.remove()
