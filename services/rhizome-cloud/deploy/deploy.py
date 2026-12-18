#!/usr/bin/env python3
"""Deploy an existing Rhizome Cloud stack safely via CloudFormation change sets.

Preserves out-of-band account parameters/secrets, rejects unsafe replacements
of stateful resources (including PublisherInstance), archives versioned release
manifests & web/cloud/dist bundles for atomic rollback, updates cloudpublisher
in place via SSM, invalidates CloudFront, and smoke-tests the CloudFront origin.
"""

import argparse
import hashlib
import json
from pathlib import Path
import re
import subprocess
import tempfile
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
    "tools/cloudproto/cmd/projectionwatch",
    "tools/cloudproto/cmd/cloudseal",
    "services/rhizome-cloud",
    "web/cloud",
    "web/src",
    "web/public",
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
    "OriginVerifySecret",
    "PolicySecrets",
    "RouterSecrets",
    "PublisherSecrets",
    "PublisherInstance",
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


def verifier_key_hash(verifier_pubkey):
    trimmed = (verifier_pubkey or "").strip()
    if not trimmed:
        return ""
    return hashlib.sha256(trimmed.encode("utf-8")).hexdigest()


def tree_fingerprint(repo_root, commit, verifier_pubkey=""):
    """Deterministic SHA-256 over committed Git tree entries and verifier key."""
    if not SHA_RE.fullmatch(commit):
        raise ValueError("commit must be a 40-char lowercase SHA")
    cmd = ["git", "ls-tree", "-r", commit, "--", *CLOUD_INPUT_PATHS]
    result = subprocess.run(cmd, cwd=repo_root, check=True, capture_output=True, text=True)
    h = hashlib.sha256()
    for line in sorted(result.stdout.splitlines()):
        h.update(line.encode("utf-8"))
        h.update(b"\n")
    h.update(f"verifier={verifier_key_hash(verifier_pubkey)}\n".encode("utf-8"))
    return h.hexdigest()


def fetch_live_release_meta(assets_bucket):
    try:
        out = subprocess.run(
            ["aws", "s3", "cp", f"s3://{assets_bucket}/release-meta.json", "-", "--no-cli-pager"],
            check=True,
            capture_output=True,
            text=True,
        )
        return json.loads(out.stdout)
    except (subprocess.SubprocessError, ValueError):
        return None


def check_unchanged(stack_name, repo_root, source_commit, verifier_pubkey="", github_output=None):
    stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
    params = stack_params(stack)
    outputs = stack_outputs(stack)
    live_tag = params.get("ImageTag", "")
    unchanged = False
    if SHA_RE.fullmatch(live_tag) and params.get("EnableService") == "true":
        want_fp = tree_fingerprint(repo_root, source_commit, verifier_pubkey)
        live_fp = tree_fingerprint(repo_root, live_tag, verifier_pubkey)
        meta = fetch_live_release_meta(outputs.get("AssetsBucketName", "")) if outputs.get("AssetsBucketName") else None
        meta_matches = (
            isinstance(meta, dict)
            and meta.get("image_tag") == live_tag
            and meta.get("verifier_pubkey_sha256", "") == verifier_key_hash(verifier_pubkey)
        )
        if want_fp == live_fp and meta_matches and outputs.get("CloudFrontOrigin"):
            try:
                smoke_test_https(outputs["CloudFrontOrigin"])
                unchanged = True
            except Exception as exc:
                print(f"Live HTTPS smoke check failed during unchanged check: {exc}")
                unchanged = False
    if github_output:
        with open(github_output, "a", encoding="utf-8") as fh:
            fh.write(f"unchanged={'true' if unchanged else 'false'}\n")
    print(f"Rhizome Cloud inputs unchanged: {unchanged} (live={live_tag or 'bootstrap'})")
    return unchanged


def wait_for_stack(stack_name, deadline, sleep=time.sleep, clock=time.monotonic):
    while clock() < deadline:
        stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
        if not stack.get("StackStatus", "").endswith("_IN_PROGRESS"):
            return stack
        sleep(15)
    raise TimeoutError("CloudFormation stack did not settle")


def sync_assets_and_invalidate(outputs, dist_dir, image_tag, deployment_id, verifier_pubkey=""):
    bucket = outputs["AssetsBucketName"]
    objects_bucket = outputs.get("ObjectsBucketName", "")
    dist_id = outputs["DistributionId"]
    dist_path = Path(dist_dir)
    bundle_manifest_path = dist_path / "bundle-manifest.json"
    if not bundle_manifest_path.is_file():
        raise ValueError(f"missing compiled {bundle_manifest_path}")
    bundle_manifest = json.loads(bundle_manifest_path.read_text(encoding="utf-8"))
    bundle_digest = bundle_manifest.get("bundle_digest", "")
    if not re.fullmatch(r"sha256:[0-9a-f]{64}", bundle_digest):
        raise ValueError(f"invalid bundle_digest in {bundle_manifest_path}")

    release_meta = {
        "image_tag": image_tag,
        "deployment_id": deployment_id,
        "bundle_digest": bundle_digest,
        "verifier_pubkey_sha256": verifier_key_hash(verifier_pubkey),
        "policy_image": f"{outputs.get('PolicyRepositoryUri', '')}:{image_tag}",
        "router_image": f"{outputs.get('RouterRepositoryUri', '')}:{image_tag}",
        "publisher_image": f"{outputs.get('PublisherRepositoryUri', '')}:{image_tag}",
    }

    # Archive versioned web bundle + manifest in ObjectsBucket so rollback restores UI atomically.
    if objects_bucket:
        subprocess.run(
            ["aws", "s3", "sync", str(dist_path), f"s3://{objects_bucket}/releases/{image_tag}/web/", "--delete", "--no-cli-pager"],
            check=True,
        )
        with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False, encoding="utf-8") as tmp:
            json.dump(release_meta, tmp, indent=2, sort_keys=True)
            tmp.write("\n")
            tmp_path = Path(tmp.name)
        try:
            subprocess.run(
                ["aws", "s3", "cp", str(tmp_path), f"s3://{objects_bucket}/releases/{image_tag}/release-manifest.json", "--no-cli-pager"],
                check=True,
            )
            subprocess.run(
                ["aws", "s3", "cp", str(tmp_path), f"s3://{bucket}/release-meta.json", "--no-cli-pager"],
                check=True,
            )
        finally:
            tmp_path.unlink(missing_ok=True)

    subprocess.run(
        [
            "aws",
            "s3",
            "sync",
            str(dist_path),
            f"s3://{bucket}/",
            "--delete",
            "--exclude",
            "release-meta.json",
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
        "/release-meta.json",
    )


def restore_release_assets(outputs, image_tag):
    """Restore archived versioned web/cloud/dist + release-meta.json during image rollback."""
    bucket = outputs["AssetsBucketName"]
    objects_bucket = outputs["ObjectsBucketName"]
    dist_id = outputs["DistributionId"]
    manifest_raw = subprocess.run(
        ["aws", "s3", "cp", f"s3://{objects_bucket}/releases/{image_tag}/release-manifest.json", "-", "--no-cli-pager"],
        check=True,
        capture_output=True,
        text=True,
    ).stdout
    manifest = json.loads(manifest_raw)
    if manifest.get("image_tag") != image_tag:
        raise ValueError("archived release-manifest image_tag mismatch")
    subprocess.run(
        [
            "aws",
            "s3",
            "sync",
            f"s3://{objects_bucket}/releases/{image_tag}/web/",
            f"s3://{bucket}/",
            "--delete",
            "--exclude",
            "release-meta.json",
            "--no-cli-pager",
        ],
        check=True,
    )
    subprocess.run(
        [
            "aws",
            "s3",
            "cp",
            f"s3://{objects_bucket}/releases/{image_tag}/release-manifest.json",
            f"s3://{bucket}/release-meta.json",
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
        "/release-meta.json",
    )


def rollout_publisher_in_place(outputs, image_tag, deadline, sleep=time.sleep, clock=time.monotonic):
    instance_id = outputs.get("PublisherInstanceId", "")
    if not instance_id:
        return
    if not SHA_RE.fullmatch(image_tag):
        raise ValueError("image_tag must be a 40-char lowercase SHA")
    cmd_out = aws(
        "ssm",
        "send-command",
        "--instance-ids",
        instance_id,
        "--document-name",
        "AWS-RunShellScript",
        "--parameters",
        json.dumps(
            {
                "commands": [
                    f"echo '{image_tag}' > /etc/rhizome-publisher.tag",
                    "systemctl restart rhizome-cloudpublisher.service",
                ]
            }
        ),
    )
    command_id = cmd_out["Command"]["CommandId"]
    while clock() < deadline:
        inv = aws("ssm", "get-command-invocation", "--command-id", command_id, "--instance-id", instance_id)
        status = inv.get("Status", "")
        if status == "Success":
            return
        if status in ("Failed", "Cancelled", "TimedOut"):
            raise ValueError(f"publisher SSM rollout failed: {status}")
        sleep(5)
    raise TimeoutError("Timed out waiting for publisher in-place SSM rollout")


def smoke_test_https(origin):
    req = urllib.request.Request(origin + "/", method="GET")
    with urllib.request.urlopen(req, timeout=20) as resp:
        if resp.status != 200:
            raise ValueError(f"CloudFront origin returned HTTP {resp.status}")
        body = resp.read(4096).decode("utf-8", errors="replace")
        if "<html" not in body.lower():
            raise ValueError("CloudFront origin did not serve index.html")
    print(f"Smoke test passed: {origin}/ returned 200 OK")


def deploy_stack(
    stack_name,
    image_tag,
    deployment_id,
    enable_service=False,
    assets_dir=None,
    restore_assets=False,
    verifier_pubkey="",
    timeout_minutes=30,
    sleep=time.sleep,
    clock=time.monotonic,
):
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

    deadline = clock() + timeout_minutes * 60
    settled_cs = False
    while clock() < deadline:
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
            settled = wait_for_stack(stack_name, deadline, sleep=sleep, clock=clock)
            if settled["StackStatus"] not in ("UPDATE_COMPLETE", "CREATE_COMPLETE"):
                raise ValueError(f"stack update failed: {settled['StackStatus']}")
            settled_cs = True
            break
        if status == "FAILED":
            reason = desc.get("StatusReason", "")
            if "didn't contain changes" in reason:
                aws("cloudformation", "delete-change-set", "--stack-name", stack_name, "--change-set-name", cs_name)
                print("No CloudFormation changes required.")
                settled_cs = True
                break
            raise ValueError(f"change set failed: {reason}")
        sleep(5)

    if not settled_cs:
        raise TimeoutError(f"CloudFormation change set {cs_name} timed out before CREATE_COMPLETE")

    final_stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
    final_params = stack_params(final_stack)
    if final_params.get("ImageTag") != image_tag or final_params.get("DeploymentId") != deployment_id:
        raise ValueError(
            f"stack parameters mismatch after rollout: got ImageTag={final_params.get('ImageTag')} DeploymentId={final_params.get('DeploymentId')}"
        )

    outputs = stack_outputs(final_stack)
    rollout_publisher_in_place(outputs, image_tag, deadline, sleep=sleep, clock=clock)
    if assets_dir:
        sync_assets_and_invalidate(outputs, Path(assets_dir), image_tag, deployment_id, verifier_pubkey=verifier_pubkey)
    elif restore_assets:
        restore_release_assets(outputs, image_tag)
    if outputs.get("CloudFrontOrigin"):
        smoke_test_https(outputs["CloudFrontOrigin"])


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--stack", required=True)
    parser.add_argument("--check-unchanged", action="store_true")
    parser.add_argument("--source-repo", type=Path)
    parser.add_argument("--source-commit", default="")
    parser.add_argument("--verifier-pubkey", default="")
    parser.add_argument("--github-output", default="")
    parser.add_argument("--image-tag", default="")
    parser.add_argument("--deployment-id", default="")
    parser.add_argument("--enable-service", action="store_true")
    parser.add_argument("--assets-dir", default="")
    parser.add_argument("--restore-release-assets", action="store_true")
    args = parser.parse_args()

    if args.check_unchanged:
        check_unchanged(
            args.stack,
            args.source_repo,
            args.source_commit,
            verifier_pubkey=args.verifier_pubkey,
            github_output=args.github_output or None,
        )
        return
    if not args.image_tag or not args.deployment_id:
        raise SystemExit("--image-tag and --deployment-id are required")
    deploy_stack(
        args.stack,
        args.image_tag,
        args.deployment_id,
        enable_service=args.enable_service,
        assets_dir=args.assets_dir or None,
        restore_assets=args.restore_release_assets,
        verifier_pubkey=args.verifier_pubkey,
    )


if __name__ == "__main__":
    main()
