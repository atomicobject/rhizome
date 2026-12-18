#!/usr/bin/env python3
"""Deploy an existing Rhizome Cloud stack safely via CloudFormation change sets.

Preserves out-of-band account parameters/secrets, rejects unsafe replacements
of stateful resources, syncs immutable web/cloud/dist assets to the OAC S3
bucket, invalidates CloudFront, and smoke-tests the CloudFront HTTPS origin.
"""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import time
import urllib.request

CLOUD_INPUT_PATHS = (
    "go.mod",
    "go.sum",
    "pkg/fileio",
    "tools/cloudproto/aws/cloudsplit",
    "tools/cloudproto/aws/direct",
    "tools/cloudproto/aws/nitropool",
    "tools/cloudproto/aws/attestation",
    "tools/cloudproto/aws/modelbroker",
    "tools/cloudproto/internal",
    "tools/cloudproto/cmd/cloudguest",
    "services/rhizome-cloud",
    "web/cloud",
    "web/package.json",
    "web/package-lock.json",
)
SHA_RE = re.compile(r"[a-f0-9]{40}")

ALLOWED_CHANGE_RESOURCES = {
    "PolicyTaskDefinition",
    "PolicyService",
    "RouterTaskDefinition",
    "RouterService",
    "Distribution",
    "PolicyInternalAlb",
    "PolicyTargetGroup",
    "PolicyAlbListener",
    "PolicyVpcOrigin",
    "RouterInternalAlb",
    "RouterTargetGroup",
    "RouterAlbListener",
    "RouterVpcOrigin",
    "PublisherInternalAlb",
    "PublisherTargetGroup",
    "PublisherAlbListener",
    "PublisherVpcOrigin",
    "PublisherInstance",
}

FORBIDDEN_REPLACE_RESOURCES = {
    "Distribution",
    "AssetsBucket",
    "ObjectsBucket",
    "PolicyStateTable",
    "AssignmentsTable",
    "PolicyStateKey",
    "PolicyRepository",
    "RouterRepository",
    "PublisherRepository",
    "PolicySecrets",
    "RouterSecrets",
    "PublisherSecrets",
    "Vpc",
}


def aws(*args):
    result = subprocess.run(
        ["aws", *args, "--output", "json", "--no-cli-pager"],
        check=True,
        capture_output=True,
        text=True,
    )
    return json.loads(result.stdout) if result.stdout.strip() else {}


def checked_changes(changes):
    """Reject any deletion or replacement of protected stateful resources."""
    for change in changes:
        res = change["ResourceChange"]
        logical = res["LogicalResourceId"]
        action = res["Action"]
        replacement = res.get("Replacement", "False")
        if logical in FORBIDDEN_REPLACE_RESOURCES and (action == "Remove" or replacement != "False"):
            raise ValueError(f"unsafe stateful change: {logical} {action} replacement={replacement}")
        if logical not in ALLOWED_CHANGE_RESOURCES:
            raise ValueError(f"unexpected deployment change: {logical} {action}")
        if action == "Remove":
            raise ValueError(f"unsafe resource removal: {logical}")


def stack_outputs(stack):
    return {item["OutputKey"]: item["OutputValue"] for item in stack.get("Outputs", [])}


def stack_params(stack):
    return {item["ParameterKey"]: item["ParameterValue"] for item in stack.get("Parameters", [])}


def tree_fingerprint(repo_root, commit):
    """Deterministic SHA-256 over committed Git tree entries affecting Rhizome Cloud."""
    if not SHA_RE.fullmatch(commit):
        raise ValueError("commit must be a 40-char lowercase SHA")
    cmd = ["git", "ls-tree", "-r", commit, "--", *CLOUD_INPUT_PATHS]
    result = subprocess.run(cmd, cwd=repo_root, check=True, capture_output=True, text=True)
    h = hashlib.sha256()
    for line in sorted(result.stdout.splitlines()):
        h.update(line.encode("utf-8"))
        h.update(b"\n")
    return h.hexdigest()


def check_unchanged(stack_name, repo_root, source_commit, github_output=None):
    stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
    params = stack_params(stack)
    live_tag = params.get("ImageTag", "")
    unchanged = False
    if SHA_RE.fullmatch(live_tag) and params.get("EnableService") == "true":
        if tree_fingerprint(repo_root, live_tag) == tree_fingerprint(repo_root, source_commit):
            unchanged = True
    if github_output:
        with open(github_output, "a", encoding="utf-8") as fh:
            fh.write(f"unchanged={'true' if unchanged else 'false'}\n")
    print(f"Rhizome Cloud inputs unchanged: {unchanged} (live={live_tag or 'bootstrap'})")
    return unchanged


def wait_for_stack(stack_name, deadline):
    while time.monotonic() < deadline:
        stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
        if not stack.get("StackStatus", "").endswith("_IN_PROGRESS"):
            return stack
        time.sleep(15)
    raise TimeoutError("CloudFormation stack did not settle")


def sync_assets_and_invalidate(outputs, dist_dir):
    bucket = outputs["AssetsBucketName"]
    dist_id = outputs["DistributionId"]
    subprocess.run(
        [
            "aws",
            "s3",
            "sync",
            str(dist_dir),
            f"s3://{bucket}/",
            "--delete",
            "--no-cli-pager",
        ],
        check=True,
    )
    aws(
        "cloudfront",
        "create-invalidation",
        "--distribution-id",
        dist_id,
        "--paths",
        "/index.html",
        "/bundle-manifest.json",
    )


def smoke_test_https(origin):
    req = urllib.request.Request(origin + "/", method="GET")
    with urllib.request.urlopen(req, timeout=20) as resp:
        if resp.status != 200:
            raise ValueError(f"CloudFront origin returned HTTP {resp.status}")
        body = resp.read(4096).decode("utf-8", errors="replace")
        if "<html" not in body.lower():
            raise ValueError("CloudFront origin did not serve index.html")
    print(f"Smoke test passed: {origin}/ returned 200 OK")


def deploy_stack(stack_name, image_tag, deployment_id, enable_service=False, assets_dir=None, timeout_minutes=30):
    if not SHA_RE.fullmatch(image_tag):
        raise ValueError("image_tag must be a 40-char lowercase commit SHA")
    stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
    params = stack_params(stack)
    overrides = []
    for key in sorted(params):
        if key == "ImageTag":
            overrides.append({"ParameterKey": key, "ParameterValue": image_tag})
        elif key == "DeploymentId":
            overrides.append({"ParameterKey": key, "ParameterValue": deployment_id})
        elif key == "EnableService" and enable_service:
            overrides.append({"ParameterKey": key, "ParameterValue": "true"})
        else:
            overrides.append({"ParameterKey": key, "UsePreviousValue": True})

    cs_name = f"rhizome-cloud-{deployment_id[:24]}"
    aws(
        "cloudformation",
        "create-change-set",
        "--stack-name",
        stack_name,
        "--change-set-name",
        cs_name,
        "--use-previous-template",
        "--capabilities",
        "CAPABILITY_IAM",
        "--parameters",
        json.dumps(overrides),
    )

    deadline = time.monotonic() + timeout_minutes * 60
    while time.monotonic() < deadline:
        desc = aws(
            "cloudformation",
            "describe-change-set",
            "--stack-name",
            stack_name,
            "--change-set-name",
            cs_name,
        )
        status = desc.get("Status", "")
        if status == "CREATE_COMPLETE":
            checked_changes(desc.get("Changes", []))
            aws(
                "cloudformation",
                "execute-change-set",
                "--stack-name",
                stack_name,
                "--change-set-name",
                cs_name,
            )
            settled = wait_for_stack(stack_name, deadline)
            if settled["StackStatus"] not in ("UPDATE_COMPLETE", "CREATE_COMPLETE"):
                raise ValueError(f"stack update failed: {settled['StackStatus']}")
            break
        if status == "FAILED":
            reason = desc.get("StatusReason", "")
            if "didn't contain changes" in reason:
                print("No CloudFormation changes required.")
                break
            raise ValueError(f"change set failed: {reason}")
        time.sleep(5)

    final_stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
    outputs = stack_outputs(final_stack)
    if assets_dir:
        sync_assets_and_invalidate(outputs, Path(assets_dir))
    if outputs.get("CloudFrontOrigin"):
        smoke_test_https(outputs["CloudFrontOrigin"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--stack", required=True)
    parser.add_argument("--check-unchanged", action="store_true")
    parser.add_argument("--source-repo", type=Path)
    parser.add_argument("--source-commit", default="")
    parser.add_argument("--github-output", default="")
    parser.add_argument("--image-tag", default="")
    parser.add_argument("--deployment-id", default="")
    parser.add_argument("--enable-service", action="store_true")
    parser.add_argument("--assets-dir", default="")
    args = parser.parse_args()

    if args.check_unchanged:
        check_unchanged(args.stack, args.source_repo, args.source_commit, args.github_output or None)
        return
    if not args.image_tag or not args.deployment_id:
        raise SystemExit("--image-tag and --deployment-id are required")
    deploy_stack(
        args.stack,
        args.image_tag,
        args.deployment_id,
        enable_service=args.enable_service,
        assets_dir=args.assets_dir or None,
    )


if __name__ == "__main__":
    main()
