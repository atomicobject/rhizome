"""Offline unit and behavioral tests for tools/cloudproto/aws/guard.py."""

from __future__ import annotations

import importlib.util
import io
import json
import os
import sys
import unittest
import zipfile
from datetime import UTC, datetime, timedelta
from pathlib import Path
from typing import Any
from unittest import mock

import boto3
import botocore.session
from botocore.exceptions import ClientError
from botocore.validate import ParamValidator

AWS_DIR = Path(__file__).resolve().parent
if str(AWS_DIR) not in sys.path:
    sys.path.insert(0, str(AWS_DIR))

import guard as guard_mod
from guard import (
    ASSETS_DIR,
    HOST_SUBNET_FREE_IPS,
    HOST_SUBNET_RESERVED_IPS,
    KMS_PENDING_WINDOW_DAYS,
    MAX_TTL_SECONDS,
    NETWORK_KEYS,
    REGION,
    RUN_TAG_KEY,
    AccountVerificationError,
    Guard,
    GuardError,
    GuardStateError,
    NetworkInvariantError,
    PrerequisiteError,
    RehearsalError,
    ResidualResourcesError,
    package_cleanup_lambda,
)

TEST_ACCOUNT = "111122223333"
OTHER_ACCOUNT = "999988887777"
TEST_RUN = "rzm-0123456789ab"
OTHER_RUN = "rzm-fedcba987654"
FIXED_NOW = datetime(2026, 12, 16, 21, 30, 0, tzinfo=UTC)


def _client_error(code: str, message: str, operation: str = "Op") -> ClientError:
    return ClientError({"Error": {"Code": code, "Message": message}}, operation)


def _snake_to_op(service_model: Any, method_name: str) -> str:
    for op_name in service_model.operation_names:
        converted = []
        for idx, ch in enumerate(op_name):
            if ch.isupper() and idx > 0:
                prev = op_name[idx - 1]
                nxt = op_name[idx + 1] if idx + 1 < len(op_name) else ""
                if prev.islower() or (nxt and nxt.islower()):
                    converted.append("_")
            converted.append(ch.lower())
        if "".join(converted) == method_name:
            return op_name
    raise KeyError(f"Operation {method_name!r} not found in {service_model.service_name}")


_BOTOCORE_SESSION = botocore.session.get_session()
_VALIDATOR = ParamValidator()
_SERVICE_OP_CACHE: dict[tuple[str, str], Any] = {}


def _validate_boto_call(service: str, method: str, kwargs: dict[str, Any]) -> None:
    cache_key = (service, method)
    op_model = _SERVICE_OP_CACHE.get(cache_key)
    if op_model is None:
        model = _BOTOCORE_SESSION.get_service_model(service)
        op_name = _snake_to_op(model, method)
        op_model = model.operation_model(op_name)
        _SERVICE_OP_CACHE[cache_key] = op_model
    if op_model.input_shape is not None:
        report = _VALIDATOR.validate(kwargs, op_model.input_shape)
        if report.has_errors():
            raise AssertionError(
                f"Invalid botocore params for {service}.{method}: {report.generate_report()}"
            )


class _ValidatingClientProxy:
    def __init__(self, service: str, target: Any, aws: FakeAWS) -> None:
        self._service = service
        self._target = target
        self._aws = aws

    def __getattr__(self, name: str) -> Any:
        fn = getattr(self._target, name)

        def wrapped(**kwargs: Any) -> Any:
            _validate_boto_call(self._service, name, kwargs)
            self._aws.call_log.append((self._service, name, kwargs))
            return fn(**kwargs)

        return wrapped


def _tags_dict(tags: Any) -> dict[str, str]:
    if not tags:
        return {}
    if isinstance(tags, dict):
        return {str(k): str(v) for k, v in tags.items()}
    out: dict[str, str] = {}
    for item in tags:
        k = item.get("Key") or item.get("key") or item.get("TagKey")
        v = item.get("Value")
        if v is None:
            v = item.get("value")
        if v is None:
            v = item.get("TagValue", "")
        if k is not None:
            out[str(k)] = str(v)
    return out


class FakeAWS:
    """Stateful offline AWS simulator enforcing real dependency and ownership rules."""

    def __init__(self, *, account: str = TEST_ACCOUNT, now: datetime = FIXED_NOW) -> None:
        self.account = account
        self.now = now
        self.call_log: list[tuple[str, str, dict[str, Any]]] = []
        self._seq = 0

        self.availability_zones = ["us-east-1a", "us-east-1b"]
        self.stacks: dict[str, dict[str, Any]] = {}
        self.stack_resources: dict[str, dict[str, Any]] = {}
        self.lambdas: dict[str, dict[str, Any]] = {}
        self.schedules: dict[str, dict[str, Any]] = {}
        self.log_groups: dict[str, dict[str, Any]] = {}
        self.iam_roles: dict[str, dict[str, Any]] = {
            "AWSServiceRoleForECS": {
                "RoleName": "AWSServiceRoleForECS",
                "Arn": f"arn:aws:iam::{account}:role/aws-service-role/ecs.amazonaws.com/AWSServiceRoleForECS",
                "Tags": [],
                "InlinePolicies": {},
                "AttachedPolicies": [],
                "InstanceProfiles": [],
            }
        }
        self.iam_policies: dict[str, dict[str, Any]] = {}
        self.iam_instance_profiles: dict[str, dict[str, Any]] = {}

        self.buckets: dict[str, dict[str, Any]] = {}
        self.vpcs: dict[str, dict[str, Any]] = {}
        self.subnets: dict[str, dict[str, Any]] = {}
        self.security_groups: dict[str, dict[str, Any]] = {}
        self.enis: dict[str, dict[str, Any]] = {}
        self.nat_gateways: dict[str, dict[str, Any]] = {}
        self.eips: dict[str, dict[str, Any]] = {}
        self.igws: dict[str, dict[str, Any]] = {}
        self.route_tables: dict[str, dict[str, Any]] = {}
        self.vpc_endpoints: dict[str, dict[str, Any]] = {}
        self.instances: dict[str, dict[str, Any]] = {}
        self.fleets: dict[str, dict[str, Any]] = {}
        self.launch_templates: dict[str, dict[str, Any]] = {}
        self.key_pairs: dict[str, dict[str, Any]] = {}

        self.ecs_clusters: dict[str, dict[str, Any]] = {}
        self.ecs_services: dict[tuple[str, str], dict[str, Any]] = {}
        self.ecs_tasks: dict[tuple[str, str], dict[str, Any]] = {}
        self.ecs_container_instances: dict[tuple[str, str], dict[str, Any]] = {}
        self.ecs_capacity_providers: dict[str, dict[str, Any]] = {}
        self.ecs_task_definitions: dict[str, dict[str, Any]] = {}
        self.ecs_td_page_size: int | None = None
        self.ecs_td_omit_dip_only_families: bool = False
        self.ecs_td_delete_failures: dict[str, dict[str, str]] = {}
        self.ecs_td_delete_in_progress_polls: dict[str, int] = {}
        self.ecs_td_calls: list[tuple[str, dict[str, Any]]] = []
        self.ecs_td_tag_calls: list[str] = []

        self.ecr_repos: dict[str, dict[str, Any]] = {}
        self.kms_keys: dict[str, dict[str, Any]] = {}
        self.kms_aliases: dict[str, dict[str, Any]] = {}
        self.cognito_pools: dict[str, dict[str, Any]] = {}
        self.avp_stores: dict[str, dict[str, Any]] = {}

        self.auto_fire_rehearsal_schedule = True
        self.role_propagation_failures_remaining = 0
        self.stuck_ecs_managed_retirement = False
        self.deployed_ec2_discovery = []
        self.fail_delete_stacks: set[str] = set()
        self.fail_delete_stack_once: set[str] = set()
        self.fail_kms_schedule_keys: set[str] = set()
        self.fail_s3_delete_keys: set[str] = set()
        self.fail_ecr_delete_digests: set[str] = set()
        self.deny_bucket_tagging: set[str] = set()
        self.deny_cognito_list = False
        self.deny_avp_list = False
        self.terminated_ec2_ids: list[str] = []

    def next_id(self, prefix: str) -> str:
        self._seq += 1
        return f"{prefix}-{self._seq:08x}"

    def make_session(self, region_name: str = REGION) -> FakeSession:
        return FakeSession(self, region_name=region_name)

    def _compute_subnet_free_ips(self, subnet_id: str) -> int:
        sub = self.subnets[subnet_id]
        cidr = sub["CidrBlock"]
        prefix = int(cidr.split("/")[1])
        usable = (2 ** (32 - prefix)) - 5
        used = sum(
            1 for eni in self.enis.values() if eni["SubnetId"] == subnet_id
        )
        return max(0, usable - used)

    def invoke_packaged_lambda(self, fn_name: str, payload: dict[str, Any]) -> dict[str, Any]:
        fn = self.lambdas[fn_name]
        zip_bytes = fn["ZipFile"]
        with zipfile.ZipFile(io.BytesIO(zip_bytes), "r") as zf:
            source = zf.read("cleanup_lambda.py").decode("utf-8")
        mod_name = f"_unzipped_cleanup_{self._seq}"
        self._seq += 1
        spec = importlib.util.spec_from_loader(mod_name, loader=None)
        assert spec is not None
        module = importlib.util.module_from_spec(spec)
        sys.modules[mod_name] = module
        exec(compile(source, "cleanup_lambda.py", "exec"), module.__dict__)  # noqa: S102 - run the locally packaged Lambda artifact
        env_vars = dict(fn.get("Environment", {}).get("Variables", {}))
        with mock.patch.dict(os.environ, env_vars, clear=False):
            return module.lambda_handler(
                payload,
                None,
                session=self.make_session(REGION),
                poll_interval_seconds=0.0,
                wait_timeout_seconds=10.0,
                clock=lambda: self.now,
                sleep=lambda _: None,
            )

    def _sts_client(self) -> Any:
        aws = self

        class STS:
            def get_caller_identity(self) -> dict[str, Any]:
                return {
                    "Account": aws.account,
                    "Arn": f"arn:aws:sts::{aws.account}:assumed-role/test-operator/session",
                    "UserId": "AROAEXAMPLEROLE:session",
                }

        return STS()

    def _iam_client(self) -> Any:
        aws = self

        class IAM:
            def get_role(self, RoleName: str) -> dict[str, Any]:
                role = aws.iam_roles.get(RoleName)
                if role is None:
                    raise _client_error("NoSuchEntity", f"Role {RoleName} not found", "GetRole")
                out: dict[str, Any] = {"RoleName": role["RoleName"], "Arn": role["Arn"]}
                if "PermissionsBoundary" in role:
                    out["PermissionsBoundary"] = dict(role["PermissionsBoundary"])
                return {"Role": out}

            def list_roles(self, **kwargs: Any) -> dict[str, Any]:
                return {
                    "Roles": [
                        {"RoleName": r["RoleName"], "Arn": r["Arn"]}
                        for r in aws.iam_roles.values()
                    ],
                    "IsTruncated": False,
                }

            def list_role_tags(self, RoleName: str, **kwargs: Any) -> dict[str, Any]:
                role = aws.iam_roles.get(RoleName)
                if role is None:
                    raise _client_error("NoSuchEntity", RoleName, "ListRoleTags")
                return {"Tags": list(role.get("Tags", [])), "IsTruncated": False}

            def list_role_policies(self, RoleName: str, **kwargs: Any) -> dict[str, Any]:
                role = aws.iam_roles.get(RoleName)
                if role is None:
                    raise _client_error("NoSuchEntity", RoleName, "ListRolePolicies")
                return {
                    "PolicyNames": list(role.get("InlinePolicies", {}).keys()),
                    "IsTruncated": False,
                }

            def delete_role_policy(self, RoleName: str, PolicyName: str) -> dict[str, Any]:
                role = aws.iam_roles.get(RoleName)
                if role is None:
                    raise _client_error("NoSuchEntity", RoleName, "DeleteRolePolicy")
                role.get("InlinePolicies", {}).pop(PolicyName, None)
                return {}

            def list_attached_role_policies(self, RoleName: str, **kwargs: Any) -> dict[str, Any]:
                role = aws.iam_roles.get(RoleName)
                if role is None:
                    raise _client_error("NoSuchEntity", RoleName, "ListAttachedRolePolicies")
                return {
                    "AttachedPolicies": [
                        {"PolicyArn": arn} for arn in role.get("AttachedPolicies", [])
                    ],
                    "IsTruncated": False,
                }

            def detach_role_policy(self, RoleName: str, PolicyArn: str) -> dict[str, Any]:
                role = aws.iam_roles.get(RoleName)
                if role is None:
                    raise _client_error("NoSuchEntity", RoleName, "DetachRolePolicy")
                if PolicyArn in role.get("AttachedPolicies", []):
                    role["AttachedPolicies"].remove(PolicyArn)
                return {}

            def list_instance_profiles_for_role(
                self, RoleName: str, **kwargs: Any
            ) -> dict[str, Any]:
                role = aws.iam_roles.get(RoleName)
                if role is None:
                    raise _client_error("NoSuchEntity", RoleName, "ListInstanceProfilesForRole")
                return {
                    "InstanceProfiles": [
                        {"InstanceProfileName": name}
                        for name in role.get("InstanceProfiles", [])
                    ],
                    "IsTruncated": False,
                }

            def remove_role_from_instance_profile(
                self, InstanceProfileName: str, RoleName: str
            ) -> dict[str, Any]:
                role = aws.iam_roles.get(RoleName)
                if role and InstanceProfileName in role.get("InstanceProfiles", []):
                    role["InstanceProfiles"].remove(InstanceProfileName)
                return {}

            def delete_instance_profile(self, InstanceProfileName: str) -> dict[str, Any]:
                aws.iam_instance_profiles.pop(InstanceProfileName, None)
                return {}

            def delete_role(self, RoleName: str) -> dict[str, Any]:
                if RoleName not in aws.iam_roles:
                    raise _client_error("NoSuchEntity", RoleName, "DeleteRole")
                del aws.iam_roles[RoleName]
                return {}

            def list_policies(self, **kwargs: Any) -> dict[str, Any]:
                return {
                    "Policies": [
                        {"PolicyName": p["PolicyName"], "Arn": p["Arn"]}
                        for p in aws.iam_policies.values()
                    ],
                    "IsTruncated": False,
                }

            def get_policy(self, PolicyArn: str) -> dict[str, Any]:
                pol = aws.iam_policies.get(PolicyArn)
                if pol is None:
                    raise _client_error("NoSuchEntity", PolicyArn, "GetPolicy")
                return {"Policy": dict(pol)}

            def list_policy_versions(self, PolicyArn: str, **kwargs: Any) -> dict[str, Any]:
                pol = aws.iam_policies.get(PolicyArn)
                if pol is None:
                    raise _client_error("NoSuchEntity", PolicyArn, "ListPolicyVersions")
                return {
                    "Versions": [{"VersionId": "v1", "IsDefaultVersion": True}],
                    "IsTruncated": False,
                }

            def delete_policy_version(self, PolicyArn: str, VersionId: str) -> dict[str, Any]:
                return {}

            def delete_policy(self, PolicyArn: str) -> dict[str, Any]:
                if PolicyArn not in aws.iam_policies:
                    raise _client_error("NoSuchEntity", PolicyArn, "DeletePolicy")
                del aws.iam_policies[PolicyArn]
                return {}

        return IAM()

    def _provision_template(
        self,
        stack_name: str,
        template: dict[str, Any],
        params: dict[str, str],
        stack_tags: list[dict[str, str]],
    ) -> tuple[dict[str, str], dict[str, Any]]:
        resources = template.get("Resources", {})
        run = params.get("RunId") or _tags_dict(stack_tags).get(RUN_TAG_KEY, "")
        expires = params.get("ExpiresAt", "")
        created: dict[str, Any] = {}
        outputs: dict[str, str] = {}

        if "GuardPermissionsBoundary" in resources:
            bname = f"{run}-guard-boundary"
            barn = f"arn:aws:iam::{self.account}:policy/{bname}"
            self.iam_policies[barn] = {
                "PolicyName": bname,
                "Arn": barn,
                "Tags": [],
            }
            cname = f"{run}-expiry-cleanup-role"
            carn = f"arn:aws:iam::{self.account}:role/{cname}"
            self.iam_roles[cname] = {
                "RoleName": cname,
                "Arn": carn,
                "PermissionsBoundary": {"PermissionsBoundaryArn": barn},
                "Tags": [
                    {"Key": RUN_TAG_KEY, "Value": run},
                    {"Key": "Name", "Value": cname},
                    {"Key": "ManagedBy", "Value": "rhizome-cloudproto-aws-guard"},
                ],
                "InlinePolicies": {f"{run}-expiry-cleanup-policy": {}},
                "AttachedPolicies": [],
                "InstanceProfiles": [],
            }
            sname = f"{run}-expiry-scheduler-role"
            sarn = f"arn:aws:iam::{self.account}:role/{sname}"
            self.iam_roles[sname] = {
                "RoleName": sname,
                "Arn": sarn,
                "PermissionsBoundary": {"PermissionsBoundaryArn": barn},
                "Tags": [
                    {"Key": RUN_TAG_KEY, "Value": run},
                    {"Key": "Name", "Value": sname},
                    {"Key": "ManagedBy", "Value": "rhizome-cloudproto-aws-guard"},
                ],
                "InlinePolicies": {f"{run}-expiry-scheduler-invoke": {}},
                "AttachedPolicies": [],
                "InstanceProfiles": [],
            }
            lg_name = f"/aws/lambda/{run}-expiry-cleanup"
            self.log_groups[lg_name] = {
                "logGroupName": lg_name,
                "arn": f"arn:aws:logs:{REGION}:{self.account}:log-group:{lg_name}:*",
                "Tags": {
                    RUN_TAG_KEY: run,
                    "Name": f"{run}-expiry-cleanup-logs",
                    "ManagedBy": "rhizome-cloudproto-aws-guard",
                },
            }
            created = {
                "policies": [barn],
                "roles": [cname, sname],
                "log_groups": [lg_name],
            }
            outputs = {
                "BoundaryArn": barn,
                "CleanupRoleArn": carn,
                "SchedulerRoleArn": sarn,
                "LogGroupName": lg_name,
            }
            return outputs, created

        if "PrivateBucket" in resources:
            az = params["AvailabilityZone"]
            acct = params["AccountId"]
            bname = f"{run}-{acct}-work"
            self.buckets[bname] = {
                "Name": bname,
                "Owner": acct,
                "PublicAccessBlock": {
                    "BlockPublicAcls": True,
                    "IgnorePublicAcls": True,
                    "BlockPublicPolicy": True,
                    "RestrictPublicBuckets": True,
                },
                "Versioning": "Enabled",
                "Tags": [
                    {"Key": RUN_TAG_KEY, "Value": run},
                    {"Key": "Name", "Value": f"{run}-work"},
                    {"Key": "ExpiresAt", "Value": expires},
                ],
                "Versions": [],
                "DeleteMarkers": [],
                "Uploads": [],
            }
            vpc_id = self.next_id("vpc")
            self.vpcs[vpc_id] = {
                "VpcId": vpc_id,
                "CidrBlock": "10.99.0.0/22",
                "State": "available",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-vpc"}],
            }
            igw_id = self.next_id("igw")
            self.igws[igw_id] = {
                "InternetGatewayId": igw_id,
                "Attachments": [{"VpcId": vpc_id, "State": "available"}],
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-igw"}],
            }
            pub_sub = self.next_id("subnet")
            host_sub = self.next_id("subnet")
            task_sub = self.next_id("subnet")
            self.subnets[pub_sub] = {
                "SubnetId": pub_sub,
                "VpcId": vpc_id,
                "CidrBlock": "10.99.2.0/28",
                "AvailabilityZone": az,
                "MapPublicIpOnLaunch": False,
                "AssignIpv6AddressOnCreation": False,
                "Ipv6CidrBlockAssociationSet": [],
                "State": "available",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-public-subnet"}],
            }
            self.subnets[host_sub] = {
                "SubnetId": host_sub,
                "VpcId": vpc_id,
                "CidrBlock": "10.99.0.0/28",
                "AvailabilityZone": az,
                "MapPublicIpOnLaunch": False,
                "AssignIpv6AddressOnCreation": False,
                "Ipv6CidrBlockAssociationSet": [],
                "State": "available",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-host-subnet"}],
            }
            self.subnets[task_sub] = {
                "SubnetId": task_sub,
                "VpcId": vpc_id,
                "CidrBlock": "10.99.1.0/24",
                "AvailabilityZone": az,
                "MapPublicIpOnLaunch": False,
                "AssignIpv6AddressOnCreation": False,
                "Ipv6CidrBlockAssociationSet": [],
                "State": "available",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-task-subnet"}],
            }
            eip_alloc = self.next_id("eipalloc")
            self.eips[eip_alloc] = {
                "AllocationId": eip_alloc,
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-nat-eip"}],
            }
            nat_id = self.next_id("nat")
            self.nat_gateways[nat_id] = {
                "NatGatewayId": nat_id,
                "VpcId": vpc_id,
                "SubnetId": pub_sub,
                "AllocationId": eip_alloc,
                "State": "available",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-nat-gw"}],
            }
            pub_rt = self.next_id("rtb")
            self.route_tables[pub_rt] = {
                "RouteTableId": pub_rt,
                "VpcId": vpc_id,
                "Routes": [{"DestinationCidrBlock": "0.0.0.0/0", "GatewayId": igw_id}],
                "Associations": [
                    {
                        "RouteTableAssociationId": self.next_id("rtbassoc"),
                        "SubnetId": pub_sub,
                        "Main": False,
                    }
                ],
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-public-rt"}],
            }
            priv_rt = self.next_id("rtb")
            self.route_tables[priv_rt] = {
                "RouteTableId": priv_rt,
                "VpcId": vpc_id,
                "Routes": [{"DestinationCidrBlock": "0.0.0.0/0", "NatGatewayId": nat_id}],
                "Associations": [
                    {
                        "RouteTableAssociationId": self.next_id("rtbassoc"),
                        "SubnetId": host_sub,
                        "Main": False,
                    },
                    {
                        "RouteTableAssociationId": self.next_id("rtbassoc"),
                        "SubnetId": task_sub,
                        "Main": False,
                    },
                ],
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-private-rt"}],
            }
            ep_id = self.next_id("vpce")
            self.vpc_endpoints[ep_id] = {
                "VpcEndpointId": ep_id,
                "VpcId": vpc_id,
                "VpcEndpointType": "Gateway",
                "ServiceName": f"com.amazonaws.{REGION}.s3",
                "RouteTableIds": [priv_rt],
                "State": "available",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-s3-endpoint"}],
            }
            sg_props = resources["SecurityGroup"]["Properties"]
            sg_id = self.next_id("sg")
            self.security_groups[sg_id] = {
                "GroupId": sg_id,
                "GroupName": f"{run}-sg",
                "VpcId": vpc_id,
                "IpPermissions": list(sg_props.get("SecurityGroupIngress", [])),
                "IpPermissionsEgress": list(sg_props.get("SecurityGroupEgress", [])),
                "Tags": [{"Key": RUN_TAG_KEY, "Value": run}, {"Key": "Name", "Value": f"{run}-sg"}],
            }
            reserved_enis: list[str] = []
            for idx in range(9):
                eni_id = self.next_id("eni")
                self.enis[eni_id] = {
                    "NetworkInterfaceId": eni_id,
                    "SubnetId": host_sub,
                    "VpcId": vpc_id,
                    "PrivateIpAddress": f"10.99.0.{4 + idx}",
                    "Groups": [{"GroupId": sg_id}],
                    "Status": "available",
                    "TagSet": [
                        {"Key": RUN_TAG_KEY, "Value": run},
                        {"Key": "Name", "Value": f"{run}-host-ip-reserve-{idx}"},
                        {"Key": "Purpose", "Value": "host-subnet-ip-reservation"},
                    ],
                }
                reserved_enis.append(eni_id)
            created = {
                "buckets": [bname],
                "enis": reserved_enis,
                "nat_gateways": [nat_id],
                "eips": [eip_alloc],
                "vpc_endpoints": [ep_id],
                "route_tables": [priv_rt, pub_rt],
                "subnets": [host_sub, task_sub, pub_sub],
                "security_groups": [sg_id],
                "igws": [igw_id],
                "vpcs": [vpc_id],
            }
            outputs = {
                "BucketName": bname,
                "VpcId": vpc_id,
                "HostSubnet": host_sub,
                "TaskSubnet": task_sub,
                "SecurityGroup": sg_id,
                "PublicSubnet": pub_sub,
                "NatGatewayId": nat_id,
                "NatEipAllocationId": eip_alloc,
                "S3EndpointId": ep_id,
                "AvailabilityZone": az,
                "ReservedEniIds": ",".join(reserved_enis),
            }
            return outputs, created

        if "RehearsalVpc" in resources:
            az = params["AvailabilityZone"]
            propagated = [
                t for t in stack_tags if t.get("Key") not in ("Name", RUN_TAG_KEY)
            ]

            def _rehearsal_tags(name: str) -> list[dict[str, str]]:
                merged = {t["Key"]: t["Value"] for t in propagated}
                merged[RUN_TAG_KEY] = run
                merged["Name"] = name
                merged["Purpose"] = "guard-rehearsal"
                return [{"Key": k, "Value": v} for k, v in merged.items()]

            vpc_id = self.next_id("vpc")
            self.vpcs[vpc_id] = {
                "VpcId": vpc_id,
                "CidrBlock": "10.98.0.0/26",
                "State": "available",
                "Tags": _rehearsal_tags(f"{run}-rehearsal-vpc"),
            }
            sub_id = self.next_id("subnet")
            self.subnets[sub_id] = {
                "SubnetId": sub_id,
                "VpcId": vpc_id,
                "CidrBlock": "10.98.0.0/28",
                "AvailabilityZone": az,
                "MapPublicIpOnLaunch": False,
                "AssignIpv6AddressOnCreation": False,
                "Ipv6CidrBlockAssociationSet": [],
                "State": "available",
                "Tags": _rehearsal_tags(f"{run}-rehearsal-subnet"),
            }
            sg_id = self.next_id("sg")
            self.security_groups[sg_id] = {
                "GroupId": sg_id,
                "GroupName": f"{run}-rehearsal-sg",
                "VpcId": vpc_id,
                "IpPermissions": [],
                "Tags": _rehearsal_tags(f"{run}-rehearsal-sg"),
            }
            created = {
                "subnets": [sub_id],
                "security_groups": [sg_id],
                "vpcs": [vpc_id],
            }
            outputs = {
                "RehearsalVpcId": vpc_id,
                "RehearsalSubnetId": sub_id,
                "RehearsalSecurityGroupId": sg_id,
            }
            return outputs, created

        return outputs, created

    def _delete_stack_resources(self, stack_name: str) -> str | None:
        if stack_name in self.fail_delete_stacks:
            return f"Injected failure deleting stack {stack_name}"
        if stack_name in self.fail_delete_stack_once:
            self.fail_delete_stack_once.remove(stack_name)
            return f"Transient failure deleting stack {stack_name}"
        res = self.stack_resources.get(stack_name, {})
        for bname in res.get("buckets", []):
            bucket = self.buckets.get(bname)
            if bucket and (
                bucket["Versions"] or bucket["DeleteMarkers"] or bucket["Uploads"]
            ):
                return f"Bucket {bname} is not empty"
        for cname in res.get("ecs_clusters", []):
            if any(c == cname for c, _ in self.ecs_services) or any(
                c == cname and t.get("lastStatus") != "STOPPED"
                for (c, _), t in self.ecs_tasks.items()
            ):
                return f"ECS cluster {cname} still has active services or tasks"
        for sub_id in res.get("subnets", []):
            stack_enis = set(res.get("enis", []))
            external_enis = [
                eid
                for eid, eni in self.enis.items()
                if eni["SubnetId"] == sub_id and eid not in stack_enis
            ]
            if external_enis:
                return f"Subnet {sub_id} still has external ENI(s): {external_enis}"

        for eni_id in res.get("enis", []):
            self.enis.pop(eni_id, None)
        for nat_id in res.get("nat_gateways", []):
            self.nat_gateways.pop(nat_id, None)
        for ep_id in res.get("vpc_endpoints", []):
            self.vpc_endpoints.pop(ep_id, None)
        for eip_id in res.get("eips", []):
            self.eips.pop(eip_id, None)
        for rt_id in res.get("route_tables", []):
            self.route_tables.pop(rt_id, None)
        for sub_id in res.get("subnets", []):
            self.subnets.pop(sub_id, None)
        for sg_id in res.get("security_groups", []):
            self.security_groups.pop(sg_id, None)
        for igw_id in res.get("igws", []):
            self.igws.pop(igw_id, None)
        for vpc_id in res.get("vpcs", []):
            self.vpcs.pop(vpc_id, None)
        for bname in res.get("buckets", []):
            self.buckets.pop(bname, None)
        for rname in res.get("roles", []):
            self.iam_roles.pop(rname, None)
        for parn in res.get("policies", []):
            self.iam_policies.pop(parn, None)
        for lg in res.get("log_groups", []):
            self.log_groups.pop(lg, None)
        for cname in res.get("ecs_clusters", []):
            self.ecs_clusters.pop(cname, None)
        for iid in res.get("direct_instances", []):
            if iid in self.instances:
                self.instances[iid]["State"] = {"Name": "terminated"}
        for pid in res.get("cognito_pools", []):
            self.cognito_pools.pop(pid, None)
        for sid in res.get("avp_stores", []):
            self.avp_stores.pop(sid, None)
        for fn in res.get("lambdas", []):
            self.lambdas.pop(fn, None)
        return None

    def _cfn_client(self) -> Any:
        aws = self

        class CFN:
            def list_stacks(self, **kwargs: Any) -> dict[str, Any]:
                status_filter = set(kwargs.get("StackStatusFilter", []))
                summaries = []
                for stack in aws.stacks.values():
                    if status_filter and stack["StackStatus"] not in status_filter:
                        continue
                    summaries.append(
                        {
                            "StackName": stack["StackName"],
                            "StackStatus": stack["StackStatus"],
                        }
                    )
                return {"StackSummaries": summaries}

            def describe_stacks(self, StackName: str | None = None) -> dict[str, Any]:
                if StackName is not None:
                    stack = aws.stacks.get(StackName)
                    if stack is None:
                        raise _client_error(
                            "ValidationError",
                            f"Stack with id {StackName} does not exist",
                            "DescribeStacks",
                        )
                    return {"Stacks": [dict(stack)]}
                return {"Stacks": [dict(s) for s in aws.stacks.values()]}

            def create_stack(self, **kwargs: Any) -> dict[str, Any]:
                name = kwargs["StackName"]
                if name in aws.stacks:
                    raise _client_error("AlreadyExistsException", f"Stack {name} exists", "CreateStack")
                template = json.loads(kwargs["TemplateBody"])
                params = {
                    p["ParameterKey"]: p["ParameterValue"]
                    for p in kwargs.get("Parameters", [])
                }
                tags = list(kwargs.get("Tags", []))
                outputs, created = aws._provision_template(name, template, params, tags)
                aws.stack_resources[name] = created
                aws.stacks[name] = {
                    "StackName": name,
                    "StackId": f"arn:aws:cloudformation:{REGION}:{aws.account}:stack/{name}/{aws.next_id('cfn')}",
                    "StackStatus": "CREATE_COMPLETE",
                    "Tags": tags,
                    "Outputs": [
                        {"OutputKey": k, "OutputValue": v} for k, v in outputs.items()
                    ],
                }
                return {"StackId": aws.stacks[name]["StackId"]}

            def delete_stack(self, StackName: str) -> dict[str, Any]:
                stack = aws.stacks.get(StackName)
                if stack is None:
                    return {}
                err = aws._delete_stack_resources(StackName)
                if err is not None:
                    stack["StackStatus"] = "DELETE_FAILED"
                    stack["StackStatusReason"] = err
                    return {}
                del aws.stacks[StackName]
                aws.stack_resources.pop(StackName, None)
                return {}

        return CFN()

    def _lambda_client(self) -> Any:
        aws = self

        class Lambda:
            def create_function(self, **kwargs: Any) -> dict[str, Any]:
                if aws.role_propagation_failures_remaining > 0:
                    aws.role_propagation_failures_remaining -= 1
                    raise _client_error(
                        "InvalidParameterValueException",
                        "The role defined for the function cannot be assumed by Lambda.",
                        "CreateFunction",
                    )
                name = kwargs["FunctionName"]
                if name in aws.lambdas:
                    raise _client_error("ResourceConflictException", f"Function {name} exists", "CreateFunction")
                arn = f"arn:aws:lambda:{REGION}:{aws.account}:function:{name}"
                aws.lambdas[name] = {
                    "FunctionName": name,
                    "FunctionArn": arn,
                    "Role": kwargs["Role"],
                    "Runtime": kwargs["Runtime"],
                    "Handler": kwargs["Handler"],
                    "Timeout": kwargs.get("Timeout", 3),
                    "MemorySize": kwargs.get("MemorySize", 128),
                    "ZipFile": kwargs["Code"]["ZipFile"],
                    "Environment": kwargs.get("Environment", {"Variables": {}}),
                    "Tags": dict(kwargs.get("Tags", {})),
                    "State": "Active",
                    "LastUpdateStatus": "Successful",
                }
                return dict(aws.lambdas[name])

            def update_function_code(self, **kwargs: Any) -> dict[str, Any]:
                name = kwargs["FunctionName"]
                fn = aws.lambdas.get(name)
                if fn is None:
                    raise _client_error("ResourceNotFoundException", name, "UpdateFunctionCode")
                fn["ZipFile"] = kwargs["ZipFile"]
                fn["LastUpdateStatus"] = "Successful"
                return dict(fn)

            def update_function_configuration(self, **kwargs: Any) -> dict[str, Any]:
                name = kwargs["FunctionName"]
                fn = aws.lambdas.get(name)
                if fn is None:
                    raise _client_error("ResourceNotFoundException", name, "UpdateFunctionConfiguration")
                for key in ("Role", "Runtime", "Handler", "Timeout", "MemorySize", "Environment"):
                    if key in kwargs:
                        fn[key] = kwargs[key]
                fn["LastUpdateStatus"] = "Successful"
                return dict(fn)

            def get_function_configuration(self, FunctionName: str, **kwargs: Any) -> dict[str, Any]:
                fn = aws.lambdas.get(FunctionName)
                if fn is None:
                    raise _client_error("ResourceNotFoundException", FunctionName, "GetFunctionConfiguration")
                return dict(fn)

            def tag_resource(self, Resource: str, Tags: dict[str, str]) -> dict[str, Any]:
                for fn in aws.lambdas.values():
                    if fn["FunctionArn"] == Resource:
                        fn["Tags"].update(Tags)
                        return {}
                raise _client_error("ResourceNotFoundException", Resource, "TagResource")

            def list_functions(self, **kwargs: Any) -> dict[str, Any]:
                raise AssertionError("regional Lambda inventory is forbidden")

            def list_tags(self, Resource: str) -> dict[str, Any]:
                for fn in aws.lambdas.values():
                    if fn["FunctionArn"] == Resource:
                        return {"Tags": dict(fn["Tags"])}
                raise _client_error("ResourceNotFoundException", Resource, "ListTags")

            def delete_function(self, FunctionName: str) -> dict[str, Any]:
                if FunctionName not in aws.lambdas:
                    raise _client_error("ResourceNotFoundException", FunctionName, "DeleteFunction")
                del aws.lambdas[FunctionName]
                return {}

        return Lambda()

    def _scheduler_client(self) -> Any:
        aws = self

        class Scheduler:
            def create_schedule(self, **kwargs: Any) -> dict[str, Any]:
                name = kwargs["Name"]
                group = kwargs.get("GroupName", "default")
                if name in aws.schedules:
                    raise _client_error("ConflictException", f"Schedule {name} exists", "CreateSchedule")
                stored = dict(kwargs)
                stored["GroupName"] = group
                aws.schedules[name] = stored
                if (
                    aws.auto_fire_rehearsal_schedule
                    and name.endswith("-expiry-rehearsal")
                ):
                    target = kwargs["Target"]
                    fn_name = target["Arn"].rsplit(":", 1)[-1]
                    payload = json.loads(target["Input"])
                    aws.invoke_packaged_lambda(fn_name, payload)
                return {
                    "ScheduleArn": f"arn:aws:scheduler:{REGION}:{aws.account}:schedule/{group}/{name}"
                }

            def update_schedule(self, **kwargs: Any) -> dict[str, Any]:
                name = kwargs["Name"]
                group = kwargs.get("GroupName", "default")
                stored = dict(kwargs)
                stored["GroupName"] = group
                aws.schedules[name] = stored
                if (
                    aws.auto_fire_rehearsal_schedule
                    and name.endswith("-expiry-rehearsal")
                ):
                    target = kwargs["Target"]
                    fn_name = target["Arn"].rsplit(":", 1)[-1]
                    payload = json.loads(target["Input"])
                    aws.invoke_packaged_lambda(fn_name, payload)
                return {
                    "ScheduleArn": f"arn:aws:scheduler:{REGION}:{aws.account}:schedule/{group}/{name}"
                }

            def get_schedule(self, Name: str, **kwargs: Any) -> dict[str, Any]:
                item = aws.schedules.get(Name)
                group = kwargs.get("GroupName", "default")
                if item is None or item.get("GroupName", "default") != group:
                    raise _client_error("ResourceNotFoundException", Name, "GetSchedule")
                return dict(item)

            def list_schedules(self, **kwargs: Any) -> dict[str, Any]:
                prefix = kwargs.get("NamePrefix", "")
                group = kwargs.get("GroupName", "default")
                items = [
                    {
                        "Name": name,
                        "GroupName": item.get("GroupName", "default"),
                        "State": item.get("State", "ENABLED"),
                    }
                    for name, item in aws.schedules.items()
                    if item.get("GroupName", "default") == group
                    and (not prefix or name.startswith(prefix))
                ]
                return {"Schedules": items}

            def delete_schedule(self, Name: str, **kwargs: Any) -> dict[str, Any]:
                group = kwargs.get("GroupName", "default")
                item = aws.schedules.get(Name)
                if item is None or item.get("GroupName", "default") != group:
                    raise _client_error("ResourceNotFoundException", Name, "DeleteSchedule")
                del aws.schedules[Name]
                return {}

        return Scheduler()

    def _s3_client(self) -> Any:
        aws = self

        def get_bucket(name: str, expected_owner: str | None = None) -> dict[str, Any]:
            bucket = aws.buckets.get(name)
            if bucket is None:
                raise _client_error("NoSuchBucket", name, "S3")
            if expected_owner is not None and bucket["Owner"] != expected_owner:
                raise _client_error("AccessDenied", "Bucket owner mismatch", "S3")
            return bucket

        class S3:
            def list_buckets(self) -> dict[str, Any]:
                return {
                    "Buckets": [
                        {"Name": b["Name"]}
                        for b in aws.buckets.values()
                        if b["Owner"] == aws.account
                    ]
                }

            def create_bucket(self, **kwargs: Any) -> dict[str, Any]:
                if "LocationConstraint" in kwargs.get("CreateBucketConfiguration", {}):
                    raise _client_error(
                        "InvalidLocationConstraint",
                        "us-east-1 does not accept CreateBucketConfiguration",
                        "CreateBucket",
                    )
                name = kwargs["Bucket"]
                aws.buckets[name] = {
                    "Name": name,
                    "Owner": aws.account,
                    "PublicAccessBlock": {},
                    "Versioning": "Suspended",
                    "Tags": list(kwargs["CreateBucketConfiguration"]["Tags"]),
                    "Versions": [],
                    "DeleteMarkers": [],
                    "Uploads": [],
                }
                return {"Location": f"/{name}"}

            def put_public_access_block(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                b["PublicAccessBlock"] = dict(kwargs["PublicAccessBlockConfiguration"])
                return {}

            def get_public_access_block(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                return {"PublicAccessBlockConfiguration": dict(b["PublicAccessBlock"])}

            def put_bucket_versioning(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                b["Versioning"] = kwargs["VersioningConfiguration"]["Status"]
                return {}

            def put_bucket_tagging(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                b["Tags"] = list(kwargs["Tagging"]["TagSet"])
                return {}

            def get_bucket_tagging(self, **kwargs: Any) -> dict[str, Any]:
                if kwargs["Bucket"] in aws.deny_bucket_tagging:
                    raise _client_error("AccessDenied", "Access Denied", "GetBucketTagging")
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                if not b["Tags"]:
                    raise _client_error("NoSuchTagSet", "No tags", "GetBucketTagging")
                return {"TagSet": list(b["Tags"])}

            def put_object(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                vid = aws.next_id("ver") if b["Versioning"] == "Enabled" else "null"
                b["Versions"].append(
                    {"Key": kwargs["Key"], "VersionId": vid, "Body": kwargs["Body"]}
                )
                return {"VersionId": vid}

            def delete_object(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                key = kwargs["Key"]
                if b["Versioning"] == "Enabled":
                    vid = aws.next_id("dm")
                    b["DeleteMarkers"].append({"Key": key, "VersionId": vid})
                    return {"VersionId": vid, "DeleteMarker": True}
                b["Versions"] = [v for v in b["Versions"] if v["Key"] != key]
                return {}

            def create_multipart_upload(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                uid = aws.next_id("mpu")
                b["Uploads"].append({"Key": kwargs["Key"], "UploadId": uid})
                return {"UploadId": uid}

            def list_multipart_uploads(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                return {"Uploads": list(b["Uploads"]), "IsTruncated": False}

            def abort_multipart_upload(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                b["Uploads"] = [
                    u
                    for u in b["Uploads"]
                    if not (
                        u["Key"] == kwargs["Key"]
                        and u["UploadId"] == kwargs["UploadId"]
                    )
                ]
                return {}

            def list_object_versions(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                return {
                    "Versions": [
                        {"Key": v["Key"], "VersionId": v["VersionId"]}
                        for v in b["Versions"]
                    ],
                    "DeleteMarkers": [
                        {"Key": d["Key"], "VersionId": d["VersionId"]}
                        for d in b["DeleteMarkers"]
                    ],
                    "IsTruncated": False,
                }

            def list_objects_v2(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                return {
                    "Contents": [{"Key": v["Key"]} for v in b["Versions"]],
                    "IsTruncated": False,
                }

            def delete_objects(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                delete_errors: list[dict[str, str]] = []
                for target in kwargs["Delete"]["Objects"]:
                    key = target["Key"]
                    if key in aws.fail_s3_delete_keys:
                        delete_errors.append({"Key": key, "Code": "AccessDenied", "Message": "Injected failure"})
                        continue
                    vid = target.get("VersionId")
                    if vid is not None:
                        b["Versions"] = [
                            v
                            for v in b["Versions"]
                            if not (v["Key"] == key and v["VersionId"] == vid)
                        ]
                        b["DeleteMarkers"] = [
                            d
                            for d in b["DeleteMarkers"]
                            if not (d["Key"] == key and d["VersionId"] == vid)
                        ]
                    else:
                        b["Versions"] = [v for v in b["Versions"] if v["Key"] != key]
                return {"Deleted": [], "Errors": delete_errors}

            def delete_bucket(self, **kwargs: Any) -> dict[str, Any]:
                b = get_bucket(kwargs["Bucket"], kwargs.get("ExpectedBucketOwner"))
                if b["Versions"] or b["DeleteMarkers"] or b["Uploads"]:
                    raise _client_error(
                        "BucketNotEmpty",
                        f"Bucket {b['Name']} still contains objects, versions, delete markers, or uploads",
                        "DeleteBucket",
                    )
                del aws.buckets[b["Name"]]
                return {}

        return S3()

    def _ec2_client(self) -> Any:
        aws = self

        def matches_filters(
            item: dict[str, Any],
            filters: list[dict[str, Any]] | None,
            *,
            tags_key: str = "Tags",
        ) -> bool:
            if not filters:
                return True
            tmap = _tags_dict(item.get(tags_key, []))
            for flt in filters:
                name = flt["Name"]
                vals = flt["Values"]
                if name.startswith("tag:"):
                    tkey = name[4:]
                    actual = tmap.get(tkey)
                    if actual is None:
                        return False
                    matched = False
                    for val in vals:
                        if val.endswith("*") and actual.startswith(val[:-1]) or actual == val:
                            matched = True
                    if not matched:
                        return False
                elif name == "vpc-id" and item.get("VpcId") not in vals or name == "subnet-id" and item.get("SubnetId") not in vals:
                    return False
            return True

        class EC2:
            def describe_availability_zones(self, **kwargs: Any) -> dict[str, Any]:
                return {
                    "AvailabilityZones": [
                        {"ZoneName": az, "State": "available"}
                        for az in aws.availability_zones
                    ]
                }

            def describe_vpcs(self, **kwargs: Any) -> dict[str, Any]:
                ids = set(kwargs.get("VpcIds", []))
                filters = kwargs.get("Filters")
                items = [
                    dict(v)
                    for vid, v in aws.vpcs.items()
                    if (not ids or vid in ids) and matches_filters(v, filters)
                ]
                return {"Vpcs": items}

            def describe_subnets(self, **kwargs: Any) -> dict[str, Any]:
                ids = set(kwargs.get("SubnetIds", []))
                filters = kwargs.get("Filters")
                out = []
                for sid, sub in aws.subnets.items():
                    if ids and sid not in ids:
                        continue
                    if not matches_filters(sub, filters):
                        continue
                    copy = dict(sub)
                    copy["AvailableIpAddressCount"] = aws._compute_subnet_free_ips(sid)
                    out.append(copy)
                return {"Subnets": out}

            def describe_security_groups(self, **kwargs: Any) -> dict[str, Any]:
                ids = set(kwargs.get("GroupIds", []))
                filters = kwargs.get("Filters")
                items = [
                    dict(sg)
                    for gid, sg in aws.security_groups.items()
                    if (not ids or gid in ids) and matches_filters(sg, filters)
                ]
                return {"SecurityGroups": items}

            def describe_network_interfaces(self, **kwargs: Any) -> dict[str, Any]:
                filters = kwargs.get("Filters")
                items = [
                    dict(eni)
                    for eni in aws.enis.values()
                    if matches_filters(eni, filters, tags_key="TagSet")
                ]
                return {"NetworkInterfaces": items}

            def create_network_interface(self, **kwargs: Any) -> dict[str, Any]:
                sub_id = kwargs["SubnetId"]
                sub = aws.subnets[sub_id]
                eni_id = aws.next_id("eni")
                tags: list[dict[str, str]] = []
                for spec in kwargs.get("TagSpecifications", []):
                    tags.extend(spec.get("Tags", []))
                eni = {
                    "NetworkInterfaceId": eni_id,
                    "SubnetId": sub_id,
                    "VpcId": sub["VpcId"],
                    "Groups": [{"GroupId": g} for g in kwargs.get("Groups", [])],
                    "Status": "available",
                    "TagSet": tags,
                }
                aws.enis[eni_id] = eni
                return {"NetworkInterface": dict(eni)}

            def delete_network_interface(self, NetworkInterfaceId: str) -> dict[str, Any]:
                if NetworkInterfaceId not in aws.enis:
                    raise _client_error("InvalidNetworkInterfaceID.NotFound", NetworkInterfaceId, "DeleteNetworkInterface")
                del aws.enis[NetworkInterfaceId]
                return {}

            def describe_nat_gateways(self, **kwargs: Any) -> dict[str, Any]:
                ids = set(kwargs.get("NatGatewayIds", []))
                filters = kwargs.get("Filter")
                items = [
                    dict(n)
                    for nid, n in aws.nat_gateways.items()
                    if (not ids or nid in ids) and matches_filters(n, filters)
                ]
                return {"NatGateways": items}

            def delete_nat_gateway(self, NatGatewayId: str) -> dict[str, Any]:
                nat = aws.nat_gateways.get(NatGatewayId)
                if nat is None:
                    raise _client_error("NatGatewayNotFound", NatGatewayId, "DeleteNatGateway")
                nat["State"] = "deleted"
                return {"NatGatewayId": NatGatewayId}

            def describe_addresses(self, **kwargs: Any) -> dict[str, Any]:
                filters = kwargs.get("Filters")
                items = [
                    dict(e) for e in aws.eips.values() if matches_filters(e, filters)
                ]
                return {"Addresses": items}

            def disassociate_address(self, **kwargs: Any) -> dict[str, Any]:
                assoc_id = kwargs.get("AssociationId")
                for eip in aws.eips.values():
                    if eip.get("AssociationId") == assoc_id:
                        eip.pop("AssociationId", None)
                return {}

            def release_address(self, AllocationId: str) -> dict[str, Any]:
                if AllocationId not in aws.eips:
                    raise _client_error("InvalidAllocationID.NotFound", AllocationId, "ReleaseAddress")
                if any(
                    n.get("AllocationId") == AllocationId and n.get("State") != "deleted"
                    for n in aws.nat_gateways.values()
                ):
                    raise _client_error("InvalidIPAddress.InUse", AllocationId, "ReleaseAddress")
                del aws.eips[AllocationId]
                return {}

            def describe_vpc_endpoints(self, **kwargs: Any) -> dict[str, Any]:
                ids = set(kwargs.get("VpcEndpointIds", []))
                filters = kwargs.get("Filters")
                items = [
                    dict(ep)
                    for eid, ep in aws.vpc_endpoints.items()
                    if (not ids or eid in ids) and matches_filters(ep, filters)
                ]
                return {"VpcEndpoints": items}

            def delete_vpc_endpoints(self, VpcEndpointIds: list[str]) -> dict[str, Any]:
                for eid in VpcEndpointIds:
                    if eid in aws.vpc_endpoints:
                        aws.vpc_endpoints[eid]["State"] = "deleted"
                return {"Unsuccessful": []}

            def describe_internet_gateways(self, **kwargs: Any) -> dict[str, Any]:
                filters = kwargs.get("Filters")
                return {
                    "InternetGateways": [
                        dict(igw)
                        for igw in aws.igws.values()
                        if matches_filters(igw, filters)
                    ]
                }

            def detach_internet_gateway(
                self, InternetGatewayId: str, VpcId: str
            ) -> dict[str, Any]:
                igw = aws.igws.get(InternetGatewayId)
                if igw is None:
                    raise _client_error("InvalidInternetGatewayID.NotFound", InternetGatewayId, "DetachInternetGateway")
                igw["Attachments"] = [
                    a for a in igw.get("Attachments", []) if a.get("VpcId") != VpcId
                ]
                return {}

            def delete_internet_gateway(self, InternetGatewayId: str) -> dict[str, Any]:
                igw = aws.igws.get(InternetGatewayId)
                if igw is None:
                    raise _client_error("InvalidInternetGatewayID.NotFound", InternetGatewayId, "DeleteInternetGateway")
                if igw.get("Attachments"):
                    raise _client_error("DependencyViolation", "IGW still attached", "DeleteInternetGateway")
                del aws.igws[InternetGatewayId]
                return {}

            def describe_route_tables(self, **kwargs: Any) -> dict[str, Any]:
                filters = kwargs.get("Filters")
                return {
                    "RouteTables": [
                        dict(rt)
                        for rt in aws.route_tables.values()
                        if matches_filters(rt, filters)
                    ]
                }

            def disassociate_route_table(self, AssociationId: str) -> dict[str, Any]:
                for rt in aws.route_tables.values():
                    rt["Associations"] = [
                        a
                        for a in rt.get("Associations", [])
                        if a.get("RouteTableAssociationId") != AssociationId
                    ]
                return {}

            def delete_route_table(self, RouteTableId: str) -> dict[str, Any]:
                rt = aws.route_tables.get(RouteTableId)
                if rt is None:
                    raise _client_error("InvalidRouteTableID.NotFound", RouteTableId, "DeleteRouteTable")
                if rt.get("Associations"):
                    raise _client_error("DependencyViolation", "Route table still associated", "DeleteRouteTable")
                del aws.route_tables[RouteTableId]
                return {}

            def delete_subnet(self, SubnetId: str) -> dict[str, Any]:
                if SubnetId not in aws.subnets:
                    raise _client_error("InvalidSubnetID.NotFound", SubnetId, "DeleteSubnet")
                if any(e["SubnetId"] == SubnetId for e in aws.enis.values()):
                    raise _client_error("DependencyViolation", "Subnet has ENIs", "DeleteSubnet")
                del aws.subnets[SubnetId]
                return {}

            def revoke_security_group_ingress(self, GroupId: str, **kwargs: Any) -> dict[str, Any]:
                sg = aws.security_groups.get(GroupId)
                if sg:
                    sg["IpPermissions"] = []
                return {}

            def revoke_security_group_egress(self, GroupId: str, **kwargs: Any) -> dict[str, Any]:
                sg = aws.security_groups.get(GroupId)
                if sg:
                    sg["IpPermissionsEgress"] = [
                        p
                        for p in sg.get("IpPermissionsEgress", [])
                        if not p.get("UserIdGroupPairs")
                    ]
                return {}

            def delete_security_group(self, GroupId: str) -> dict[str, Any]:
                sg = aws.security_groups.get(GroupId)
                if sg is None:
                    raise _client_error("InvalidGroup.NotFound", GroupId, "DeleteSecurityGroup")
                if sg.get("GroupName") == "default":
                    raise _client_error("CannotDelete", "Cannot delete default SG", "DeleteSecurityGroup")
                for other_id, other in aws.security_groups.items():
                    if other_id == GroupId:
                        continue
                    for perm in list(other.get("IpPermissions", [])) + list(other.get("IpPermissionsEgress", [])):
                        for pair in perm.get("UserIdGroupPairs", []):
                            if pair.get("GroupId") == GroupId:
                                raise _client_error(
                                    "DependencyViolation",
                                    f"SG {GroupId} is still referenced by {other_id}",
                                    "DeleteSecurityGroup",
                                )
                del aws.security_groups[GroupId]
                return {}

            def delete_vpc(self, VpcId: str) -> dict[str, Any]:
                if VpcId not in aws.vpcs:
                    raise _client_error("InvalidVpcID.NotFound", VpcId, "DeleteVpc")
                if any(s["VpcId"] == VpcId for s in aws.subnets.values()):
                    raise _client_error("DependencyViolation", "VPC has subnets", "DeleteVpc")
                if any(
                    sg["VpcId"] == VpcId and sg.get("GroupName") != "default"
                    for sg in aws.security_groups.values()
                ):
                    raise _client_error("DependencyViolation", "VPC has SGs", "DeleteVpc")
                if any(
                    any(a.get("VpcId") == VpcId for a in igw.get("Attachments", []))
                    for igw in aws.igws.values()
                ):
                    raise _client_error("DependencyViolation", "VPC has IGW", "DeleteVpc")
                del aws.vpcs[VpcId]
                return {}

            def describe_tags(self, **kwargs: Any) -> dict[str, Any]:
                assert kwargs["Filters"] == [
                    {"Name": "resource-type", "Values": ["fleet"]},
                    {"Name": "key", "Values": [RUN_TAG_KEY]},
                    {"Name": "value", "Values": [TEST_RUN]},
                ]
                return {"Tags": [{"ResourceId": key} for key in aws.fleets]}

            def describe_fleets(self, *, FleetIds: list[str]) -> dict[str, Any]:
                return {"Fleets": [aws.fleets[key] for key in FleetIds]}

            def describe_instances(self, **kwargs: Any) -> dict[str, Any]:
                if os.environ.get("EVENT_AUTH_SECRET"):
                    aws.deployed_ec2_discovery.append(kwargs.get("IncludeManagedResources"))
                filters = kwargs.get("Filters")
                matched = [
                    dict(inst)
                    for inst in aws.instances.values()
                    if matches_filters(inst, filters)
                ]
                return {"Reservations": [{"Instances": matched}] if matched else []}

            def terminate_instances(self, InstanceIds: list[str]) -> dict[str, Any]:
                aws.terminated_ec2_ids.extend(InstanceIds)
                for iid in InstanceIds:
                    inst = aws.instances.get(iid)
                    if inst is None:
                        raise _client_error("InvalidInstanceID.NotFound", iid, "TerminateInstances")
                    inst["State"] = {"Name": "terminated"}
                return {}

            def describe_launch_templates(self, **kwargs: Any) -> dict[str, Any]:
                filters = kwargs.get("Filters")
                return {
                    "LaunchTemplates": [
                        dict(lt)
                        for lt in aws.launch_templates.values()
                        if matches_filters(lt, filters)
                    ]
                }

            def delete_launch_template(self, LaunchTemplateId: str) -> dict[str, Any]:
                aws.launch_templates.pop(LaunchTemplateId, None)
                return {}

            def describe_key_pairs(self, **kwargs: Any) -> dict[str, Any]:
                filters = kwargs.get("Filters")
                return {
                    "KeyPairs": [
                        dict(kp)
                        for kp in aws.key_pairs.values()
                        if matches_filters(kp, filters)
                    ]
                }

            def delete_key_pair(self, KeyName: str) -> dict[str, Any]:
                aws.key_pairs.pop(KeyName, None)
                return {}

        return EC2()

    def _ecs_client(self) -> Any:
        aws = self

        class ECS:
            def list_clusters(self, **kwargs: Any) -> dict[str, Any]:
                return {
                    "clusterArns": [
                        c["clusterArn"]
                        for c in aws.ecs_clusters.values()
                        if c.get("status") != "INACTIVE"
                    ]
                }

            def describe_clusters(self, clusters: list[str], **kwargs: Any) -> dict[str, Any]:
                out = []
                for ref in clusters:
                    name = ref.rsplit("/", 1)[-1]
                    if name in aws.ecs_clusters:
                        out.append(dict(aws.ecs_clusters[name]))
                return {"clusters": out}

            def list_services(self, cluster: str, **kwargs: Any) -> dict[str, Any]:
                return {
                    "serviceArns": [
                        svc["serviceArn"]
                        for (c, _), svc in aws.ecs_services.items()
                        if c == cluster
                    ]
                }

            def update_service(self, cluster: str, service: str, **kwargs: Any) -> dict[str, Any]:
                key = (cluster, service)
                if key not in aws.ecs_services:
                    raise _client_error("ServiceNotFoundException", service, "UpdateService")
                if "desiredCount" in kwargs:
                    aws.ecs_services[key]["desiredCount"] = kwargs["desiredCount"]
                return {"service": dict(aws.ecs_services[key])}

            def delete_service(self, cluster: str, service: str, **kwargs: Any) -> dict[str, Any]:
                key = (cluster, service)
                if key not in aws.ecs_services:
                    raise _client_error("ServiceNotFoundException", service, "DeleteService")
                del aws.ecs_services[key]
                return {}

            def list_tasks(self, cluster: str, **kwargs: Any) -> dict[str, Any]:
                return {
                    "taskArns": [
                        t["taskArn"]
                        for (c, _), t in aws.ecs_tasks.items()
                        if c == cluster and t.get("lastStatus") != "STOPPED"
                    ]
                }

            def describe_tasks(self, cluster: str, tasks: list[str], **kwargs: Any) -> dict[str, Any]:
                return {"tasks": [aws.ecs_tasks[(cluster, task)] for task in tasks]}

            def stop_task(self, cluster: str, task: str, **kwargs: Any) -> dict[str, Any]:
                key = (cluster, task)
                if key in aws.ecs_tasks:
                    aws.ecs_tasks[key]["lastStatus"] = "STOPPED"
                return {}

            def list_container_instances(self, cluster: str, **kwargs: Any) -> dict[str, Any]:
                if not aws.stuck_ecs_managed_retirement:
                    for key in list(aws.ecs_container_instances.keys()):
                        if key[0] == cluster:
                            del aws.ecs_container_instances[key]
                    for inst in aws.instances.values():
                        t = _tags_dict(inst.get("Tags", []))
                        if t.get("aws:ecs:clusterName") == cluster:
                            inst["State"] = {"Name": "terminated"}
                return {
                    "containerInstanceArns": [
                        ci["containerInstanceArn"]
                        for (c, _), ci in aws.ecs_container_instances.items()
                        if c == cluster
                    ]
                }

            def describe_container_instances(
                self, cluster: str, containerInstances: list[str], **kwargs: Any
            ) -> dict[str, Any]:
                return {
                    "containerInstances": [
                        dict(ci)
                        for (c, arn), ci in aws.ecs_container_instances.items()
                        if c == cluster and arn in containerInstances
                    ]
                }

            def update_container_instances_state(
                self, cluster: str, containerInstances: list[str], status: str
            ) -> dict[str, Any]:
                for arn in containerInstances:
                    if (cluster, arn) in aws.ecs_container_instances:
                        aws.ecs_container_instances[(cluster, arn)]["status"] = status
                return {}

            def put_cluster_capacity_providers(
                self,
                cluster: str,
                capacityProviders: list[str],
                defaultCapacityProviderStrategy: list[dict[str, Any]],
            ) -> dict[str, Any]:
                assert not any(cp.get("type") == "MANAGED_INSTANCES" for cp in aws.ecs_capacity_providers.values())
                c = aws.ecs_clusters.get(cluster)
                if c is None:
                    raise _client_error("ClusterNotFoundException", cluster, "PutClusterCapacityProviders")
                c["capacityProviders"] = list(capacityProviders)
                c["defaultCapacityProviderStrategy"] = list(defaultCapacityProviderStrategy)
                return {"cluster": dict(c)}

            def describe_capacity_providers(self, **kwargs: Any) -> dict[str, Any]:
                cluster = kwargs.get("cluster")
                out = []
                for cp in aws.ecs_capacity_providers.values():
                    if cluster is not None and cp.get("cluster") != cluster:
                        continue
                    out.append(dict(cp))
                return {"capacityProviders": out}

            def delete_capacity_provider(self, **kwargs: Any) -> dict[str, Any]:
                name = kwargs["capacityProvider"]
                cp = aws.ecs_capacity_providers.get(name)
                if cp is None:
                    raise _client_error("ClientException", f"Capacity provider {name} not found", "DeleteCapacityProvider")
                if cp.get("type") == "MANAGED_INSTANCES" and kwargs.get("cluster") != cp.get("cluster"):
                    raise _client_error(
                        "InvalidParameterException",
                        "Managed instances capacity provider requires matching cluster parameter",
                        "DeleteCapacityProvider",
                    )
                cluster = cp.get("cluster")
                assert not any(key[0] == cluster for key in aws.ecs_container_instances)
                del aws.ecs_capacity_providers[name]
                return {}

            def delete_cluster(self, cluster: str) -> dict[str, Any]:
                if cluster not in aws.ecs_clusters:
                    raise _client_error("ClusterNotFoundException", cluster, "DeleteCluster")
                if any(c == cluster for c, _ in aws.ecs_services):
                    raise _client_error("ClusterContainsServicesException", cluster, "DeleteCluster")
                if any(
                    c == cluster and t.get("lastStatus") != "STOPPED"
                    for (c, _), t in aws.ecs_tasks.items()
                ):
                    raise _client_error("ClusterContainsTasksException", cluster, "DeleteCluster")
                if any(cp.get("cluster") == cluster for cp in aws.ecs_capacity_providers.values()):
                    raise _client_error("ClusterContainsCapacityProviderException", cluster, "DeleteCluster")
                del aws.ecs_clusters[cluster]
                return {}

            def list_task_definition_families(self, **kwargs: Any) -> dict[str, Any]:
                aws.ecs_td_calls.append(("list_task_definition_families", dict(kwargs)))
                prefix = kwargs.get("familyPrefix", "")
                status = kwargs.get("status", "ALL")
                if status not in ("ACTIVE", "INACTIVE", "ALL"):
                    raise _client_error(
                        "InvalidParameterException",
                        f"Invalid status {status}",
                        "ListTaskDefinitionFamilies",
                    )
                by_family: dict[str, set[str]] = {}
                for td in aws.ecs_task_definitions.values():
                    by_family.setdefault(td["family"], set()).add(td["status"])
                families: list[str] = []
                for fam in sorted(by_family):
                    if prefix and not fam.startswith(prefix):
                        continue
                    statuses = by_family[fam]
                    if (
                        aws.ecs_td_omit_dip_only_families
                        and statuses == {"DELETE_IN_PROGRESS"}
                    ):
                        continue
                    if status == "ACTIVE" and "ACTIVE" not in statuses:
                        continue
                    if status == "INACTIVE" and "ACTIVE" in statuses:
                        continue
                    families.append(fam)
                page_size = kwargs.get("maxResults") or aws.ecs_td_page_size
                if page_size:
                    start = int(kwargs.get("nextToken") or "0")
                    chunk = families[start : start + page_size]
                    if start + page_size < len(families):
                        return {
                            "families": chunk,
                            "nextToken": str(start + page_size),
                        }
                    return {"families": chunk}
                return {"families": families}

            def list_task_definitions(self, **kwargs: Any) -> dict[str, Any]:
                aws.ecs_td_calls.append(("list_task_definitions", dict(kwargs)))
                family_exact = kwargs.get("familyPrefix")
                status = kwargs.get("status", "ACTIVE")
                if status not in ("ACTIVE", "INACTIVE", "DELETE_IN_PROGRESS"):
                    raise _client_error(
                        "InvalidParameterException",
                        f"Invalid status {status}",
                        "ListTaskDefinitions",
                    )
                if (
                    status == "DELETE_IN_PROGRESS"
                    and family_exact is None
                    and kwargs.get("nextToken") is None
                ):
                    for arn in list(aws.ecs_td_delete_in_progress_polls.keys()):
                        remaining = aws.ecs_td_delete_in_progress_polls[arn]
                        if remaining <= 0:
                            aws.ecs_td_delete_in_progress_polls.pop(arn, None)
                            td = aws.ecs_task_definitions.get(arn)
                            if td and td.get("status") == "DELETE_IN_PROGRESS":
                                aws.ecs_task_definitions.pop(arn, None)
                        else:
                            aws.ecs_td_delete_in_progress_polls[arn] = remaining - 1
                # Real AWS ECS ListTaskDefinitions requires exact full family name when familyPrefix is set.
                arns = sorted(
                    arn
                    for arn, td in aws.ecs_task_definitions.items()
                    if td["status"] == status
                    and (family_exact is None or td["family"] == family_exact)
                )
                page_size = kwargs.get("maxResults") or aws.ecs_td_page_size
                if page_size:
                    start = int(kwargs.get("nextToken") or "0")
                    chunk = arns[start : start + page_size]
                    if start + page_size < len(arns):
                        return {
                            "taskDefinitionArns": chunk,
                            "nextToken": str(start + page_size),
                        }
                    return {"taskDefinitionArns": chunk}
                return {"taskDefinitionArns": arns}

            def list_tags_for_resource(self, resourceArn: str) -> dict[str, Any]:
                aws.ecs_td_tag_calls.append(resourceArn)
                td = aws.ecs_task_definitions.get(resourceArn)
                if td is None:
                    raise _client_error(
                        "ClientException",
                        f"The specified task definition {resourceArn} was not found.",
                        "ListTagsForResource",
                    )
                return {"tags": list(td.get("tags", []))}

            def deregister_task_definition(self, taskDefinition: str) -> dict[str, Any]:
                aws.ecs_td_calls.append(
                    ("deregister_task_definition", {"taskDefinition": taskDefinition})
                )
                td = aws.ecs_task_definitions.get(taskDefinition)
                if td is None:
                    raise _client_error(
                        "ClientException",
                        f"The specified task definition {taskDefinition} was not found.",
                        "DeregisterTaskDefinition",
                    )
                td["status"] = "INACTIVE"
                return {"taskDefinition": dict(td, taskDefinitionArn=taskDefinition)}

            def delete_task_definitions(self, taskDefinitions: list[str]) -> dict[str, Any]:
                aws.ecs_td_calls.append(
                    ("delete_task_definitions", {"taskDefinitions": list(taskDefinitions)})
                )
                if len(taskDefinitions) > 10:
                    raise _client_error(
                        "ClientException",
                        "DeleteTaskDefinitions accepts at most 10 task definitions per call.",
                        "DeleteTaskDefinitions",
                    )
                deleted: list[dict[str, Any]] = []
                failures: list[dict[str, str]] = []
                for arn in taskDefinitions:
                    if arn in aws.ecs_td_delete_failures:
                        failures.append(dict(aws.ecs_td_delete_failures[arn]))
                        continue
                    td = aws.ecs_task_definitions.get(arn)
                    if td is None:
                        failures.append({"arn": arn, "reason": "MISSING", "detail": "not found"})
                        continue
                    if td["status"] != "INACTIVE":
                        failures.append(
                            {
                                "arn": arn,
                                "reason": "CLIENT",
                                "detail": f"task definition must be INACTIVE, got {td['status']}",
                            }
                        )
                        continue
                    if arn in aws.ecs_td_delete_in_progress_polls:
                        td["status"] = "DELETE_IN_PROGRESS"
                        deleted.append(
                            {"taskDefinitionArn": arn, "status": "DELETE_IN_PROGRESS"}
                        )
                    else:
                        aws.ecs_task_definitions.pop(arn, None)
                        deleted.append(
                            {"taskDefinitionArn": arn, "status": "DELETE_IN_PROGRESS"}
                        )
                return {"taskDefinitions": deleted, "failures": failures}

        return ECS()

    def _ecr_client(self) -> Any:
        aws = self

        class ECR:
            def describe_repositories(self, **kwargs: Any) -> dict[str, Any]:
                return {
                    "repositories": [
                        {
                            "repositoryName": r["repositoryName"],
                            "repositoryArn": r["repositoryArn"],
                        }
                        for r in aws.ecr_repos.values()
                    ]
                }

            def list_tags_for_resource(self, resourceArn: str) -> dict[str, Any]:
                for repo in aws.ecr_repos.values():
                    if repo["repositoryArn"] == resourceArn:
                        return {"tags": list(repo.get("tags", []))}
                raise _client_error("RepositoryNotFoundException", resourceArn, "ListTagsForResource")

            def list_images(self, repositoryName: str, **kwargs: Any) -> dict[str, Any]:
                repo = aws.ecr_repos.get(repositoryName)
                if repo is None:
                    raise _client_error("RepositoryNotFoundException", repositoryName, "ListImages")
                return {"imageIds": list(repo.get("images", []))}

            def batch_delete_image(
                self, repositoryName: str, imageIds: list[dict[str, str]]
            ) -> dict[str, Any]:
                repo = aws.ecr_repos.get(repositoryName)
                if repo is None:
                    raise _client_error("RepositoryNotFoundException", repositoryName, "BatchDeleteImage")
                failures = []
                deleted_digests = set()
                for img in imageIds:
                    digest = img.get("imageDigest")
                    if digest in aws.fail_ecr_delete_digests:
                        failures.append(
                            {
                                "imageId": img,
                                "failureCode": "KmsError",
                                "failureReason": "Injected ECR failure",
                            }
                        )
                    elif digest:
                        deleted_digests.add(digest)
                repo["images"] = [
                    img for img in repo["images"] if img.get("imageDigest") not in deleted_digests
                ]
                return {"imageIds": imageIds, "failures": failures}

            def delete_repository(self, repositoryName: str, force: bool = False) -> dict[str, Any]:
                repo = aws.ecr_repos.get(repositoryName)
                if repo is None:
                    raise _client_error("RepositoryNotFoundException", repositoryName, "DeleteRepository")
                if repo["images"] and not force:
                    raise _client_error("RepositoryNotEmptyException", repositoryName, "DeleteRepository")
                del aws.ecr_repos[repositoryName]
                return {}

        return ECR()

    def _kms_client(self) -> Any:
        aws = self

        class KMS:
            def create_key(self, **kwargs: Any) -> dict[str, Any]:
                kid = aws.next_id("key")
                arn = f"arn:aws:kms:{REGION}:{aws.account}:key/{kid}"
                aws.kms_keys[kid] = {
                    "KeyId": kid,
                    "Arn": arn,
                    "KeyManager": "CUSTOMER",
                    "KeyState": "Enabled",
                    "Description": kwargs.get("Description", ""),
                    "Tags": list(kwargs.get("Tags", [])),
                }
                return {"KeyMetadata": dict(aws.kms_keys[kid])}

            def create_alias(self, AliasName: str, TargetKeyId: str) -> dict[str, Any]:
                aws.kms_aliases[AliasName] = {
                    "AliasName": AliasName,
                    "TargetKeyId": TargetKeyId,
                }
                return {}

            def list_keys(self, **kwargs: Any) -> dict[str, Any]:
                return {
                    "Keys": [
                        {"KeyId": k["KeyId"], "KeyArn": k["Arn"]}
                        for k in aws.kms_keys.values()
                    ],
                    "Truncated": False,
                }

            def list_aliases(self, **kwargs: Any) -> dict[str, Any]:
                return {
                    "Aliases": [dict(a) for a in aws.kms_aliases.values()],
                    "Truncated": False,
                }

            def describe_key(self, KeyId: str) -> dict[str, Any]:
                meta = aws.kms_keys.get(KeyId)
                if meta is None:
                    raise _client_error("NotFoundException", KeyId, "DescribeKey")
                return {"KeyMetadata": dict(meta)}

            def list_resource_tags(self, KeyId: str, **kwargs: Any) -> dict[str, Any]:
                meta = aws.kms_keys.get(KeyId)
                if meta is None:
                    raise _client_error("NotFoundException", KeyId, "ListResourceTags")
                if meta.get("DenyTagRead"):
                    raise _client_error("AccessDeniedException", "Restricted key", "ListResourceTags")
                return {"Tags": list(meta.get("Tags", [])), "Truncated": False}

            def delete_alias(self, AliasName: str) -> dict[str, Any]:
                if AliasName not in aws.kms_aliases:
                    raise _client_error("NotFoundException", AliasName, "DeleteAlias")
                del aws.kms_aliases[AliasName]
                return {}

            def disable_key(self, KeyId: str) -> dict[str, Any]:
                meta = aws.kms_keys.get(KeyId)
                if meta is None:
                    raise _client_error("NotFoundException", KeyId, "DisableKey")
                if meta["KeyManager"] != "CUSTOMER":
                    raise _client_error("AccessDeniedException", "Cannot disable AWS key", "DisableKey")
                if meta["KeyState"] == "PendingDeletion":
                    raise _client_error("KMSInvalidStateException", "Pending deletion", "DisableKey")
                meta["KeyState"] = "Disabled"
                return {}

            def schedule_key_deletion(
                self, KeyId: str, PendingWindowInDays: int = 30
            ) -> dict[str, Any]:
                if KeyId in aws.fail_kms_schedule_keys:
                    raise _client_error("KMSInternalException", f"Injected KMS failure for {KeyId}", "ScheduleKeyDeletion")
                meta = aws.kms_keys.get(KeyId)
                if meta is None:
                    raise _client_error("NotFoundException", KeyId, "ScheduleKeyDeletion")
                if not (7 <= PendingWindowInDays <= 30):
                    raise _client_error("ValidationException", "PendingWindowInDays must be 7..30", "ScheduleKeyDeletion")
                if meta["KeyManager"] != "CUSTOMER":
                    raise _client_error("AccessDeniedException", "Cannot delete AWS key", "ScheduleKeyDeletion")
                del_date = aws.now + timedelta(days=PendingWindowInDays)
                meta["KeyState"] = "PendingDeletion"
                meta["DeletionDate"] = del_date
                meta["PendingWindowInDays"] = PendingWindowInDays
                return {
                    "KeyId": KeyId,
                    "DeletionDate": del_date,
                    "KeyState": "PendingDeletion",
                    "PendingWindowInDays": PendingWindowInDays,
                }

        return KMS()

    def _logs_client(self) -> Any:
        aws = self

        class Logs:
            def describe_log_groups(self, **kwargs: Any) -> dict[str, Any]:
                prefix = kwargs.get("logGroupNamePrefix", "")
                return {
                    "logGroups": [
                        {"logGroupName": g["logGroupName"], "arn": g["arn"]}
                        for g in aws.log_groups.values()
                        if not prefix or g["logGroupName"].startswith(prefix)
                    ]
                }

            def list_tags_for_resource(self, resourceArn: str) -> dict[str, Any]:
                for g in aws.log_groups.values():
                    if g["arn"].removesuffix(":*") == resourceArn:
                        return {"tags": dict(g.get("Tags", {}))}
                raise _client_error("ResourceNotFoundException", resourceArn, "ListTagsForResource")

            def delete_log_group(self, logGroupName: str) -> dict[str, Any]:
                if logGroupName not in aws.log_groups:
                    raise _client_error("ResourceNotFoundException", logGroupName, "DeleteLogGroup")
                del aws.log_groups[logGroupName]
                return {}

        return Logs()

    def _cognito_client(self) -> Any:
        aws = self

        class Cognito:
            def list_user_pools(self, MaxResults: int, **kwargs: Any) -> dict[str, Any]:
                if aws.deny_cognito_list:
                    raise _client_error("AccessDeniedException", "Denied", "ListUserPools")
                return {
                    "UserPools": [
                        {"Id": p["Id"], "Name": p["Name"]}
                        for p in aws.cognito_pools.values()
                    ]
                }

            def describe_user_pool(self, UserPoolId: str) -> dict[str, Any]:
                pool = aws.cognito_pools.get(UserPoolId)
                if pool is None:
                    raise _client_error("ResourceNotFoundException", UserPoolId, "DescribeUserPool")
                return {"UserPool": dict(pool)}

            def delete_user_pool_domain(self, Domain: str, UserPoolId: str) -> dict[str, Any]:
                pool = aws.cognito_pools.get(UserPoolId)
                if pool and pool.get("Domain") == Domain:
                    pool.pop("Domain", None)
                return {}

            def delete_user_pool(self, UserPoolId: str) -> dict[str, Any]:
                pool = aws.cognito_pools.get(UserPoolId)
                if pool and pool.get("Domain"):
                    raise _client_error(
                        "InvalidParameterException",
                        "User pool still has an associated domain",
                        "DeleteUserPool",
                    )
                aws.cognito_pools.pop(UserPoolId, None)
                return {}

        return Cognito()

    def _avp_client(self) -> Any:
        aws = self

        class AVP:
            def list_policy_stores(self, **kwargs: Any) -> dict[str, Any]:
                if aws.deny_avp_list:
                    raise _client_error("AccessDeniedException", "Denied", "ListPolicyStores")
                return {
                    "policyStores": [
                        {"policyStoreId": s["policyStoreId"], "arn": s["arn"]}
                        for s in aws.avp_stores.values()
                    ]
                }

            def list_tags_for_resource(self, resourceArn: str) -> dict[str, Any]:
                for s in aws.avp_stores.values():
                    if s["arn"] == resourceArn:
                        return {"tags": dict(s.get("tags", {}))}
                raise _client_error("ResourceNotFoundException", resourceArn, "ListTagsForResource")

            def delete_policy_store(self, policyStoreId: str) -> dict[str, Any]:
                aws.avp_stores.pop(policyStoreId, None)
                return {}

        return AVP()

    def client(self, service: str) -> Any:
        factories = {
            "sts": self._sts_client,
            "iam": self._iam_client,
            "cloudformation": self._cfn_client,
            "lambda": self._lambda_client,
            "scheduler": self._scheduler_client,
            "s3": self._s3_client,
            "ec2": self._ec2_client,
            "ecs": self._ecs_client,
            "ecr": self._ecr_client,
            "kms": self._kms_client,
            "logs": self._logs_client,
            "cognito-idp": self._cognito_client,
            "verifiedpermissions": self._avp_client,
        }
        return _ValidatingClientProxy(service, factories[service](), self)


class FakeSession(boto3.Session):
    """boto3.Session subclass backed entirely by offline FakeAWS."""

    def __init__(self, aws: FakeAWS, region_name: str = REGION) -> None:
        super().__init__(region_name=region_name)
        self._aws = aws

    def client(self, service_name: str, region_name: str | None = None, **kwargs: Any) -> Any:
        if region_name is not None and region_name != REGION:
            raise AssertionError(f"Unexpected client region {region_name!r}")
        return self._aws.client(service_name)


def _new_guard(aws: FakeAWS, run: str = TEST_RUN, account: str = TEST_ACCOUNT, **kwargs: Any) -> Guard:
    defaults: dict[str, Any] = {
        "poll_interval_seconds": 0.0,
        "wait_timeout_seconds": 5.0,
        "rehearsal_delay_seconds": 60,
        "clock": lambda: aws.now,
        "sleep": lambda _: None,
    }
    defaults.update(kwargs)
    return Guard(aws.make_session(REGION), run, account, **defaults)


def _seed_unowned_resources(aws: FakeAWS) -> dict[str, str]:
    """Seed unrelated, other-run, and name-only resources that cleanup must never touch."""
    other_bucket = f"{OTHER_RUN}-{TEST_ACCOUNT}-work"
    aws.buckets[other_bucket] = {
        "Name": other_bucket,
        "Owner": TEST_ACCOUNT,
        "PublicAccessBlock": {},
        "Versioning": "Suspended",
        "Tags": [{"Key": RUN_TAG_KEY, "Value": OTHER_RUN}],
        "Versions": [{"Key": "keep.txt", "VersionId": "v1", "Body": b"keep"}],
        "DeleteMarkers": [],
        "Uploads": [],
    }
    untagged_run_prefix_bucket = f"{TEST_RUN}-unowned"
    aws.buckets[untagged_run_prefix_bucket] = {
        "Name": untagged_run_prefix_bucket,
        "Owner": TEST_ACCOUNT,
        "PublicAccessBlock": {},
        "Versioning": "Suspended",
        "Tags": [],
        "Versions": [{"Key": "untouched.txt", "VersionId": "null", "Body": b"keep"}],
        "DeleteMarkers": [],
        "Uploads": [],
    }
    other_inst = "i-other0001"
    aws.instances[other_inst] = {
        "InstanceId": other_inst,
        "State": {"Name": "running"},
        "Tags": [
            {"Key": RUN_TAG_KEY, "Value": OTHER_RUN},
            {"Key": "Name", "Value": f"{OTHER_RUN}-direct-0"},
        ],
    }
    untagged_inst = "i-untagged01"
    aws.instances[untagged_inst] = {
        "InstanceId": untagged_inst,
        "State": {"Name": "running"},
        "Tags": [{"Key": "Name", "Value": f"{TEST_RUN}-unowned-ec2"}],
    }
    aws_managed_key = "key-aws-s3"
    aws.kms_keys[aws_managed_key] = {
        "KeyId": aws_managed_key,
        "Arn": f"arn:aws:kms:{REGION}:{TEST_ACCOUNT}:key/{aws_managed_key}",
        "KeyManager": "AWS",
        "KeyState": "Enabled",
        "Tags": [],
    }
    other_key = "key-other-run"
    aws.kms_keys[other_key] = {
        "KeyId": other_key,
        "Arn": f"arn:aws:kms:{REGION}:{TEST_ACCOUNT}:key/{other_key}",
        "KeyManager": "CUSTOMER",
        "KeyState": "Enabled",
        "Tags": [{"TagKey": RUN_TAG_KEY, "TagValue": OTHER_RUN}],
    }
    restricted_key = "key-restricted"
    aws.kms_keys[restricted_key] = {
        "KeyId": restricted_key,
        "Arn": f"arn:aws:kms:{REGION}:{TEST_ACCOUNT}:key/{restricted_key}",
        "KeyManager": "CUSTOMER",
        "KeyState": "Enabled",
        "DenyTagRead": True,
        "Tags": [],
    }
    other_stack = f"{OTHER_RUN}-identity"
    aws.stacks[other_stack] = {
        "StackName": other_stack,
        "StackStatus": "CREATE_COMPLETE",
        "Tags": [{"Key": RUN_TAG_KEY, "Value": OTHER_RUN}],
        "Outputs": [],
    }
    other_repo = f"{OTHER_RUN}-guest"
    aws.ecr_repos[other_repo] = {
        "repositoryName": other_repo,
        "repositoryArn": f"arn:aws:ecr:{REGION}:{TEST_ACCOUNT}:repository/{other_repo}",
        "tags": [{"Key": RUN_TAG_KEY, "Value": OTHER_RUN}],
        "images": [{"imageDigest": "sha256:other"}],
    }
    other_cluster = OTHER_RUN
    aws.ecs_clusters[other_cluster] = {
        "clusterName": other_cluster,
        "clusterArn": f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:cluster/{other_cluster}",
        "status": "ACTIVE",
        "tags": [{"key": RUN_TAG_KEY, "value": OTHER_RUN}],
    }
    return {
        "other_bucket": other_bucket,
        "untagged_bucket": untagged_run_prefix_bucket,
        "other_inst": other_inst,
        "untagged_inst": untagged_inst,
        "aws_managed_key": aws_managed_key,
        "other_key": other_key,
        "restricted_key": restricted_key,
        "other_stack": other_stack,
        "other_repo": other_repo,
        "other_cluster": other_cluster,
    }


def _assert_unowned_intact(test: unittest.TestCase, aws: FakeAWS, seeded: dict[str, str]) -> None:
    test.assertIn(seeded["other_bucket"], aws.buckets)
    test.assertEqual(len(aws.buckets[seeded["other_bucket"]]["Versions"]), 1)
    test.assertIn(seeded["untagged_bucket"], aws.buckets)
    test.assertEqual(len(aws.buckets[seeded["untagged_bucket"]]["Versions"]), 1)
    test.assertEqual(aws.instances[seeded["other_inst"]]["State"]["Name"], "running")
    test.assertEqual(aws.instances[seeded["untagged_inst"]]["State"]["Name"], "running")
    test.assertNotIn(seeded["other_inst"], aws.terminated_ec2_ids)
    test.assertNotIn(seeded["untagged_inst"], aws.terminated_ec2_ids)
    test.assertEqual(aws.kms_keys[seeded["aws_managed_key"]]["KeyState"], "Enabled")
    test.assertEqual(aws.kms_keys[seeded["other_key"]]["KeyState"], "Enabled")
    test.assertEqual(aws.kms_keys[seeded["restricted_key"]]["KeyState"], "Enabled")
    test.assertIn(seeded["other_stack"], aws.stacks)
    test.assertIn(seeded["other_repo"], aws.ecr_repos)
    test.assertEqual(len(aws.ecr_repos[seeded["other_repo"]]["images"]), 1)
    test.assertIn(seeded["other_cluster"], aws.ecs_clusters)
    test.assertIn("AWSServiceRoleForECS", aws.iam_roles)


class GuardTests(unittest.TestCase):
    def test_boundary_validation_and_sts_account_comparison(self) -> None:
        aws = FakeAWS(account=TEST_ACCOUNT)

        with self.assertRaises(GuardError):
            Guard(object(), TEST_RUN, TEST_ACCOUNT)  # type: ignore[arg-type]
        with self.assertRaises(AccountVerificationError):
            Guard(aws.make_session("us-west-2"), TEST_RUN, TEST_ACCOUNT)
        for bad_run in (
            "rzm-0123456789AB",
            "rzm-0123456789a",
            "rzm-0123456789abc",
            "other-0123456789ab",
            "rzm-0123456789ag",
            "rzm-0123456789ab\n",
        ):
            with self.assertRaises(GuardError):
                _new_guard(aws, run=bad_run)
        for bad_acct in ("11112222333", "1111222233334", "11112222333a"):
            with self.assertRaises(GuardError):
                _new_guard(aws, account=bad_acct)
        with self.assertRaises(GuardError):
            _new_guard(aws, ttl_seconds=MAX_TTL_SECONDS + 1)
        with self.assertRaises(GuardError):
            _new_guard(aws, ttl_seconds=30)
        with self.assertRaises(GuardError):
            _new_guard(aws, availability_zone="us-west-2a")

        with self.assertRaises(AccountVerificationError):
            _new_guard(aws, account=OTHER_ACCOUNT)
        mutating_calls = [
            call for call in aws.call_log if call[0] != "sts"
        ]
        self.assertEqual(mutating_calls, [])

        guard = _new_guard(aws)
        self.assertEqual(guard.caller.account, TEST_ACCOUNT)
        self.assertEqual(guard.region, REGION)

        aws.account = OTHER_ACCOUNT
        with self.assertRaises(AccountVerificationError):
            guard.close()

    def test_templates_enforce_least_privilege_and_network_contract(self) -> None:
        guard_tpl = json.loads((ASSETS_DIR / "guard_stack.json").read_text(encoding="utf-8"))
        net_tpl = json.loads((ASSETS_DIR / "network_stack.json").read_text(encoding="utf-8"))
        reh_tpl = json.loads((ASSETS_DIR / "rehearsal_stack.json").read_text(encoding="utf-8"))

        for tpl in (guard_tpl, net_tpl, reh_tpl):
            self.assertEqual(tpl["Parameters"]["RunId"]["AllowedPattern"], r"^rzm-[0-9a-f]{12}$")

        boundary_stmts = guard_tpl["Resources"]["GuardPermissionsBoundary"]["Properties"][
            "PolicyDocument"
        ]["Statement"]
        deny_stmt = next(s for s in boundary_stmts if s["Sid"] == "DenyAccountAndSharedChanges")
        self.assertEqual(deny_stmt["Effect"], "Deny")
        for forbidden in (
            "iam:CreateServiceLinkedRole",
            "iam:DeleteServiceLinkedRole",
            "organizations:*",
            "account:*",
            "budgets:*",
            "s3:PutAccountPublicAccessBlock",
        ):
            self.assertIn(forbidden, deny_stmt["Action"])

        term_stmt = next(s for s in boundary_stmts if s["Sid"] == "AllowScopedDirectEc2Terminate")
        self.assertEqual(term_stmt["Condition"]["StringEquals"]["ec2:ResourceTag/RunId"], {"Ref": "RunId"})
        self.assertEqual(term_stmt["Condition"]["Null"]["ec2:ResourceTag/aws:ecs:clusterName"], "true")
        self.assertEqual(term_stmt["Condition"]["Null"]["ec2:ResourceTag/AmazonECSManaged"], "true")

        for role_key in ("CleanupLambdaRole", "SchedulerExecutionRole"):
            props = guard_tpl["Resources"][role_key]["Properties"]
            self.assertEqual(props["PermissionsBoundary"], {"Ref": "GuardPermissionsBoundary"})
            trust_cond = props["AssumeRolePolicyDocument"]["Statement"][0]["Condition"]
            self.assertEqual(trust_cond["StringEquals"]["aws:SourceAccount"], {"Ref": "AWS::AccountId"})

        # G01: SchedulerExecutionRole trusts exact default schedule-group ARN (not schedule ARN)
        # and both role policy and permissions boundary restrict lambda:InvokeFunction to the run cleanup Lambda.
        sched_trust = guard_tpl["Resources"]["SchedulerExecutionRole"]["Properties"][
            "AssumeRolePolicyDocument"
        ]["Statement"][0]
        self.assertNotIn("ArnLike", sched_trust["Condition"])
        self.assertEqual(
            sched_trust["Condition"]["StringEquals"]["aws:SourceArn"],
            {"Fn::Sub": "arn:aws:scheduler:us-east-1:${AWS::AccountId}:schedule-group/default"},
        )
        self.assertEqual(
            guard_tpl["Resources"]["SchedulerExecutionRole"].get("DependsOn"),
            "CleanupLambdaRole",
        )
        self.assertEqual(
            guard_tpl["Resources"]["CleanupLogGroup"].get("DependsOn"),
            "CleanupLambdaRole",
        )

        sched_policy = guard_tpl["Resources"]["SchedulerExecutionRole"]["Properties"]["Policies"][0][
            "PolicyDocument"
        ]["Statement"]
        self.assertEqual(len(sched_policy), 1)
        self.assertEqual(sched_policy[0]["Action"], ["lambda:InvokeFunction"])
        self.assertEqual(
            sched_policy[0]["Resource"],
            {"Fn::Sub": "arn:aws:lambda:us-east-1:${AWS::AccountId}:function:${RunId}-expiry-cleanup"},
        )
        self.assertEqual(
            sched_policy[0]["Condition"]["StringEquals"]["aws:RequestedRegion"],
            "us-east-1",
        )
        self.assertEqual(
            sched_policy[0]["Condition"]["StringEquals"]["aws:ResourceTag/RunId"],
            {"Ref": "RunId"},
        )

        boundary_invoke_stmts = [
            s
            for s in boundary_stmts
            if s["Effect"] == "Allow"
            and (
                s["Action"] == "lambda:InvokeFunction"
                or (isinstance(s["Action"], list) and "lambda:InvokeFunction" in s["Action"])
            )
        ]
        self.assertEqual(len(boundary_invoke_stmts), 1)
        self.assertEqual(
            boundary_invoke_stmts[0]["Resource"],
            {"Fn::Sub": "arn:aws:lambda:us-east-1:${AWS::AccountId}:function:${RunId}-expiry-cleanup"},
        )
        self.assertEqual(
            boundary_invoke_stmts[0]["Condition"]["StringEquals"]["aws:ResourceTag/RunId"],
            {"Ref": "RunId"},
        )

        # G02: kms:DeleteAlias allowed on BOTH run-prefixed alias AND run-tagged target key in policy AND boundary.
        cleanup_stmts = guard_tpl["Resources"]["CleanupLambdaRole"]["Properties"]["Policies"][0][
            "PolicyDocument"
        ]["Statement"]
        for label, stmts in (("boundary", boundary_stmts), ("cleanup_role", cleanup_stmts)):
            has_alias_delete = False
            has_tagged_key_delete = False
            for s in stmts:
                if s["Effect"] != "Allow":
                    continue
                actions = [s["Action"]] if isinstance(s["Action"], str) else list(s["Action"])
                if "kms:DeleteAlias" not in actions:
                    continue
                resources = [s["Resource"]] if isinstance(s["Resource"], (str, dict)) else list(s["Resource"])
                if {"Fn::Sub": "arn:aws:kms:us-east-1:${AWS::AccountId}:alias/${RunId}*"} in resources:
                    has_alias_delete = True
                if (
                    {"Fn::Sub": "arn:aws:kms:us-east-1:${AWS::AccountId}:key/*"} in resources
                    and s.get("Condition", {}).get("StringEquals", {}).get("aws:ResourceTag/RunId")
                    == {"Ref": "RunId"}
                ):
                    has_tagged_key_delete = True
            self.assertTrue(has_alias_delete, f"{label} missing kms:DeleteAlias on run-prefixed alias")
            self.assertTrue(has_tagged_key_delete, f"{label} missing kms:DeleteAlias on run-tagged key")

        # G05: no account-wide lambda:GetFunction/lambda:Get*/scheduler:Get*; run-scoped AVP DeleteIdentitySource.
        for label, stmts in (("boundary", boundary_stmts), ("cleanup_role", cleanup_stmts)):
            for s in stmts:
                if s["Effect"] != "Allow":
                    continue
                actions = [s["Action"]] if isinstance(s["Action"], str) else list(s["Action"])
                self.assertNotIn("s3:GetObject", actions, f"{label} must never grant s3:GetObject")
                if s["Resource"] == "*":
                    for forbidden_wide in (
                        "lambda:Get*",
                        "lambda:GetFunction",
                        "lambda:GetFunctionConfiguration",
                        "lambda:List*",
                        "lambda:ListTags",
                        "scheduler:Get*",
                        "scheduler:GetSchedule",
                    ):
                        self.assertNotIn(
                            forbidden_wide,
                            actions,
                            f"{label} grants account-wide {forbidden_wide}",
                        )
            has_avp_delete_id_src = any(
                s["Effect"] == "Allow"
                and "verifiedpermissions:DeleteIdentitySource"
                in ([s["Action"]] if isinstance(s["Action"], str) else s["Action"])
                and {"Fn::Sub": "arn:aws:verifiedpermissions::${AWS::AccountId}:policy-store/*"}
                in ([s["Resource"]] if isinstance(s["Resource"], (str, dict)) else s["Resource"])
                and s.get("Condition", {}).get("StringEquals", {}).get("aws:ResourceTag/RunId")
                == {"Ref": "RunId"}
                for s in stmts
            )
            self.assertTrue(
                has_avp_delete_id_src,
                f"{label} missing run-scoped verifiedpermissions:DeleteIdentitySource",
            )
            has_run_scoped_s3_get_policy = any(
                s["Effect"] == "Allow"
                and "s3:GetBucketPolicy"
                in ([s["Action"]] if isinstance(s["Action"], str) else s["Action"])
                and {"Fn::Sub": "arn:aws:s3:::${RunId}*"}
                in ([s["Resource"]] if isinstance(s["Resource"], (str, dict)) else s["Resource"])
                for s in stmts
            )
            self.assertTrue(
                has_run_scoped_s3_get_policy,
                f"{label} missing run-scoped s3:GetBucketPolicy",
            )
            has_run_scoped_lambda_get = any(
                s["Effect"] == "Allow"
                and "lambda:GetFunction"
                in ([s["Action"]] if isinstance(s["Action"], str) else s["Action"])
                and {"Fn::Sub": "arn:aws:lambda:us-east-1:${AWS::AccountId}:function:${RunId}-*"}
                in ([s["Resource"]] if isinstance(s["Resource"], (str, dict)) else s["Resource"])
                for s in stmts
            )
            self.assertTrue(
                has_run_scoped_lambda_get,
                f"{label} missing run-scoped lambda:GetFunction for CFN stack delete",
            )

        cleanup_discovery_actions = next(
            s["Action"] for s in cleanup_stmts if s["Sid"] == "AllowReadOnlyDiscovery"
        )
        for required_cfn_read in (
            "verifiedpermissions:GetIdentitySource",
            "verifiedpermissions:ListIdentitySources",
            "ec2:DescribeVpcAttribute",
            "ec2:DescribeSecurityGroupRules",
            "ec2:DescribeLaunchTemplateVersions",
        ):
            self.assertIn(required_cfn_read, cleanup_discovery_actions)

        def resolve_cfn(obj: Any) -> Any:
            if isinstance(obj, dict):
                if list(obj.keys()) == ["Ref"]:
                    return {"RunId": TEST_RUN, "AWS::AccountId": TEST_ACCOUNT}.get(
                        obj["Ref"], obj["Ref"]
                    )
                if list(obj.keys()) == ["Fn::Sub"]:
                    return (
                        obj["Fn::Sub"]
                        .replace("${RunId}", TEST_RUN)
                        .replace("${AWS::AccountId}", TEST_ACCOUNT)
                    )
                return {k: resolve_cfn(v) for k, v in obj.items()}
            if isinstance(obj, list):
                return [resolve_cfn(v) for v in obj]
            return obj

        for tpl_path in sorted(ASSETS_DIR.glob("*.json")):
            self.assertLessEqual(len(tpl_path.read_bytes()), 51200, tpl_path.name)
        boundary_doc = resolve_cfn(
            guard_tpl["Resources"]["GuardPermissionsBoundary"]["Properties"]["PolicyDocument"]
        )
        self.assertLessEqual(len(json.dumps(boundary_doc, separators=(",", ":"))), 6144)
        for role_key in ("CleanupLambdaRole", "SchedulerExecutionRole"):
            inline_doc = resolve_cfn(
                guard_tpl["Resources"][role_key]["Properties"]["Policies"][0]["PolicyDocument"]
            )
            self.assertLessEqual(len(json.dumps(inline_doc, separators=(",", ":"))), 10240)

        eni_keys = [k for k in net_tpl["Resources"] if k.startswith("HostReserveEni")]
        self.assertEqual(len(eni_keys), HOST_SUBNET_RESERVED_IPS)
        self.assertEqual(
            net_tpl["Resources"]["HostSubnet"]["Properties"]["CidrBlock"], "10.99.0.0/28"
        )
        self.assertEqual(
            net_tpl["Resources"]["SecurityGroup"]["Properties"]["SecurityGroupIngress"], []
        )
        self.assertEqual(
            net_tpl["Resources"]["S3GatewayEndpoint"]["Properties"]["VpcEndpointType"], "Gateway"
        )

    def test_verify_service_linked_roles_is_read_only(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        roles = guard.verify_service_linked_roles()
        self.assertIn("AWSServiceRoleForECS", roles)

        del aws.iam_roles["AWSServiceRoleForECS"]
        with self.assertRaises(PrerequisiteError):
            guard.verify_service_linked_roles()
        self.assertNotIn("AWSServiceRoleForECS", aws.iam_roles)
        iam_ops = [op for svc, op, _ in aws.call_log if svc == "iam"]
        self.assertTrue(all(op == "get_role" for op in iam_ops))

    def test_install_retries_role_propagation_and_is_idempotent(self) -> None:
        aws = FakeAWS()
        aws.role_propagation_failures_remaining = 2
        guard = _new_guard(aws)

        with self.assertRaises(GuardStateError):
            guard.create()
        with self.assertRaises(GuardStateError):
            guard.rehearse()

        info1 = guard.install()
        self.assertEqual(info1.stack_name, f"{TEST_RUN}-guard")
        self.assertEqual(info1.lambda_name, f"{TEST_RUN}-expiry-cleanup")
        self.assertEqual(info1.schedule_name, f"{TEST_RUN}-expiry-cleanup")
        self.assertEqual(info1.schedule_expression, "rate(20 minutes)")
        self.assertEqual(aws.schedules[info1.schedule_name]["StartDate"], FIXED_NOW + timedelta(seconds=MAX_TTL_SECONDS))
        self.assertEqual(info1.deadline_utc, "2026-12-16T23:30:00Z")

        info2 = guard.install()
        self.assertEqual(info2.lambda_arn, info1.lambda_arn)
        self.assertEqual(info2.schedule_name, info1.schedule_name)

        self.assertEqual(package_cleanup_lambda(), package_cleanup_lambda())

        with self.assertRaises(GuardError):
            guard.install(deadline=FIXED_NOW + timedelta(seconds=MAX_TTL_SECONDS + 1))
        with self.assertRaises(GuardError):
            guard.install(deadline=FIXED_NOW - timedelta(seconds=1))

    def test_rehearse_proves_independent_lambda_partial_cleanup_and_keeps_guard_armed(
        self,
    ) -> None:
        aws = FakeAWS()
        unowned = _seed_unowned_resources(aws)
        guard = _new_guard(aws)
        guard.install()

        report = guard.rehearse()
        self.assertTrue(aws.deployed_ec2_discovery)
        self.assertTrue(all(aws.deployed_ec2_discovery))
        self.assertTrue(report.guard_still_armed)
        self.assertTrue(report.repeat_cleanup.is_clean)
        self.assertEqual(report.repeat_cleanup.residual, ())
        self.assertEqual(len(report.pending_deletions), 1)
        pending_key = report.pending_deletions[0]
        self.assertEqual(pending_key.identifier, report.rehearsal_key_id)
        self.assertEqual(pending_key.state, "PendingDeletion")
        self.assertEqual(pending_key.deletion_date, "2026-12-23T21:30:00Z")

        self.assertIn(f"{TEST_RUN}-guard", aws.stacks)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws.lambdas)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws.schedules)
        self.assertNotIn(f"{TEST_RUN}-rehearsal", aws.stacks)
        self.assertNotIn(f"{TEST_RUN}-{TEST_ACCOUNT}-rehearsal", aws.buckets)
        self.assertNotIn(f"{TEST_RUN}-expiry-rehearsal", aws.schedules)
        _assert_unowned_intact(self, aws, unowned)

    def test_rehearse_fails_and_cleans_up_if_independent_lambda_never_runs(self) -> None:
        aws = FakeAWS()
        aws.auto_fire_rehearsal_schedule = False
        guard = _new_guard(aws)
        guard.install()

        with self.assertRaises(RehearsalError):
            guard.rehearse(timeout_seconds=1.0)

        inv = guard.inventory(exclude_guard=True)
        self.assertTrue(inv.is_clean)
        self.assertEqual(len(inv.pending_deletions), 1)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws.lambdas)

    def test_create_enforces_aws01_bucket_and_no_inbound_invariants(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()

        created = guard.create()
        self.assertEqual(guard.bucket, f"{TEST_RUN}-{TEST_ACCOUNT}-work")
        self.assertEqual(created.bucket, guard.bucket)
        self.assertEqual(tuple(guard.network.keys()), NETWORK_KEYS)
        self.assertEqual(created.network, guard.network)
        self.assertIsNotNone(guard.network_details)
        assert guard.network_details is not None
        self.assertEqual(len(guard.network_details.reserved_eni_ids), HOST_SUBNET_RESERVED_IPS)
        self.assertEqual(guard.network_details.host_subnet_free_ips, HOST_SUBNET_FREE_IPS)
        self.assertNotEqual(guard.network["HostSubnet"], guard.network["TaskSubnet"])

        created2 = guard.create()
        self.assertEqual(created2.network, created.network)

        with self.assertRaises(GuardStateError):
            guard.rehearse()

        removed_eni = aws.enis.pop(guard.network_details.reserved_eni_ids[0])
        with self.assertRaises(NetworkInvariantError):
            guard.create()
        aws.enis[removed_eni["NetworkInterfaceId"]] = removed_eni

        sg = aws.security_groups[guard.network["SecurityGroup"]]
        sg["IpPermissions"] = [{"IpProtocol": "tcp", "FromPort": 443, "ToPort": 443}]
        with self.assertRaises(NetworkInvariantError):
            guard.create()
        sg["IpPermissions"] = []

        extra_sub = aws.next_id("subnet")
        aws.subnets[extra_sub] = {
            "SubnetId": extra_sub,
            "VpcId": guard.network["VpcId"],
            "CidrBlock": "10.99.3.0/28",
            "AvailabilityZone": "us-east-1b",
            "MapPublicIpOnLaunch": False,
            "AssignIpv6AddressOnCreation": False,
            "Ipv6CidrBlockAssociationSet": [],
            "State": "available",
            "Tags": [],
        }
        with self.assertRaises(NetworkInvariantError):
            guard.create()
        del aws.subnets[extra_sub]

        aws.buckets[guard.bucket]["PublicAccessBlock"]["RestrictPublicBuckets"] = False
        with self.assertRaises(NetworkInvariantError):
            guard.create()
        aws.buckets[guard.bucket]["PublicAccessBlock"]["RestrictPublicBuckets"] = True

    def test_full_multi_worker_dependency_ordered_close_and_idempotency(self) -> None:
        aws = FakeAWS()
        unowned = _seed_unowned_resources(aws)
        guard = _new_guard(aws)
        guard.install()
        guard.create()
        assert guard.bucket is not None

        s3 = aws.make_session().client("s3")
        s3.put_object(Bucket=guard.bucket, Key="mailbox/req-1", Body=b"cipher-1")
        s3.put_object(Bucket=guard.bucket, Key="mailbox/req-1", Body=b"cipher-2")
        s3.put_object(Bucket=guard.bucket, Key="mailbox/old", Body=b"gone")
        s3.delete_object(Bucket=guard.bucket, Key="mailbox/old")
        s3.create_multipart_upload(Bucket=guard.bucket, Key="mailbox/part")

        for suffix in ("issuer", "managed", "direct", "identity"):
            sname = f"{TEST_RUN}-{suffix}"
            aws.stacks[sname] = {
                "StackName": sname,
                "StackStatus": "CREATE_COMPLETE",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
                "Outputs": [],
            }
            aws.stack_resources[sname] = {}

        aws.ecs_clusters[TEST_RUN] = {
            "clusterName": TEST_RUN,
            "clusterArn": f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:cluster/{TEST_RUN}",
            "status": "ACTIVE",
            "capacityProviders": [f"{TEST_RUN}-cp"],
            "defaultCapacityProviderStrategy": [{"capacityProvider": f"{TEST_RUN}-cp", "weight": 1}],
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        svc_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:service/{TEST_RUN}/{TEST_RUN}-pause"
        aws.ecs_services[(TEST_RUN, svc_arn)] = {
            "serviceArn": svc_arn,
            "desiredCount": 1,
        }
        task_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task/{TEST_RUN}/task-1"
        aws.ecs_tasks[(TEST_RUN, task_arn)] = {
            "taskArn": task_arn,
            "lastStatus": "RUNNING",
        }
        ci_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:container-instance/{TEST_RUN}/ci-1"
        managed_ec2 = "i-ecsmanaged1"
        aws.ecs_container_instances[(TEST_RUN, ci_arn)] = {
            "containerInstanceArn": ci_arn,
            "ec2InstanceId": managed_ec2,
            "status": "ACTIVE",
        }
        aws.instances[managed_ec2] = {
            "InstanceId": managed_ec2,
            "State": {"Name": "running"},
            "Tags": [
                {"Key": RUN_TAG_KEY, "Value": TEST_RUN},
                {"Key": "Name", "Value": f"{TEST_RUN}-managed-host-0"},
                {"Key": "aws:ecs:clusterName", "Value": TEST_RUN},
                {"Key": "AmazonECSManaged", "Value": "true"},
            ],
        }
        aws.ecs_capacity_providers[f"{TEST_RUN}-cp"] = {
            "name": f"{TEST_RUN}-cp",
            "cluster": TEST_RUN,
            "type": "MANAGED_INSTANCES",
            "managedInstancesProvider": {"instanceLaunchTemplate": {}},
            "status": "ACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        td_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}-reader:1"
        aws.ecs_task_definitions[td_arn] = {
            "family": f"{TEST_RUN}-reader",
            "status": "ACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        aws.stack_resources[f"{TEST_RUN}-managed"] = {"ecs_clusters": [TEST_RUN]}

        direct_ec2 = "i-direct0001"
        aws.instances[direct_ec2] = {
            "InstanceId": direct_ec2,
            "State": {"Name": "running"},
            "Tags": [
                {"Key": RUN_TAG_KEY, "Value": TEST_RUN},
                {"Key": "Name", "Value": f"{TEST_RUN}-direct-0"},
            ],
        }

        repo_name = f"{TEST_RUN}-guest"
        aws.ecr_repos[repo_name] = {
            "repositoryName": repo_name,
            "repositoryArn": f"arn:aws:ecr:{REGION}:{TEST_ACCOUNT}:repository/{repo_name}",
            "tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "images": [
                {"imageDigest": "sha256:aaa111"},
                {"imageDigest": "sha256:bbb222"},
            ],
        }

        kms = aws.make_session().client("kms")
        vault_key_id = kms.create_key(
            Description=f"Vault key for {TEST_RUN}",
            Tags=[{"TagKey": RUN_TAG_KEY, "TagValue": TEST_RUN}],
        )["KeyMetadata"]["KeyId"]
        kms.create_alias(AliasName=f"alias/{TEST_RUN}-vault-a", TargetKeyId=vault_key_id)

        auth_fn = f"{TEST_RUN}-authorizer"
        aws.lambdas[auth_fn] = {
            "FunctionName": auth_fn,
            "FunctionArn": f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:{auth_fn}",
            "Role": f"arn:aws:iam::{TEST_ACCOUNT}:role/{TEST_RUN}-authorizer-role",
            "Tags": {RUN_TAG_KEY: TEST_RUN},
            "State": "Active",
            "ZipFile": b"",
            "Environment": {"Variables": {}},
        }
        aws.log_groups[f"/ecs/{TEST_RUN}"] = {
            "logGroupName": f"/ecs/{TEST_RUN}",
            "arn": f"arn:aws:logs:{REGION}:{TEST_ACCOUNT}:log-group:/ecs/{TEST_RUN}:*",
            "Tags": {RUN_TAG_KEY: TEST_RUN},
        }
        aws.cognito_pools["us-east-1_runpool"] = {
            "Id": "us-east-1_runpool",
            "Name": f"{TEST_RUN}-users",
            "UserPoolTags": {RUN_TAG_KEY: TEST_RUN},
        }
        aws.avp_stores["ps-run1"] = {
            "policyStoreId": "ps-run1",
            "arn": f"arn:aws:verifiedpermissions::{TEST_ACCOUNT}:policy-store/ps-run1",
            "tags": {RUN_TAG_KEY: TEST_RUN},
        }

        aws.call_log.clear()
        fresh_guard = _new_guard(aws)
        report = fresh_guard.close()

        self.assertTrue(report.is_clean)
        self.assertTrue(report.guard_removed)
        self.assertEqual(report.residual, ())
        self.assertEqual(len(report.pending_deletions), 1)
        self.assertEqual(report.pending_deletions[0].identifier, vault_key_id)
        self.assertEqual(report.pending_deletions[0].state, "PendingDeletion")
        self.assertEqual(
            report.pending_deletions[0].deletion_date, "2026-12-23T21:30:00Z"
        )
        self.assertEqual(aws.kms_keys[vault_key_id]["PendingWindowInDays"], KMS_PENDING_WINDOW_DAYS)

        self.assertEqual(aws.instances[direct_ec2]["State"]["Name"], "terminated")
        self.assertEqual(aws.instances[managed_ec2]["State"]["Name"], "terminated")
        self.assertIn(direct_ec2, aws.terminated_ec2_ids)
        self.assertNotIn(managed_ec2, aws.terminated_ec2_ids)

        def idx_of(prefix: str) -> int:
            for i, act in enumerate(report.actions):
                if act.startswith(prefix):
                    return i
            raise AssertionError(f"Missing action starting with {prefix!r}")

        self.assertLess(idx_of("ecs:stop_task"), idx_of("ecs:delete_service"))
        self.assertLess(idx_of("ecs:delete_service"), idx_of("ecs:delete_capacity_provider"))
        self.assertLess(idx_of("ecs:delete_capacity_provider"), idx_of("ecs:delete_cluster"))
        self.assertLess(idx_of("ecs:delete_cluster"), idx_of(f"cloudformation:delete_stack {TEST_RUN}-managed"))
        self.assertLess(
            idx_of(f"cloudformation:delete_stack {TEST_RUN}-managed"),
            idx_of(f"cloudformation:delete_stack {TEST_RUN}-identity"),
        )
        self.assertLess(
            idx_of(f"cloudformation:delete_stack {TEST_RUN}-identity"),
            idx_of(f"cloudformation:delete_stack {TEST_RUN}-network"),
        )
        self.assertLess(
            idx_of(f"cloudformation:delete_stack {TEST_RUN}-network"),
            idx_of(f"scheduler:delete_schedule {TEST_RUN}-expiry-cleanup"),
        )
        self.assertLess(
            idx_of(f"cloudformation:delete_stack {TEST_RUN}-network"),
            idx_of(f"cloudformation:delete_stack {TEST_RUN}-guard"),
        )

        _assert_unowned_intact(self, aws, unowned)

        repeat = fresh_guard.close()
        self.assertTrue(repeat.is_clean)
        self.assertEqual(repeat.residual, ())
        self.assertEqual(len(repeat.pending_deletions), 1)
        self.assertEqual(repeat.pending_deletions[0].identifier, vault_key_id)

    def test_interrupted_partial_creation_cleanup_and_retry(self) -> None:
        aws = FakeAWS()
        unowned = _seed_unowned_resources(aws)
        guard = _new_guard(aws)
        guard.install()

        aws.stacks[f"{TEST_RUN}-network"] = {
            "StackName": f"{TEST_RUN}-network",
            "StackStatus": "ROLLBACK_COMPLETE",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "Outputs": [],
        }
        aws.stacks[f"{TEST_RUN}-direct"] = {
            "StackName": f"{TEST_RUN}-direct",
            "StackStatus": "CREATE_FAILED",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "Outputs": [],
        }
        aws.fail_delete_stack_once.add(f"{TEST_RUN}-direct")
        vpc_id = aws.next_id("vpc")
        aws.vpcs[vpc_id] = {
            "VpcId": vpc_id,
            "CidrBlock": "10.99.0.0/22",
            "State": "available",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}, {"Key": "Name", "Value": f"{TEST_RUN}-vpc"}],
        }
        sub_id = aws.next_id("subnet")
        aws.subnets[sub_id] = {
            "SubnetId": sub_id,
            "VpcId": vpc_id,
            "CidrBlock": "10.99.0.0/28",
            "AvailabilityZone": "us-east-1a",
            "MapPublicIpOnLaunch": False,
            "AssignIpv6AddressOnCreation": False,
            "Ipv6CidrBlockAssociationSet": [],
            "State": "available",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}, {"Key": "Name", "Value": f"{TEST_RUN}-host-subnet"}],
        }
        eni_id = aws.next_id("eni")
        aws.enis[eni_id] = {
            "NetworkInterfaceId": eni_id,
            "SubnetId": sub_id,
            "VpcId": vpc_id,
            "Status": "available",
            "TagSet": [
                {"Key": RUN_TAG_KEY, "Value": TEST_RUN},
                {"Key": "Name", "Value": f"{TEST_RUN}-host-ip-reserve-0"},
                {"Key": "Purpose", "Value": "host-subnet-ip-reservation"},
            ],
        }
        igw_id = aws.next_id("igw")
        aws.igws[igw_id] = {
            "InternetGatewayId": igw_id,
            "Attachments": [{"VpcId": vpc_id, "State": "available"}],
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}, {"Key": "Name", "Value": f"{TEST_RUN}-igw"}],
        }
        eip_id = aws.next_id("eipalloc")
        aws.eips[eip_id] = {
            "AllocationId": eip_id,
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}, {"Key": "Name", "Value": f"{TEST_RUN}-nat-eip"}],
        }
        nat_id = aws.next_id("nat")
        aws.nat_gateways[nat_id] = {
            "NatGatewayId": nat_id,
            "VpcId": vpc_id,
            "SubnetId": sub_id,
            "AllocationId": eip_id,
            "State": "available",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}, {"Key": "Name", "Value": f"{TEST_RUN}-nat-gw"}],
        }

        report = _new_guard(aws).close()
        self.assertTrue(report.is_clean)
        self.assertEqual(report.residual, ())
        self.assertEqual(aws.vpcs, {})
        self.assertEqual(aws.subnets, {})
        self.assertEqual(aws.enis, {})
        self.assertEqual(aws.eips, {})
        self.assertEqual(aws.igws, {})
        _assert_unowned_intact(self, aws, unowned)

    def _seed_managed_cleanup(self, aws: FakeAWS) -> tuple[str, str]:
        stack = f"{TEST_RUN}-managed"
        aws.stacks[stack] = {
            "StackName": stack, "StackStatus": "CREATE_COMPLETE",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}], "Outputs": [],
        }
        aws.stack_resources[stack] = {}
        infra = f"{TEST_RUN}-ecs-infra-role"
        aws.iam_roles[infra] = {
            "RoleName": infra, "Arn": f"arn:aws:iam::{TEST_ACCOUNT}:role/{infra}",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
        }
        aws.ecs_clusters[TEST_RUN] = {
            "clusterName": TEST_RUN,
            "clusterArn": f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:cluster/{TEST_RUN}",
            "status": "ACTIVE",
            "capacityProviders": [f"{TEST_RUN}-cp"],
            "defaultCapacityProviderStrategy": [],
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        aws.ecs_capacity_providers[f"{TEST_RUN}-cp"] = {
            "name": f"{TEST_RUN}-cp",
            "cluster": TEST_RUN,
            "type": "MANAGED_INSTANCES",
            "managedInstancesProvider": {},
            "status": "ACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        return stack, infra

    def test_stop_failure_before_first_host_retains_provider_for_retry(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws, wait_timeout_seconds=0.5)
        guard.install()
        stack, infra = self._seed_managed_cleanup(aws)
        task = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task/{TEST_RUN}/pending"
        aws.ecs_tasks[(TEST_RUN, task)] = {"taskArn": task, "lastStatus": "PROVISIONING"}
        cleaner = guard._cleaner()
        with (
            mock.patch.object(
                cleaner.client("ecs"), "stop_task",
                side_effect=_client_error("AccessDeniedException", "denied", "StopTask"),
            ),
            self.assertRaises(ResidualResourcesError),
        ):
            cleaner.cleanup()
        self.assertIn(f"{TEST_RUN}-cp", aws.ecs_capacity_providers)
        self.assertIn(TEST_RUN, aws.ecs_clusters)
        self.assertIn(stack, aws.stacks)
        self.assertIn(infra, aws.iam_roles)
        self.assertTrue(guard.close().is_clean)

    def test_instant_fleet_outlives_terminated_hosts(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        for fleet_id, owner in [("fleet-owned", TEST_RUN), ("fleet-foreign", "other")]:
            aws.fleets[fleet_id] = {
                "FleetId": fleet_id, "Type": "instant", "FleetState": "active",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": owner}],
            }
        for state in ("active", "deleted_terminating"):
            aws.fleets["fleet-owned"]["FleetState"] = state
            with self.assertRaises(ResidualResourcesError) as failure:
                guard.close()
            report = failure.exception.report
            self.assertFalse(report.guard_removed)
            self.assertEqual([(r.identifier, r.state) for r in report.residual], [("fleet-owned", state)])
        aws.fleets["fleet-owned"]["FleetState"] = "deleted"
        self.assertTrue(guard.close().is_clean)
        self.assertEqual(aws.fleets["fleet-foreign"]["FleetState"], "active")

    def test_unclean_residue_fails_and_keeps_expiry_guard_armed(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()

        stack, infra = self._seed_managed_cleanup(aws)
        aws.stuck_ecs_managed_retirement = True
        stuck_host = "i-stuckmanaged"
        aws.instances[stuck_host] = {
            "InstanceId": stuck_host,
            "State": {"Name": "running"},
            "Tags": [
                {"Key": RUN_TAG_KEY, "Value": TEST_RUN},
                {"Key": "Name", "Value": f"{TEST_RUN}-managed-0"},
                {"Key": "aws:ecs:clusterName", "Value": TEST_RUN},
            ],
        }

        with self.assertRaises(ResidualResourcesError) as ctx:
            guard.close()

        self.assertIn(stack, aws.stacks)
        self.assertIn(infra, aws.iam_roles)
        self.assertIn(f"{TEST_RUN}-cp", aws.ecs_capacity_providers)
        self.assertNotIn(stuck_host, aws.terminated_ec2_ids)
        self.assertFalse(ctx.exception.report.guard_removed)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws.lambdas)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws.schedules)
        self.assertIn(f"{TEST_RUN}-guard", aws.stacks)
        residual_ids = {r.identifier for r in ctx.exception.report.residual}
        self.assertIn(stuck_host, residual_ids)

        aws.instances[stuck_host]["State"] = {"Name": "terminated"}
        clean_report = guard.close()
        self.assertTrue(clean_report.is_clean)
        self.assertTrue(clean_report.guard_removed)
        self.assertNotIn(f"{TEST_RUN}-expiry-cleanup", aws.lambdas)
        self.assertNotIn(f"{TEST_RUN}-expiry-cleanup", aws.schedules)
        self.assertNotIn(f"{TEST_RUN}-guard", aws.stacks)

    def test_kms_active_key_failure_is_reported_as_residual_not_pending(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        kms = aws.make_session().client("kms")
        kid = kms.create_key(
            Description=f"Key for {TEST_RUN}",
            Tags=[{"TagKey": RUN_TAG_KEY, "TagValue": TEST_RUN}],
        )["KeyMetadata"]["KeyId"]
        aws.fail_kms_schedule_keys.add(kid)

        with self.assertRaises(ResidualResourcesError) as ctx:
            guard.close()
        self.assertFalse(ctx.exception.report.guard_removed)
        self.assertEqual(ctx.exception.report.pending_deletions, ())
        self.assertIn(kid, {r.identifier for r in ctx.exception.report.residual})

        aws.fail_kms_schedule_keys.clear()
        report = guard.close()
        self.assertTrue(report.is_clean)
        self.assertEqual(len(report.pending_deletions), 1)
        self.assertEqual(report.pending_deletions[0].identifier, kid)

    def test_packaged_lambda_expiry_execution_and_cross_run_rejection(self) -> None:
        aws = FakeAWS()
        unowned = _seed_unowned_resources(aws)
        guard = _new_guard(aws)
        info = guard.install()
        guard.create()

        expiry_payload = json.loads(
            aws.schedules[info.schedule_name]["Target"]["Input"]
        )

        with self.assertRaisesRegex(RuntimeError, "does not match pinned"):
            aws.invoke_packaged_lambda(
                f"{TEST_RUN}-expiry-cleanup",
                {**expiry_payload, "run": OTHER_RUN},
            )
        with self.assertRaisesRegex(RuntimeError, "does not match pinned"):
            aws.invoke_packaged_lambda(
                f"{TEST_RUN}-expiry-cleanup",
                {**expiry_payload, "account": OTHER_ACCOUNT},
            )
        with self.assertRaisesRegex(RuntimeError, "authentication failed"):
            aws.invoke_packaged_lambda(
                f"{TEST_RUN}-expiry-cleanup",
                {k: v for k, v in expiry_payload.items() if k != "auth_mac"},
            )
        with self.assertRaisesRegex(RuntimeError, "premature expiry"):
            aws.invoke_packaged_lambda(
                f"{TEST_RUN}-expiry-cleanup",
                expiry_payload,
            )
        self.assertIn(f"{TEST_RUN}-network", aws.stacks)
        self.assertIn(f"{TEST_RUN}-guard", aws.stacks)

        aws.now = FIXED_NOW + timedelta(seconds=MAX_TTL_SECONDS)
        result = aws.invoke_packaged_lambda(
            f"{TEST_RUN}-expiry-cleanup",
            expiry_payload,
        )
        self.assertTrue(result["is_clean"])
        self.assertFalse(result["guard_removed"])
        self.assertNotIn(f"{TEST_RUN}-network", aws.stacks)
        self.assertIn(f"{TEST_RUN}-guard", aws.stacks)
        self.assertTrue(guard.close().guard_removed)
        self.assertNotIn(f"{TEST_RUN}-guard", aws.stacks)
        self.assertNotIn(f"{TEST_RUN}-expiry-cleanup", aws.lambdas)
        self.assertNotIn(f"{TEST_RUN}-expiry-cleanup", aws.schedules)
        _assert_unowned_intact(self, aws, unowned)

    def test_context_manager_cleans_up_on_exception(self) -> None:
        aws = FakeAWS()
        with self.assertRaises(ValueError), _new_guard(aws) as guard:
            guard.install()
            guard.create()
            raise ValueError("simulated driver failure")

        inv = _new_guard(aws).inventory()
        self.assertTrue(inv.is_clean)
        self.assertNotIn(f"{TEST_RUN}-network", aws.stacks)
        self.assertNotIn(f"{TEST_RUN}-guard", aws.stacks)

    def test_cleanup_cli_inventory_only_exit_codes(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        cleanup_mod = guard_mod._cleanup
        session = aws.make_session(REGION)
        out = io.StringIO()
        with mock.patch.object(sys, "stdout", out):
            rc_dirty = cleanup_mod.main(
                ["--run", TEST_RUN, "--account", TEST_ACCOUNT, "--inventory-only"],
                session=session,
            )
        self.assertEqual(rc_dirty, 1)
        payload = json.loads(out.getvalue())
        self.assertFalse(payload["is_clean"])

        out2 = io.StringIO()
        with mock.patch.object(sys, "stdout", out2):
            rc_clean = cleanup_mod.main(
                ["--run", TEST_RUN, "--account", TEST_ACCOUNT],
                session=session,
            )
        self.assertEqual(rc_clean, 0)
        payload2 = json.loads(out2.getvalue())
        self.assertTrue(payload2["is_clean"])

    def test_install_and_create_recover_from_rollback_complete_stacks(self) -> None:
        aws = FakeAWS()
        aws.stacks[f"{TEST_RUN}-guard"] = {
            "StackName": f"{TEST_RUN}-guard",
            "StackStatus": "ROLLBACK_COMPLETE",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "Outputs": [],
        }
        guard = _new_guard(aws)
        info = guard.install()
        self.assertEqual(info.stack_name, f"{TEST_RUN}-guard")
        self.assertEqual(aws.stacks[f"{TEST_RUN}-guard"]["StackStatus"], "CREATE_COMPLETE")

        aws.stacks[f"{TEST_RUN}-network"] = {
            "StackName": f"{TEST_RUN}-network",
            "StackStatus": "ROLLBACK_COMPLETE",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "Outputs": [],
        }
        created = guard.create()
        self.assertEqual(created.bucket, f"{TEST_RUN}-{TEST_ACCOUNT}-work")
        self.assertEqual(aws.stacks[f"{TEST_RUN}-network"]["StackStatus"], "CREATE_COMPLETE")

    def test_create_rejects_missing_s3_endpoint_or_nat_route(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        guard.create()
        assert guard.network_details is not None

        ep = aws.vpc_endpoints[guard.network_details.s3_endpoint_id]
        saved_rts = list(ep["RouteTableIds"])
        ep["RouteTableIds"] = []
        with self.assertRaises(NetworkInvariantError):
            guard.create()
        ep["RouteTableIds"] = saved_rts

        priv_rt = aws.route_tables[saved_rts[0]]
        saved_routes = list(priv_rt["Routes"])
        priv_rt["Routes"] = []
        with self.assertRaises(NetworkInvariantError):
            guard.create()
        priv_rt["Routes"] = saved_routes

    def test_real_boto3_session_with_botocore_stubber_sts_verification(self) -> None:
        from botocore import UNSIGNED
        from botocore.config import Config
        from botocore.stub import Stubber

        real_session = boto3.Session(region_name=REGION)
        sts_client = real_session.client(
            "sts",
            region_name=REGION,
            config=Config(signature_version=UNSIGNED),
        )
        stubber = Stubber(sts_client)
        stubber.add_response(
            "get_caller_identity",
            {
                "UserId": "AROAEXAMPLE:driver",
                "Account": TEST_ACCOUNT,
                "Arn": f"arn:aws:sts::{TEST_ACCOUNT}:assumed-role/driver/session",
            },
            {},
        )
        stubber.activate()
        try:
            with mock.patch.object(real_session, "client", return_value=sts_client):
                guard = Guard(real_session, TEST_RUN, TEST_ACCOUNT)
                self.assertEqual(guard.caller.account, TEST_ACCOUNT)
                self.assertEqual(guard.region, REGION)
        finally:
            stubber.deactivate()

    def test_signed_reservation_event_is_task_bound_and_expires(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        info = guard.install()
        prefix = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:"
        arn = f"{prefix}task/{TEST_RUN}/" + "b" * 32
        task = {
            "taskArn": arn, "clusterArn": prefix + "cluster/" + TEST_RUN,
            "taskDefinitionArn": prefix + "task-definition/" + TEST_RUN + "-reserve:1",
            "group": TEST_RUN + ":reserve", "startedBy": TEST_RUN,
            "desiredStatus": "RUNNING", "lastStatus": "RUNNING",
            "tags": [{"key": "Role", "value": "reservation"}, {"key":"RunId","value":TEST_RUN}],
        }
        aws.ecs_tasks[(TEST_RUN, arn)] = task
        event = guard.reservation_event(arn)
        with self.assertRaisesRegex(RuntimeError, "authentication failed"):
            aws.invoke_packaged_lambda(info.lambda_name, {**event, "task": arn + "1"})
        self.assertEqual(task["lastStatus"], "RUNNING")
        self.assertEqual(aws.invoke_packaged_lambda(info.lambda_name, event), {"retired": arn})
        self.assertEqual(task["lastStatus"], "STOPPED")
        self.assertIn(info.schedule_name, aws.schedules)
        aws.now += timedelta(minutes=3)
        with self.assertRaisesRegex(RuntimeError, "expired reservation"):
            aws.invoke_packaged_lambda(info.lambda_name, event)

    def test_guard_stack_task_definition_iam_scope_and_policy_sizes(self) -> None:
        guard_tpl = json.loads((ASSETS_DIR / "guard_stack.json").read_text(encoding="utf-8"))

        def resolve_cfn(obj: Any) -> Any:
            if isinstance(obj, dict):
                if list(obj.keys()) == ["Ref"]:
                    return {"RunId": TEST_RUN, "AWS::AccountId": TEST_ACCOUNT}.get(
                        obj["Ref"], obj["Ref"]
                    )
                if list(obj.keys()) == ["Fn::Sub"]:
                    return (
                        obj["Fn::Sub"]
                        .replace("${RunId}", TEST_RUN)
                        .replace("${AWS::AccountId}", TEST_ACCOUNT)
                    )
                return {k: resolve_cfn(v) for k, v in obj.items()}
            if isinstance(obj, list):
                return [resolve_cfn(v) for v in obj]
            return obj

        boundary_doc = resolve_cfn(
            guard_tpl["Resources"]["GuardPermissionsBoundary"]["Properties"]["PolicyDocument"]
        )
        inline_doc = resolve_cfn(
            guard_tpl["Resources"]["CleanupLambdaRole"]["Properties"]["Policies"][0]["PolicyDocument"]
        )
        self.assertLessEqual(len(json.dumps(boundary_doc, separators=(",", ":"))), 6144)
        self.assertLessEqual(len(json.dumps(inline_doc, separators=(",", ":"))), 10240)
        self.assertLessEqual(len((ASSETS_DIR / "guard_stack.json").read_bytes()), 51200)

        def _actions_of(stmt: dict[str, Any]) -> set[str]:
            act = stmt.get("Action", [])
            return {act} if isinstance(act, str) else set(act)

        def _resources_of(stmt: dict[str, Any]) -> list[str]:
            res = stmt.get("Resource", [])
            return [res] if isinstance(res, str) else list(res)

        for label, doc in (("GuardPermissionsBoundary", boundary_doc), ("CleanupLambdaRole", inline_doc)):
            protection = next(s for s in doc["Statement"] if s["Sid"] == "ProtectGuardIAM")
            self.assertEqual(protection["Effect"], "Deny")
            self.assertEqual(_actions_of(protection), {"iam:Delete*", "iam:DetachRolePolicy"})
            self.assertEqual(set(_resources_of(protection)), {
                f"arn:aws:iam::{TEST_ACCOUNT}:role/{TEST_RUN}-expiry-cleanup-role",
                f"arn:aws:iam::{TEST_ACCOUNT}:role/{TEST_RUN}-expiry-scheduler-role",
                f"arn:aws:iam::{TEST_ACCOUNT}:policy/{TEST_RUN}-guard-boundary",
            })
            self.assertNotIn("lambda:ListFunctions", json.dumps(doc))
            dereg_stmts = [
                s for s in doc["Statement"]
                if s.get("Effect") == "Allow" and "ecs:DeregisterTaskDefinition" in _actions_of(s)
            ]
            self.assertEqual(dereg_stmts, [], f"{label} grants unscoped deregistration")

            del_stmts = [
                s for s in doc["Statement"]
                if s.get("Effect") == "Allow" and "ecs:DeleteTaskDefinitions" in _actions_of(s)
            ]
            self.assertEqual(len(del_stmts), 1, f"{label} must have exact DeleteTaskDefinitions statement")
            del_resources = _resources_of(del_stmts[0])
            expected_exact = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}:*"
            expected_prefixed = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}-*:*"
            self.assertIn(expected_exact, del_resources)
            self.assertIn(expected_prefixed, del_resources)
            self.assertNotIn(
                f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}*",
                del_resources,
            )
            self.assertEqual(
                del_stmts[0]["Condition"]["StringEquals"]["aws:ResourceTag/RunId"],
                TEST_RUN,
            )

        guard_stack = f"arn:aws:cloudformation:{REGION}:{TEST_ACCOUNT}:stack/{TEST_RUN}-guard/*"
        denied = next(s for s in boundary_doc["Statement"] if s["Sid"] == "DenyGuardStackDeletion")
        self.assertEqual(denied["Effect"], "Deny")
        self.assertEqual(denied["Resource"], guard_stack)
        allowed = next(s for s in inline_doc["Statement"] if s["Sid"] == "AllowScopedCloudFormationDelete")
        self.assertEqual(set(_resources_of(allowed)), {
            f"arn:aws:cloudformation:{REGION}:{TEST_ACCOUNT}:stack/{TEST_RUN}-{name}/*"
            for name in ("identity", "network", "managed", "direct", "rehearsal", "issuer")
        })
        discovery = next(s for s in inline_doc["Statement"] if s["Sid"] == "AllowReadOnlyDiscovery")
        self.assertIn("ecs:ListTaskDefinitionFamilies", _actions_of(discovery))
        self.assertIn("ecs:ListTaskDefinitions", _actions_of(discovery))

    def test_expiry_removes_network_but_reports_active_definitions_until_operator_cleanup(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        guard.create()
        family = f"{TEST_RUN}-reader"
        arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{family}:1"
        aws.ecs_task_definitions[arn] = {
            "family": family, "status": "ACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        with self.assertRaises(ResidualResourcesError) as ctx:
            guard._cleaner().cleanup(invoked_in_lambda=True)
        self.assertNotIn(f"{TEST_RUN}-network", aws.stacks)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws.schedules)
        self.assertEqual([item.identifier for item in ctx.exception.report.residual], [arn])
        self.assertNotIn("deregister_task_definition", [op for op, _ in aws.ecs_td_calls])
        self.assertTrue(guard.close().is_clean)
        self.assertNotIn(arn, aws.ecs_task_definitions)
        self.assertTrue(guard.close().is_clean)

    def test_guard_task_definition_exact_family_reconciliation_active_inactive_and_ownership(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        guard.create()

        # 12 owned revisions across exact TEST_RUN and TEST_RUN-* families, mixing ACTIVE & INACTIVE.
        owned_active: set[str] = set()
        owned_inactive: set[str] = set()
        for family in (TEST_RUN, f"{TEST_RUN}-reader-a", f"{TEST_RUN}-reserve"):
            for rev in range(1, 5):
                arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{family}:{rev}"
                status = "INACTIVE" if rev <= 2 else "ACTIVE"
                aws.ecs_task_definitions[arn] = {
                    "family": family,
                    "status": status,
                    "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
                }
                if status == "ACTIVE":
                    owned_active.add(arn)
                else:
                    owned_inactive.add(arn)

        # Non-owned resources that must never be touched (or tag-probed when prefix does not match).
        confusable_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}extra:1"
        aws.ecs_task_definitions[confusable_arn] = {
            "family": f"{TEST_RUN}extra",
            "status": "ACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        foreign_active = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/prod-service:1"
        foreign_dip = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/prod-service:2"
        aws.ecs_task_definitions[foreign_active] = {
            "family": "prod-service",
            "status": "ACTIVE",
            "tags": [{"key": "Env", "value": "prod"}],
        }
        aws.ecs_task_definitions[foreign_dip] = {
            "family": "prod-service",
            "status": "DELETE_IN_PROGRESS",
            "tags": [{"key": "Env", "value": "prod"}],
        }
        untagged_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}-untagged:1"
        aws.ecs_task_definitions[untagged_arn] = {
            "family": f"{TEST_RUN}-untagged",
            "status": "ACTIVE",
            "tags": [],
        }
        other_run_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}-other:1"
        aws.ecs_task_definitions[other_run_arn] = {
            "family": f"{TEST_RUN}-other",
            "status": "INACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": OTHER_RUN}],
        }

        aws.ecs_td_page_size = 2
        aws.ecs_td_calls.clear()
        aws.ecs_td_tag_calls.clear()

        inv = guard.inventory(exclude_guard=True)
        td_residue = {
            r.identifier: r.state
            for r in inv.residual
            if r.service == "ecs" and r.kind == "task-definition"
        }
        self.assertEqual(
            td_residue,
            {
                **{a: "ACTIVE" for a in owned_active},
                **{a: "INACTIVE" for a in owned_inactive},
            },
        )
        # Never call ListTagsForResource for foreign or confusable-prefix families.
        self.assertNotIn(confusable_arn, aws.ecs_td_tag_calls)
        self.assertNotIn(foreign_active, aws.ecs_td_tag_calls)
        self.assertNotIn(foreign_dip, aws.ecs_td_tag_calls)

        aws.ecs_td_calls.clear()
        aws.ecs_td_tag_calls.clear()
        report = guard.close()

        self.assertTrue(report.is_clean)
        self.assertTrue(report.guard_removed)
        self.assertEqual(
            set(aws.ecs_task_definitions.keys()),
            {confusable_arn, foreign_active, foreign_dip, untagged_arn, other_run_arn},
        )
        self.assertEqual(aws.ecs_task_definitions[untagged_arn]["status"], "ACTIVE")
        self.assertEqual(aws.ecs_task_definitions[other_run_arn]["status"], "INACTIVE")

        # Never call ListTaskDefinitions with partial family prefix for TEST_RUN-* families.
        ltd_calls = [k for op, k in aws.ecs_td_calls if op == "list_task_definitions"]
        self.assertTrue(ltd_calls)
        for call_kwargs in ltd_calls:
            fp = call_kwargs.get("familyPrefix")
            if fp is not None:
                self.assertIn(
                    fp,
                    {
                        TEST_RUN,
                        f"{TEST_RUN}-reader-a",
                        f"{TEST_RUN}-reserve",
                        f"{TEST_RUN}-untagged",
                        f"{TEST_RUN}-other",
                    },
                )
        dereg_calls = [k["taskDefinition"] for op, k in aws.ecs_td_calls if op == "deregister_task_definition"]
        self.assertEqual(set(dereg_calls), owned_active)
        del_batches = [k["taskDefinitions"] for op, k in aws.ecs_td_calls if op == "delete_task_definitions"]
        self.assertEqual([len(b) for b in del_batches], [10, 2])
        self.assertEqual(
            {arn for b in del_batches for arn in b},
            owned_active | owned_inactive,
        )

    def test_guard_task_definition_delete_failures_keep_guard_armed(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        guard.create()

        td_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}-reader:1"
        aws.ecs_task_definitions[td_arn] = {
            "family": f"{TEST_RUN}-reader",
            "status": "INACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        aws.ecs_td_delete_failures[td_arn] = {
            "arn": td_arn,
            "reason": "CLIENT",
            "detail": "IN_USE",
        }

        with self.assertRaises(ResidualResourcesError) as ctx:
            guard.close()
        report = ctx.exception.report
        self.assertFalse(report.guard_removed)
        self.assertTrue(
            any("ecs:delete_task_definitions failure" in err and "IN_USE" in err for err in report.errors)
        )
        td_res = [
            r for r in report.inventory.residual
            if r.service == "ecs" and r.kind == "task-definition"
        ]
        self.assertEqual(len(td_res), 1)
        self.assertEqual(td_res[0].identifier, td_arn)
        self.assertEqual(td_res[0].state, "INACTIVE")

    def test_guard_task_definition_delete_in_progress_transient_and_stuck_evidence(self) -> None:
        # Case 1: Transient DELETE_IN_PROGRESS finishes during polling and retains evidence in actions.
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        guard.create()

        td_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}-transient:1"
        aws.ecs_task_definitions[td_arn] = {
            "family": f"{TEST_RUN}-transient",
            "status": "ACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        aws.ecs_td_delete_in_progress_polls[td_arn] = 2

        report = guard.close()
        self.assertTrue(report.is_clean)
        self.assertTrue(report.guard_removed)
        self.assertEqual(aws.ecs_task_definitions, {})
        self.assertIn(f"ecs:task_definition_delete_in_progress {td_arn}", report.actions)

        # Case 2: Stuck DELETE_IN_PROGRESS (even if omitted from ListTaskDefinitionFamilies)
        # keeps guard armed and retains full DELETE_IN_PROGRESS evidence in actions, errors, and residual.
        aws2 = FakeAWS()
        guard2 = _new_guard(aws2, wait_timeout_seconds=0.5)
        guard2.install()
        guard2.create()

        stuck_arn = f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:task-definition/{TEST_RUN}-stuck:1"
        aws2.ecs_task_definitions[stuck_arn] = {
            "family": f"{TEST_RUN}-stuck",
            "status": "DELETE_IN_PROGRESS",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        aws2.ecs_td_delete_in_progress_polls[stuck_arn] = 99
        aws2.ecs_td_omit_dip_only_families = True

        with self.assertRaises(ResidualResourcesError) as ctx:
            guard2.close()
        stuck_report = ctx.exception.report
        self.assertFalse(stuck_report.guard_removed)
        self.assertNotIn(f"{TEST_RUN}-network", aws2.stacks)
        self.assertEqual(aws2.nat_gateways, {})
        self.assertNotIn(guard2.bucket, aws2.buckets)
        self.assertIn(f"ecs:task_definition_delete_in_progress {stuck_arn}", stuck_report.actions)
        self.assertTrue(
            any("DELETE_IN_PROGRESS" in err and stuck_arn in err for err in stuck_report.errors)
        )
        dip_res = [
            r for r in stuck_report.inventory.residual
            if r.service == "ecs" and r.kind == "task-definition"
        ]
        self.assertEqual(len(dip_res), 1)
        self.assertEqual(dip_res[0].identifier, stuck_arn)
        self.assertEqual(dip_res[0].state, "DELETE_IN_PROGRESS")
        self.assertEqual(dip_res[0].detail, "delete-in-progress")

    def test_g02_kms_alias_verification_rejects_unowned_target_keys(self) -> None:
        aws = FakeAWS()
        unowned = _seed_unowned_resources(aws)
        guard = _new_guard(aws)
        guard.install()

        untagged_key = "key-untagged-customer"
        aws.kms_keys[untagged_key] = {
            "KeyId": untagged_key,
            "Arn": f"arn:aws:kms:{REGION}:{TEST_ACCOUNT}:key/{untagged_key}",
            "KeyManager": "CUSTOMER",
            "KeyState": "Enabled",
            "Tags": [],
        }

        kms = aws.make_session().client("kms")
        owned_key = kms.create_key(
            Description=f"Owned key for {TEST_RUN}",
            Tags=[{"TagKey": RUN_TAG_KEY, "TagValue": TEST_RUN}],
        )["KeyMetadata"]["KeyId"]

        owned_alias = f"alias/{TEST_RUN}-owned"
        unrelated_alias_on_owned = "alias/unrelated-custom-alias"
        foreign_aliases = {
            f"alias/{TEST_RUN}-foreign-other": unowned["other_key"],
            f"alias/{TEST_RUN}-foreign-aws": unowned["aws_managed_key"],
            f"alias/{TEST_RUN}-foreign-restricted": unowned["restricted_key"],
            f"alias/{TEST_RUN}-foreign-untagged": untagged_key,
        }
        kms.create_alias(AliasName=owned_alias, TargetKeyId=owned_key)
        kms.create_alias(AliasName=unrelated_alias_on_owned, TargetKeyId=owned_key)
        for aname, target_kid in foreign_aliases.items():
            kms.create_alias(AliasName=aname, TargetKeyId=target_kid)
        dangling_alias = f"alias/{TEST_RUN}-dangling"
        aws.kms_aliases[dangling_alias] = {"AliasName": dangling_alias}

        inv = guard.inventory(exclude_guard=True)
        inv_aliases = {r.identifier for r in inv.residual if r.service == "kms" and r.kind == "alias"}
        self.assertEqual(inv_aliases, {owned_alias})

        report = guard.close()
        self.assertTrue(report.is_clean)
        self.assertNotIn(owned_alias, aws.kms_aliases)
        self.assertEqual(aws.kms_keys[owned_key]["KeyState"], "PendingDeletion")

        self.assertIn(unrelated_alias_on_owned, aws.kms_aliases)
        self.assertIn(dangling_alias, aws.kms_aliases)
        for aname in foreign_aliases:
            self.assertIn(aname, aws.kms_aliases)
        self.assertEqual(aws.kms_keys[untagged_key]["KeyState"], "Enabled")
        _assert_unowned_intact(self, aws, unowned)

    def test_g03_duplicate_and_delayed_rehearsal_never_touches_active_workload(self) -> None:
        aws = FakeAWS()
        unowned = _seed_unowned_resources(aws)
        guard = _new_guard(aws)
        guard.install()

        rehearsal_report = guard.rehearse()
        self.assertTrue(rehearsal_report.guard_still_armed)
        rehearsal_create_calls = [
            kwargs
            for svc, op, kwargs in aws.call_log
            if svc == "scheduler"
            and op in ("create_schedule", "update_schedule")
            and kwargs.get("Name") == f"{TEST_RUN}-expiry-rehearsal"
        ]
        self.assertTrue(rehearsal_create_calls)
        rehearsal_payload = json.loads(rehearsal_create_calls[-1]["Target"]["Input"])
        self.assertEqual(rehearsal_payload["reason"], "rehearsal")
        self.assertTrue(rehearsal_payload["keep_guard"])
        self.assertIn("rehearsal_id", rehearsal_payload)
        self.assertIn("auth_mac", rehearsal_payload)

        # Provision full active workload after rehearsal succeeded.
        guard.create()
        assert guard.bucket is not None
        s3 = aws.make_session().client("s3")
        s3.put_object(Bucket=guard.bucket, Key="mailbox/active", Body=b"live-ciphertext")

        for suffix in ("issuer", "managed", "direct", "identity"):
            sname = f"{TEST_RUN}-{suffix}"
            aws.stacks[sname] = {
                "StackName": sname,
                "StackStatus": "CREATE_COMPLETE",
                "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
                "Outputs": [],
            }
            aws.stack_resources[sname] = {}
        aws.ecs_clusters[TEST_RUN] = {
            "clusterName": TEST_RUN,
            "clusterArn": f"arn:aws:ecs:{REGION}:{TEST_ACCOUNT}:cluster/{TEST_RUN}",
            "status": "ACTIVE",
            "capacityProviders": [f"{TEST_RUN}-cp"],
            "defaultCapacityProviderStrategy": [],
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        aws.ecs_capacity_providers[f"{TEST_RUN}-cp"] = {
            "name": f"{TEST_RUN}-cp",
            "cluster": TEST_RUN,
            "type": "MANAGED_INSTANCES",
            "managedInstancesProvider": {},
            "status": "ACTIVE",
            "tags": [{"key": RUN_TAG_KEY, "value": TEST_RUN}],
        }
        direct_ec2 = "i-activedirect1"
        aws.instances[direct_ec2] = {
            "InstanceId": direct_ec2,
            "State": {"Name": "running"},
            "Tags": [
                {"Key": RUN_TAG_KEY, "Value": TEST_RUN},
                {"Key": "Name", "Value": f"{TEST_RUN}-direct-0"},
            ],
        }
        aws.ecr_repos[TEST_RUN] = {
            "repositoryName": TEST_RUN,
            "repositoryArn": f"arn:aws:ecr:{REGION}:{TEST_ACCOUNT}:repository/{TEST_RUN}",
            "tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "images": [{"imageDigest": "sha256:liveimage"}],
        }
        kms = aws.make_session().client("kms")
        vault_key_id = kms.create_key(
            Description=f"Live vault key for {TEST_RUN}",
            Tags=[{"TagKey": RUN_TAG_KEY, "TagValue": TEST_RUN}],
        )["KeyMetadata"]["KeyId"]
        kms.create_alias(AliasName=f"alias/{TEST_RUN}-vault-a", TargetKeyId=vault_key_id)
        aws.lambdas[f"{TEST_RUN}-authorizer"] = {
            "FunctionName": f"{TEST_RUN}-authorizer",
            "FunctionArn": f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:{TEST_RUN}-authorizer",
            "Role": f"arn:aws:iam::{TEST_ACCOUNT}:role/{TEST_RUN}-authorizer-role",
            "Tags": {RUN_TAG_KEY: TEST_RUN},
            "State": "Active",
            "ZipFile": b"",
            "Environment": {"Variables": {}},
        }
        aws.cognito_pools["us-east-1_livepool"] = {
            "Id": "us-east-1_livepool",
            "Name": f"{TEST_RUN}-user-pool",
            "UserPoolTags": {RUN_TAG_KEY: TEST_RUN},
        }
        aws.avp_stores["ps-live"] = {
            "policyStoreId": "ps-live",
            "arn": f"arn:aws:verifiedpermissions::{TEST_ACCOUNT}:policy-store/ps-live",
            "tags": {RUN_TAG_KEY: TEST_RUN},
        }

        # Replay duplicate/delayed rehearsal delivery 30s later while active workload is running.
        aws.now = FIXED_NOW + timedelta(seconds=90)
        aws.call_log.clear()
        dup_result = aws.invoke_packaged_lambda(
            f"{TEST_RUN}-expiry-cleanup",
            rehearsal_payload,
        )
        self.assertTrue(dup_result["is_clean"])
        self.assertFalse(dup_result["guard_removed"])
        self.assertTrue(dup_result["keep_guard"])
        self.assertEqual(dup_result["actions"], [])

        mutating_ops = [
            (svc, op)
            for svc, op, _ in aws.call_log
            if op.startswith(("delete_", "terminate_", "stop_", "disable_", "schedule_", "abort_", "batch_delete_", "deregister_", "update_"))
        ]
        self.assertEqual(mutating_ops, [])

        # Every active workload resource and the expiry guard remain completely intact.
        for sname in (
            f"{TEST_RUN}-guard",
            f"{TEST_RUN}-network",
            f"{TEST_RUN}-issuer",
            f"{TEST_RUN}-managed",
            f"{TEST_RUN}-direct",
            f"{TEST_RUN}-identity",
        ):
            self.assertIn(sname, aws.stacks)
        self.assertIn(guard.bucket, aws.buckets)
        self.assertEqual(len(aws.buckets[guard.bucket]["Versions"]), 1)
        self.assertIn(TEST_RUN, aws.ecs_clusters)
        self.assertIn(f"{TEST_RUN}-cp", aws.ecs_capacity_providers)
        self.assertEqual(aws.instances[direct_ec2]["State"]["Name"], "running")
        self.assertIn(TEST_RUN, aws.ecr_repos)
        self.assertEqual(len(aws.ecr_repos[TEST_RUN]["images"]), 1)
        self.assertEqual(aws.kms_keys[vault_key_id]["KeyState"], "Enabled")
        self.assertIn(f"alias/{TEST_RUN}-vault-a", aws.kms_aliases)
        self.assertIn(f"{TEST_RUN}-authorizer", aws.lambdas)
        self.assertIn("us-east-1_livepool", aws.cognito_pools)
        self.assertIn("ps-live", aws.avp_stores)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws.schedules)
        _assert_unowned_intact(self, aws, unowned)

        # Replay of an earlier rehearsal_id also never touches a newer rehearsal's seeded bucket/key.
        newer_rehearsal_id = "reh-ffffffffffffffff"
        newer_bucket = f"{TEST_RUN}-{TEST_ACCOUNT}-rehearsal"
        aws.buckets[newer_bucket] = {
            "Name": newer_bucket,
            "Owner": TEST_ACCOUNT,
            "PublicAccessBlock": {},
            "Versioning": "Enabled",
            "Tags": [
                {"Key": RUN_TAG_KEY, "Value": TEST_RUN},
                {"Key": "Purpose", "Value": "guard-rehearsal"},
                {"Key": "RehearsalId", "Value": newer_rehearsal_id},
            ],
            "Versions": [{"Key": "fresh.bin", "VersionId": "v1", "Body": b"new"}],
            "DeleteMarkers": [],
            "Uploads": [],
        }
        dup_result2 = aws.invoke_packaged_lambda(
            f"{TEST_RUN}-expiry-cleanup",
            rehearsal_payload,
        )
        self.assertTrue(dup_result2["is_clean"])
        self.assertIn(newer_bucket, aws.buckets)
        self.assertEqual(len(aws.buckets[newer_bucket]["Versions"]), 1)

    def test_g03_lambda_authenticates_events_and_rejects_premature_or_stale_triggers(
        self,
    ) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        info = guard.install()
        guard.create()

        fn_name = f"{TEST_RUN}-expiry-cleanup"
        auth_secret = aws.lambdas[fn_name]["Environment"]["Variables"]["EVENT_AUTH_SECRET"]
        expiry_payload = json.loads(
            aws.schedules[info.schedule_name]["Target"]["Input"]
        )
        deadline_dt = FIXED_NOW + timedelta(seconds=MAX_TTL_SECONDS)

        def sign(payload: dict[str, Any]) -> dict[str, Any]:
            return guard_mod.sign_event_payload(auth_secret, payload)

        bad_cases: list[tuple[Any, str]] = [
            (None, "JSON object"),
            ({}, "does not match pinned"),
            ({k: v for k, v in expiry_payload.items() if k != "auth_mac"}, "authentication failed"),
            ({**expiry_payload, "auth_mac": "0" * 64}, "authentication failed"),
            ({**expiry_payload, "keep_guard": True}, "authentication failed"),
            (
                sign(
                    {
                        "run": TEST_RUN,
                        "account": TEST_ACCOUNT,
                        "region": REGION,
                        "keep_guard": True,
                        "deadline_utc": info.deadline_utc,
                        "reason": "expiry",
                    }
                ),
                "keep_guard=False",
            ),
            (
                sign(
                    {
                        "run": TEST_RUN,
                        "account": TEST_ACCOUNT,
                        "region": REGION,
                        "keep_guard": False,
                        "reason": "rehearsal",
                        "rehearsal_id": "reh-0123456789abcdef",
                        "not_after_utc": guard_mod.format_utc(FIXED_NOW + timedelta(seconds=300)),
                    }
                ),
                "keep_guard=True",
            ),
            (
                sign(
                    {
                        "run": TEST_RUN,
                        "account": TEST_ACCOUNT,
                        "region": REGION,
                        "keep_guard": False,
                        "reason": "manual",
                    }
                ),
                "Unsupported cleanup event reason",
            ),
            (
                sign(
                    {
                        "run": TEST_RUN,
                        "account": TEST_ACCOUNT,
                        "region": REGION,
                        "keep_guard": False,
                        "deadline_utc": guard_mod.format_utc(FIXED_NOW),
                        "reason": "expiry",
                    }
                ),
                "does not match pinned DEADLINE_UTC",
            ),
        ]

        aws.call_log.clear()
        for bad_event, expected_msg in bad_cases:
            with self.assertRaisesRegex(RuntimeError, expected_msg):
                aws.invoke_packaged_lambda(fn_name, bad_event)  # type: ignore[arg-type]
        self.assertEqual(aws.call_log, [])

        # Premature expiry: 1 second before deadline must fail closed with zero AWS calls.
        aws.now = deadline_dt - timedelta(seconds=1)
        with self.assertRaisesRegex(RuntimeError, "premature expiry"):
            aws.invoke_packaged_lambda(fn_name, expiry_payload)
        self.assertEqual(aws.call_log, [])
        self.assertIn(f"{TEST_RUN}-network", aws.stacks)

        # Stale/expired rehearsal: 1 second past not_after_utc must fail closed with zero AWS calls.
        stale_rehearsal = sign(
            {
                "run": TEST_RUN,
                "account": TEST_ACCOUNT,
                "region": REGION,
                "keep_guard": True,
                "reason": "rehearsal",
                "rehearsal_id": "reh-0123456789abcdef",
                "not_after_utc": guard_mod.format_utc(FIXED_NOW + timedelta(seconds=300)),
            }
        )
        aws.now = FIXED_NOW + timedelta(seconds=301)
        with self.assertRaisesRegex(RuntimeError, "expired rehearsal"):
            aws.invoke_packaged_lambda(fn_name, stale_rehearsal)
        self.assertEqual(aws.call_log, [])

        # Missing EVENT_AUTH_SECRET in Lambda environment fails closed.
        saved_secret = aws.lambdas[fn_name]["Environment"]["Variables"].pop("EVENT_AUTH_SECRET")
        aws.now = deadline_dt
        with self.assertRaisesRegex(RuntimeError, "EVENT_AUTH_SECRET"):
            aws.invoke_packaged_lambda(fn_name, expiry_payload)
        aws.lambdas[fn_name]["Environment"]["Variables"]["EVENT_AUTH_SECRET"] = saved_secret

        res = aws.invoke_packaged_lambda(fn_name, expiry_payload)
        self.assertTrue(res["is_clean"])
        self.assertFalse(res["guard_removed"])
        self.assertNotIn(f"{TEST_RUN}-network", aws.stacks)
        self.assertTrue(guard.close().guard_removed)
        self.assertNotIn(f"{TEST_RUN}-guard", aws.stacks)

    def test_guard_role_without_boundary_is_not_owned(self) -> None:
        for suffix in ("expiry-cleanup-role", "expiry-scheduler-role"):
            with self.subTest(role=suffix):
                aws = FakeAWS()
                guard = _new_guard(aws)
                info = guard.install()
                role = f"{TEST_RUN}-{suffix}"
                del aws.iam_roles[role]["PermissionsBoundary"]
                with self.assertRaises(ResidualResourcesError):
                    guard.close()
                self.assertIn(role, aws.iam_roles)
                self.assertIn(info.schedule_name, aws.schedules)
                self.assertIn(info.lambda_name, aws.lambdas)
                self.assertIn(f"{TEST_RUN}-guard", aws.stacks)

    def test_foreign_guard_roles_block_stack_deletion_even_without_consumers(self) -> None:
        for suffix in ("expiry-cleanup-role", "expiry-scheduler-role"):
            with self.subTest(role=suffix):
                aws = FakeAWS()
                guard = _new_guard(aws)
                info = guard.install()
                del aws.schedules[info.schedule_name]
                del aws.lambdas[info.lambda_name]
                role = f"{TEST_RUN}-{suffix}"
                aws.iam_roles[role]["Tags"] = [{"Key": RUN_TAG_KEY, "Value": OTHER_RUN}]
                with self.assertRaises(ResidualResourcesError):
                    guard.close()
                self.assertIn(role, aws.iam_roles)
                self.assertIn(f"{TEST_RUN}-guard", aws.stacks)

    def test_create_bucket_interruption_preserves_discoverable_ownership(self) -> None:
        aws = FakeAWS()
        guard = _new_guard(aws)
        guard.install()
        s3 = guard._client("s3")
        with (
            mock.patch.object(s3, "put_public_access_block", side_effect=KeyboardInterrupt),
            self.assertRaises(KeyboardInterrupt),
        ):
            guard.rehearse()
        bucket = guard_mod._cleanup.rehearsal_bucket_name(TEST_RUN, TEST_ACCOUNT)
        self.assertIn(bucket, aws.buckets)
        self.assertIn(bucket, {item.identifier for item in guard.inventory().residual})
        self.assertTrue(_new_guard(aws).close().is_clean)
        self.assertNotIn(bucket, aws.buckets)

    def test_g04_conflicting_install_and_ambiguous_ownership_fail_closed(self) -> None:
        # 1. Pre-existing conflicting guard role before guard stack exists blocks install.
        aws1 = FakeAWS()
        conflict_role = f"{TEST_RUN}-expiry-cleanup-role"
        aws1.iam_roles[conflict_role] = {
            "RoleName": conflict_role,
            "Arn": f"arn:aws:iam::{TEST_ACCOUNT}:role/{conflict_role}",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": OTHER_RUN}],
            "InlinePolicies": {},
            "AttachedPolicies": [],
            "InstanceProfiles": [],
        }
        guard1 = _new_guard(aws1)
        with self.assertRaisesRegex(GuardStateError, "conflicting pre-existing role"):
            guard1.install()
        self.assertNotIn(f"{TEST_RUN}-guard", aws1.stacks)
        self.assertIn(conflict_role, aws1.iam_roles)

        # 2. Conflicting cleanup Lambda (wrong Role even with matching RunId tag) blocks install.
        aws2 = FakeAWS()
        guard2 = _new_guard(aws2)
        fn_name = f"{TEST_RUN}-expiry-cleanup"
        aws2.lambdas[fn_name] = {
            "FunctionName": fn_name,
            "FunctionArn": f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:{fn_name}",
            "Role": f"arn:aws:iam::{TEST_ACCOUNT}:role/foreign-admin-role",
            "Runtime": "python3.12",
            "Handler": "foreign.handler",
            "ZipFile": b"foreign-code",
            "Environment": {"Variables": {"RUN_ID": TEST_RUN, "EXPECTED_ACCOUNT": TEST_ACCOUNT, "EXPECTED_REGION": REGION}},
            "Tags": {RUN_TAG_KEY: TEST_RUN, "ManagedBy": "rhizome-cloudproto-aws-guard"},
            "State": "Active",
            "LastUpdateStatus": "Successful",
        }
        with self.assertRaisesRegex(GuardStateError, "unowned or ambiguous cleanup function"):
            guard2.install()
        self.assertEqual(aws2.lambdas[fn_name]["ZipFile"], b"foreign-code")

        # 3. Conflicting expiry schedule blocks install; conflicting rehearsal schedule blocks rehearse before seeding.
        aws3 = FakeAWS()
        guard3 = _new_guard(aws3)
        sched_name = f"{TEST_RUN}-expiry-cleanup"
        aws3.schedules[sched_name] = {
            "Name": sched_name,
            "GroupName": "default",
            "State": "ENABLED",
            "Target": {
                "Arn": f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:other-fn",
                "RoleArn": f"arn:aws:iam::{TEST_ACCOUNT}:role/other-role",
                "Input": json.dumps({"other": True}),
            },
        }
        with self.assertRaisesRegex(GuardStateError, "unowned or ambiguous expiry schedule"):
            guard3.install()
        self.assertEqual(
            aws3.schedules[sched_name]["Target"]["Arn"],
            f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:other-fn",
        )

        # Cleanly install on fresh FakeAWS and test conflicting rehearsal schedule + tampered guard verification.
        aws4 = FakeAWS()
        guard4 = _new_guard(aws4)
        info4 = guard4.install()

        rsched_name = f"{TEST_RUN}-expiry-rehearsal"
        aws4.schedules[rsched_name] = {
            "Name": rsched_name,
            "GroupName": "default",
            "State": "ENABLED",
            "Target": {
                "Arn": info4.lambda_arn,
                "RoleArn": f"arn:aws:iam::{TEST_ACCOUNT}:role/foreign-scheduler-role",
                "Input": json.dumps({"run": TEST_RUN, "account": TEST_ACCOUNT, "region": REGION, "reason": "rehearsal", "keep_guard": True}),
            },
        }
        with self.assertRaisesRegex(GuardStateError, "conflicting or ambiguous schedule"):
            guard4.rehearse()
        self.assertNotIn(f"{TEST_RUN}-rehearsal", aws4.stacks)
        self.assertNotIn(f"{TEST_RUN}-{TEST_ACCOUNT}-rehearsal", aws4.buckets)
        self.assertIn(rsched_name, aws4.schedules)
        del aws4.schedules[rsched_name]

        # Conflicting rehearsal schedule appearing mid-rehearsal (ConflictException race)
        # refuses overwrite AND recovery cleans only seeded rehearsal resources without touching the foreign schedule.
        orig_create_key = aws4._kms_client
        injected_conflict = {"done": False}

        def race_kms_client() -> Any:
            real_kms = orig_create_key()
            real_create_alias = real_kms.create_alias

            def create_alias_with_race(AliasName: str, TargetKeyId: str) -> dict[str, Any]:
                res = real_create_alias(AliasName=AliasName, TargetKeyId=TargetKeyId)
                if not injected_conflict["done"]:
                    injected_conflict["done"] = True
                    aws4.schedules[rsched_name] = {
                        "Name": rsched_name,
                        "GroupName": "default",
                        "State": "ENABLED",
                        "Target": {
                            "Arn": f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:raced-foreign-fn",
                            "RoleArn": f"arn:aws:iam::{TEST_ACCOUNT}:role/raced-foreign-role",
                            "Input": json.dumps({"other": True}),
                        },
                    }
                return res

            real_kms.create_alias = create_alias_with_race
            return real_kms

        with (
            mock.patch.object(aws4, "_kms_client", side_effect=race_kms_client),
            self.assertRaisesRegex(GuardStateError, "unowned or ambiguous rehearsal schedule"),
        ):
            guard4.rehearse()
        self.assertIn(rsched_name, aws4.schedules)
        self.assertEqual(
            aws4.schedules[rsched_name]["Target"]["Arn"],
            f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:raced-foreign-fn",
        )
        self.assertNotIn(f"{TEST_RUN}-rehearsal", aws4.stacks)
        self.assertNotIn(f"{TEST_RUN}-{TEST_ACCOUNT}-rehearsal", aws4.buckets)
        del aws4.schedules[rsched_name]

        # Tampered expiry schedule MAC fails _require_installed_guard().
        orig_input = aws4.schedules[info4.schedule_name]["Target"]["Input"]
        tampered = json.loads(orig_input)
        tampered["auth_mac"] = "f" * 64
        aws4.schedules[info4.schedule_name]["Target"]["Input"] = json.dumps(tampered)
        with self.assertRaisesRegex(GuardStateError, "authentication verification"):
            guard4.create()
        aws4.schedules[info4.schedule_name]["Target"]["Input"] = orig_input

        # 4. Ambiguous schedule ownership on close: target Lambda deleted out-of-band -> refuses to delete schedule.
        aws5 = FakeAWS()
        guard5 = _new_guard(aws5)
        guard5.install()
        del aws5.lambdas[f"{TEST_RUN}-expiry-cleanup"]
        with self.assertRaises(ResidualResourcesError) as ctx5:
            guard5.close()
        self.assertFalse(ctx5.exception.report.guard_removed)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws5.schedules)

        # 5. Ambiguous schedule ownership on close: scheduler role missing RunId tag -> refuses to delete schedule.
        aws6 = FakeAWS()
        guard6 = _new_guard(aws6)
        guard6.install()
        aws6.iam_roles[f"{TEST_RUN}-expiry-scheduler-role"]["Tags"] = []
        with self.assertRaises(ResidualResourcesError) as ctx6:
            guard6.close()
        self.assertFalse(ctx6.exception.report.guard_removed)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws6.schedules)

        # 6. Ambiguous cleanup Lambda role on close -> refuses to delete BOTH schedule and Lambda.
        aws7 = FakeAWS()
        guard7 = _new_guard(aws7)
        guard7.install()
        aws7.lambdas[f"{TEST_RUN}-expiry-cleanup"]["Role"] = (
            f"arn:aws:iam::{TEST_ACCOUNT}:role/foreign-role"
        )
        with self.assertRaises(ResidualResourcesError) as ctx7:
            guard7.close()
        self.assertFalse(ctx7.exception.report.guard_removed)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws7.schedules)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws7.lambdas)

        # 7. Non-guard Lambda tagged with RunId but pointing to a foreign role -> refuses delete & keeps guard armed.
        aws8 = FakeAWS()
        guard8 = _new_guard(aws8)
        guard8.install()
        bad_non_guard_fn = f"{TEST_RUN}-authorizer-always-allow"
        aws8.lambdas[bad_non_guard_fn] = {
            "FunctionName": bad_non_guard_fn,
            "FunctionArn": f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:{bad_non_guard_fn}",
            "Role": f"arn:aws:iam::{TEST_ACCOUNT}:role/shared-prod-role",
            "Tags": {RUN_TAG_KEY: TEST_RUN},
            "State": "Active",
            "ZipFile": b"",
            "Environment": {"Variables": {}},
        }
        with self.assertRaises(ResidualResourcesError) as ctx8:
            guard8.close()
        self.assertFalse(ctx8.exception.report.guard_removed)
        self.assertIn(bad_non_guard_fn, aws8.lambdas)
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws8.schedules)

        # 8. Clearly foreign run-prefixed schedule targeting unrelated Lambda/role is untouched and does not block close.
        aws9 = FakeAWS()
        guard9 = _new_guard(aws9)
        guard9.install()
        foreign_sched = f"{TEST_RUN}-other-team"
        aws9.schedules[foreign_sched] = {
            "Name": foreign_sched,
            "GroupName": "default",
            "State": "ENABLED",
            "Target": {
                "Arn": f"arn:aws:lambda:{REGION}:{TEST_ACCOUNT}:function:other-team-fn",
                "RoleArn": f"arn:aws:iam::{TEST_ACCOUNT}:role/other-team-role",
                "Input": json.dumps({"team": "other"}),
            },
        }
        rep9 = guard9.close()
        self.assertTrue(rep9.is_clean)
        self.assertTrue(rep9.guard_removed)
        self.assertIn(foreign_sched, aws9.schedules)
        self.assertNotIn(f"{TEST_RUN}-expiry-cleanup", aws9.schedules)

    def test_g05_fail_closed_discovery_partial_errors_and_real_deletion_order(self) -> None:
        # 1. Account list / run-prefixed AccessDenied must fail closed (never appear clean).
        aws1 = FakeAWS()
        guard1 = _new_guard(aws1)
        aws1.deny_cognito_list = True
        with self.assertRaises(ClientError):
            guard1.inventory()
        aws1.deny_cognito_list = False

        aws1.deny_avp_list = True
        with self.assertRaises(ClientError):
            guard1.inventory()
        aws1.deny_avp_list = False

        blocked_bucket = f"{TEST_RUN}-blocked-tags"
        aws1.buckets[blocked_bucket] = {
            "Name": blocked_bucket,
            "Owner": TEST_ACCOUNT,
            "PublicAccessBlock": {},
            "Versioning": "Suspended",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "Versions": [],
            "DeleteMarkers": [],
            "Uploads": [],
        }
        aws1.deny_bucket_tagging.add(blocked_bucket)
        with self.assertRaises(ClientError):
            guard1.inventory()

        # 2. Partial S3 delete_objects error in list_objects_v2 path fails closed and keeps guard armed.
        aws2 = FakeAWS()
        guard2 = _new_guard(aws2)
        guard2.install()
        unversioned = f"{TEST_RUN}-unversioned"
        aws2.buckets[unversioned] = {
            "Name": unversioned,
            "Owner": TEST_ACCOUNT,
            "PublicAccessBlock": {},
            "Versioning": "Suspended",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "Versions": [{"Key": "stuck.bin", "VersionId": "null", "Body": b"x"}],
            "DeleteMarkers": [],
            "Uploads": [],
        }
        aws2.fail_s3_delete_keys.add("stuck.bin")
        with self.assertRaises(ResidualResourcesError) as ctx2:
            guard2.close()
        self.assertFalse(ctx2.exception.report.guard_removed)
        self.assertTrue(any("s3:delete_objects" in e for e in ctx2.exception.report.errors))
        self.assertIn(f"{TEST_RUN}-expiry-cleanup", aws2.schedules)

        # 3. Partial ECR batch_delete_image failures fail closed and keep guard armed.
        aws3 = FakeAWS()
        guard3 = _new_guard(aws3)
        guard3.install()
        aws3.ecr_repos[f"{TEST_RUN}-repo"] = {
            "repositoryName": f"{TEST_RUN}-repo",
            "repositoryArn": f"arn:aws:ecr:{REGION}:{TEST_ACCOUNT}:repository/{TEST_RUN}-repo",
            "tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}],
            "images": [{"imageDigest": "sha256:stuck"}],
        }
        aws3.fail_ecr_delete_digests.add("sha256:stuck")
        with self.assertRaises(ResidualResourcesError) as ctx3:
            guard3.close()
        self.assertFalse(ctx3.exception.report.guard_removed)
        self.assertTrue(any("ecr:batch_delete_image" in e for e in ctx3.exception.report.errors))

        # 4. Cognito pool with domain + mutually cross-referencing security groups delete cleanly in order.
        aws4 = FakeAWS()
        guard4 = _new_guard(aws4)
        guard4.install()
        aws4.cognito_pools["us-east-1_dompool"] = {
            "Id": "us-east-1_dompool",
            "Name": f"{TEST_RUN}-users",
            "Domain": f"{TEST_RUN}-auth",
            "UserPoolTags": {RUN_TAG_KEY: TEST_RUN},
        }
        vpc_id = aws4.next_id("vpc")
        aws4.vpcs[vpc_id] = {
            "VpcId": vpc_id,
            "CidrBlock": "10.99.0.0/22",
            "State": "available",
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}, {"Key": "Name", "Value": f"{TEST_RUN}-vpc"}],
        }
        sg_a = aws4.next_id("sg")
        sg_b = aws4.next_id("sg")
        aws4.security_groups[sg_a] = {
            "GroupId": sg_a,
            "GroupName": f"{TEST_RUN}-sg-a",
            "VpcId": vpc_id,
            "IpPermissions": [{"IpProtocol": "tcp", "FromPort": 443, "ToPort": 443, "UserIdGroupPairs": [{"GroupId": sg_b}]}],
            "IpPermissionsEgress": [{"IpProtocol": "tcp", "FromPort": 443, "ToPort": 443, "UserIdGroupPairs": [{"GroupId": sg_b}]}],
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}, {"Key": "Name", "Value": f"{TEST_RUN}-sg-a"}],
        }
        aws4.security_groups[sg_b] = {
            "GroupId": sg_b,
            "GroupName": f"{TEST_RUN}-sg-b",
            "VpcId": vpc_id,
            "IpPermissions": [{"IpProtocol": "tcp", "FromPort": 443, "ToPort": 443, "UserIdGroupPairs": [{"GroupId": sg_a}]}],
            "IpPermissionsEgress": [{"IpProtocol": "tcp", "FromPort": 443, "ToPort": 443, "UserIdGroupPairs": [{"GroupId": sg_a}]}],
            "Tags": [{"Key": RUN_TAG_KEY, "Value": TEST_RUN}, {"Key": "Name", "Value": f"{TEST_RUN}-sg-b"}],
        }
        rep4 = guard4.close()
        self.assertTrue(rep4.is_clean)
        self.assertTrue(rep4.guard_removed)
        self.assertEqual(aws4.cognito_pools, {})
        self.assertEqual(aws4.security_groups, {})
        self.assertEqual(aws4.vpcs, {})


if __name__ == "__main__":
    unittest.main()
