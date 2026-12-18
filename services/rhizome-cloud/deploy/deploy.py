#!/usr/bin/env python3
"""Deploy an existing Rhizome Cloud stack safely via CloudFormation change sets.

Preserves out-of-band account parameters/secrets, rejects unsafe replacements
of stateful resources (permitting PublisherInstance Add ONLY during initial
disabled-to-enabled transition), verifies live EIF/runtime bundle_digest & PCR0
pins before mutating stack or S3, validates rollback archives before rollout,
publishes exact manifest-checked assets (entry points & release-meta.json last),
waits for CloudFront invalidation, rolls out cloudpublisher via its parameterized
SSM document, and smoke-tests HTTPS.
"""

import argparse
import hashlib
import json
from pathlib import Path, PurePosixPath
import re
import subprocess
import tempfile
import time
import urllib.request

CLOUD_INPUT_PATHS = (
    "go.mod",
    "go.sum",
    "pkg",
    "vendor",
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
DIGEST_RE = re.compile(r"sha256:[0-9a-f]{64}")
PCR0_RE = re.compile(r"[0-9a-fA-F]{96}")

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


def checked_changes(changes, allow_initial_enable=False):
    """Reject any deletion or replacement of protected stateful resources.

    S8: PublisherInstance is created conditionally when EnableService switches
    from 'false' to 'true', so Action=='Add' is permitted ONLY when
    allow_initial_enable=True; Modify/Remove/Replacement remain rejected.
    """
    for change in changes:
        res = change["ResourceChange"]
        logical = res["LogicalResourceId"]
        action = res["Action"]
        replacement = res.get("Replacement", "False")
        if logical == "PublisherInstance" and allow_initial_enable and action == "Add" and replacement == "False":
            continue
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


def validate_manifest_rel_path(rel, root_dir):
    """Reject absolute, noncanonical, backslash, NUL, or traversal paths before any I/O (S41)."""
    if not isinstance(rel, str) or not rel or "\x00" in rel or "\\" in rel:
        raise ValueError(f"invalid manifest path: {rel!r}")
    if rel.startswith("/"):
        raise ValueError(f"absolute manifest path forbidden: {rel!r}")
    posix = PurePosixPath(rel)
    if posix.is_absolute() or any(part in ("", ".", "..") for part in posix.parts):
        raise ValueError(f"traversal or empty segment in manifest path: {rel!r}")
    if posix.as_posix() != rel:
        raise ValueError(f"non-canonical manifest path: {rel!r}")
    root_resolved = Path(root_dir).resolve()
    target = (root_resolved / rel).resolve()
    if root_resolved != target and root_resolved not in target.parents:
        raise ValueError(f"manifest path escapes staging root: {rel!r}")
    return target


def verify_bundle_digest_pin(outputs, bundle_digest, pinned_pcr0="", require_pins=True):
    """Fail closed unless Policy, Router, and Publisher configs all pin the release bundle_digest and consistent PCR0 (S15)."""
    if not DIGEST_RE.fullmatch(bundle_digest or ""):
        raise ValueError(f"invalid bundle_digest: {bundle_digest!r}")
    pcr0s = {}
    checked_any = False
    for key in ("PolicyConfigParam", "RouterConfigParam", "PublisherConfigParam"):
        param_name = outputs.get(key, "")
        if not param_name:
            if require_pins:
                raise ValueError(f"missing required stack output {key} for runtime pin verification")
            continue
        checked_any = True
        out = aws("ssm", "get-parameter", "--name", param_name)
        raw_val = out.get("Parameter", {}).get("Value", "").strip()
        if not raw_val or raw_val == "{}":
            raise ValueError(f"{key} is unconfigured; populate measured runtime config before deploying")
        cfg = json.loads(raw_val)
        pinned = cfg.get("bundle_digest")
        if not isinstance(pinned, str) or not DIGEST_RE.fullmatch(pinned):
            raise ValueError(f"{key} missing valid exact pinned bundle_digest")
        if pinned != bundle_digest:
            raise ValueError(
                f"{key} pins bundle_digest={pinned}, which does not match release bundle_digest={bundle_digest}; "
                "rebuild and pin the measured Nitro EIF (PCR0) and update runtime config + vault KMS policies before deploying UI changes"
            )
        if key in ("RouterConfigParam", "PublisherConfigParam"):
            pcr0 = cfg.get("pcr0")
            if not isinstance(pcr0, str) or not PCR0_RE.fullmatch(pcr0):
                raise ValueError(f"{key} missing valid exact 96-hex measured EIF pcr0")
            pcr0s[key] = pcr0.lower()

    if require_pins and not checked_any:
        raise ValueError("no runtime config parameters available to verify bundle_digest and PCR0 pins")
    if len(pcr0s) == 2 and len(set(pcr0s.values())) != 1:
        raise ValueError(f"RouterConfigParam and PublisherConfigParam disagree on pcr0: {pcr0s}")
    if pinned_pcr0:
        if not PCR0_RE.fullmatch(pinned_pcr0):
            raise ValueError(f"invalid stack PinnedPCR0 parameter: {pinned_pcr0!r}")
        for key, val in pcr0s.items():
            if val != pinned_pcr0.lower():
                raise ValueError(f"{key} pcr0={val} does not match stack PinnedPCR0={pinned_pcr0.lower()}")


def parse_manifest_file_entries(manifest, root_dir):
    """Validate manifest structure, canonical relative paths, and uniqueness before downloading/reading (S41)."""
    bundle_digest = manifest.get("bundle_digest", "")
    if not DIGEST_RE.fullmatch(bundle_digest):
        raise ValueError(f"invalid bundle_digest in bundle-manifest.json: {bundle_digest!r}")
    files = manifest.get("files")
    if not isinstance(files, list) or not files:
        raise ValueError("bundle-manifest.json has no file entries")
    seen = set()
    entries = []
    for rec in files:
        if not isinstance(rec, dict):
            raise ValueError("malformed file entry in bundle-manifest.json")
        rel = rec.get("path")
        want_sha = rec.get("sha256", "")
        if not isinstance(want_sha, str) or not re.fullmatch(r"[0-9a-f]{64}", want_sha):
            raise ValueError(f"invalid sha256 for manifest entry {rel!r}")
        target = validate_manifest_rel_path(rel, root_dir)
        if rel in seen:
            raise ValueError(f"duplicate manifest entry: {rel!r}")
        seen.add(rel)
        entries.append((rel, want_sha, target))
    if "index.html" not in seen:
        raise ValueError("bundle-manifest.json missing index.html entry")
    return bundle_digest, entries


def load_and_verify_bundle_manifest(dist_path):
    """Parse bundle-manifest.json and verify canonical ordering + SHA-256 of every file on disk (S35/S41)."""
    dist_path = Path(dist_path)
    manifest_path = dist_path / "bundle-manifest.json"
    if not manifest_path.is_file():
        raise ValueError(f"missing compiled {manifest_path}")
    manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
    bundle_digest, entries = parse_manifest_file_entries(manifest, dist_path)

    # Canonical ASCII/UTF-16 codepoint order matches web/cloud/build.mjs (S35).
    ordered = sorted(entries, key=lambda item: item[0])
    bundle_hash = hashlib.sha256()
    verified_paths = []
    for rel, want_sha, target in ordered:
        if not target.is_file() or target.is_symlink():
            raise ValueError(f"bundle-manifest entry missing or symlink on disk: {rel}")
        got_sha = hashlib.sha256(target.read_bytes()).hexdigest()
        if got_sha != want_sha:
            raise ValueError(f"SHA-256 mismatch for {rel}: got {got_sha}, want {want_sha}")
        bundle_hash.update(rel.encode("utf-8"))
        bundle_hash.update(b"\x00")
        bundle_hash.update(got_sha.encode("utf-8"))
        bundle_hash.update(b"\n")
        verified_paths.append(rel)

    computed_digest = "sha256:" + bundle_hash.hexdigest()
    if computed_digest != bundle_digest:
        raise ValueError(f"bundle_digest mismatch: computed {computed_digest}, manifest {bundle_digest}")
    return manifest, bundle_digest, verified_paths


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
        meta_digest = meta.get("bundle_digest", "") if isinstance(meta, dict) else ""
        meta_matches = (
            isinstance(meta, dict)
            and meta.get("image_tag") == live_tag
            and meta.get("verifier_pubkey_sha256", "") == verifier_key_hash(verifier_pubkey)
            and bool(DIGEST_RE.fullmatch(meta_digest))
        )
        if want_fp == live_fp and meta_matches and outputs.get("CloudFrontOrigin"):
            try:
                smoke_test_https(outputs["CloudFrontOrigin"], expected_bundle_digest=meta_digest)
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


def s3_put_file(local_path, s3_uri, cache_control=None):
    cmd = ["aws", "s3", "cp", str(local_path), s3_uri, "--no-cli-pager"]
    if cache_control:
        cmd.extend(["--cache-control", cache_control])
    subprocess.run(cmd, check=True)


def invalidate_and_wait(dist_id, paths, deadline=None, sleep=time.sleep, clock=time.monotonic):
    """Create a CloudFront invalidation and wait for completion within deadline (S40)."""
    out = aws("cloudfront", "create-invalidation", "--distribution-id", dist_id, "--paths", *paths)
    inv_id = out.get("Invalidation", {}).get("Id", "")
    if not inv_id:
        return
    limit = deadline if deadline is not None else clock() + 300.0
    while clock() < limit:
        st = aws("cloudfront", "get-invalidation", "--distribution-id", dist_id, "--id", inv_id)
        if st.get("Invalidation", {}).get("Status") == "Completed":
            return
        sleep(5)
    raise TimeoutError(f"CloudFront invalidation {inv_id} did not complete before deadline")


def publish_verified_directory(dist_path, verified_paths, bucket, release_meta):
    """Upload hashed assets FIRST, then manifest + index.html, then release-meta.json LAST (S31/S32)."""
    non_entry = [p for p in verified_paths if p != "index.html"]
    for rel in non_entry:
        cc = "public, max-age=31536000, immutable" if rel.startswith("assets/") else "no-cache"
        s3_put_file(dist_path / rel, f"s3://{bucket}/{rel}", cache_control=cc)

    # Switch entry points ONLY after all referenced assets exist in S3.
    s3_put_file(dist_path / "bundle-manifest.json", f"s3://{bucket}/bundle-manifest.json", cache_control="no-cache")
    s3_put_file(dist_path / "index.html", f"s3://{bucket}/index.html", cache_control="no-cache")

    # Publish release-meta.json LAST so a partial upload never claims the new release is live.
    with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False, encoding="utf-8") as tmp:
        json.dump(release_meta, tmp, indent=2, sort_keys=True)
        tmp.write("\n")
        tmp_path = Path(tmp.name)
    try:
        s3_put_file(tmp_path, f"s3://{bucket}/release-meta.json", cache_control="no-cache")
    finally:
        tmp_path.unlink(missing_ok=True)


def sync_assets_and_invalidate(
    outputs,
    dist_dir,
    image_tag,
    deployment_id,
    verifier_pubkey="",
    deadline=None,
    sleep=time.sleep,
    clock=time.monotonic,
):
    bucket = outputs["AssetsBucketName"]
    objects_bucket = outputs.get("ObjectsBucketName", "")
    dist_id = outputs["DistributionId"]
    dist_path = Path(dist_dir)
    _, bundle_digest, verified_paths = load_and_verify_bundle_manifest(dist_path)

    release_meta = {
        "image_tag": image_tag,
        "deployment_id": deployment_id,
        "bundle_digest": bundle_digest,
        "verifier_pubkey_sha256": verifier_key_hash(verifier_pubkey),
        "policy_image": f"{outputs.get('PolicyRepositoryUri', '')}:{image_tag}",
        "router_image": f"{outputs.get('RouterRepositoryUri', '')}:{image_tag}",
        "publisher_image": f"{outputs.get('PublisherRepositoryUri', '')}:{image_tag}",
    }

    # Archive exact versioned web bundle + manifest in ObjectsBucket before touching live bucket.
    if objects_bucket:
        for rel in verified_paths:
            s3_put_file(dist_path / rel, f"s3://{objects_bucket}/releases/{image_tag}/web/{rel}")
        s3_put_file(dist_path / "bundle-manifest.json", f"s3://{objects_bucket}/releases/{image_tag}/web/bundle-manifest.json")
        with tempfile.NamedTemporaryFile("w", suffix=".json", delete=False, encoding="utf-8") as tmp:
            json.dump(release_meta, tmp, indent=2, sort_keys=True)
            tmp.write("\n")
            tmp_path = Path(tmp.name)
        try:
            s3_put_file(tmp_path, f"s3://{objects_bucket}/releases/{image_tag}/release-manifest.json")
        finally:
            tmp_path.unlink(missing_ok=True)

    publish_verified_directory(dist_path, verified_paths, bucket, release_meta)
    invalidate_and_wait(
        dist_id,
        ["/index.html", "/bundle-manifest.json", "/release-meta.json"],
        deadline=deadline,
        sleep=sleep,
        clock=clock,
    )
    return bundle_digest


def stage_and_verify_rollback_archive(outputs, image_tag, stage_dir, pinned_pcr0="", require_pins=True):
    """Download, path-validate (S41), SHA-256 verify, and pin-check (S15) rollback archive BEFORE mutating stack/publisher."""
    objects_bucket = outputs["ObjectsBucketName"]
    stage = Path(stage_dir)
    manifest_file = stage / "release-manifest.json"
    subprocess.run(
        ["aws", "s3", "cp", f"s3://{objects_bucket}/releases/{image_tag}/release-manifest.json", str(manifest_file), "--no-cli-pager"],
        check=True,
    )
    release_meta = json.loads(manifest_file.read_text(encoding="utf-8"))
    if release_meta.get("image_tag") != image_tag:
        raise ValueError("archived release-manifest image_tag mismatch")

    web_dir = stage / "web"
    web_dir.mkdir(parents=True, exist_ok=True)
    subprocess.run(
        ["aws", "s3", "cp", f"s3://{objects_bucket}/releases/{image_tag}/web/bundle-manifest.json", str(web_dir / "bundle-manifest.json"), "--no-cli-pager"],
        check=True,
    )
    bm = json.loads((web_dir / "bundle-manifest.json").read_text(encoding="utf-8"))
    # S41: Validate EVERY manifest path for canonical relative containment BEFORE any S3 download.
    _, entries = parse_manifest_file_entries(bm, web_dir)
    for rel, _, dst in entries:
        dst.parent.mkdir(parents=True, exist_ok=True)
        subprocess.run(
            ["aws", "s3", "cp", f"s3://{objects_bucket}/releases/{image_tag}/web/{rel}", str(dst), "--no-cli-pager"],
            check=True,
        )

    _, bundle_digest, verified_paths = load_and_verify_bundle_manifest(web_dir)
    if bundle_digest != release_meta.get("bundle_digest"):
        raise ValueError("archived bundle_digest does not match release-manifest.json")
    verify_bundle_digest_pin(outputs, bundle_digest, pinned_pcr0=pinned_pcr0, require_pins=require_pins)
    return web_dir, verified_paths, release_meta, bundle_digest


def rollout_publisher_in_place(outputs, image_tag, deadline, sleep=time.sleep, clock=time.monotonic):
    instance_id = outputs.get("PublisherInstanceId", "")
    if not instance_id:
        return
    if not SHA_RE.fullmatch(image_tag):
        raise ValueError("image_tag must be a 40-char lowercase SHA")
    doc_name = outputs.get("PublisherRolloutDocumentName", "")
    if not doc_name:
        raise ValueError("missing PublisherRolloutDocumentName stack output")
    cmd_out = aws(
        "ssm",
        "send-command",
        "--instance-ids",
        instance_id,
        "--document-name",
        doc_name,
        "--parameters",
        json.dumps({"ImageTag": [image_tag]}),
    )
    command_id = cmd_out["Command"]["CommandId"]
    while clock() < deadline:
        try:
            inv = aws("ssm", "get-command-invocation", "--command-id", command_id, "--instance-id", instance_id)
        except subprocess.CalledProcessError as exc:
            err_text = (exc.stderr or "") + (exc.stdout or "")
            if "InvocationDoesNotExist" in err_text:
                sleep(5)
                continue
            raise
        status = inv.get("Status", "")
        if status == "Success":
            return
        if status in ("Failed", "Cancelled", "TimedOut"):
            raise ValueError(f"publisher SSM rollout failed: {status}")
        sleep(5)
    raise TimeoutError("Timed out waiting for publisher in-place SSM rollout")


def smoke_test_https(origin, expected_bundle_digest="", deadline=None, sleep=time.sleep, clock=time.monotonic):
    """Verify CloudFront HTTPS index.html and /bundle-manifest.json, retrying transient edge cache lag until deadline (S40)."""
    last_err = None
    while True:
        try:
            req = urllib.request.Request(origin + "/", method="GET")
            with urllib.request.urlopen(req, timeout=20) as resp:
                if resp.status != 200:
                    raise ValueError(f"CloudFront origin returned HTTP {resp.status}")
                body = resp.read(4096).decode("utf-8", errors="replace")
                if "<html" not in body.lower():
                    raise ValueError("CloudFront origin did not serve index.html")

            mreq = urllib.request.Request(origin + "/bundle-manifest.json", method="GET")
            with urllib.request.urlopen(mreq, timeout=20) as mresp:
                if mresp.status != 200:
                    raise ValueError(f"CloudFront /bundle-manifest.json returned HTTP {mresp.status}")
                manifest = json.loads(mresp.read(256 * 1024).decode("utf-8"))
                got_digest = manifest.get("bundle_digest", "")
                if not DIGEST_RE.fullmatch(got_digest):
                    raise ValueError(f"CloudFront /bundle-manifest.json invalid bundle_digest: {got_digest!r}")
                if expected_bundle_digest and got_digest != expected_bundle_digest:
                    raise ValueError(
                        f"CloudFront /bundle-manifest.json digest mismatch: got {got_digest}, want {expected_bundle_digest}"
                    )
            print(f"Smoke test passed: {origin}/ returned 200 OK (bundle_digest={got_digest})")
            return
        except Exception as exc:
            last_err = exc
            if deadline is None or clock() >= deadline:
                raise last_err
            sleep(5)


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
    # S15: Require strictly one asset mode so every deployment verifies its bundle & runtime pins.
    if bool(assets_dir) == bool(restore_assets):
        raise ValueError("exactly one of --assets-dir or --restore-release-assets is required")
    stack = aws("cloudformation", "describe-stacks", "--stack-name", stack_name)["Stacks"][0]
    params = stack_params(stack)
    pre_outputs = stack_outputs(stack)
    pinned_pcr0 = params.get("PinnedPCR0", "")
    initial_enable = bool(enable_service and params.get("EnableService") == "false")

    with tempfile.TemporaryDirectory() as rollback_tmp:
        expected_digest = ""
        rollback_stage = None

        # S15 & S41: Validate forward bundle OR rollback archive + live runtime pins BEFORE mutating stack or publisher!
        if assets_dir:
            _, expected_digest, _ = load_and_verify_bundle_manifest(Path(assets_dir))
            verify_bundle_digest_pin(pre_outputs, expected_digest, pinned_pcr0=pinned_pcr0, require_pins=True)
        elif restore_assets:
            rollback_stage = stage_and_verify_rollback_archive(
                pre_outputs, image_tag, rollback_tmp, pinned_pcr0=pinned_pcr0, require_pins=True
            )
            expected_digest = rollback_stage[3]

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
                checked_changes(desc.get("Changes", []), allow_initial_enable=initial_enable)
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
            expected_digest = sync_assets_and_invalidate(
                outputs,
                Path(assets_dir),
                image_tag,
                deployment_id,
                verifier_pubkey=verifier_pubkey,
                deadline=deadline,
                sleep=sleep,
                clock=clock,
            )
        elif rollback_stage is not None:
            web_dir, verified_paths, release_meta, expected_digest = rollback_stage
            publish_verified_directory(web_dir, verified_paths, outputs["AssetsBucketName"], release_meta)
            invalidate_and_wait(
                outputs["DistributionId"],
                ["/index.html", "/bundle-manifest.json", "/release-meta.json"],
                deadline=deadline,
                sleep=sleep,
                clock=clock,
            )
        if outputs.get("CloudFrontOrigin"):
            smoke_test_https(
                outputs["CloudFrontOrigin"],
                expected_bundle_digest=expected_digest,
                deadline=deadline,
                sleep=sleep,
                clock=clock,
            )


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
