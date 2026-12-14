#!/usr/bin/env python3
"""Deploy an existing bootstrap stack. AWS access belongs only to the operator/CI.

Use the previous template and parameters so account configuration never enters
Git, and reject any change that would replace the service or alter its resources.
"""
import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import time
import urllib.request

GATEWAY_REQUIRED = (
    "go.mod", "go.sum", "pkg/diagnostics", "pkg/fileio", "pkg/typesafe",
    "pkg/teamapi/wire", "services/team-api",
)
GATEWAY_OPTIONAL = (".dockerignore", "services/team-api/Dockerfile.dockerignore")
SHA_RE = re.compile(r"[a-f0-9]{40}")


def aws(*args):
    result = subprocess.run(["aws", *args, "--output", "json", "--no-cli-pager"],
                            check=True, capture_output=True, text=True)
    return json.loads(result.stdout) if result.stdout.strip() else {}


def checked_changes(changes):
    """Only a new task revision and an in-place service deployment are allowed."""
    for change in changes:
        resource = change["ResourceChange"]
        logical = resource["LogicalResourceId"]
        if logical == "TaskDefinition" and resource["Action"] == "Modify":
            continue
        if logical == "Gateway" and resource["Action"] in ("Add", "Modify"):
            if resource.get("Replacement", "False") == "False":
                continue
        raise ValueError(f"unsafe deployment change: {logical} {resource['Action']}")


def stack_outputs(stack):
    return {item["OutputKey"]: item["OutputValue"] for item in stack.get("Outputs", [])}


def wait_for_revision(service_arn, task_arn, deadline):
    # Match the canary deployment to the requested task definition. An ACTIVE
    # Express service, or a stable old task after rollback, is not success.
    cluster, service = service_arn.split(":service/", 1)[1].split("/", 1)
    while time.monotonic() < deadline:
        active = aws("ecs", "describe-express-gateway-service", "--service-arn", service_arn)["service"]
        configs = active.get("activeConfigurations", [])
        desired = next((c for c in configs if c["taskDefinitionArn"] == task_arn), None)
        if configs and desired is None:
            raise ValueError("requested task revision is no longer active; deployment may have rolled back")
        history = aws("ecs", "list-service-deployments", "--cluster", cluster, "--service", service)["serviceDeployments"]
        matches = [d for d in history if desired and d["targetServiceRevisionArn"] == desired["serviceRevisionArn"]]
        latest = max(matches, key=lambda d: d["createdAt"], default=None)
        if latest and latest["status"] in ("STOPPED", "STOP_REQUESTED", "ROLLBACK_REQUESTED", "ROLLBACK_IN_PROGRESS", "ROLLBACK_SUCCESSFUL", "ROLLBACK_FAILED"):
            raise ValueError("requested canary failed or rolled back: " + latest["status"])
        details = aws("ecs", "describe-services", "--cluster", cluster, "--services", service)
        if details.get("failures"):
            raise ValueError("ECS service lookup failed")
        item = details["services"][0]
        revisions = item.get("currentServiceRevisions", [])
        if (latest and latest["status"] == "SUCCESSFUL"
                and len(revisions) == 1 and revisions[0]["arn"] == desired["serviceRevisionArn"]
                and item["desiredCount"] == 1 and item["runningCount"] == 1 and item["pendingCount"] == 0):
            print("Canary successful: requested ARM64 task revision, one running task")
            return
        time.sleep(15)
    raise TimeoutError("ECS did not converge on the requested single-task revision")


def wait_for_stack(stack_name, deadline):
    """Return the stack once no operation, including an update rollback, is in
    progress. The CLI has no waiter for update rollbacks."""
    while time.monotonic() < deadline:
        stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
        if not stack.get("StackStatus", "").endswith("_IN_PROGRESS"):
            return stack
        time.sleep(15)
    raise TimeoutError("CloudFormation stack did not settle")


UNSETTLED = ("PENDING", "IN_PROGRESS", "STOP_REQUESTED", "ROLLBACK_REQUESTED", "ROLLBACK_IN_PROGRESS")


def wait_until_settled(service_arn, deadline):
    """Wait until no ECS deployment is still running or rolling back, so ALB
    settings apply to the load balancer that survives."""
    cluster, service = service_arn.split(":service/", 1)[1].split("/", 1)
    while time.monotonic() < deadline:
        history = aws("ecs", "list-service-deployments", "--cluster", cluster, "--service", service)["serviceDeployments"]
        if not any(d["status"] in UNSETTLED for d in history):
            return
        time.sleep(15)
    raise TimeoutError("ECS deployments did not settle")


def configure_alb(arn):
    aws("elbv2", "modify-load-balancer-attributes", "--load-balancer-arn", arn,
        "--attributes", "Key=idle_timeout.timeout_seconds,Value=300",
        "Key=routing.http.xff_header_processing.mode,Value=append",
        "Key=routing.http.xff_client_port.enabled,Value=false")
    attrs = {a["Key"]: a["Value"] for a in aws("elbv2", "describe-load-balancer-attributes", "--load-balancer-arn", arn)["Attributes"]}
    expected = {"idle_timeout.timeout_seconds": "300", "routing.http.xff_header_processing.mode": "append", "routing.http.xff_client_port.enabled": "false"}
    if any(attrs.get(k) != v for k, v in expected.items()):
        raise ValueError("ALB timeout or trusted forwarding verification failed")
    print("ALB verified: idle timeout 300 s; X-Forwarded-For append; client port disabled")


def verify_ingress(outputs):
    lb = aws("elbv2", "describe-load-balancers", "--load-balancer-arns", outputs["LoadBalancerArn"])["LoadBalancers"][0]
    lb_groups = set(lb["SecurityGroups"])
    groups = [group.rsplit("/", 1)[-1] for group in outputs["ServiceSecurityGroups"].split(",") if group]
    if not groups:
        raise ValueError("no task security groups were returned")
    rules = aws("ec2", "describe-security-groups", "--group-ids", *groups)["SecurityGroups"]
    for group in rules:
        for rule in group["IpPermissions"]:
            # A direct connection to the task must never be able to spoof XFF.
            if rule.get("IpRanges") or rule.get("Ipv6Ranges") or rule.get("PrefixListIds"):
                raise ValueError("task ingress permits CIDR/prefix-list access; require ALB security groups only")
            if any(p["GroupId"] not in lb_groups for p in rule.get("UserIdGroupPairs", [])):
                raise ValueError("task ingress permits a security group other than the ALB")
    print("Task ingress verified: ALB security groups only")


def smoke(endpoint):
    if not endpoint.startswith("https://"):
        endpoint = "https://" + endpoint
    # No auth headers, redirects, custom CA overrides, or provider traffic.
    class NoRedirect(urllib.request.HTTPRedirectHandler):
        def redirect_request(self, req, fp, code, msg, headers, newurl):
            return None
    opener = urllib.request.build_opener(NoRedirect())
    with opener.open(endpoint.rstrip("/") + "/healthz", timeout=20) as response:
        if response.status != 200:
            raise ValueError("HTTPS health check failed")
    print("HTTPS /healthz: 200")


def gateway_fingerprint(repo_root: Path, commit: str) -> str | None:
    """Compute a deterministic content fingerprint of all Docker build inputs at commit."""
    if not SHA_RE.fullmatch(commit):
        return None
    check = subprocess.run(
        ["git", "-C", str(repo_root), "cat-file", "-e", f"{commit}^{{commit}}"],
        capture_output=True, text=True,
    )
    if check.returncode != 0:
        return None
    entries = []
    for path in sorted(GATEWAY_REQUIRED + GATEWAY_OPTIONAL):
        result = subprocess.run(
            ["git", "-C", str(repo_root), "ls-tree", "-z", commit, "--", path],
            capture_output=True, text=True,
        )
        if result.returncode != 0:
            return None
        output = result.stdout
        if not output:
            if path in GATEWAY_REQUIRED:
                return None
            entries.append([path, "absent", "absent", "absent"])
            continue
        metadata, found = output.removesuffix("\0").split("\t")
        mode, kind, oid = metadata.split()
        if found != path or not SHA_RE.fullmatch(oid):
            return None
        entries.append([path, mode, kind, oid])
    return hashlib.sha256(
        json.dumps(entries, separators=(",", ":"), ensure_ascii=True).encode()
    ).hexdigest()


def live_matches_source(stack_name: str, source_repo: Path, source_commit: str) -> tuple[bool, dict]:
    """Return True when the live ECS service is healthy and its deployed image has identical build inputs."""
    target_fp = gateway_fingerprint(source_repo, source_commit)
    if not target_fp:
        return False, {}
    stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
    if stack.get("StackStatus") not in {"CREATE_COMPLETE", "UPDATE_COMPLETE"}:
        return False, stack
    params = {p["ParameterKey"]: p.get("ParameterValue", "") for p in stack.get("Parameters", [])}
    outputs = stack_outputs(stack)
    if params.get("EnableService") != "true":
        return False, stack
    current_tag = params.get("ImageTag", "")
    if not SHA_RE.fullmatch(current_tag):
        return False, stack
    required_outputs = ("ServiceArn", "LoadBalancerArn", "Endpoint", "ServiceSecurityGroups", "RepositoryUri")
    if any(not outputs.get(key) for key in required_outputs):
        return False, stack
    if gateway_fingerprint(source_repo, current_tag) != target_fp:
        return False, stack
    resource = aws("cloudformation", "describe-stack-resource", "--stack-name", stack_name,
                   "--logical-resource-id", "TaskDefinition")
    task_arn = resource["StackResourceDetail"]["PhysicalResourceId"]
    task_def = aws("ecs", "describe-task-definition", "--task-definition", task_arn)["taskDefinition"]
    expected_image = f"{outputs['RepositoryUri']}:{current_tag}"
    containers = task_def.get("containerDefinitions", [])
    if not any(c.get("name") == "Main" and c.get("image") == expected_image for c in containers):
        return False, stack
    service_arn = outputs["ServiceArn"]
    cluster, service = service_arn.split(":service/", 1)[1].split("/", 1)
    history = aws("ecs", "list-service-deployments", "--cluster", cluster, "--service", service)["serviceDeployments"]
    if any(d.get("status") in UNSETTLED for d in history):
        return False, stack
    active = aws("ecs", "describe-express-gateway-service", "--service-arn", service_arn)["service"]
    configs = active.get("activeConfigurations", [])
    desired = next((c for c in configs if c.get("taskDefinitionArn") == task_arn), None)
    if desired is None:
        return False, stack
    details = aws("ecs", "describe-services", "--cluster", cluster, "--services", service)
    if details.get("failures") or not details.get("services"):
        return False, stack
    item = details["services"][0]
    revisions = item.get("currentServiceRevisions", [])
    if not (len(revisions) == 1 and revisions[0].get("arn") == desired.get("serviceRevisionArn")
            and item.get("desiredCount") == 1 and item.get("runningCount") == 1 and item.get("pendingCount") == 0):
        return False, stack
    return True, stack


def verify_unchanged(stack_name: str, source_repo: Path, source_commit: str) -> bool:
    """Verify ALB, ingress, and HTTPS when the live service already matches source_commit inputs."""
    matched, stack = live_matches_source(stack_name, source_repo, source_commit)
    if not matched:
        print("Gateway inputs changed or live service not converged; full deployment required")
        return False
    outputs = stack_outputs(stack)
    params = {p["ParameterKey"]: p.get("ParameterValue", "") for p in stack.get("Parameters", [])}
    print(f"Gateway inputs unchanged from live revision {params.get('ImageTag')}; verifying live service")
    wait_until_settled(outputs["ServiceArn"], time.monotonic() + 300)
    configure_alb(outputs["LoadBalancerArn"])
    verify_ingress(outputs)
    smoke(outputs["Endpoint"])
    return True


def deploy(stack_name, tag, deployment_id):
    if not re.fullmatch(r"[a-f0-9]{40}", tag):
        raise ValueError("image tag must be a full Git commit SHA")
    previous = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
    outputs = stack_outputs(previous)
    registry, repo = outputs["RepositoryUri"].split("/", 1)
    aws("ecr", "describe-images", "--registry-id", registry.split(".")[0], "--repository-name", repo, "--image-ids", f"imageTag={tag}")
    params = [{"ParameterKey": p["ParameterKey"], "UsePreviousValue": True} for p in previous["Parameters"]
              if p["ParameterKey"] not in ("ImageTag", "DeploymentId", "EnableService")]
    params += [{"ParameterKey": k, "ParameterValue": v} for k, v in {"ImageTag":tag, "DeploymentId":deployment_id, "EnableService":"true"}.items()]
    change_set = "team-api-" + deployment_id
    aws("cloudformation", "create-change-set", "--stack-name", stack_name, "--change-set-name", change_set,
        "--change-set-type", "UPDATE", "--use-previous-template", "--parameters", json.dumps(params), "--capabilities", "CAPABILITY_IAM")
    aws("cloudformation", "wait", "change-set-create-complete", "--stack-name", stack_name, "--change-set-name", change_set)
    change = aws("cloudformation", "describe-change-set", "--stack-name", stack_name, "--change-set-name", change_set)
    if change.get("NextToken"):
        raise ValueError("unexpected paginated change set")
    checked_changes(change.get("Changes", []))
    # Fail before executing if a service replacement would change the hostname.
    aws("cloudformation", "execute-change-set", "--stack-name", stack_name, "--change-set-name", change_set)
    try:
        aws("cloudformation", "wait", "stack-update-complete", "--stack-name", stack_name)
        stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
        outputs = stack_outputs(stack)
        if previous_endpoint := stack_outputs(previous).get("Endpoint"):
            if outputs["Endpoint"] != previous_endpoint:
                raise ValueError("gateway endpoint changed unexpectedly")
        resource = aws("cloudformation", "describe-stack-resource", "--stack-name", stack_name, "--logical-resource-id", "TaskDefinition")
        wait_for_revision(outputs["ServiceArn"], resource["StackResourceDetail"]["PhysicalResourceId"], time.monotonic() + 2400)
    finally:
        # An automatic rollback is also an Express deployment. Restore ALB
        # settings on the surviving service even when the requested update failed.
        current = wait_for_stack(stack_name, time.monotonic() + 2400)
        surviving = stack_outputs(current)
        if "LoadBalancerArn" in surviving:
            wait_until_settled(surviving["ServiceArn"], time.monotonic() + 2400)
            configure_alb(surviving["LoadBalancerArn"])
            verify_ingress(surviving)
            smoke(surviving["Endpoint"])



if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--stack", required=True)
    parser.add_argument("--image-tag")
    parser.add_argument("--deployment-id")
    parser.add_argument("--check-unchanged", action="store_true")
    parser.add_argument("--source-repo", type=Path)
    parser.add_argument("--source-commit")
    parser.add_argument("--github-output", type=Path)
    args = parser.parse_args()
    if args.check_unchanged:
        if not args.source_repo or not args.source_commit:
            parser.error("--check-unchanged requires --source-repo and --source-commit")
        unchanged = verify_unchanged(args.stack, args.source_repo, args.source_commit)
        if args.github_output:
            with args.github_output.open("a", encoding="utf-8") as handle:
                handle.write(f"unchanged={'true' if unchanged else 'false'}\n")
    else:
        if not args.image_tag or not args.deployment_id:
            parser.error("--image-tag and --deployment-id are required")
        deploy(args.stack, args.image_tag, args.deployment_id)
