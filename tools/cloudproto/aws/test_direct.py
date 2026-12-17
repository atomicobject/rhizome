from __future__ import annotations

import base64
import hashlib
import importlib.util
import json
import re
import socket
import struct
import subprocess
import sys
import tempfile
import threading
from pathlib import Path
from typing import Any

import pytest
from botocore.exceptions import ClientError

AWS_DIR = Path(__file__).resolve().parent
DIRECT_DIR = AWS_DIR / "direct"

if str(AWS_DIR) not in sys.path:
    sys.path.insert(0, str(AWS_DIR))

import direct as direct_mod
from direct import (
    Direct,
    DirectCapacityError,
    DirectCleanupError,
    DirectError,
    DirectPreflightError,
)


def _load_sub(name: str, filename: str):
    spec = importlib.util.spec_from_file_location(name, DIRECT_DIR / filename)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = mod
    spec.loader.exec_module(mod)
    return mod


eif_mod = _load_sub("_test_eif", "eif.py")
host_agent_mod = _load_sub("_test_host_agent", "host_agent.py")


def make_static_arm64_elf(payload: bytes = b"stub", *, machine: int = 183, dynamic: bool = False) -> bytes:
    phoff = 64
    phentsize = 56
    phnum = 1
    e_ident = bytes([0x7F, ord("E"), ord("L"), ord("F"), 2, 1, 1, 0]) + b"\x00" * 8
    header = e_ident + struct.pack(
        "<HHIQQQIHHHHHH",
        2,
        machine,
        1,
        0x400000,
        phoff,
        0,
        0,
        64,
        phentsize,
        phnum,
        0,
        0,
        0,
    )
    p_type = 3 if dynamic else 1
    phdr = struct.pack("<IIQQQQQQ", p_type, 5, 0, 0x400000, 0x400000, len(payload), len(payload), 0x1000)
    return header + phdr + payload


def make_arm64_efi_kernel(payload: bytes = b"kernel-dmb-nsm", *, machine: int = 0xAA64) -> bytes:
    dos = bytearray(0x80)
    dos[0:2] = b"MZ"
    struct.pack_into("<I", dos, 0x3C, 0x80)
    pe = b"PE\x00\x00" + struct.pack("<H", machine) + b"\x00" * 20
    return bytes(dos) + pe + payload


def make_arm64_ko(name: str, *, include_dmb: bool = True) -> bytes:
    extra = b"Enabled %lu-byte Virtio DMB (lockless bitmap)\x00" if include_dmb else b"plain\x00"
    return make_static_arm64_elf(name.encode("ascii") + b"\x00" + extra)


def make_client_error(code: str, message: str = "error", status: int = 400) -> ClientError:
    return ClientError(
        {
            "Error": {"Code": code, "Message": message},
            "ResponseMetadata": {"HTTPStatusCode": status},
        },
        "TestOp",
    )


class FakeAWSState:
    def __init__(self, *, run: str = "rzm-0123456789ab", bucket: str = "rhizome-test-bucket", region: str = "us-east-1") -> None:
        self.run = run
        self.bucket = bucket
        self.region = region
        self.account_id = "111122223333"
        self.vpc_id = "vpc-0123456789abcdef0"
        self.host_subnet = "subnet-01111111111111111"
        self.task_subnet = "subnet-02222222222222222"
        self.security_group = "sg-03333333333333333"
        self.az = f"{region}a"

        self.subnets: dict[str, dict[str, Any]] = {
            self.host_subnet: {
                "SubnetId": self.host_subnet,
                "VpcId": self.vpc_id,
                "CidrBlock": "10.99.0.0/28",
                "AvailabilityZone": self.az,
                "MapPublicIpOnLaunch": False,
                "AvailableIpAddressCount": 2,
                "Ipv6CidrBlockAssociationSet": [],
            },
            self.task_subnet: {
                "SubnetId": self.task_subnet,
                "VpcId": self.vpc_id,
                "CidrBlock": "10.99.1.0/24",
                "AvailabilityZone": self.az,
                "MapPublicIpOnLaunch": False,
                "AvailableIpAddressCount": 250,
                "Ipv6CidrBlockAssociationSet": [],
            },
        }
        self.route_tables: list[dict[str, Any]] = [
            {
                "RouteTableId": "rtb-01",
                "VpcId": self.vpc_id,
                "Associations": [{"SubnetId": self.host_subnet, "Main": False}],
                "Routes": [
                    {"DestinationCidrBlock": "10.99.0.0/16", "GatewayId": "local", "State": "active"},
                    {"DestinationCidrBlock": "0.0.0.0/0", "NatGatewayId": "nat-0123456789abcdef0", "State": "active"},
                ],
            }
        ]
        self.security_groups: dict[str, dict[str, Any]] = {
            self.security_group: {
                "GroupId": self.security_group,
                "VpcId": self.vpc_id,
                "IpPermissions": [],
            }
        }
        self.ssm_parameters: dict[str, str] = {
            eif_mod.AL2023_AMI_SSM_PARAMETER: "ami-0al2023k618arm64"
        }
        self.images: dict[str, dict[str, Any]] = {
            "ami-0al2023k618arm64": {
                "ImageId": "ami-0al2023k618arm64",
                "Name": "al2023-ami-2023.11.20261210.0-kernel-6.18-arm64",
                "Description": "Amazon Linux 2023 AMI 6.18.65-133.195.amzn2023 arm64",
                "State": "available",
                "Architecture": "arm64",
                "VirtualizationType": "hvm",
            }
        }
        self.offerings: dict[str, set[str]] = {
            self.az: {"m6g.large", "c6g.large"},
        }
        self.instance_types: dict[str, dict[str, Any]] = {
            "m6g.large": {
                "InstanceType": "m6g.large",
                "NitroEnclavesSupport": "supported",
                "BareMetal": False,
                "ProcessorInfo": {"SupportedArchitectures": ["arm64"]},
                "VCpuInfo": {"DefaultVCpus": 2},
                "MemoryInfo": {"SizeInMiB": 8192},
            },
            "c6g.large": {
                "InstanceType": "c6g.large",
                "NitroEnclavesSupport": "supported",
                "BareMetal": False,
                "ProcessorInfo": {"SupportedArchitectures": ["arm64"]},
                "VCpuInfo": {"DefaultVCpus": 2},
                "MemoryInfo": {"SizeInMiB": 4096},
            },
        }

        self.buckets: dict[str, dict[str, bytes]] = {bucket: {}}
        self.stacks: dict[str, dict[str, Any]] = {}
        self.launch_templates: dict[str, dict[str, Any]] = {}
        self.instances: dict[str, dict[str, Any]] = {}
        self.client_tokens: dict[str, str] = {}
        self.instance_counter = 0
        self.command_counter = 0
        self.commands: dict[tuple[str, str], dict[str, Any]] = {}
        self.ssm_history: list[tuple[str, str]] = []
        self.host_sandboxes: dict[str, dict[str, dict[str, Any]]] = {}

        self.host_ready_payload: dict[str, Any] = {
            "ok": True,
            "error": None,
            "kernel": eif_mod.AL2023_KERNEL_VERSION,
            "mempool_arg_present": True,
            "mempool_total_bytes": 6144 * 1024 * 1024,
            "mempool_free_bytes": 6144 * 1024 * 1024,
            "cpu_pool_total": 1,
            "cpu_pool_free": 1,
            "pcie_slots": 4,
            "pcie_slots_total": 16,
            "pcie_slots_in_use": 0,
            "supported_flags": eif_mod.SANDBOX_BASE_MATCHED_FLAGS,
            "cpu_overcommit_supported": False,
            "firecracker_version": "Firecracker v1.18.0",
        }
        self.run_instances_hook = None
        self.delete_objects_error_keys: set[str] = set()
        self.fail_delete_stack = False
        self.unhealthy_handles: set[str] = set()

    @property
    def network(self) -> dict[str, str]:
        return {
            "VpcId": self.vpc_id,
            "HostSubnet": self.host_subnet,
            "TaskSubnet": self.task_subnet,
            "SecurityGroup": self.security_group,
        }


class _FakeSTS:
    def __init__(self, state: FakeAWSState) -> None:
        self.s = state

    def get_caller_identity(self) -> dict[str, str]:
        return {
            "Account": self.s.account_id,
            "Arn": f"arn:aws:sts::{self.s.account_id}:assumed-role/operator/test",
            "UserId": "AROAEXAMPLE:test",
        }


class _FakeS3:
    def __init__(self, state: FakeAWSState) -> None:
        self.s = state

    def head_bucket(self, Bucket: str) -> dict[str, Any]:
        if Bucket not in self.s.buckets:
            raise make_client_error("404", "Not Found", status=404)
        return {}

    def put_object(self, Bucket: str, Key: str, Body: bytes) -> dict[str, Any]:
        if Bucket not in self.s.buckets:
            raise make_client_error("NoSuchBucket", "no bucket", status=404)
        self.s.buckets[Bucket][Key] = bytes(Body)
        return {"ETag": hashlib.md5(Body).hexdigest()}

    def list_objects_v2(self, Bucket: str, Prefix: str = "", ContinuationToken: str | None = None) -> dict[str, Any]:
        if Bucket not in self.s.buckets:
            raise make_client_error("NoSuchBucket", "no bucket", status=404)
        keys = sorted(k for k in self.s.buckets[Bucket] if k.startswith(Prefix))
        return {
            "Contents": [{"Key": k, "Size": len(self.s.buckets[Bucket][k])} for k in keys],
            "IsTruncated": False,
        }

    def delete_objects(self, Bucket: str, Delete: dict[str, Any]) -> dict[str, Any]:
        deleted = []
        errors = []
        for item in Delete.get("Objects", []):
            key = item["Key"]
            if key in self.s.delete_objects_error_keys:
                errors.append({"Key": key, "Code": "AccessDenied", "Message": "simulated failure"})
            else:
                self.s.buckets[Bucket].pop(key, None)
                deleted.append({"Key": key})
        return {"Deleted": deleted, "Errors": errors}


class _FakeEC2:
    def __init__(self, state: FakeAWSState) -> None:
        self.s = state

    def describe_subnets(self, SubnetIds: list[str]) -> dict[str, Any]:
        found = []
        for sid in SubnetIds:
            if sid in self.s.subnets:
                entry = dict(self.s.subnets[sid])
                if sid == self.s.host_subnet:
                    used = sum(
                        1
                        for inst in self.s.instances.values()
                        if inst["SubnetId"] == sid and inst["State"]["Name"] != "terminated"
                    )
                    entry["AvailableIpAddressCount"] = max(0, entry["AvailableIpAddressCount"] - used)
                found.append(entry)
        return {"Subnets": found}

    def describe_route_tables(self, Filters: list[dict[str, Any]] | None = None) -> dict[str, Any]:
        return {"RouteTables": list(self.s.route_tables)}

    def describe_security_groups(self, GroupIds: list[str]) -> dict[str, Any]:
        return {
            "SecurityGroups": [
                self.s.security_groups[g] for g in GroupIds if g in self.s.security_groups
            ]
        }

    def describe_images(self, ImageIds: list[str]) -> dict[str, Any]:
        return {"Images": [self.s.images[i] for i in ImageIds if i in self.s.images]}

    def describe_instance_type_offerings(
        self, LocationType: str, Filters: list[dict[str, Any]]
    ) -> dict[str, Any]:
        loc = ""
        wanted: set[str] = set()
        for f in Filters:
            if f["Name"] == "location":
                loc = f["Values"][0]
            elif f["Name"] == "instance-type":
                wanted.update(f["Values"])
        avail = self.s.offerings.get(loc, set()) & wanted
        return {
            "InstanceTypeOfferings": [
                {"InstanceType": it, "LocationType": LocationType, "Location": loc}
                for it in sorted(avail)
            ]
        }

    def describe_instance_types(self, InstanceTypes: list[str]) -> dict[str, Any]:
        return {
            "InstanceTypes": [
                self.s.instance_types[it] for it in InstanceTypes if it in self.s.instance_types
            ]
        }

    def describe_instances(
        self,
        InstanceIds: list[str] | None = None,
        Filters: list[dict[str, Any]] | None = None,
    ) -> dict[str, Any]:
        results = []
        for iid, inst in self.s.instances.items():
            if InstanceIds is not None and iid not in InstanceIds:
                continue
            if Filters:
                tags = {t["Key"]: t["Value"] for t in inst.get("Tags", [])}
                matched = True
                for flt in Filters:
                    name = flt["Name"]
                    vals = set(flt["Values"])
                    if name.startswith("tag:"):
                        tkey = name[4:]
                        if tags.get(tkey) not in vals:
                            matched = False
                            break
                if not matched:
                    continue
            results.append(dict(inst))
        return {"Reservations": [{"Instances": results}] if results else []}

    def run_instances(
        self,
        ClientToken: str,
        MinCount: int,
        MaxCount: int,
        LaunchTemplate: dict[str, str],
        Placement: dict[str, str],
    ) -> dict[str, Any]:
        if self.s.run_instances_hook is not None:
            outcome = self.s.run_instances_hook(
                self.s,
                {
                    "ClientToken": ClientToken,
                    "LaunchTemplate": LaunchTemplate,
                    "Placement": Placement,
                },
            )
            if outcome == "create_then_fail":
                self._create_instance(ClientToken, LaunchTemplate, Placement)
                raise ConnectionError("simulated lost RunInstances response after AWS created instance")
            if outcome == "fail_without_create":
                raise ConnectionError("simulated timeout before AWS received RunInstances")
            if isinstance(outcome, Exception):
                raise outcome

        if ClientToken in self.s.client_tokens:
            iid = self.s.client_tokens[ClientToken]
            return {"Instances": [dict(self.s.instances[iid])]}

        inst = self._create_instance(ClientToken, LaunchTemplate, Placement)
        return {"Instances": [dict(inst)]}

    def _create_instance(
        self,
        client_token: str,
        lt: dict[str, str],
        placement: dict[str, str],
    ) -> dict[str, Any]:
        lt_data = self.s.launch_templates[lt["LaunchTemplateId"]]
        self.s.instance_counter += 1
        iid = f"i-{self.s.instance_counter:017x}"
        inst = {
            "InstanceId": iid,
            "ClientToken": client_token,
            "ImageId": lt_data["ImageId"],
            "InstanceType": lt_data["InstanceType"],
            "SubnetId": lt_data["SubnetId"],
            "Placement": {"AvailabilityZone": placement["AvailabilityZone"]},
            "State": {"Name": "running"},
            "Tags": [
                {"Key": "Name", "Value": f"{lt_data['RunId']}-direct-host"},
                {"Key": "RunId", "Value": lt_data["RunId"]},
                {"Key": "RhizomeComponent", "Value": "direct-host"},
            ],
        }
        self.s.instances[iid] = inst
        self.s.client_tokens[client_token] = iid
        self.s.host_sandboxes[iid] = {}
        return inst

    def terminate_instances(self, InstanceIds: list[str]) -> dict[str, Any]:
        changes = []
        for iid in InstanceIds:
            inst = self.s.instances[iid]
            prev = inst["State"]["Name"]
            inst["State"] = {"Name": "terminated"}
            self.s.host_sandboxes.pop(iid, None)
            changes.append(
                {
                    "InstanceId": iid,
                    "PreviousState": {"Name": prev},
                    "CurrentState": {"Name": "terminated"},
                }
            )
        return {"TerminatingInstances": changes}


class _FakeSSM:
    def __init__(self, state: FakeAWSState) -> None:
        self.s = state

    def get_parameter(self, Name: str) -> dict[str, Any]:
        if Name not in self.s.ssm_parameters:
            raise make_client_error("ParameterNotFound", f"{Name} not found", status=400)
        return {"Parameter": {"Name": Name, "Value": self.s.ssm_parameters[Name]}}

    def describe_instance_information(self, Filters: list[dict[str, Any]]) -> dict[str, Any]:
        ids: set[str] = set()
        for f in Filters:
            if f["Key"] == "InstanceIds":
                ids.update(f["Values"])
        out = []
        for iid in ids:
            inst = self.s.instances.get(iid)
            if inst and inst["State"]["Name"] == "running":
                out.append({"InstanceId": iid, "PingStatus": "Online"})
        return {"InstanceInformationList": out}

    def send_command(
        self,
        InstanceIds: list[str],
        DocumentName: str,
        Parameters: dict[str, list[str]],
        TimeoutSeconds: int = 60,
    ) -> dict[str, Any]:
        self.s.command_counter += 1
        cmd_id = f"cmd-{self.s.command_counter:08d}"
        command = Parameters["commands"][0]
        for iid in InstanceIds:
            self.s.ssm_history.append((iid, command))
            inst = self.s.instances.get(iid)
            if inst is None or inst["State"]["Name"] != "running":
                self.s.commands[(cmd_id, iid)] = {
                    "Status": "Failed",
                    "StandardOutputContent": "",
                    "StandardErrorContent": "instance not running",
                }
                continue
            if "ready.json" in command:
                self.s.commands[(cmd_id, iid)] = {
                    "Status": "Success",
                    "StandardOutputContent": json.dumps(self.s.host_ready_payload),
                    "StandardErrorContent": "",
                }
            elif "host_agent.py start " in command:
                m_h = re.search(r"--handle\s+(\S+)", command)
                m_v = re.search(r"--vault\s+(\S+)", command)
                assert m_h and m_v
                handle = m_h.group(1).strip("'\"")
                vault = m_v.group(1).strip("'\"")
                self.s.host_sandboxes.setdefault(iid, {})[handle] = {
                    "vault": vault,
                    "cmd": command,
                }
                self.s.commands[(cmd_id, iid)] = {
                    "Status": "Success",
                    "StandardOutputContent": json.dumps({"ok": True, "handle": handle}),
                    "StandardErrorContent": "",
                }
            elif "host_agent.py stop " in command:
                m_h = re.search(r"--handle\s+(\S+)", command)
                assert m_h
                handle = m_h.group(1).strip("'\"")
                self.s.host_sandboxes.get(iid, {}).pop(handle, None)
                self.s.commands[(cmd_id, iid)] = {
                    "Status": "Success",
                    "StandardOutputContent": json.dumps({"ok": True, "handle": handle}),
                    "StandardErrorContent": "",
                }
            elif "host_agent.py health " in command:
                m_h = re.search(r"--handle\s+(\S+)", command)
                assert m_h
                handle = m_h.group(1).strip("'\"")
                alive = (
                    handle in self.s.host_sandboxes.get(iid, {})
                    and handle not in self.s.unhealthy_handles
                )
                self.s.commands[(cmd_id, iid)] = {
                    "Status": "Success",
                    "StandardOutputContent": json.dumps({"healthy": alive, "handle": handle}),
                    "StandardErrorContent": "",
                }
            else:
                self.s.commands[(cmd_id, iid)] = {
                    "Status": "Failed",
                    "StandardOutputContent": "",
                    "StandardErrorContent": f"unexpected command: {command}",
                }
        return {"Command": {"CommandId": cmd_id}}

    def get_command_invocation(self, CommandId: str, InstanceId: str) -> dict[str, Any]:
        return dict(self.s.commands[(CommandId, InstanceId)])


class _FakeCFN:
    def __init__(self, state: FakeAWSState) -> None:
        self.s = state

    def describe_stacks(self, StackName: str) -> dict[str, Any]:
        if StackName not in self.s.stacks:
            raise make_client_error("ValidationError", f"Stack with id {StackName} does not exist")
        return {"Stacks": [dict(self.s.stacks[StackName])]}

    def create_stack(
        self,
        StackName: str,
        TemplateBody: str,
        Parameters: list[dict[str, str]],
        Capabilities: list[str],
        OnFailure: str,
        Tags: list[dict[str, str]],
    ) -> dict[str, Any]:
        p = {item["ParameterKey"]: item["ParameterValue"] for item in Parameters}
        lt_id = f"lt-{hashlib.sha256(StackName.encode()).hexdigest()[:17]}"
        self.s.launch_templates[lt_id] = {
            "RunId": p["RunId"],
            "ImageId": p["HostAmiId"],
            "InstanceType": p["InstanceType"],
            "SubnetId": p["HostSubnetId"],
            "TemplateBody": TemplateBody,
        }
        self.s.stacks[StackName] = {
            "StackName": StackName,
            "StackStatus": "CREATE_COMPLETE",
            "TemplateBody": TemplateBody,
            "Parameters": Parameters,
            "Capabilities": Capabilities,
            "Tags": Tags,
            "Outputs": [
                {"OutputKey": "HostRoleArn", "OutputValue": f"arn:aws:iam::{self.s.account_id}:role/{p['RunId']}-direct-host-role"},
                {"OutputKey": "HostInstanceProfileArn", "OutputValue": f"arn:aws:iam::{self.s.account_id}:instance-profile/{p['RunId']}-direct-host-profile"},
                {"OutputKey": "LaunchTemplateId", "OutputValue": lt_id},
                {"OutputKey": "LaunchTemplateVersion", "OutputValue": "1"},
            ],
        }
        return {"StackId": f"arn:aws:cloudformation:{self.s.region}:{self.s.account_id}:stack/{StackName}/1"}

    def delete_stack(self, StackName: str) -> dict[str, Any]:
        if self.s.fail_delete_stack:
            raise make_client_error("ValidationError", "simulated stack delete failure")
        self.s.stacks.pop(StackName, None)
        return {}


class FakeSession:
    def __init__(self, state: FakeAWSState) -> None:
        self.state = state
        self.region_name = state.region
        self._clients = {
            "sts": _FakeSTS(state),
            "s3": _FakeS3(state),
            "ec2": _FakeEC2(state),
            "ssm": _FakeSSM(state),
            "cloudformation": _FakeCFN(state),
        }

    def client(self, service: str, region_name: str | None = None):
        return self._clients[service]


@pytest.fixture
def offline_env(tmp_path: Path, monkeypatch: pytest.MonkeyPatch):
    artifacts = tmp_path / "artifacts"
    artifacts.mkdir()
    (artifacts / "relay").write_bytes(make_static_arm64_elf(b"relay-bin"))
    (artifacts / "cloudguest").write_bytes(make_static_arm64_elf(b"cloudguest-bin"))
    (artifacts / "recipient").write_bytes(make_static_arm64_elf(b"recipient-bin"))
    (artifacts / "ca-certificates.crt").write_text(
        "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n",
        encoding="utf-8",
    )

    kdir = tmp_path / "kernel"
    mdir = kdir / "modules"
    mdir.mkdir(parents=True)
    kernel_path = kdir / "vmlinuz"
    kernel_path.write_bytes(make_arm64_efi_kernel(b"al2023-6.18-dmb-nsm"))
    modules = {}
    for mod_name, _ in eif_mod.REQUIRED_GUEST_MODULES:
        p = mdir / mod_name
        p.write_bytes(make_arm64_ko(mod_name, include_dmb=True))
        modules[mod_name] = p
    kernel_assets = eif_mod.GuestKernelAssets(
        kernel_path=kernel_path,
        modules=modules,
        kernel_version=eif_mod.AL2023_KERNEL_VERSION,
    )

    fc_tgz = tmp_path / "firecracker-v1.18.0-aarch64.tgz"
    fc_tgz.write_bytes(b"synthetic-firecracker-v1.18.0-arm64-tarball")
    fc_sha = eif_mod.sha256_file(fc_tgz)
    monkeypatch.setattr(direct_mod._eif, "FIRECRACKER_ARM64_SHA256", fc_sha)

    guest_init = tmp_path / "guestinit"
    guest_init.write_bytes(make_static_arm64_elf(b"guestinit-bin"))

    state = FakeAWSState()
    session = FakeSession(state)

    def make_direct(**kwargs):
        defaults = {
            "state_dir": tmp_path / "state",
            "cache_dir": tmp_path / "cache",
            "kernel_assets": kernel_assets,
            "firecracker_tarball": fc_tgz,
            "guest_init_bin": guest_init,
            "poll_interval": 0.0,
            "host_ready_timeout": 5.0,
            "terminate_timeout": 5.0,
            "stack_timeout": 5.0,
            "ssm_timeout": 5.0,
        }
        defaults.update(kwargs)
        return Direct(session, state.run, state.bucket, state.network, **defaults)

    return {
        "tmp_path": tmp_path,
        "artifacts": artifacts,
        "kernel_assets": kernel_assets,
        "fc_tgz": fc_tgz,
        "guest_init": guest_init,
        "state": state,
        "session": session,
        "make_direct": make_direct,
    }


def test_constructor_validation(offline_env):
    session = offline_env["session"]
    net = offline_env["state"].network

    with pytest.raises(ValueError, match="run must match"):
        Direct(session, "bad-run", "rhizome-test-bucket", net)
    with pytest.raises(ValueError, match="run must match"):
        Direct(session, "rzm-0123456789AB", "rhizome-test-bucket", net)
    with pytest.raises(ValueError, match="missing required keys"):
        Direct(session, "rzm-0123456789ab", "rhizome-test-bucket", {"VpcId": net["VpcId"]})
    with pytest.raises(ValueError, match="must be distinct"):
        Direct(
            session,
            "rzm-0123456789ab",
            "rhizome-test-bucket",
            {**net, "TaskSubnet": net["HostSubnet"]},
        )

    bad_session = FakeSession(offline_env["state"])
    bad_session.region_name = ""
    with pytest.raises(ValueError, match="region_name"):
        Direct(bad_session, "rzm-0123456789ab", "rhizome-test-bucket", net)


def test_pinned_official_artifact_constants():
    assert eif_mod.FIRECRACKER_VERSION == "v1.18.0"
    assert (
        eif_mod.FIRECRACKER_ARM64_SHA256
        == "2a6130ff0338901ff9d7fbd73ce046c6b1c6123889dc84a34d678aa53bd0c0c2"
    )
    assert (
        eif_mod.AL2023_KERNEL_RPM_SHA256
        == "57e194a50e16b005edb343f71849b81053128ff1f47c72fac977e3476ab396f1"
    )
    assert eif_mod.AL2023_AMI_SSM_PARAMETER.endswith("al2023-ami-kernel-6.18-arm64")


def test_eif_pcr0_matches_aws_reference_vectors_and_detects_tampering():
    kernel = bytes([0x4B]) * 4096
    cmdline = "console=ttyS0"
    ramdisk = bytes([0x21]) * 2048

    def reference(fold: bytes) -> str:
        img = hashlib.sha384()
        img.update(kernel)
        img.update(cmdline.encode("ascii"))
        img.update(ramdisk)
        img.update(fold)
        return hashlib.sha384(b"\x00" * 48 + img.digest()).hexdigest()

    plain = eif_mod.build_eif(kernel, cmdline, (ramdisk,), matched_flags=0, arm64=False)
    assert plain.measurements.pcr0 == reference(b"")
    assert eif_mod.parse_eif(plain.data).measurements.pcr0 == plain.measurements.pcr0

    flagged = eif_mod.build_eif(kernel, cmdline, (ramdisk,), matched_flags=0x00C0, arm64=True)
    assert flagged.flags == 0x00C1
    assert flagged.measurements.pcr0 == reference(bytes([0x00, 0xC0]))
    assert flagged.measurements.pcr1 == plain.measurements.pcr1
    assert flagged.measurements.pcr2 == plain.measurements.pcr2
    assert flagged.measurements.pcr6 is not None

    sandbox_ded = eif_mod.build_eif(
        kernel, cmdline, (ramdisk,), matched_flags=eif_mod.SANDBOX_BASE_MATCHED_FLAGS, arm64=True
    )
    assert sandbox_ded.flags == 0x0241
    assert sandbox_ded.measurements.pcr0 == reference(bytes([0x02, 0x40]))

    sandbox_oc = eif_mod.build_eif(
        kernel, cmdline, (ramdisk,), matched_flags=eif_mod.SANDBOX_OVERCOMMIT_MATCHED_FLAGS, arm64=True
    )
    assert sandbox_oc.flags == 0x0A41
    assert sandbox_oc.measurements.pcr0 == reference(bytes([0x0A, 0x40]))
    assert sandbox_oc.measurements.pcr0 != sandbox_ded.measurements.pcr0

    tampered = bytearray(sandbox_ded.data)
    tampered[-1] ^= 0xFF
    with pytest.raises(eif_mod.EifFormatError, match="CRC32 mismatch"):
        eif_mod.parse_eif(bytes(tampered))


def test_prepare_builds_zero_shell_measured_eif_and_vault_specific_pcr0(offline_env):
    d = offline_env["make_direct"]()
    d.create(offline_env["artifacts"])

    issuer_a = "ab" * 32
    issuer_b = "cd" * 32
    res_a1 = d.prepare("vault-a", issuer_a)
    res_a2 = d.prepare("vault-a", issuer_a)
    res_b = d.prepare("vault-b", issuer_a)
    res_other_issuer = d.prepare("vault-a", issuer_b)

    assert set(res_a1.keys()) == {"pcr0"}
    assert re.fullmatch(r"[0-9a-f]{96}", res_a1["pcr0"])
    assert res_a1["pcr0"] == res_a2["pcr0"]
    assert res_a1["pcr0"] != res_b["pcr0"]
    assert res_a1["pcr0"] != res_other_issuer["pcr0"]

    info = d.prepared_info("vault-b")
    eif_bytes = offline_env["state"].buckets[offline_env["state"].bucket][info.eif_s3_key]
    parsed = eif_mod.parse_eif(eif_bytes)
    assert parsed.measurements.pcr0 == res_b["pcr0"]
    assert parsed.flags == (eif_mod.EIF_HDR_ARCH_ARM64 | eif_mod.SANDBOX_BASE_MATCHED_FLAGS)

    ramdisks = [payload for stype, payload in parsed.sections if stype == eif_mod.EIF_SECTION_RAMDISK]
    assert len(ramdisks) == 1
    paths = set(eif_mod.parse_cpio_gz_paths(ramdisks[0]))
    assert {"init", "cloudguest", "recipient", "etc/ssl/certs/ca-certificates.crt", "etc/rhizome-guest.json"} <= paths
    for mod_name, _ in eif_mod.REQUIRED_GUEST_MODULES:
        assert f"modules/{mod_name}" in paths
    for forbidden in ("bin/sh", "bin/bash", "usr/bin/sh", "usr/bin/bash", "sh", "bash"):
        assert forbidden not in paths

    with pytest.raises(ValueError, match="vault"):
        d.prepare("../escape", issuer_a)
    with pytest.raises(ValueError, match="issuer_hex"):
        d.prepare("vault-a", "ABCD")


def test_cloudformation_stack_iam_boundary_tags_and_enclave_settings(offline_env):
    d = offline_env["make_direct"]()
    d.create(offline_env["artifacts"])

    state = offline_env["state"]
    stack = state.stacks[f"{state.run}-direct"]
    assert stack["StackName"] == f"{state.run}-direct"
    assert {"Key": "RunId", "Value": state.run} in stack["Tags"]
    assert "CAPABILITY_NAMED_IAM" in stack["Capabilities"]

    tpl = json.loads(stack["TemplateBody"])
    role = tpl["Resources"]["HostRole"]["Properties"]
    boundary = tpl["Resources"]["HostPermissionsBoundary"]["Properties"]
    profile = tpl["Resources"]["HostInstanceProfile"]["Properties"]
    lt = tpl["Resources"]["HostLaunchTemplate"]["Properties"]

    assert role["RoleName"]["Fn::Sub"].startswith("${RunId}-")
    assert boundary["ManagedPolicyName"]["Fn::Sub"].startswith("${RunId}-")
    assert profile["InstanceProfileName"]["Fn::Sub"].startswith("${RunId}-")
    assert lt["LaunchTemplateName"]["Fn::Sub"].startswith("${RunId}-")
    assert role["PermissionsBoundary"] == {"Ref": "HostPermissionsBoundary"}

    for doc in (boundary["PolicyDocument"], role["Policies"][0]["PolicyDocument"]):
        actions = [a for stmt in doc["Statement"] for a in (stmt["Action"] if isinstance(stmt["Action"], list) else [stmt["Action"]])]
        assert "s3:GetObject" in actions
        assert "s3:PutObject" in actions
        for action in actions:
            assert not action.startswith("kms:")
            assert not action.startswith("verifiedpermissions:")
            assert not action.startswith("cognito-idp:")
            assert action != "s3:DeleteObject"
            assert action != "s3:*"

        get_stmts = [st for st in doc["Statement"] if "s3:GetObject" in st["Action"]]
        put_stmts = [st for st in doc["Statement"] if "s3:PutObject" in st["Action"]]
        get_resources = [r["Fn::Sub"] for st in get_stmts for r in st["Resource"]]
        put_resources = [r["Fn::Sub"] for st in put_stmts for r in st["Resource"]]
        assert any(r.endswith("/objects/*") for r in get_resources)
        assert any(r.endswith("/mail/*/in/*") for r in get_resources)
        assert any(r.endswith("/${BootstrapPrefix}/*") for r in get_resources)
        assert put_resources == ["arn:${AWS::Partition}:s3:::${BucketName}/mail/*/out/*"]

    lt_data = lt["LaunchTemplateData"]
    assert lt_data["EnclaveOptions"] == {"Enabled": True}
    assert lt_data["NetworkInterfaces"][0]["AssociatePublicIpAddress"] is False
    assert lt_data["MetadataOptions"]["HttpTokens"] == "required"
    assert lt_data["MetadataOptions"]["HttpPutResponseHopLimit"] == 1
    assert lt_data["BlockDeviceMappings"][0]["Ebs"]["Encrypted"] is True

    userdata = base64.b64decode(lt_data["UserData"]).decode("utf-8")
    assert 'MEMPOOL_SPEC="6144M@0"' in userdata
    assert 'nitro_enclaves.mempool=${MEMPOOL_SPEC}' in userdata
    assert "grubby --update-kernel=ALL" in userdata
    assert "rhizome-direct-ready.service" in userdata
    assert "__RUN_ID__" not in userdata
    proc = subprocess.run(["bash", "-n"], input=userdata, text=True, capture_output=True, check=False)
    assert proc.returncode == 0, proc.stderr


def test_preflight_rejects_missing_prerequisites_without_fallback(offline_env):
    state = offline_env["state"]

    state.subnets[state.host_subnet]["CidrBlock"] = "10.99.0.0/24"
    with pytest.raises(DirectPreflightError, match="/28"):
        offline_env["make_direct"]().create(offline_env["artifacts"])
    state.subnets[state.host_subnet]["CidrBlock"] = "10.99.0.0/28"

    state.subnets[state.host_subnet]["AvailableIpAddressCount"] = 11
    with pytest.raises(DirectPreflightError, match="expected exactly 2 free IPs"):
        offline_env["make_direct"]().create(offline_env["artifacts"])
    state.subnets[state.host_subnet]["AvailableIpAddressCount"] = 2

    state.subnets[state.host_subnet]["Ipv6CidrBlockAssociationSet"] = [
        {"Ipv6CidrBlock": "2001:db8::/64", "Ipv6CidrBlockState": {"State": "associated"}}
    ]
    with pytest.raises(DirectPreflightError, match="IPv4-only"):
        offline_env["make_direct"]().create(offline_env["artifacts"])
    state.subnets[state.host_subnet]["Ipv6CidrBlockAssociationSet"] = []

    orig_routes = list(state.route_tables[0]["Routes"])
    state.route_tables[0]["Routes"] = [
        {"DestinationCidrBlock": "0.0.0.0/0", "GatewayId": "igw-12345", "State": "active"}
    ]
    with pytest.raises(DirectPreflightError, match="Internet Gateway"):
        offline_env["make_direct"]().create(offline_env["artifacts"])

    state.route_tables[0]["Routes"] = [
        {"DestinationCidrBlock": "10.99.0.0/16", "GatewayId": "local", "State": "active"}
    ]
    with pytest.raises(DirectPreflightError, match="NAT gateway"):
        offline_env["make_direct"]().create(offline_env["artifacts"])
    state.route_tables[0]["Routes"] = orig_routes

    state.security_groups[state.security_group]["IpPermissions"] = [
        {"IpProtocol": "tcp", "FromPort": 443, "ToPort": 443, "IpRanges": [{"CidrIp": "0.0.0.0/0"}]}
    ]
    with pytest.raises(DirectPreflightError, match="0.0.0.0/0"):
        offline_env["make_direct"]().create(offline_env["artifacts"])
    state.security_groups[state.security_group]["IpPermissions"] = []

    orig_param = state.ssm_parameters.pop(eif_mod.AL2023_AMI_SSM_PARAMETER)
    with pytest.raises(DirectPreflightError, match="al2023-ami-kernel-6.18-arm64"):
        offline_env["make_direct"]().create(offline_env["artifacts"])
    state.ssm_parameters[eif_mod.AL2023_AMI_SSM_PARAMETER] = orig_param

    state.images["ami-0al2023k618arm64"]["Architecture"] = "x86_64"
    with pytest.raises(DirectPreflightError, match="arm64"):
        offline_env["make_direct"]().create(offline_env["artifacts"])
    state.images["ami-0al2023k618arm64"]["Architecture"] = "arm64"

    state.instance_types["m6g.large"]["NitroEnclavesSupport"] = "unsupported"
    state.instance_types["c6g.large"]["NitroEnclavesSupport"] = "unsupported"
    with pytest.raises(DirectPreflightError, match="no compatible ARM64 Nitro Sandbox instance type"):
        offline_env["make_direct"]().create(offline_env["artifacts"])
    state.instance_types["c6g.large"]["NitroEnclavesSupport"] = "supported"

    d_c6g = offline_env["make_direct"]()
    d_c6g.create(offline_env["artifacts"])
    assert d_c6g.preflight_report is not None
    assert d_c6g.preflight_report.instance_type == "c6g.large"
    assert d_c6g.preflight_report.mempool_spec == "2560M@0"
    d_c6g.close()
    state.instance_types["m6g.large"]["NitroEnclavesSupport"] = "supported"


def test_artifact_and_kernel_validation_rejects_bad_inputs(offline_env):
    artifacts = offline_env["artifacts"]
    bad_dir = offline_env["tmp_path"] / "bad_artifacts"
    bad_dir.mkdir()
    (bad_dir / "relay").write_bytes(make_static_arm64_elf(b"x", dynamic=True))
    (bad_dir / "cloudguest").write_bytes((artifacts / "cloudguest").read_bytes())
    (bad_dir / "recipient").write_bytes((artifacts / "recipient").read_bytes())
    (bad_dir / "ca-certificates.crt").write_bytes((artifacts / "ca-certificates.crt").read_bytes())

    with pytest.raises(DirectPreflightError, match="statically linked"):
        offline_env["make_direct"]().create(bad_dir)

    (bad_dir / "relay").write_bytes(make_static_arm64_elf(b"x", machine=62))
    with pytest.raises(DirectPreflightError, match="Linux ARM64"):
        offline_env["make_direct"]().create(bad_dir)

    no_dmb_mods = dict(offline_env["kernel_assets"].modules)
    bad_vp = offline_env["tmp_path"] / "virtio_pci_nodmb.ko"
    bad_vp.write_bytes(make_arm64_ko("virtio_pci.ko", include_dmb=False))
    no_dmb_mods["virtio_pci.ko"] = bad_vp
    bad_kernel = eif_mod.GuestKernelAssets(
        kernel_path=offline_env["kernel_assets"].kernel_path,
        modules=no_dmb_mods,
    )
    with pytest.raises(DirectPreflightError, match="Device Memory Buffer"):
        offline_env["make_direct"](kernel_assets=bad_kernel).create(artifacts)

    bad_fc = offline_env["tmp_path"] / "tampered-fc.tgz"
    bad_fc.write_bytes(b"tampered")
    with pytest.raises(DirectPreflightError, match="SHA-256 mismatch"):
        offline_env["make_direct"](firecracker_tarball=bad_fc).create(artifacts)


def test_host_launch_waits_for_instance_visibility_without_relaunch(offline_env, monkeypatch):
    backend = offline_env["make_direct"]()
    backend.create(offline_env["artifacts"])
    describe = backend._ec2.describe_instances
    observed = []

    def delayed(**params):
        if params.get("InstanceIds"):
            observed.append(params["InstanceIds"])
            if len(observed) <= 2:
                raise make_client_error("InvalidInstanceID.NotFound")
        return describe(**params)

    monkeypatch.setattr(backend._ec2, "describe_instances", delayed)
    backend.floor(1)
    assert len(offline_env["state"].instances) == 1
    assert observed[:3] == [list(offline_env["state"].instances)] * 3
    backend.close()


def test_host_runtime_preflight_failure_terminates_host_and_never_falls_back(offline_env):
    state = offline_env["state"]
    state.host_ready_payload = {
        "ok": False,
        "error": "NE_GET_SUPPORTED_FLAGS ioctl failed: ENOTTY",
        "supported_flags": 0,
        "cpu_overcommit_supported": False,
        "mempool_total_bytes": 0,
    }
    d = offline_env["make_direct"]()
    d.create(offline_env["artifacts"])
    with pytest.raises(DirectPreflightError, match="ENOTTY"):
        d.floor(1)
    assert d.hosts() == []

    state.host_ready_payload = {
        "ok": True,
        "error": None,
        "supported_flags": eif_mod.SANDBOX_BASE_MATCHED_FLAGS,
        "cpu_overcommit_supported": False,
        "mempool_total_bytes": 6144 * 1024 * 1024,
        "cpu_pool_total": 1,
        "pcie_slots": 4,
    }
    d_oc = offline_env["make_direct"](cpu_overcommit=True)
    d_oc.create(offline_env["artifacts"])
    with pytest.raises(DirectPreflightError, match="NE_ENCLAVE_CPU_OVERCOMMIT_MODE"):
        d_oc.floor(1)
    assert d_oc.hosts() == []

    state.host_ready_payload = {
        "ok": True,
        "error": None,
        "supported_flags": eif_mod.SANDBOX_OVERCOMMIT_MATCHED_FLAGS,
        "cpu_overcommit_supported": True,
        "mempool_total_bytes": 6144 * 1024 * 1024,
        "cpu_pool_total": 1,
        "pcie_slots": 4,
    }
    issuer = "22" * 32
    p1 = d_oc.prepare("vault-oc-1", issuer)
    p2 = d_oc.prepare("vault-oc-2", issuer)
    assert d_oc.prepared_info("vault-oc-1").matched_flags == eif_mod.SANDBOX_OVERCOMMIT_MATCHED_FLAGS
    assert p1["pcr0"] != p2["pcr0"]
    h1 = d_oc.start("vault-oc-1")
    h2 = d_oc.start("vault-oc-2")
    assert len(d_oc.hosts()) == 1
    assert d_oc.healthy(h1) is True and d_oc.healthy(h2) is True
    d_oc.close()


def test_full_lifecycle_burst_drain_zero_floor_host_loss_and_close(offline_env):
    state = offline_env["state"]
    state.buckets[state.bucket]["objects/vault-a/rev1.enc"] = b"sealed-snapshot"
    state.buckets[state.bucket]["mail/vault-a/in/0001.json"] = b"encrypted-req"

    d = offline_env["make_direct"]()
    d.create(offline_env["artifacts"])
    assert d.hosts() == []

    issuer = "11" * 32
    p_a = d.prepare("vault-a", issuer)
    p_b = d.prepare("vault-b", issuer)
    p_c = d.prepare("vault-c", issuer)
    assert len({p_a["pcr0"], p_b["pcr0"], p_c["pcr0"]}) == 3

    d.floor(1)
    hosts_after_floor = d.hosts()
    assert len(hosts_after_floor) == 1

    h1 = d.start("vault-a")
    assert h1.startswith(f"{state.run}-")
    assert d.hosts() == hosts_after_floor
    assert d.healthy(h1) is True

    h2 = d.start("vault-b")
    hosts_at_burst = d.hosts()
    assert len(hosts_at_burst) == 2
    assert d.healthy(h2) is True

    with pytest.raises(DirectCapacityError, match="cap"):
        d.start("vault-c")
    assert len(d.hosts()) == 2

    state.unhealthy_handles.add(h2)
    assert d.healthy(h2) is False
    state.unhealthy_handles.remove(h2)
    assert d.healthy(h2) is True

    d.stop(h2)
    assert d.healthy(h2) is False
    assert len(d.hosts()) == 1

    d.floor(0)
    assert len(d.hosts()) == 1
    d.stop(h1)
    assert d.hosts() == []

    h3 = d.start("vault-a")
    assert len(d.hosts()) == 1
    assert d.healthy(h3) is True
    lost_host = d.hosts()[0]

    d.lose(h3)
    assert d.healthy(h3) is False
    assert lost_host not in d.hosts()
    assert d.hosts() == []

    h4 = d.start("vault-a")
    assert len(d.hosts()) == 1
    assert d.hosts()[0] != lost_host
    assert d.healthy(h4) is True

    d.close()
    assert d.hosts() == []
    assert f"{state.run}-direct" not in state.stacks
    assert not d.ledger_path.exists()
    remaining_keys = set(state.buckets[state.bucket].keys())
    assert remaining_keys == {"objects/vault-a/rev1.enc", "mail/vault-a/in/0001.json"}

    d.close()


def test_client_token_persisted_before_dispatch_and_lost_response_reconciliation(offline_env):
    state = offline_env["state"]
    d = offline_env["make_direct"]()
    d.create(offline_env["artifacts"])

    observed_before_dispatch: list[dict[str, Any]] = []

    def hook_create_then_fail(_st, req):
        on_disk = json.loads(d.ledger_path.read_text(encoding="utf-8"))
        token = req["ClientToken"]
        assert token in on_disk["launches"]
        persisted = on_disk["launches"][token]
        assert persisted["status"] == "dispatched"
        assert persisted["availability_zone"] == req["Placement"]["AvailabilityZone"]
        assert persisted["launch_template_id"] == req["LaunchTemplate"]["LaunchTemplateId"]
        observed_before_dispatch.append(persisted)
        return "create_then_fail"

    state.run_instances_hook = hook_create_then_fail
    with pytest.raises(DirectError, match="response lost"):
        d.floor(1)
    assert len(observed_before_dispatch) == 1

    state.run_instances_hook = None
    d_restarted = offline_env["make_direct"]()
    reconciled_hosts = d_restarted.hosts()
    assert len(reconciled_hosts) == 1
    d_restarted.floor(1)
    assert d_restarted.hosts() == reconciled_hosts

    seen_tokens: list[tuple[str, str]] = []
    attempts = {"n": 0}

    def hook_fail_then_succeed(_st, req):
        seen_tokens.append((req["ClientToken"], req["Placement"]["AvailabilityZone"]))
        attempts["n"] += 1
        if attempts["n"] == 1:
            return "fail_without_create"
        return None

    state.run_instances_hook = hook_fail_then_succeed
    with pytest.raises(DirectError, match="response lost"):
        d_restarted.floor(2)
    d_restarted.floor(2)
    assert len(seen_tokens) == 2
    assert seen_tokens[0] == seen_tokens[1]
    assert len(d_restarted.hosts()) == 2


def test_cap_never_relaxed_for_shutting_down_host_and_unexpected_count_halts(offline_env):
    state = offline_env["state"]
    d = offline_env["make_direct"]()
    d.create(offline_env["artifacts"])
    d.floor(2)
    h_ids = d.hosts()
    assert len(h_ids) == 2

    state.instances[h_ids[0]]["State"] = {"Name": "shutting-down"}
    assert d.hosts() == [h_ids[1]]
    with pytest.raises(DirectCapacityError, match="cap"):
        d.floor(2)

    state.instances["i-99999999999999999"] = {
        "InstanceId": "i-99999999999999999",
        "ClientToken": "external-token",
        "ImageId": "ami-0al2023k618arm64",
        "InstanceType": "m6g.large",
        "SubnetId": state.host_subnet,
        "Placement": {"AvailabilityZone": state.az},
        "State": {"Name": "running"},
        "Tags": [
            {"Key": "Name", "Value": f"{state.run}-direct-host"},
            {"Key": "RunId", "Value": state.run},
            {"Key": "RhizomeComponent", "Value": "direct-host"},
        ],
    }
    with pytest.raises(DirectCapacityError, match="unexpected owned direct host count"):
        d.hosts()


def test_close_failure_reports_residue_and_retries_cleanly(offline_env):
    state = offline_env["state"]
    d = offline_env["make_direct"]()
    d.create(offline_env["artifacts"])
    d.floor(1)

    target_key = f"direct/{state.run}/bootstrap/manifest.json"
    state.delete_objects_error_keys.add(target_key)
    state.fail_delete_stack = True

    with pytest.raises(DirectCleanupError) as exc_info:
        d.close()
    assert target_key in str(exc_info.value)
    assert f"{state.run}-direct" in str(exc_info.value)
    assert d.ledger_path.exists()

    state.delete_objects_error_keys.clear()
    state.fail_delete_stack = False
    d.close()
    assert not d.ledger_path.exists()
    assert f"{state.run}-direct" not in state.stacks


def test_host_agent_reports_only_the_failed_start_stage(tmp_path, monkeypatch, capsys):
    host = host_agent_mod
    monkeypatch.setattr(host, "STATE_DIR", tmp_path)
    monkeypatch.setattr(host, "run_preflight", lambda cfg: {"ok": True, "mempool_free_bytes": 2**31})
    monkeypatch.setattr(host.subprocess, "run", lambda *a, **kw: subprocess.CompletedProcess(
        [], 1, stderr="sensitive upstream error"
    ))
    config = tmp_path / "config.json"
    config.write_text("{}")
    assert host.main([
        "start", "--host-config", str(config), "--handle", "handle", "--vault", "alpha",
        "--issuer", "issuer", "--eif-s3-key", "private-object", "--eif-sha256", "a" * 64,
        "--mem-mib", "1024", "--vcpu-count", "1", "--cpu-overcommit", "1",
        "--bucket", "private-bucket", "--region", "us-east-1",
    ]) == 1
    output = capsys.readouterr()
    assert json.loads(output.out) == {"ok": False, "error": "image_fetch"}
    assert output.err == ""


def test_host_agent_firecracker_config_and_preflight(tmp_path: Path):
    cfg = host_agent_mod.build_firecracker_config(
        eif_path="/var/lib/rhizome-direct/images/abc.eif",
        uds_path="/run/rhizome-direct/h1/v.sock",
        mem_size_mib=1024,
        vcpu_count=1,
        cpu_overcommit=False,
    )
    assert cfg["boot-source"] == {"kernel_image_path": "/var/lib/rhizome-direct/images/abc.eif"}
    assert cfg["enclave"] == {"debug_mode": False, "direct_mode": False, "cpu_overcommit": False}
    assert cfg["vsock"]["dmb_size_mib"] == 16
    assert cfg["drives"] == []
    assert "network-interfaces" not in cfg
    assert "entropy" not in cfg

    sysfs = tmp_path / "sysfs"
    (sysfs / "mem_pool").mkdir(parents=True)
    (sysfs / "cpu_pool").mkdir(parents=True)
    (sysfs / "mem_pool" / "total").write_text(str(6144 * 1024 * 1024))
    (sysfs / "mem_pool" / "free").write_text(str(6144 * 1024 * 1024))
    (sysfs / "cpu_pool" / "total").write_text("1")
    (sysfs / "cpu_pool" / "free").write_text("1")
    (sysfs / "pcie_slots").write_text("4")
    (sysfs / "pcie_slots_total").write_text("16")
    (sysfs / "pcie_slots_in_use").write_text("0")

    fake_fc = tmp_path / "firecracker"
    fake_fc.write_text("#!/bin/sh\necho 'Firecracker v1.18.0'\n", encoding="utf-8")
    fake_fc.chmod(0o755)
    fake_relay = tmp_path / "relay"
    fake_relay.write_bytes(b"relay")

    base_cfg = {
        "min_mempool_mib": 1042,
        "require_cpu_overcommit": False,
        "firecracker_version": "v1.18.0",
        "firecracker_sha256": host_agent_mod.sha256_file(fake_fc),
        "relay_sha256": host_agent_mod.sha256_file(fake_relay),
    }

    report = host_agent_mod.run_preflight(
        base_cfg,
        kernel_release="6.18.65-133.195.amzn2023.aarch64",
        proc_cmdline="root=/dev/nvme0n1p1 nitro_enclaves.mempool=6144M@0",
        dev_path="/dev/null",
        sysfs_dir=sysfs,
        firecracker_bin=fake_fc,
        relay_bin=fake_relay,
        flags_querier=lambda _p: host_agent_mod.REQUIRED_BASE_FLAGS,
        ready_path=tmp_path / "ready.json",
    )
    assert report["ok"] is True
    assert report["cpu_overcommit_supported"] is False

    bad_kernel = host_agent_mod.run_preflight(
        base_cfg,
        kernel_release="6.18.40-90.100.amzn2023.aarch64",
        proc_cmdline="nitro_enclaves.mempool=6144M@0",
        dev_path="/dev/null",
        sysfs_dir=sysfs,
        firecracker_bin=fake_fc,
        relay_bin=fake_relay,
        flags_querier=lambda _p: host_agent_mod.REQUIRED_BASE_FLAGS,
        ready_path=None,
    )
    assert bad_kernel["ok"] is False
    assert "older than 6.18.51-120.162" in bad_kernel["error"]

    bad_overcommit = host_agent_mod.run_preflight(
        {**base_cfg, "require_cpu_overcommit": True},
        kernel_release="6.18.65-133.195.amzn2023.aarch64",
        proc_cmdline="nitro_enclaves.mempool=6144M@0",
        dev_path="/dev/null",
        sysfs_dir=sysfs,
        firecracker_bin=fake_fc,
        relay_bin=fake_relay,
        flags_querier=lambda _p: host_agent_mod.REQUIRED_BASE_FLAGS,
        ready_path=None,
    )
    assert bad_overcommit["ok"] is False
    assert "NE_ENCLAVE_CPU_OVERCOMMIT_MODE" in bad_overcommit["error"]


def test_host_vsock_unix_bridge_raw_stream_and_health_probe():
    with tempfile.TemporaryDirectory(prefix="rzm-sock-", dir="/tmp") as td:
        sock_dir = Path(td)
        fc_uds = str(sock_dir / "v.sock")
        relay_sock = str(sock_dir / "relay.sock")

        fc_srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        fc_srv.bind(fc_uds)
        fc_srv.listen(8)
        fc_srv.settimeout(0.2)
        stop_fc = threading.Event()
        seen_connects: list[str] = []

        def fc_loop():
            while not stop_fc.is_set():
                try:
                    conn, _ = fc_srv.accept()
                except TimeoutError:
                    continue
                except OSError:
                    break

                def handle(c: socket.socket):
                    try:
                        line = host_agent_mod._recv_line_bounded(c, 128).decode("ascii")
                        seen_connects.append(line.strip())
                        if line == "CONNECT 5001\n":
                            c.sendall(b"OK 1073741825\n")
                            c.sendall(b'{"status":"ok","nsm":true,"cloudguest_alive":true}\n')
                        elif line == "CONNECT 5000\n":
                            c.sendall(b"OK 1073741824\n")
                            buf = b""
                            while True:
                                chunk = c.recv(4096)
                                if not chunk:
                                    break
                                buf += chunk
                                while b"\n" in buf:
                                    one, buf = buf.split(b"\n", 1)
                                    c.sendall(b'{"echo":' + one + b"}\n")
                    finally:
                        c.close()

                threading.Thread(target=handle, args=(conn,), daemon=True).start()

        fc_thread = threading.Thread(target=fc_loop, daemon=True)
        fc_thread.start()

        health = host_agent_mod.probe_guest_health(fc_uds, 5001, timeout=2.0)
        assert health == {"status": "ok", "nsm": True, "cloudguest_alive": True}

        bridge = host_agent_mod.VsockUnixBridge(
            vsock_uds=fc_uds,
            vsock_port=5000,
            listen_sock=relay_sock,
            max_line_bytes=128,
        )
        bridge.bind()
        bridge_thread = threading.Thread(target=bridge.serve_forever, daemon=True)
        bridge_thread.start()

        try:
            bridge_thread.join(timeout=0.45)
            assert bridge_thread.is_alive(), "idle bridge exited on accept timeout"
            with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as client:
                client.settimeout(2.0)
                client.connect(relay_sock)
                client.sendall(b'{"req":1}\n{"req":2}\n')
                r1 = host_agent_mod._recv_line_bounded(client, 256)
                r2 = host_agent_mod._recv_line_bounded(client, 256)
                assert r1 == b'{"echo":{"req":1}}\n'
                assert r2 == b'{"echo":{"req":2}}\n'

            with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as client:
                client.settimeout(2.0)
                client.connect(relay_sock)
                client.sendall(b"a" * 200 + b"\n")
                data = client.recv(256)
                assert data == b""
        finally:
            bridge.close()
            stop_fc.set()
            fc_srv.close()
            bridge_thread.join(timeout=2.0)
            fc_thread.join(timeout=2.0)

        assert "CONNECT 5001" in seen_connects
        assert "CONNECT 5000" in seen_connects


def test_direct_cleanup_refuses_unowned_stack(offline_env):
    state = offline_env["state"]
    direct = offline_env["make_direct"]()
    direct.create(offline_env["artifacts"])
    state.stacks[direct.stack_name]["Tags"] = []
    with pytest.raises(DirectCleanupError, match="ownership"):
        direct.close()
    assert direct.stack_name in state.stacks
