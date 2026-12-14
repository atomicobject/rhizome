#!/usr/bin/env python3
"""Deploy the pinned public gateway before supported client publication."""

from __future__ import annotations

import argparse
import json
import os
from pathlib import Path
import re
import subprocess
import sys
import tempfile
import time
import uuid

from release_gateway_runs import (
    DISCOVERY_SECONDS, POLL_SECONDS, REPOSITORY, WAIT_SECONDS, WORKFLOW,
    GatewayError, command, fetch_run, find_run, successful, workflow_id,
)
from release_gateway_source import SourceError, resolve_source
from release_intent import validate_prepared


_PROCESS_INSTANCE = uuid.uuid4().hex


def _process_start(pid):
    try:
        result = subprocess.run(("ps", "-o", "lstart=", "-p", str(pid)),
                                capture_output=True, text=True, timeout=5)
        if result.returncode == 0 and result.stdout.strip():
            return result.stdout.strip()
    except (OSError, subprocess.SubprocessError):
        pass
    return _PROCESS_INSTANCE if pid == os.getpid() else None


def _live_handoff(attempt):
    """Only the publisher process or its descendants may borrow its receipt."""
    owner = attempt.get("publisher", {})
    if not isinstance(owner, dict) or type(owner.get("pid")) is not int or not owner.get("started"):
        return False
    pid = os.getpid()
    for _ in range(64):
        if pid == owner["pid"]:
            return _process_start(pid) == owner["started"]
        if pid <= 1:
            return False
        try:
            result = subprocess.run(("ps", "-o", "ppid=", "-p", str(pid)),
                                    capture_output=True, text=True, timeout=5)
            if result.returncode:
                return False
            pid = int(result.stdout.strip())
        except (ValueError, OSError, subprocess.SubprocessError):
            return False
    return False


def _load(path: Path):
    if not path.exists():
        return None
    try:
        receipt = json.loads(path.read_text(encoding="utf-8"))
        source = receipt["source"]
        attempt = receipt["attempt"]
        if (receipt.get("version") != 1 or not isinstance(source, dict)
                or source.get("repository") != REPOSITORY
                or not isinstance(attempt, dict)
                or not re.fullmatch(r"[0-9a-f]{32}", attempt.get("request_id", ""))
                or attempt.get("state") not in {"prepared", "dispatch_uncertain", "pending", "success", "failed"}
                or (attempt.get("run_id") is not None and
                    (type(attempt["run_id"]) is not int or attempt["run_id"] <= 0))):
            raise ValueError("receipt identity")
        return receipt
    except (OSError, ValueError, TypeError, KeyError) as error:
        raise GatewayError("Invalid gateway receipt; publication is blocked") from error


def _save(path: Path, receipt: dict):
    path.parent.mkdir(parents=True, exist_ok=True)
    descriptor, temporary = tempfile.mkstemp(prefix=f".{path.name}.", dir=path.parent)
    with os.fdopen(descriptor, "w", encoding="utf-8") as handle:
        json.dump(receipt, handle, indent=2, sort_keys=True)
        handle.write("\n")
        handle.flush()
        os.fsync(handle.fileno())
    os.replace(temporary, path)


def _source(repo_root, release_commit, receipt, internal, runner, *, require_release_branch=True):
    try:
        kwargs = {"saved_source": receipt["source"].get("source_commit") if receipt else None,
                  "internal": internal, "runner": runner}
        if not require_release_branch:
            kwargs["require_release_branch"] = False
        source = resolve_source(Path(repo_root), release_commit, **kwargs)
    except SourceError as error:
        raise GatewayError(str(error)) from error
    if source.get("repository") != REPOSITORY or (receipt and receipt["source"] != source):
        raise GatewayError("Gateway receipt source identity does not match this release")
    return source


def ensure_gateway(repo_root: Path, release_commit: str, receipt_path: Path, *,
                   internal=False, runner=None, clock=None, sleep=None, output=print,
                   require_release_branch=True) -> dict:
    """Resume an uncertain/pending attempt, or verify a fresh deployment attempt."""
    runner = runner or command
    clock = clock or time.monotonic
    sleep = sleep or time.sleep
    receipt_path = Path(receipt_path)
    receipt = _load(receipt_path)
    source = _source(repo_root, release_commit, receipt, internal, runner,
                     require_release_branch=require_release_branch)
    expected_workflow = workflow_id(runner)
    if receipt is None or receipt["attempt"]["state"] in {"success", "failed"}:
        receipt = {"version": 1, "source": source,
                   "attempt": {"request_id": uuid.uuid4().hex, "state": "prepared"}}
        _save(receipt_path, receipt)
        attempt = receipt["attempt"]
        # Persist before sending: a crash or uncertain dispatch response must never
        # cause a second dispatch with a new request ID on resume.
        attempt["state"] = "dispatch_uncertain"
        _save(receipt_path, receipt)
        try:
            runner(("gh", "workflow", "run", WORKFLOW, "--repo", REPOSITORY,
                    "--ref", "main", "-f", f"source_commit={source['source_commit']}",
                    "-f", f"request_id={attempt['request_id']}"))
        except Exception as error:
            output("Gateway dispatch response was uncertain; reconciling its saved request ID.")
            # The server may have accepted the request. Only correlation can tell.
            dispatch_error = error
        else:
            dispatch_error = None
    else:
        attempt = receipt["attempt"]
        dispatch_error = None
        if attempt["state"] == "prepared":
            # Even a pre-dispatch crash is deliberately not blindly retried.
            attempt["state"] = "dispatch_uncertain"
            _save(receipt_path, receipt)
    start = clock()
    announced = False
    while clock() - start <= WAIT_SECONDS:
        if attempt.get("run_id") is None:
            run = find_run(runner, attempt, source, expected_workflow)
            if run is None:
                if clock() - start >= DISCOVERY_SECONDS:
                    raise GatewayError("No correlated gateway run found; saved dispatch remains uncertain") from dispatch_error
                sleep(POLL_SECONDS)
                continue
            attempt.update(run_id=run["id"], run_url=run["html_url"], state="pending")
            _save(receipt_path, receipt)
        if not announced:
            output(f"Gateway deployment: {attempt['run_url']}")
            announced = True
        run = fetch_run(runner, attempt, source, expected_workflow)
        try:
            complete = successful(run)
        except GatewayError:
            attempt["state"] = "failed"
            _save(receipt_path, receipt)
            raise
        if complete:
            # Recheck uniqueness at completion, including resumed known run IDs.
            matched = find_run(runner, attempt, source, expected_workflow)
            if matched is None:
                raise GatewayError("Successful gateway run is missing from the correlated listing")
            attempt["state"] = "success"
            attempt["publisher"] = {"pid": os.getpid(), "started": _process_start(os.getpid())}
            _save(receipt_path, receipt)
            return receipt
        sleep(POLL_SECONDS)
    raise GatewayError("Timed out waiting for gateway deployment; resume with the retained receipt")


def verify_pre_publish_refs(repo_root: Path, release_commit: str, *, runner=None, validator=validate_prepared) -> None:
    """Block stale pre-publish reruns once origin/release or the version tag has moved on."""
    runner = runner or command
    repo_root = Path(repo_root)
    try:
        intent = validator(repo_root)
    except (ValueError, OSError) as error:
        raise GatewayError(f"invalid release intent for pre-publish gateway check: {error}") from error
    version = intent["version"]
    base_tag = intent["base_tag"]
    previous = (
        runner(("git", "-C", str(repo_root), "rev-parse", f"{base_tag}^{{commit}}")).strip()
        if base_tag else None
    )
    output = runner(("git", "-C", str(repo_root), "ls-remote", "origin",
                     "refs/heads/release", f"refs/tags/{version}", f"refs/tags/{version}^{{}}"))
    refs = {}
    for line in output.splitlines():
        fields = line.split()
        if len(fields) != 2:
            raise GatewayError("invalid remote release refs")
        refs[fields[1]] = fields[0]
    remote_release = refs.get("refs/heads/release")
    remote_tag = refs.get(f"refs/tags/{version}^{{}}") or refs.get(f"refs/tags/{version}")
    if remote_release not in {previous, release_commit} or remote_tag not in {None, release_commit}:
        raise GatewayError("conflicting canonical release branch or tag; refusing pre-publish gateway deployment")


def restore_ci_receipt(receipt_path: Path, *, artifact_name: str, job_name: str, step_name: str,
                       environment: dict | None = None, runner=None) -> None:
    """Recover a prior CI attempt's gateway receipt, or prove no earlier attempt reached dispatch."""
    env = os.environ if environment is None else environment
    attempt = env.get("GITHUB_RUN_ATTEMPT", "1")
    if attempt == "1":
        return
    run_id = env.get("GITHUB_RUN_ID", "")
    if not re.fullmatch(r"[1-9][0-9]*", attempt) or not re.fullmatch(r"[1-9][0-9]*", run_id):
        raise GatewayError("invalid CI retry identity")
    runner = runner or command

    def listing(endpoint: str, field: str) -> list:
        items, page = [], 1
        while True:
            try:
                value = json.loads(runner(("gh", "api", f"repos/{REPOSITORY}/actions/runs/{run_id}/{endpoint}?per_page=100&page={page}")))
            except Exception as error:
                raise GatewayError("cannot verify prior gateway job state") from error
            if not isinstance(value, dict) or not isinstance(value.get(field), list):
                raise GatewayError("cannot verify prior gateway job state")
            items.extend(value[field])
            if len(value[field]) < 100:
                return items
            page += 1

    artifacts = listing("artifacts", "artifacts")
    saved = [item for item in artifacts if item.get("name") == artifact_name and not item.get("expired")]
    if len(saved) > 1:
        raise GatewayError("ambiguous retained gateway receipts")
    if saved:
        receipt_path.parent.mkdir(parents=True, exist_ok=True)
        runner(("gh", "run", "download", run_id, "--repo", REPOSITORY,
                "--name", artifact_name, "--dir", str(receipt_path.parent)))
        if not receipt_path.is_file() or receipt_path.is_symlink():
            raise GatewayError("retained gateway receipt is missing")
        return
    for number in range(1, int(attempt)):
        for job in listing(f"attempts/{number}/jobs", "jobs"):
            if job.get("name") != job_name:
                continue
            for step in job.get("steps", []):
                if (step.get("name") == step_name
                        and step.get("started_at") and step.get("conclusion") != "skipped"):
                    raise GatewayError("prior gateway job started without a retained receipt; reconcile its deployment before retrying")


def verify_gateway_receipt(repo_root: Path, release_commit: str, receipt_path: Path, *,
                           internal=False, runner=None) -> dict:
    """Recheck a live publisher handoff, renewing receipts from old invocations."""
    runner = runner or command
    receipt = _load(Path(receipt_path))
    if receipt is None or receipt["attempt"]["state"] != "success":
        raise GatewayError("A successful gateway receipt is required before publication")
    source = _source(repo_root, release_commit, receipt, internal, runner)
    if not _live_handoff(receipt["attempt"]):
        return ensure_gateway(repo_root, release_commit, receipt_path,
                              internal=internal, runner=runner)
    attempt = receipt["attempt"]
    if attempt.get("run_id") is None:
        raise GatewayError("Gateway receipt has no deployment run")
    expected_workflow = workflow_id(runner)
    if find_run(runner, attempt, source, expected_workflow) is None:
        raise GatewayError("Gateway receipt run is missing")
    if not successful(fetch_run(runner, attempt, source, expected_workflow)):
        raise GatewayError("Gateway receipt run has not completed")
    return receipt


def main(argv=None):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--repo-root", type=Path, required=True)
    parser.add_argument("--release-commit", required=True)
    parser.add_argument("--receipt", type=Path, required=True)
    parser.add_argument("--internal", action="store_true")
    parser.add_argument("--pre-publish", action="store_true",
                        help="CI parallel gateway dispatch before origin/release advances")
    parser.add_argument("--check-pre-publish-refs", action="store_true",
                        help="read-only check that origin/release and the version tag allow pre-publish dispatch")
    parser.add_argument("--refs-checked", action="store_true",
                        help="caller already ran --check-pre-publish-refs in an earlier CI step")
    parser.add_argument("--restore-artifact",
                        help="strictly recover this retained receipt artifact on CI retries")
    parser.add_argument("--job-name", default="Deploy or verify team API gateway")
    parser.add_argument("--step-name", default="Ensure pinned gateway deployment matches approved source")
    parser.add_argument("--verify-receipt", action="store_true",
                        help="internal handoff within one uninterrupted gated publish invocation")
    args = parser.parse_args(argv)
    try:
        if args.verify_receipt:
            verify_gateway_receipt(args.repo_root, args.release_commit, args.receipt, internal=args.internal)
        elif args.check_pre_publish_refs:
            if args.internal:
                raise GatewayError("--check-pre-publish-refs is only valid for public CI releases")
            verify_pre_publish_refs(args.repo_root, args.release_commit)
        elif args.pre_publish:
            if args.internal:
                raise GatewayError("--pre-publish is only valid for public CI releases")
            if not args.refs_checked:
                verify_pre_publish_refs(args.repo_root, args.release_commit)
            if args.restore_artifact:
                restore_ci_receipt(args.receipt, artifact_name=args.restore_artifact,
                                   job_name=args.job_name, step_name=args.step_name)
            ensure_gateway(args.repo_root, args.release_commit, args.receipt, internal=False,
                           require_release_branch=False)
        else:
            ensure_gateway(args.repo_root, args.release_commit, args.receipt, internal=args.internal)
    except GatewayError as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
