from __future__ import annotations

import base64
import copy
import hashlib
import io
import json
import struct
import subprocess
import tarfile
from pathlib import Path
from typing import Any

import botocore.session
import botocore.validate
import pytest
import yaml
from botocore.exceptions import ClientError

try:
    from tools.cloudproto.aws import managed as mod
except ImportError:
    import managed as mod

RUN_ID = "rzm-0123456789ab"
BUCKET = "rzm-feasibility-test-bucket"
REGION = "us-east-1"
ACCOUNT_ID = "111122223333"
ISSUER_HEX = "AB" * 32
SAMPLE_PCR17 = "a1" * 48
SAMPLE_ENVELOPE = base64.b64encode(b'{"version":"1.0","policy":"cedar"}').decode("ascii")

NETWORK = {
    "VpcId": "vpc-0123456789abcdef0",
    "HostSubnet": "subnet-01111111111111111",
    "TaskSubnet": "subnet-02222222222222222",
    "SecurityGroup": "sg-0123456789abcdef0",
}

_BOTOCORE_SESSION = botocore.session.get_session()
_SERVICE_MODELS = {
    svc: _BOTOCORE_SESSION.get_service_model(svc)
    for svc in ("sts", "iam", "ec2", "cloudformation", "ecr", "ecs")
}
_VALIDATOR = botocore.validate.ParamValidator()


def _validate_botocore_params(service: str, op_snake: str, kwargs: dict[str, Any]) -> None:
    model = _SERVICE_MODELS[service]
    op_name = "".join(part.capitalize() for part in op_snake.split("_"))
    op_model = model.operation_model(op_name)
    if op_model.input_shape is None:
        assert not kwargs, f"{service}.{op_snake} takes no params, got {kwargs!r}"
        return
    cleaned = {k: v for k, v in kwargs.items() if v is not None}
    report = _VALIDATOR.validate(cleaned, op_model.input_shape)
    assert not report.has_errors(), f"{service}.{op_snake} invalid boto3 params: {report.generate_report()}"


def make_elf64_bytes(*, e_machine: int = mod.EM_AARCH64, dynamic: bool = False) -> bytes:
    header = bytearray(64)
    header[0:4] = b"\x7fELF"
    header[4] = 2
    header[5] = 1
    header[6] = 1
    struct.pack_into("<H", header, 16, 2)
    struct.pack_into("<H", header, 18, e_machine)
    struct.pack_into("<I", header, 20, 1)
    struct.pack_into("<Q", header, 32, 64)
    struct.pack_into("<H", header, 52, 64)
    struct.pack_into("<H", header, 54, 56)
    struct.pack_into("<H", header, 56, 1)
    phdr = bytearray(56)
    struct.pack_into("<I", phdr, 0, mod.PT_INTERP if dynamic else 1)
    return bytes(header) + bytes(phdr)


def make_artifacts_dir(base: Path) -> Path:
    d = base / "artifacts"
    d.mkdir(parents=True, exist_ok=True)
    elf = make_elf64_bytes(e_machine=mod.EM_AARCH64, dynamic=False)
    for name in ("relay", "cloudguest", "recipient"):
        p = d / name
        p.write_bytes(elf + name.encode("ascii"))
    (d / "ca-certificates.crt").write_text(
        "-----BEGIN CERTIFICATE-----\nMIIBTEST\n-----END CERTIFICATE-----\n",
        encoding="utf-8",
    )
    return d


def make_signed_genpolicy_bundle(
    base: Path,
    *,
    e_machine: int = mod.EM_AARCH64,
    tamper_archive: bool = False,
    tamper_sig: bool = False,
    traversal_entry: bool = False,
) -> tuple[Path, Path]:
    bundle = base / "genpolicy-bundle"
    bundle.mkdir(parents=True, exist_ok=True)
    priv_key = base / "test-p384.key"
    pub_key = base / "test-p384.pub"

    subprocess.run(
        ["openssl", "ecparam", "-name", "secp384r1", "-genkey", "-noout", "-out", str(priv_key)],
        check=True,
        capture_output=True,
    )
    subprocess.run(
        ["openssl", "pkey", "-in", str(priv_key), "-pubout", "-out", str(pub_key)],
        check=True,
        capture_output=True,
    )

    bin_bytes = make_elf64_bytes(e_machine=e_machine, dynamic=False) + b"genpolicy"
    tar_path = bundle / "nitro-sandboxes-runtime.tar.gz"
    with tarfile.open(tar_path, "w:gz") as tf:
        if traversal_entry:
            bad = tarfile.TarInfo("../evil")
            bad.size = 4
            tf.addfile(bad, io.BytesIO(b"evil"))
        info = tarfile.TarInfo("ecs-nitro-sandbox-genpolicy")
        info.size = len(bin_bytes)
        info.mode = 0o555
        tf.addfile(info, io.BytesIO(bin_bytes))

    tar_sha = hashlib.sha256(tar_path.read_bytes()).hexdigest()
    bin_sha = hashlib.sha256(bin_bytes).hexdigest()
    manifest = bundle / "SHA256SUM"
    manifest.write_text(
        f"{tar_sha}  nitro-sandboxes-runtime.tar.gz\n{bin_sha}  ecs-nitro-sandbox-genpolicy\n",
        encoding="utf-8",
    )

    sig_path = bundle / "SHA256SUM.sig"
    subprocess.run(
        ["openssl", "dgst", "-sha384", "-sign", str(priv_key), "-out", str(sig_path), str(manifest)],
        check=True,
        capture_output=True,
    )

    if tamper_archive:
        tar_path.write_bytes(tar_path.read_bytes() + b"\x00")
    if tamper_sig:
        sig_bytes = bytearray(sig_path.read_bytes())
        sig_bytes[0] ^= 0xFF
        sig_path.write_bytes(bytes(sig_bytes))

    return bundle, pub_key


def client_error(code: str, message: str, op: str = "TestOp") -> ClientError:
    return ClientError({"Error": {"Code": code, "Message": message}}, op)


class FakeAWS:
    def __init__(self) -> None:
        self.calls: list[tuple[str, str, dict[str, Any]]] = []
        self.account_id = ACCOUNT_ID
        self.slrs: dict[str, str] = {
            "AWSServiceRoleForECS": "/aws-service-role/ecs.amazonaws.com/",
            "AWSServiceRoleForECSCompute": "/aws-service-role/ecs-compute.amazonaws.com/",
        }
        self.roles: dict[str, dict[str, Any]] = {}
        self.role_inline_policies: dict[str, dict[str, str]] = {}
        self.role_attached_policies: dict[str, list[dict[str, str]]] = {}

        self.subnets: dict[str, dict[str, Any]] = {
            NETWORK["HostSubnet"]: {
                "SubnetId": NETWORK["HostSubnet"],
                "VpcId": NETWORK["VpcId"],
                "State": "available",
                "CidrBlock": "10.99.0.0/28",
                "AvailabilityZone": "us-east-1a",
                "AvailableIpAddressCount": 11,
                "Ipv6CidrBlockAssociationSet": [],
                "AssignIpv6AddressOnCreation": False,
            },
            NETWORK["TaskSubnet"]: {
                "SubnetId": NETWORK["TaskSubnet"],
                "VpcId": NETWORK["VpcId"],
                "State": "available",
                "CidrBlock": "10.99.1.0/24",
                "AvailabilityZone": "us-east-1a",
                "AvailableIpAddressCount": 250,
                "Ipv6CidrBlockAssociationSet": [],
                "AssignIpv6AddressOnCreation": False,
            },
        }
        self.security_groups: dict[str, dict[str, Any]] = {
            NETWORK["SecurityGroup"]: {"GroupId": NETWORK["SecurityGroup"], "VpcId": NETWORK["VpcId"]}
        }
        self.enis: dict[str, dict[str, Any]] = {}
        self.ec2_instances: dict[str, dict[str, Any]] = {}
        self._eni_seq = 0
        self.available_ip_override: int | None = None

        self.offerings: dict[str, list[str]] = {
            "us-east-1a": ["m6g.large", "c6g.large", "m6g.xlarge"],
        }
        self.instance_types: dict[str, dict[str, Any]] = {
            "m6g.large": {
                "InstanceType": "m6g.large",
                "NitroEnclavesSupport": "unsupported",
                "BareMetal": False,
                "ProcessorInfo": {"SupportedArchitectures": ["arm64"]},
                "VCpuInfo": {"DefaultVCpus": 2},
                "MemoryInfo": {"SizeInMiB": 8192},
            },
            "c6g.large": {
                "InstanceType": "c6g.large",
                "NitroEnclavesSupport": "unsupported",
                "BareMetal": False,
                "ProcessorInfo": {"SupportedArchitectures": ["arm64"]},
                "VCpuInfo": {"DefaultVCpus": 2},
                "MemoryInfo": {"SizeInMiB": 4096},
            },
            "m6g.xlarge": {
                "InstanceType": "m6g.xlarge",
                "NitroEnclavesSupport": "supported",
                "BareMetal": False,
                "ProcessorInfo": {"SupportedArchitectures": ["arm64"]},
                "VCpuInfo": {"DefaultVCpus": 4},
                "MemoryInfo": {"SizeInMiB": 16384},
            },
        }

        self.stacks: dict[str, dict[str, Any]] = {}
        self.stack_delete_fails = False

        self.capacity_providers: dict[str, dict[str, Any]] = {}
        self.ecr_images: dict[str, list[dict[str, Any]]] = {}
        self.ecr_repo_exists = False
        self.ecr_batch_delete_failures: list[dict[str, Any]] = []

        self.task_defs: dict[str, dict[str, Any]] = {}
        self.task_def_revs: dict[str, int] = {}
        self.mutate_registered_td: Any = None
        self.delete_task_def_failures: list[dict[str, Any]] = []

        self.tasks: dict[str, dict[str, Any]] = {}
        self._task_seq = 0
        self.run_task_isolation_override: str | None = None
        self.container_instances: dict[str, dict[str, Any]] = {}
        self.auto_retire_hosts_on_zero_tasks = True
        self.terminated_ec2_instances: list[str] = []

    def record(self, service: str, op: str, kwargs: dict[str, Any]) -> None:
        _validate_botocore_params(service, op, kwargs)
        self.calls.append((service, op, kwargs))

    def _recompute_host_subnet_ips(self) -> None:
        host_sub = self.subnets[NETWORK["HostSubnet"]]
        if self.available_ip_override is not None:
            host_sub["AvailableIpAddressCount"] = self.available_ip_override
            return
        used = sum(1 for e in self.enis.values() if e["SubnetId"] == NETWORK["HostSubnet"])
        host_sub["AvailableIpAddressCount"] = max(0, 11 - used)

    def add_managed_host(self, instance_id: str, *, with_eni_run_tag: bool = False) -> None:
        ci_arn = f"arn:aws:ecs:{REGION}:{ACCOUNT_ID}:container-instance/{RUN_ID}/{instance_id}"
        self.container_instances[ci_arn] = {
            "containerInstanceArn": ci_arn,
            "ec2InstanceId": instance_id,
            "capacityProviderName": f"{RUN_ID}-managed-cp",
            "status": "ACTIVE",
            "agentConnected": True,
        }
        self.ec2_instances[instance_id] = {
            "InstanceId": instance_id,
            "Tags": [{"Key": "RunId", "Value": RUN_ID}],
        }
        self._eni_seq += 1
        eni_id = f"eni-host-{self._eni_seq:04d}"
        self.enis[eni_id] = {
            "NetworkInterfaceId": eni_id,
            "SubnetId": NETWORK["HostSubnet"],
            "Status": "in-use",
            "Attachment": {"InstanceId": instance_id},
            "TagSet": [{"Key": "RunId", "Value": RUN_ID}] if with_eni_run_tag else [],
        }
        self._recompute_host_subnet_ips()


class _FakeSTS:
    def __init__(self, aws: FakeAWS) -> None:
        self._aws = aws

    def get_caller_identity(self) -> dict[str, str]:
        self._aws.record("sts", "get_caller_identity", {})
        return {"Account": self._aws.account_id, "Arn": f"arn:aws:iam::{self._aws.account_id}:user/test"}


class _FakeIAM:
    def __init__(self, aws: FakeAWS) -> None:
        self._aws = aws

    def get_role(self, *, RoleName: str) -> dict[str, Any]:
        self._aws.record("iam", "get_role", {"RoleName": RoleName})
        if RoleName in self._aws.slrs:
            return {
                "Role": {
                    "RoleName": RoleName,
                    "Path": self._aws.slrs[RoleName],
                    "Arn": f"arn:aws:iam::{self._aws.account_id}:role{self._aws.slrs[RoleName]}{RoleName}",
                }
            }
        if RoleName in self._aws.roles:
            return {"Role": self._aws.roles[RoleName]}
        raise client_error("NoSuchEntity", f"role {RoleName} not found", "GetRole")

    def create_role(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("iam", "create_role", kwargs)
        name = kwargs["RoleName"]
        role = {
            "RoleName": name,
            "Path": "/",
            "Arn": f"arn:aws:iam::{self._aws.account_id}:role/{name}",
            "AssumeRolePolicyDocument": kwargs["AssumeRolePolicyDocument"],
            "Tags": kwargs.get("Tags", []),
        }
        self._aws.roles[name] = role
        self._aws.role_inline_policies.setdefault(name, {})
        self._aws.role_attached_policies.setdefault(name, [])
        return {"Role": role}

    def put_role_policy(self, *, RoleName: str, PolicyName: str, PolicyDocument: str) -> dict[str, Any]:
        self._aws.record(
            "iam",
            "put_role_policy",
            {"RoleName": RoleName, "PolicyName": PolicyName, "PolicyDocument": PolicyDocument},
        )
        self._aws.role_inline_policies.setdefault(RoleName, {})[PolicyName] = PolicyDocument
        return {}

    def list_roles(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("iam", "list_roles", kwargs)
        return {"Roles": list(self._aws.roles.values()), "IsTruncated": False}

    def list_role_policies(self, *, RoleName: str, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("iam", "list_role_policies", {"RoleName": RoleName, **kwargs})
        if RoleName not in self._aws.roles:
            raise client_error("NoSuchEntity", "missing", "ListRolePolicies")
        return {"PolicyNames": list(self._aws.role_inline_policies.get(RoleName, {}).keys()), "IsTruncated": False}

    def delete_role_policy(self, *, RoleName: str, PolicyName: str) -> dict[str, Any]:
        self._aws.record("iam", "delete_role_policy", {"RoleName": RoleName, "PolicyName": PolicyName})
        self._aws.role_inline_policies.get(RoleName, {}).pop(PolicyName, None)
        return {}

    def list_attached_role_policies(self, *, RoleName: str, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("iam", "list_attached_role_policies", {"RoleName": RoleName, **kwargs})
        return {"AttachedPolicies": list(self._aws.role_attached_policies.get(RoleName, [])), "IsTruncated": False}

    def detach_role_policy(self, *, RoleName: str, PolicyArn: str) -> dict[str, Any]:
        self._aws.record("iam", "detach_role_policy", {"RoleName": RoleName, "PolicyArn": PolicyArn})
        self._aws.role_attached_policies[RoleName] = [
            p for p in self._aws.role_attached_policies.get(RoleName, []) if p["PolicyArn"] != PolicyArn
        ]
        return {}

    def delete_role(self, *, RoleName: str) -> dict[str, Any]:
        self._aws.record("iam", "delete_role", {"RoleName": RoleName})
        if RoleName not in self._aws.roles:
            raise client_error("NoSuchEntity", "missing", "DeleteRole")
        self._aws.roles.pop(RoleName)
        self._aws.role_inline_policies.pop(RoleName, None)
        self._aws.role_attached_policies.pop(RoleName, None)
        return {}


class _FakeEC2:
    def __init__(self, aws: FakeAWS) -> None:
        self._aws = aws

    def describe_subnets(self, *, SubnetIds: list[str]) -> dict[str, Any]:
        self._aws.record("ec2", "describe_subnets", {"SubnetIds": SubnetIds})
        self._aws._recompute_host_subnet_ips()
        return {"Subnets": [dict(self._aws.subnets[s]) for s in SubnetIds if s in self._aws.subnets]}

    def describe_security_groups(self, *, GroupIds: list[str]) -> dict[str, Any]:
        self._aws.record("ec2", "describe_security_groups", {"GroupIds": GroupIds})
        return {"SecurityGroups": [self._aws.security_groups[g] for g in GroupIds if g in self._aws.security_groups]}

    def describe_network_interfaces(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ec2", "describe_network_interfaces", kwargs)
        sub_filter: set[str] | None = None
        for f in kwargs.get("Filters") or []:
            if f["Name"] == "subnet-id":
                sub_filter = set(f["Values"])
        out = [e for e in self._aws.enis.values() if sub_filter is None or e["SubnetId"] in sub_filter]
        return {"NetworkInterfaces": out}

    def create_network_interface(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ec2", "create_network_interface", kwargs)
        self._aws._eni_seq += 1
        eni_id = f"eni-res-{self._aws._eni_seq:04d}"
        tags: list[dict[str, str]] = []
        for spec in kwargs.get("TagSpecifications") or []:
            if spec.get("ResourceType") == "network-interface":
                tags.extend(spec.get("Tags") or [])
        eni = {
            "NetworkInterfaceId": eni_id,
            "SubnetId": kwargs["SubnetId"],
            "Description": kwargs.get("Description", ""),
            "Status": "available",
            "TagSet": tags,
        }
        self._aws.enis[eni_id] = eni
        self._aws._recompute_host_subnet_ips()
        return {"NetworkInterface": eni}

    def delete_network_interface(self, *, NetworkInterfaceId: str) -> dict[str, Any]:
        self._aws.record("ec2", "delete_network_interface", {"NetworkInterfaceId": NetworkInterfaceId})
        if NetworkInterfaceId not in self._aws.enis:
            raise client_error("InvalidNetworkInterfaceID.NotFound", "missing", "DeleteNetworkInterface")
        self._aws.enis.pop(NetworkInterfaceId)
        self._aws._recompute_host_subnet_ips()
        return {}

    def describe_instances(self, *, InstanceIds: list[str]) -> dict[str, Any]:
        self._aws.record("ec2", "describe_instances", {"InstanceIds": InstanceIds})
        insts = [self._aws.ec2_instances[i] for i in InstanceIds if i in self._aws.ec2_instances]
        return {"Reservations": [{"Instances": insts}] if insts else []}

    def terminate_instances(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ec2", "terminate_instances", kwargs)
        self._aws.terminated_ec2_instances.extend(kwargs.get("InstanceIds") or [])
        raise AssertionError("adapter must never call ec2.terminate_instances on ECS Managed Instances")

    def describe_instance_type_offerings(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ec2", "describe_instance_type_offerings", kwargs)
        az = ""
        allowed: set[str] | None = None
        for f in kwargs.get("Filters") or []:
            if f["Name"] == "location":
                az = f["Values"][0]
            elif f["Name"] == "instance-type":
                allowed = set(f["Values"])
        types = self._aws.offerings.get(az, [])
        if allowed is not None:
            types = [t for t in types if t in allowed]
        return {"InstanceTypeOfferings": [{"InstanceType": t, "Location": az} for t in types]}

    def describe_instance_types(self, *, InstanceTypes: list[str]) -> dict[str, Any]:
        self._aws.record("ec2", "describe_instance_types", {"InstanceTypes": InstanceTypes})
        return {"InstanceTypes": [self._aws.instance_types[t] for t in InstanceTypes if t in self._aws.instance_types]}


class _FakeCFN:
    def __init__(self, aws: FakeAWS) -> None:
        self._aws = aws

    def describe_stacks(self, *, StackName: str) -> dict[str, Any]:
        self._aws.record("cloudformation", "describe_stacks", {"StackName": StackName})
        if StackName not in self._aws.stacks:
            raise client_error("ValidationError", f"Stack with id {StackName} does not exist", "DescribeStacks")
        return {"Stacks": [self._aws.stacks[StackName]]}

    def create_stack(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("cloudformation", "create_stack", kwargs)
        name = kwargs["StackName"]
        params = {p["ParameterKey"]: p["ParameterValue"] for p in kwargs.get("Parameters") or []}
        run = params["RunId"]
        repo_uri = f"{self._aws.account_id}.dkr.ecr.{REGION}.amazonaws.com/{run}"
        self._aws.ecr_repo_exists = True
        self._aws.ecr_images.setdefault(run, [])
        self._aws.stacks[name] = {
            "StackName": name,
            "StackStatus": "CREATE_COMPLETE",
            "Parameters": kwargs.get("Parameters") or [],
            "Tags": kwargs.get("Tags") or [],
            "Outputs": [
                {"OutputKey": "ClusterName", "OutputValue": run},
                {"OutputKey": "ClusterArn", "OutputValue": f"arn:aws:ecs:{REGION}:{self._aws.account_id}:cluster/{run}"},
                {"OutputKey": "CapacityProviderName", "OutputValue": f"{run}-managed-cp"},
                {"OutputKey": "RepositoryUri", "OutputValue": repo_uri},
                {"OutputKey": "RepositoryArn", "OutputValue": f"arn:aws:ecr:{REGION}:{self._aws.account_id}:repository/{run}"},
                {
                    "OutputKey": "TaskExecutionRoleArn",
                    "OutputValue": f"arn:aws:iam::{self._aws.account_id}:role/{run}-ecs-exec-role",
                },
            ],
        }
        self._aws.capacity_providers[f"{run}-managed-cp"] = {
            "name": f"{run}-managed-cp",
            "cluster": run,
            "status": "ACTIVE",
            "managedInstancesProvider": {
                "infrastructureRoleArn": f"arn:aws:iam::{self._aws.account_id}:role/{run}-ecs-infra-role",
                "propagateTags": "CAPACITY_PROVIDER",
                "infrastructureOptimization": {"scaleInAfter": int(params["ScaleInAfter"])},
                "instanceLaunchTemplate": {
                    "ec2InstanceProfileArn": f"arn:aws:iam::{self._aws.account_id}:instance-profile/{run}-ecs-instance-profile",
                    "nitroEnclavesEnabled": True,
                    "networkConfiguration": {
                        "subnets": [params["HostSubnet"]],
                        "securityGroups": [params["SecurityGroup"]],
                    },
                },
            },
        }
        return {"StackId": f"arn:aws:cloudformation:{REGION}:{self._aws.account_id}:stack/{name}/id"}

    def delete_stack(self, *, StackName: str) -> dict[str, Any]:
        self._aws.record("cloudformation", "delete_stack", {"StackName": StackName})
        if StackName not in self._aws.stacks:
            return {}
        if self._aws.stack_delete_fails:
            self._aws.stacks[StackName]["StackStatus"] = "DELETE_FAILED"
            self._aws.stacks[StackName]["StackStatusReason"] = "Simulated stack deletion failure"
            return {}
        self._aws.stacks.pop(StackName)
        self._aws.capacity_providers.clear()
        self._aws.ecr_repo_exists = False
        return {}


class _FakeECR:
    def __init__(self, aws: FakeAWS) -> None:
        self._aws = aws

    def get_authorization_token(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ecr", "get_authorization_token", kwargs)
        token = base64.b64encode(b"AWS:super-secret-ecr-password").decode("ascii")
        return {"authorizationData": [{"authorizationToken": token}]}

    def describe_images(self, *, repositoryName: str, imageIds: list[dict[str, str]] | None = None) -> dict[str, Any]:
        params: dict[str, Any] = {"repositoryName": repositoryName}
        if imageIds is not None:
            params["imageIds"] = imageIds
        self._aws.record("ecr", "describe_images", params)
        if not self._aws.ecr_repo_exists:
            raise client_error("RepositoryNotFoundException", "repo missing", "DescribeImages")
        imgs = self._aws.ecr_images.get(repositoryName, [])
        if imageIds:
            wanted_tags = {i["imageTag"] for i in imageIds if "imageTag" in i}
            matched = [d for d in imgs if any(t in wanted_tags for t in d.get("imageTags") or [])]
            if not matched:
                raise client_error("ImageNotFoundException", "image missing", "DescribeImages")
            return {"imageDetails": matched}
        return {"imageDetails": list(imgs)}

    def list_images(self, *, repositoryName: str, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ecr", "list_images", {"repositoryName": repositoryName, **kwargs})
        if not self._aws.ecr_repo_exists:
            raise client_error("RepositoryNotFoundException", "repo missing", "ListImages")
        ids = [{"imageDigest": d["imageDigest"]} for d in self._aws.ecr_images.get(repositoryName, [])]
        return {"imageIds": ids}

    def batch_delete_image(self, *, repositoryName: str, imageIds: list[dict[str, str]]) -> dict[str, Any]:
        self._aws.record("ecr", "batch_delete_image", {"repositoryName": repositoryName, "imageIds": imageIds})
        if self._aws.ecr_batch_delete_failures:
            return {"imageIds": [], "failures": list(self._aws.ecr_batch_delete_failures)}
        digests = {i.get("imageDigest") for i in imageIds}
        self._aws.ecr_images[repositoryName] = [
            d for d in self._aws.ecr_images.get(repositoryName, []) if d["imageDigest"] not in digests
        ]
        return {"imageIds": imageIds, "failures": []}


class _FakeECS:
    def __init__(self, aws: FakeAWS) -> None:
        self._aws = aws

    def describe_capacity_providers(self, *, capacityProviders: list[str], cluster: str) -> dict[str, Any]:
        self._aws.record("ecs", "describe_capacity_providers", {"capacityProviders": capacityProviders, "cluster": cluster})
        return {"capacityProviders": [self._aws.capacity_providers[c] for c in capacityProviders if c in self._aws.capacity_providers]}

    def register_task_definition(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ecs", "register_task_definition", kwargs)
        fam = kwargs["family"]
        rev = self._aws.task_def_revs.get(fam, 0) + 1
        self._aws.task_def_revs[fam] = rev
        arn = f"arn:aws:ecs:{REGION}:{self._aws.account_id}:task-definition/{fam}:{rev}"
        td = copy.deepcopy(kwargs)

        td["taskDefinitionArn"] = arn
        td["revision"] = rev
        td["status"] = "ACTIVE"
        if self._aws.mutate_registered_td is not None:
            td = self._aws.mutate_registered_td(td)
        self._aws.task_defs[arn] = td
        return {"taskDefinition": td}

    def run_task(self, **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ecs", "run_task", kwargs)
        count = int(kwargs.get("count", 1))
        td_arn = kwargs["taskDefinition"]
        td = self._aws.task_defs[td_arn]
        iso = self._aws.run_task_isolation_override or td["trustedExecutionConfiguration"]["isolationMode"]
        launched: list[dict[str, Any]] = []
        for _ in range(count):
            self._aws._task_seq += 1
            arn = f"arn:aws:ecs:{REGION}:{self._aws.account_id}:task/{kwargs['cluster']}/task{self._aws._task_seq:04d}"
            task = {
                "taskArn": arn,
                "clusterArn": f"arn:aws:ecs:{REGION}:{self._aws.account_id}:cluster/{kwargs['cluster']}",
                "taskDefinitionArn": td_arn,
                "family": td["family"],
                "lastStatus": "RUNNING",
                "desiredStatus": "RUNNING",
                "healthStatus": "UNKNOWN",
                "trustedExecutionSummary": {
                    "isolationMode": iso,
                    "attestationPolicyStatus": "CONFIGURED",
                },
                "containers": [
                    {"name": c["name"], "lastStatus": "RUNNING"} for c in td["containerDefinitions"]
                ],
            }
            self._aws.tasks[arn] = task
            launched.append(task)
        return {"tasks": launched, "failures": []}

    def stop_task(self, *, cluster: str, task: str, reason: str = "") -> dict[str, Any]:
        self._aws.record("ecs", "stop_task", {"cluster": cluster, "task": task, "reason": reason})
        if task not in self._aws.tasks:
            raise client_error("ClientException", "The specified task was not found.", "StopTask")
        self._aws.tasks[task]["desiredStatus"] = "STOPPED"
        self._aws.tasks[task]["lastStatus"] = "STOPPED"
        if self._aws.auto_retire_hosts_on_zero_tasks:
            active_tasks = [t for t in self._aws.tasks.values() if t["desiredStatus"] != "STOPPED"]
            if not active_tasks:
                for ci in list(self._aws.container_instances.values()):
                    iid = ci["ec2InstanceId"]
                    self._aws.enis = {
                        k: v
                        for k, v in self._aws.enis.items()
                        if (v.get("Attachment") or {}).get("InstanceId") != iid
                    }
                self._aws.container_instances.clear()
                self._aws._recompute_host_subnet_ips()
        return {"task": self._aws.tasks[task]}

    def describe_tasks(self, *, cluster: str, tasks: list[str]) -> dict[str, Any]:
        self._aws.record("ecs", "describe_tasks", {"cluster": cluster, "tasks": tasks})
        found = [self._aws.tasks[t] for t in tasks if t in self._aws.tasks]
        missing = [{"arn": t, "reason": "MISSING"} for t in tasks if t not in self._aws.tasks]
        return {"tasks": found, "failures": missing}

    def list_tasks(
        self,
        *,
        cluster: str,
        family: str | None = None,
        desiredStatus: str | None = None,
        **kwargs: Any,
    ) -> dict[str, Any]:
        params: dict[str, Any] = {"cluster": cluster, **kwargs}
        if family is not None:
            params["family"] = family
        if desiredStatus is not None:
            params["desiredStatus"] = desiredStatus
        self._aws.record("ecs", "list_tasks", params)
        arns = []
        for arn, task in self._aws.tasks.items():
            if family and task.get("family") != family:
                continue
            if desiredStatus and task.get("desiredStatus") != desiredStatus:
                continue
            arns.append(arn)
        return {"taskArns": arns}

    def list_container_instances(self, *, cluster: str, status: str = "ACTIVE", **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ecs", "list_container_instances", {"cluster": cluster, "status": status, **kwargs})
        arns = [arn for arn, ci in self._aws.container_instances.items() if ci.get("status") == status]
        return {"containerInstanceArns": arns}

    def describe_container_instances(self, *, cluster: str, containerInstances: list[str]) -> dict[str, Any]:
        self._aws.record("ecs", "describe_container_instances", {"cluster": cluster, "containerInstances": containerInstances})
        return {"containerInstances": [self._aws.container_instances[a] for a in containerInstances if a in self._aws.container_instances]}

    def list_task_definitions(self, *, familyPrefix: str = "", status: str = "ACTIVE", **kwargs: Any) -> dict[str, Any]:
        self._aws.record("ecs", "list_task_definitions", {"familyPrefix": familyPrefix, "status": status, **kwargs})
        arns = [
            arn
            for arn, td in self._aws.task_defs.items()
            if td["family"].startswith(familyPrefix) and td["status"] == status
        ]
        return {"taskDefinitionArns": arns}

    def list_tags_for_resource(self, *, resourceArn: str) -> dict[str, Any]:
        return {"tags": self._aws.task_defs[resourceArn].get("tags", [])}

    def deregister_task_definition(self, *, taskDefinition: str) -> dict[str, Any]:
        self._aws.record("ecs", "deregister_task_definition", {"taskDefinition": taskDefinition})
        self._aws.task_defs[taskDefinition]["status"] = "INACTIVE"
        return {"taskDefinition": self._aws.task_defs[taskDefinition]}

    def delete_task_definitions(self, *, taskDefinitions: list[str]) -> dict[str, Any]:
        self._aws.record("ecs", "delete_task_definitions", {"taskDefinitions": taskDefinitions})
        if self._aws.delete_task_def_failures:
            return {"taskDefinitions": [], "failures": list(self._aws.delete_task_def_failures)}
        for arn in taskDefinitions:
            self._aws.task_defs.pop(arn, None)
        return {"taskDefinitions": [], "failures": []}


class _FakeCredentials:
    def get_frozen_credentials(self) -> Any:
        return type("Creds", (), {"access_key": "AKIAFAKE", "secret_key": "SECRETFAKE", "token": "TOKENFAKE"})()


class FakeSession:
    def __init__(self, aws: FakeAWS, region_name: str | None = REGION) -> None:
        self.region_name = region_name
        self._aws = aws
        self._clients = {
            "sts": _FakeSTS(aws),
            "iam": _FakeIAM(aws),
            "ec2": _FakeEC2(aws),
            "cloudformation": _FakeCFN(aws),
            "ecr": _FakeECR(aws),
            "ecs": _FakeECS(aws),
        }

    def client(self, name: str, region_name: str | None = None) -> Any:
        return self._clients[name]

    def get_credentials(self) -> _FakeCredentials:
        return _FakeCredentials()


class FakeRunner:
    def __init__(
        self,
        aws: FakeAWS,
        *,
        pcr_output: str | None = None,
        envelope_output: str | None = None,
    ) -> None:
        self.aws = aws
        self.invocations: list[tuple[list[str], str | None]] = []
        self.pcr_output = pcr_output or json.dumps(
            {
                "Condition": {
                    "StringEqualsIgnoreCase": {
                        "kms:RecipientAttestation:PCR17": SAMPLE_PCR17.upper(),
                        "kms:RecipientAttestation:PCR8:ServiceName": "ecs.amazonaws.com",
                    }
                }
            }
        )
        self.envelope_output = envelope_output or SAMPLE_ENVELOPE

    def run(
        self,
        argv: list[str] | tuple[str, ...],
        *,
        cwd: Path | None = None,
        env: dict[str, str] | None = None,
        input_text: str | None = None,
    ) -> mod.CommandResult:
        cmd = list(argv)
        self.invocations.append((cmd, input_text))

        if cmd[0] == "openssl":
            proc = subprocess.run(cmd, text=True, capture_output=True, check=False)
            return mod.CommandResult(proc.returncode, proc.stdout, proc.stderr)

        if cmd[:2] == ["docker", "login"]:
            assert "super-secret-ecr-password" not in " ".join(cmd), "ECR password must travel via stdin only"
            assert input_text == "super-secret-ecr-password\n"
            return mod.CommandResult(0, "Login Succeeded\n", "")

        if cmd[:2] == ["go", "build"]:
            out_idx = cmd.index("-o") + 1
            Path(cmd[out_idx]).write_bytes(make_elf64_bytes(e_machine=mod.EM_AARCH64, dynamic=False))
            return mod.CommandResult(0, "", "")

        if cmd[:3] == ["docker", "buildx", "build"]:
            tag_idx = cmd.index("-t") + 1
            full_ref = cmd[tag_idx]
            repo_path, tag = full_ref.rsplit(":", 1)
            repo_name = repo_path.rsplit("/", 1)[1]
            digest = "sha256:" + hashlib.sha256(full_ref.encode("utf-8")).hexdigest()
            self.aws.ecr_images.setdefault(repo_name, []).append(
                {"imageDigest": digest, "imageTags": [tag], "imagePushedAt": "2026-12-16T00:00:00Z"}
            )
            return mod.CommandResult(0, "", "")

        if cmd[:2] == ["docker", "build"]:
            return mod.CommandResult(0, "", "")

        if "--task-definition" in cmd:
            if "--output" in cmd and "pcrs" in cmd:
                return mod.CommandResult(0, self.pcr_output + "\n", "")
            return mod.CommandResult(0, self.envelope_output + "\n", "")

        return mod.CommandResult(1, "", f"unexpected command: {cmd}")


def _cfn_yaml_load(path: Path) -> dict[str, Any]:
    class CfnLoader(yaml.SafeLoader):
        pass

    for tag in ("!Ref", "!Sub", "!GetAtt"):
        CfnLoader.add_constructor(
            tag,
            lambda loader, node, t=tag: {t: loader.construct_scalar(node)},
        )
    return yaml.load(path.read_text(encoding="utf-8"), Loader=CfnLoader)


def test_boundary_validation_rejects_bad_inputs() -> None:
    aws = FakeAWS()
    sess = FakeSession(aws)

    for bad_run in ("rzm-0123456789AB", "rzm-123", "other-0123456789ab", ""):
        with pytest.raises(mod.ValidationError):
            mod.Managed(sess, bad_run, BUCKET, NETWORK)

    with pytest.raises(mod.ValidationError):
        mod.Managed(FakeSession(aws, region_name=None), RUN_ID, BUCKET, NETWORK)

    with pytest.raises(mod.ValidationError):
        mod.Managed(sess, RUN_ID, "192.168.1.1", NETWORK)

    with pytest.raises(mod.ValidationError):
        mod.Managed(sess, RUN_ID, BUCKET, {**NETWORK, "TaskSubnet": NETWORK["HostSubnet"]})

    with pytest.raises(mod.ValidationError):
        mod.Managed(sess, RUN_ID, BUCKET, {"HostSubnet": NETWORK["HostSubnet"]})

    with pytest.raises(mod.ValidationError):
        mod.Managed(sess, RUN_ID, BUCKET, NETWORK, scale_in_after=61)

    with pytest.raises(mod.ValidationError):
        mod.Managed(sess, RUN_ID, BUCKET, NETWORK, tmpfs_size_mib=64)

    with pytest.raises(mod.ValidationError):
        mod.validate_vault_id("../escape")

    with pytest.raises(mod.ValidationError):
        mod.validate_vault_id("vault/*")

    with pytest.raises(mod.ValidationError):
        mod.validate_issuer_hex("abcd")


def test_artifact_validation_enforces_static_arm64_and_pem(tmp_path: Path) -> None:
    d = make_artifacts_dir(tmp_path)
    validated = mod.validate_artifacts_dir(d)
    assert set(validated.keys()) == {"relay", "cloudguest", "recipient", "ca-certificates.crt"}

    (d / "relay").write_bytes(make_elf64_bytes(e_machine=mod.EM_AARCH64, dynamic=True))
    with pytest.raises(mod.ValidationError, match="statically linked"):
        mod.validate_artifacts_dir(d)

    (d / "relay").write_bytes(make_elf64_bytes(e_machine=mod.EM_X86_64, dynamic=False))
    with pytest.raises(mod.ValidationError, match="ARM64"):
        mod.validate_artifacts_dir(d)

    d2 = make_artifacts_dir(tmp_path / "case2")
    (d2 / "ca-certificates.crt").write_text("not a cert\n", encoding="utf-8")
    with pytest.raises(mod.ValidationError, match="PEM"):
        mod.validate_artifacts_dir(d2)


def test_stack_template_and_official_pubkey_structure() -> None:
    tpl = _cfn_yaml_load(mod.STACK_TEMPLATE_PATH)
    resources = tpl["Resources"]
    assert "AWS::ECS::ClusterCapacityProviderAssociations" not in {
        r["Type"] for r in resources.values()
    }

    cp = resources["CapacityProvider"]["Properties"]
    assert cp["ClusterName"] == {"!Ref": "Cluster"}
    mip = cp["ManagedInstancesProvider"]
    assert mip["PropagateTags"] == "CAPACITY_PROVIDER"
    assert mip["InfrastructureOptimization"] == {"ScaleInAfter": {"!Ref": "ScaleInAfter"}}
    lt = mip["InstanceLaunchTemplate"]
    assert lt["NitroEnclavesEnabled"] is True
    assert lt["NetworkConfiguration"]["Subnets"] == [{"!Ref": "HostSubnet"}]
    assert lt["InstanceRequirements"]["CpuManufacturers"] == ["amazon-web-services"]
    assert lt["InstanceRequirements"]["LocalStorage"] == "excluded"

    repo = resources["Repository"]["Properties"]
    assert repo["ImageTagMutability"] == "IMMUTABLE"
    assert repo["EmptyOnDelete"] is True

    exec_stmts = resources["TaskExecutionRole"]["Properties"]["Policies"][0]["PolicyDocument"]["Statement"]
    exec_actions = {a for s in exec_stmts for a in s["Action"]}
    assert "ecr:BatchGetImage" in exec_actions
    assert not any(a.startswith(("logs:", "kms:", "s3:")) for a in exec_actions)

    infra_policies = resources["InfrastructureRole"]["Properties"]["Policies"]
    assert infra_policies[0]["PolicyDocument"]["Statement"][0]["Action"] == ["iam:PassRole"]
    assert infra_policies[0]["PolicyDocument"]["Statement"][0]["Resource"] == {"!GetAtt": "InstanceRole.Arn"}

    res = subprocess.run(
        ["openssl", "pkey", "-pubin", "-in", str(mod.GENPOLICY_PUBKEY_PATH), "-text", "-noout"],
        text=True,
        capture_output=True,
        check=True,
    )
    assert "P-384" in res.stdout


def test_full_lifecycle_create_prepare_start_floor_healthy_stop_close(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    aws = FakeAWS()
    sess = FakeSession(aws)
    runner = FakeRunner(aws)
    artifacts = make_artifacts_dir(tmp_path)
    bundle_dir, pub_key = make_signed_genpolicy_bundle(tmp_path)
    monkeypatch.setattr(mod, "GENPOLICY_PUBKEY_PATH", pub_key)

    m = mod.Managed(
        sess,
        RUN_ID,
        BUCKET,
        NETWORK,
        genpolicy_bundle_dir=bundle_dir,
        runner=runner,
        sleep_fn=lambda _: None,
    )

    info = m.create(artifacts)
    assert info["instance_type"] == "m6g.xlarge"
    assert len(info["reservation_enis"]) == 9
    assert info["reader_image"].startswith(f"{ACCOUNT_ID}.dkr.ecr.{REGION}.amazonaws.com/{RUN_ID}@sha256:")
    assert info["pause_image"].startswith(f"{ACCOUNT_ID}.dkr.ecr.{REGION}.amazonaws.com/{RUN_ID}@sha256:")

    eni_create_indices = [i for i, (s, op, _) in enumerate(aws.calls) if (s, op) == ("ec2", "create_network_interface")]
    cfn_create_idx = next(i for i, (s, op, _) in enumerate(aws.calls) if (s, op) == ("cloudformation", "create_stack"))
    assert len(eni_create_indices) == 9
    assert max(eni_create_indices) < cfn_create_idx, "9 reservation ENIs must exist before enabling capacity provider"
    assert aws.subnets[NETWORK["HostSubnet"]]["AvailableIpAddressCount"] == 2

    info2 = m.create(artifacts)
    assert info2["reader_image"] == info["reader_image"]
    assert info2["pause_image"] == info["pause_image"]
    assert len([c for c in aws.calls if c[:2] == ("ec2", "create_network_interface")]) == 9
    assert len([c for c in aws.calls if c[:2] == ("cloudformation", "create_stack")]) == 1

    prep = m.prepare("vault-alpha", ISSUER_HEX)
    assert prep == {"pcr17": SAMPLE_PCR17, "pcr8_service_name": "ecs.amazonaws.com"}

    task_roles = [r for r in aws.roles if r.startswith(f"{RUN_ID}-task-")]
    assert len(task_roles) == 1
    policy_doc = json.loads(aws.role_inline_policies[task_roles[0]]["VaultMailboxReadOnly"])
    assert policy_doc["Statement"] == [
        {
            "Sid": "ReadVaultObjectsAndInbox",
            "Effect": "Allow",
            "Action": ["s3:GetObject"],
            "Resource": [
                f"arn:aws:s3:::{BUCKET}/objects/vault-alpha/*",
                f"arn:aws:s3:::{BUCKET}/mail/vault-alpha/in/*",
            ],
        },
        {
            "Sid": "WriteVaultOutbox",
            "Effect": "Allow",
            "Action": ["s3:PutObject"],
            "Resource": [f"arn:aws:s3:::{BUCKET}/mail/vault-alpha/out/*"],
        },
    ]

    reader_td = next(td for td in aws.task_defs.values() if td["family"].startswith(f"{RUN_ID}-reader-"))
    assert reader_td["trustedExecutionConfiguration"] == {
        "isolationMode": "CONFIDENTIAL_SANDBOX",
        "attestationPolicy": SAMPLE_ENVELOPE,
    }
    container = reader_td["containerDefinitions"][0]
    assert container["entryPoint"] == ["/relay"]
    assert container["command"] == [
        "--vault",
        "vault-alpha",
        "--issuer",
        ISSUER_HEX.lower(),
        "--bucket",
        BUCKET,
        "--region",
        REGION,
    ]
    assert container["readonlyRootFilesystem"] is True
    assert container["linuxParameters"]["tmpfs"] == [
        {"containerPath": "/tmp", "size": 128, "mountOptions": ["rw", "nosuid", "nodev", "noexec"]}
    ]

    aws.add_managed_host("i-0aaa1111111111111", with_eni_run_tag=False)
    assert m.hosts() == ["i-0aaa1111111111111"]

    res1 = m.floor(1)
    assert len(res1) == 1
    reserve_td = next(td for td in aws.task_defs.values() if td["family"] == f"{RUN_ID}-reserve")
    assert "taskRoleArn" not in reserve_td
    assert reserve_td["trustedExecutionConfiguration"]["isolationMode"] == "CONFIDENTIAL_SANDBOX"

    aws.add_managed_host("i-0bbb2222222222222", with_eni_run_tag=False)
    res2 = m.floor(2)
    assert len(res2) == 2
    assert m.hosts() == ["i-0aaa1111111111111", "i-0bbb2222222222222"]

    assert len(m.floor(1)) == 1

    handle = m.start("vault-alpha")
    assert handle.startswith(f"arn:aws:ecs:{REGION}:{ACCOUNT_ID}:task/{RUN_ID}/")
    assert m.healthy(handle) is True
    run_task_call = [k for s, op, k in aws.calls if (s, op) == ("ecs", "run_task")][-1]
    assert "launchType" not in run_task_call
    assert run_task_call["capacityProviderStrategy"] == [{"capacityProvider": f"{RUN_ID}-managed-cp", "weight": 1}]
    assert run_task_call["networkConfiguration"]["awsvpcConfiguration"]["subnets"] == [NETWORK["TaskSubnet"]]
    assert run_task_call["networkConfiguration"]["awsvpcConfiguration"]["assignPublicIp"] == "DISABLED"
    assert "overrides" not in run_task_call

    m.stop(handle)
    assert m.healthy(handle) is False
    m.stop(handle)

    assert m.floor(0) == []

    reattached = mod.Managed(
        sess,
        RUN_ID,
        BUCKET,
        NETWORK,
        genpolicy_bundle_dir=bundle_dir,
        runner=runner,
        sleep_fn=lambda _: None,
    )
    assert reattached.prepare("vault-beta", ISSUER_HEX) == {"pcr17": SAMPLE_PCR17, "pcr8_service_name": "ecs.amazonaws.com"}
    reattached.close()

    assert aws.terminated_ec2_instances == []
    assert aws.stacks == {}
    assert aws.task_defs == {}
    assert aws.roles == {}
    assert aws.enis == {}
    assert aws.ecr_images[RUN_ID] == []

    del_stack_idx = next(i for i, (s, op, _) in enumerate(aws.calls) if (s, op) == ("cloudformation", "delete_stack"))
    del_eni_indices = [i for i, (s, op, _) in enumerate(aws.calls) if (s, op) == ("ec2", "delete_network_interface")]
    assert len(del_eni_indices) == 9
    assert min(del_eni_indices) > del_stack_idx, "reservation ENIs must only be deleted after stack/provider deletion"

    reattached.close()


def test_create_fails_closed_when_slr_missing(tmp_path: Path) -> None:
    aws = FakeAWS()
    del aws.slrs["AWSServiceRoleForECSCompute"]
    m = mod.Managed(FakeSession(aws), RUN_ID, BUCKET, NETWORK, runner=FakeRunner(aws))
    with pytest.raises(mod.PrerequisiteError, match="AWSServiceRoleForECSCompute"):
        m.create(make_artifacts_dir(tmp_path))
    assert aws.enis == {}
    assert aws.stacks == {}


@pytest.mark.parametrize(
    "mutator,expected_match",
    [
        (lambda a: a.subnets[NETWORK["HostSubnet"]].update({"CidrBlock": "10.99.0.0/27"}), "/28"),
        (
            lambda a: a.subnets[NETWORK["HostSubnet"]].update(
                {"Ipv6CidrBlockAssociationSet": [{"Ipv6CidrBlock": "2001:db8::/64"}]}
            ),
            "IPv4-only",
        ),
        (lambda a: a.subnets[NETWORK["TaskSubnet"]].update({"AvailabilityZone": "us-east-1b"}), "AZ"),
        (
            lambda a: a.enis.update(
                {
                    "eni-foreign": {
                        "NetworkInterfaceId": "eni-foreign",
                        "SubnetId": NETWORK["HostSubnet"],
                        "Status": "in-use",
                        "TagSet": [{"Key": "RunId", "Value": "rzm-ffffffffffff"}],
                    }
                }
            ),
            "unexpected ENI",
        ),
        (lambda a: setattr(a, "available_ip_override", 3), "cap invariant unmet"),
    ],
)
def test_r2_host_subnet_cap_failures_stop_before_stack_creation(
    tmp_path: Path, mutator: Any, expected_match: str
) -> None:
    aws = FakeAWS()
    mutator(aws)
    m = mod.Managed(FakeSession(aws), RUN_ID, BUCKET, NETWORK, runner=FakeRunner(aws))
    with pytest.raises(mod.HostCapError, match=expected_match):
        m.create(make_artifacts_dir(tmp_path))
    assert aws.stacks == {}


def test_create_fails_closed_when_no_eligible_graviton_nitro_instance_type(tmp_path: Path) -> None:
    aws = FakeAWS()
    aws.instance_types["m6g.xlarge"]["NitroEnclavesSupport"] = "unsupported"
    m = mod.Managed(FakeSession(aws), RUN_ID, BUCKET, NETWORK, runner=FakeRunner(aws))
    with pytest.raises(mod.PrerequisiteError, match="Nitro Enclaves"):
        m.create(make_artifacts_dir(tmp_path))
    assert aws.stacks == {}


def test_genpolicy_verification_rejects_tampering_and_bad_outputs(tmp_path: Path) -> None:
    aws = FakeAWS()
    runner = FakeRunner(aws)

    bad_sig_bundle, pub_key = make_signed_genpolicy_bundle(tmp_path / "sig", tamper_sig=True)
    with pytest.raises(mod.GenpolicyError, match="signature verification failed"):
        mod.verify_genpolicy_bundle(bad_sig_bundle, pub_key, runner)

    bad_tar_bundle, pub_key2 = make_signed_genpolicy_bundle(tmp_path / "tar", tamper_archive=True)
    with pytest.raises(mod.GenpolicyError, match="SHA-256 mismatch"):
        mod.verify_genpolicy_bundle(bad_tar_bundle, pub_key2, runner)

    bad_path_bundle, pub_key3 = make_signed_genpolicy_bundle(tmp_path / "trav", traversal_entry=True)
    with pytest.raises(mod.GenpolicyError, match="unsafe path"):
        mod.verify_genpolicy_bundle(bad_path_bundle, pub_key3, runner)

    wrong_pcr8 = json.dumps(
        {
            "Condition": {
                "StringEqualsIgnoreCase": {
                    "kms:RecipientAttestation:PCR17": SAMPLE_PCR17,
                    "kms:RecipientAttestation:PCR8:ServiceName": "eks.amazonaws.com",
                }
            }
        }
    )
    with pytest.raises(mod.GenpolicyError, match="PCR8 service name"):
        mod.parse_genpolicy_pcrs(wrong_pcr8)

    with pytest.raises(mod.GenpolicyError, match="PCR17"):
        mod.parse_genpolicy_pcrs('{"kms:RecipientAttestation:PCR17": "deadbeef"}')

    fragment = (
        '"Condition": {\n'
        '  "StringEqualsIgnoreCase": {\n'
        f'    "kms:RecipientAttestation:PCR17": "{SAMPLE_PCR17.upper()}",\n'
        '    "kms:RecipientAttestation:PCR8:ServiceName": "ecs.amazonaws.com"\n'
        "  }\n"
        "}"
    )
    assert mod.parse_genpolicy_pcrs(fragment) == SAMPLE_PCR17

    good_bundle, good_pub = make_signed_genpolicy_bundle(tmp_path / "script-ok")
    script = mod.MANAGED_DIR / "verify_genpolicy.sh"
    ok_res = subprocess.run(
        [str(script), "--bundle-dir", str(good_bundle), "--pubkey", str(good_pub)],
        text=True,
        capture_output=True,
        check=False,
    )
    assert ok_res.returncode == 0, ok_res.stderr
    assert Path(ok_res.stdout.strip()).is_file()

    bad_res = subprocess.run(
        [str(script), "--bundle-dir", str(bad_sig_bundle), "--pubkey", str(pub_key)],
        text=True,
        capture_output=True,
        check=False,
    )
    assert bad_res.returncode != 0


def test_reader_task_definition_invariants_reject_insecure_variants() -> None:
    base = mod.build_reader_task_definition(
        run=RUN_ID,
        vault="v1",
        issuer_hex=ISSUER_HEX.lower(),
        bucket=BUCKET,
        region=REGION,
        image_ref=f"{ACCOUNT_ID}.dkr.ecr.{REGION}.amazonaws.com/{RUN_ID}@sha256:" + "0" * 64,
        execution_role_arn=f"arn:aws:iam::{ACCOUNT_ID}:role/{RUN_ID}-ecs-exec-role",
        task_role_arn=f"arn:aws:iam::{ACCOUNT_ID}:role/{RUN_ID}-task-v1",
        cpu="512",
        memory="1024",
        tmpfs_size_mib=128,
        attestation_policy_b64=SAMPLE_ENVELOPE,
    )
    mod.verify_reader_task_definition(
        base, vault="v1", issuer_hex=ISSUER_HEX.lower(), bucket=BUCKET, region=REGION
    )

    mutations = [
        lambda td: td["containerDefinitions"][0]["command"].extend(["--launch", "abc"]),
        lambda td: td["containerDefinitions"][0].update({"readonlyRootFilesystem": False}),
        lambda td: td["containerDefinitions"][0]["linuxParameters"]["tmpfs"][0].update({"mountOptions": ["rw", "nosuid", "nodev"]}),
        lambda td: td["containerDefinitions"][0]["linuxParameters"]["tmpfs"][0].update({"mountOptions": ["ro", "noexec", "nosuid", "nodev"]}),
        lambda td: td["trustedExecutionConfiguration"].update({"isolationMode": "ISOLATED_SANDBOX"}),
        lambda td: td["containerDefinitions"][0].update({"image": f"{ACCOUNT_ID}.dkr.ecr.{REGION}.amazonaws.com/{RUN_ID}:latest"}),
        lambda td: td["containerDefinitions"][0].update({"logConfiguration": {"logDriver": "awslogs"}}),
    ]
    for mutate in mutations:
        broken = copy.deepcopy(base)
        mutate(broken)
        with pytest.raises(mod.LaunchError):
            mod.verify_reader_task_definition(
                broken, vault="v1", issuer_hex=ISSUER_HEX.lower(), bucket=BUCKET, region=REGION
            )


def test_plaintext_fallback_tmpfs_health_and_host_cap_enforcement(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    aws = FakeAWS()
    sess = FakeSession(aws)
    runner = FakeRunner(aws)
    artifacts = make_artifacts_dir(tmp_path)
    bundle_dir, pub_key = make_signed_genpolicy_bundle(tmp_path)
    monkeypatch.setattr(mod, "GENPOLICY_PUBKEY_PATH", pub_key)

    m = mod.Managed(sess, RUN_ID, BUCKET, NETWORK, genpolicy_bundle_dir=bundle_dir, runner=runner)
    m.create(artifacts)

    with pytest.raises(mod.LaunchError, match="must be prepared"):
        m.start("vault-unprepared")

    def shrink_tmpfs(td: dict[str, Any]) -> dict[str, Any]:
        td["containerDefinitions"][0]["linuxParameters"]["tmpfs"][0]["size"] = 64
        return td

    aws.mutate_registered_td = shrink_tmpfs
    with pytest.raises(mod.LaunchError, match=">= 128 MiB"):
        m.prepare("vault-bad-tmpfs", ISSUER_HEX)
    aws.mutate_registered_td = None

    m.prepare("vault-a", ISSUER_HEX)
    aws.run_task_isolation_override = "ISOLATED_SANDBOX"
    with pytest.raises(mod.LaunchError, match="non-confidential"):
        m.start("vault-a")
    assert any(op == "stop_task" for _, op, _ in aws.calls)
    aws.run_task_isolation_override = None

    handle = m.start("vault-a")
    assert m.healthy(handle) is True
    aws.tasks[handle]["trustedExecutionSummary"]["attestationPolicyStatus"] = "NOT_CONFIGURED"
    assert m.healthy(handle) is False
    aws.tasks[handle]["trustedExecutionSummary"]["attestationPolicyStatus"] = "CONFIGURED"
    aws.tasks[handle]["containers"][0]["exitCode"] = 0
    assert m.healthy(handle) is False

    with pytest.raises(mod.HostCapError):
        m.floor(3)
    with pytest.raises(mod.ValidationError):
        m.floor(-1)

    aws.add_managed_host("i-01")
    aws.add_managed_host("i-02")
    aws.add_managed_host("i-03")
    with pytest.raises(mod.HostCapError, match="exceeding cap of 2"):
        m.start("vault-a")

    foreign_task = f"arn:aws:ecs:{REGION}:{ACCOUNT_ID}:task/other-cluster/task0001"
    with pytest.raises(mod.ValidationError, match="does not belong to cluster"):
        m.stop(foreign_task)
    assert m.healthy(foreign_task) is False


def test_close_keeps_reservation_enis_if_stack_delete_fails(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    aws = FakeAWS()
    sess = FakeSession(aws)
    runner = FakeRunner(aws)
    artifacts = make_artifacts_dir(tmp_path)
    bundle_dir, pub_key = make_signed_genpolicy_bundle(tmp_path)
    monkeypatch.setattr(mod, "GENPOLICY_PUBKEY_PATH", pub_key)

    m = mod.Managed(
        sess,
        RUN_ID,
        BUCKET,
        NETWORK,
        genpolicy_bundle_dir=bundle_dir,
        runner=runner,
        sleep_fn=lambda _: None,
    )
    m.create(artifacts)
    m.prepare("vault-z", ISSUER_HEX)

    aws.stack_delete_fails = True
    with pytest.raises(mod.CleanupError, match="delete_stack"):
        m.close()

    assert len(aws.enis) == 9
    assert not any(op == "delete_network_interface" for _, op, _ in aws.calls)


def test_close_fails_loudly_on_task_definition_or_ecr_delete_errors(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
) -> None:
    aws = FakeAWS()
    sess = FakeSession(aws)
    runner = FakeRunner(aws)
    artifacts = make_artifacts_dir(tmp_path)
    bundle_dir, pub_key = make_signed_genpolicy_bundle(tmp_path)
    monkeypatch.setattr(mod, "GENPOLICY_PUBKEY_PATH", pub_key)

    m = mod.Managed(
        sess,
        RUN_ID,
        BUCKET,
        NETWORK,
        genpolicy_bundle_dir=bundle_dir,
        runner=runner,
        sleep_fn=lambda _: None,
    )
    m.create(artifacts)
    m.prepare("vault-e", ISSUER_HEX)
    aws.delete_task_def_failures = [{"arn": "td", "reason": "IN_USE"}]
    aws.ecr_batch_delete_failures = [{"imageId": {"imageDigest": "sha256:x"}, "failureCode": "ImageReferenced"}]

    with pytest.raises(mod.CleanupError) as exc_info:
        m.close()
    msg = str(exc_info.value)
    assert "task_definitions" in msg
    assert "ecr_empty" in msg


def test_managed_cleanup_refuses_unowned_stack(tmp_path: Path):
    aws = FakeAWS()
    managed = mod.Managed(FakeSession(aws), RUN_ID, BUCKET, NETWORK, runner=FakeRunner(aws))
    managed.create(make_artifacts_dir(tmp_path))
    aws.stacks[managed.stack_name]["Tags"] = []
    with pytest.raises(mod.CleanupError, match="ownership"):
        managed.close()
    assert managed.stack_name in aws.stacks
    assert len(aws.enis) == 9
