"""Local admission limits for one synthetic, single-region AWS experiment."""

import math
import re
from dataclasses import dataclass
from time import monotonic

REGION = "us-east-1"
MAX_HOURS = 2
LIMIT = 25
MAX_REQUESTS = 80_000
MAX_BYTES = 8 * 1024**3


def forecast():
    # Planning allowances in USD, rounded up. No claim of a hard billing cap.
    return {
        "hosts_including_ecs": 2 * MAX_HOURS * 0.20,
        "volumes_and_images": 2.0,
        "nat_and_addresses": MAX_HOURS * 0.15,
        "transfer": MAX_BYTES / 1024**3 * 0.25,
        "control_plane_and_requests": MAX_REQUESTS * 0.0001,
        "keys_and_logs": 4.0,
        "retry_and_teardown": 3.0,
    }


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


def preflight(session, expected, runtime):
    principal = verify_account(session, expected)
    if runtime == "managed":
        # Creating a cluster in a new account can create a shared role.
        for role in ("AWSServiceRoleForECS", "AWSServiceRoleForECSCompute"):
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
    amount = sum(forecast().values())
    if not math.isfinite(amount) or amount >= LIMIT:
        raise RuntimeError("forecast exceeds experiment limit")
    return principal


@dataclass
class Limits:
    started: float
    requests: int = 0
    transferred: int = 0

    def check(self, *, size=0):
        self.requests += 1
        self.transferred += size
        if self.requests > MAX_REQUESTS or self.transferred > MAX_BYTES:
            raise RuntimeError("driver request or transfer limit")
        if monotonic() - self.started >= MAX_HOURS * 3600 - 900:
            raise TimeoutError("reserve remaining time for cleanup")
