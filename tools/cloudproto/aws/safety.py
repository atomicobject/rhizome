"""Local admission limits for one synthetic, single-region AWS experiment."""

import math
import re
from dataclasses import dataclass, field
from threading import Lock
from time import monotonic

REGION = "us-east-1"
MAX_HOURS = 2
LIMIT = 25
MAX_REQUESTS = 80_000
MAX_BYTES = 8 * 1024**3
MAX_STARTS = 30
RELAY_REQUESTS = 12_000


def forecast():
    # Planning allowances in USD, rounded up. No claim of a hard billing cap.
    return {
        "hosts_including_ecs": 2 * MAX_HOURS * 0.20,
        "volumes_and_images": 1.0,
        "nat_and_addresses": MAX_HOURS * 0.15,
        "transfer": MAX_BYTES / 1024**3 * 0.25,
        "workstation_api_including_lambda_policy": MAX_REQUESTS * 0.000025,
        "relay_s3": MAX_STARTS * RELAY_REQUESTS * 0.000006,
        "keys_and_logs": 2.0,
        "retry_and_teardown": 2.0,
    }


def physical_host_count(ec2, subnet):
    # ECS may deregister a container instance before EC2 releases its host.
    response = ec2.describe_instances(
        IncludeManagedResources=True,
        Filters=[
            {"Name": "subnet-id", "Values": [subnet]},
            {
                "Name": "instance-state-name",
                "Values": [
                    "pending",
                    "running",
                    "stopping",
                    "stopped",
                    "shutting-down",
                ],
            },
        ],
    )
    if response.get("NextToken"):
        raise RuntimeError("unexpected instance inventory size")
    return sum(len(r["Instances"]) for r in response["Reservations"])


def verify_account(session, expected):
    if not re.fullmatch("[0-9]{12}", expected) or session.region_name != REGION:
        raise ValueError("expected a confirmed account and the experiment region")
    sts = session.client("sts")
    if sts.meta.endpoint_url != f"https://sts.{REGION}.amazonaws.com":
        raise ValueError("unexpected STS endpoint")
    caller = sts.get_caller_identity()
    if caller["Account"] != expected or caller["Arn"].endswith(":root"):
        raise PermissionError("wrong AWS account or root credentials")
    return caller["Arn"]


def preflight(session, expected, runtime, *, allow_ecs_compute_role=False):
    principal = verify_account(session, expected)
    if runtime == "managed":
        # Creating a cluster in a new account can create a shared role.
        for role in ("AWSServiceRoleForECS", "AWSServiceRoleForECSCompute"):
            if role == "AWSServiceRoleForECSCompute" and allow_ecs_compute_role:
                continue
            session.client("iam").get_role(RoleName=role)
    ec2 = session.client("ec2")
    info = ec2.describe_instance_types(InstanceTypes=["m6g.large", "c6g.large"])
    eligible = [
        t["InstanceType"]
        for t in info["InstanceTypes"]
        if t.get("NitroEnclavesSupport") == "supported"
        and "arm64" in t["ProcessorInfo"]["SupportedArchitectures"]
    ]
    if not eligible:
        raise RuntimeError("no eligible Graviton instance")
    amount = 2 * sum(forecast().values())
    if not math.isfinite(amount) or amount >= LIMIT:
        raise RuntimeError("forecast exceeds experiment limit")
    return principal


@dataclass
class Limits:
    started: float
    requests: int = 0
    transferred: int = 0

    launches: int = 0
    cleanup: bool = False
    _lock: Lock = field(default_factory=Lock)

    def check(self, *, size=0, attempt=False, launch=False):
        with self._lock:
            if self.cleanup:
                return
            self.requests += int(attempt)
            self.transferred += size
            self.launches += int(launch)
            if self.requests > MAX_REQUESTS or self.transferred > MAX_BYTES:
                raise RuntimeError("driver request or transfer limit")
            if self.launches > MAX_STARTS:
                raise RuntimeError("relay activation limit")
            if monotonic() - self.started >= MAX_HOURS * 3600 - 900:
                raise TimeoutError("reserve remaining time for cleanup")

    def begin_cleanup(self):
        # Exhausting a workload budget must never block deletion.
        with self._lock:
            self.cleanup = True

    def bind(self, session):
        # Every botocore client inherits these callbacks, including HTTP retries.
        def before_send(request, **kwargs):
            if self.cleanup:
                return
            length = request.headers.get("x-amz-decoded-content-length")
            if length is None:
                length = request.headers.get("Content-Length")
            if length is None and request.body:
                raise RuntimeError("unknown upload size")
            self.check(attempt=True, size=int(length or 0))

        def after_receive(response_dict, **kwargs):
            if response_dict and not self.cleanup:
                body = response_dict["body"]
                length = response_dict["headers"].get("content-length")
                if length is None and not isinstance(body, bytes):
                    raise RuntimeError("unknown download size")
                self.check(size=int(length) if length is not None else len(body))

        session.events.register("before-send", before_send)
        session.events.register("response-received", after_receive)
        return session

    def issuer_session(self, credentials, region):
        import boto3

        return self.bind(
            boto3.Session(
                aws_access_key_id=credentials["AccessKeyId"],
                aws_secret_access_key=credentials["SecretAccessKey"],
                aws_session_token=credentials["SessionToken"],
                region_name=region,
            )
        )
