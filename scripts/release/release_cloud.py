#!/usr/bin/env python3
"""Dispatch and verify the opt-in Rhizome Cloud deployment workflow from a release."""

from __future__ import annotations

import argparse
import json
import re
import subprocess
import sys
import time
import uuid
from typing import Callable, Sequence


REPOSITORY = "atomicobject/rhizome"
WORKFLOW = "rhizome-cloud-deploy.yml"
WORKFLOW_PATH = f".github/workflows/{WORKFLOW}"
API = f"repos/{REPOSITORY}/actions"
SHA_RE = re.compile(r"[a-f0-9]{40}")
WAIT_SECONDS = 90 * 60
DISCOVERY_SECONDS = 10 * 60
POLL_SECONDS = 15


class CloudDeployError(RuntimeError):
    """Raised when Rhizome Cloud release deployment dispatch or verification fails."""


def command(argv: Sequence[str]) -> str:
    try:
        return subprocess.run(argv, check=True, capture_output=True, text=True, timeout=120).stdout
    except (OSError, subprocess.SubprocessError) as error:
        raise CloudDeployError("GitHub Rhizome Cloud command failed") from error


def api(runner: Callable, endpoint: str, *options: str):
    try:
        return json.loads(runner(("gh", "api", endpoint, *options)))
    except Exception as error:
        raise CloudDeployError("GitHub Rhizome Cloud API failed or returned invalid JSON") from error


def workflow_id(runner: Callable) -> int:
    result = api(runner, f"{API}/workflows/{WORKFLOW}")
    if (
        not isinstance(result, dict)
        or result.get("path") != WORKFLOW_PATH
        or type(result.get("id")) is not int
        or result["id"] <= 0
    ):
        raise CloudDeployError("GitHub returned an unexpected Rhizome Cloud workflow")
    return result["id"]


def run_title(request_id: str, source_commit: str) -> str:
    return f"Deploy Rhizome Cloud {request_id} {source_commit}"


def validate_run(run: dict, request_id: str, source_commit: str, expected_workflow: int) -> dict:
    if not isinstance(run, dict):
        raise CloudDeployError("GitHub returned an invalid deployment run")
    run_id = run.get("id")
    expected_url = f"https://github.com/{REPOSITORY}/actions/runs/{run_id}"
    if (
        type(run_id) is not int
        or run_id <= 0
        or run.get("display_title") != run_title(request_id, source_commit)
        or run.get("event") != "workflow_dispatch"
        or run.get("head_branch") != "main"
        or run.get("workflow_id") != expected_workflow
        or run.get("path") != WORKFLOW_PATH
        or not isinstance(run.get("repository"), dict)
        or run["repository"].get("full_name") != REPOSITORY
        or run.get("html_url") != expected_url
    ):
        raise CloudDeployError("Rhizome Cloud deployment run identity does not match the request")
    return run


def find_run(runner: Callable, request_id: str, source_commit: str, expected_workflow: int):
    pages = api(
        runner,
        f"{API}/workflows/{WORKFLOW}/runs?event=workflow_dispatch&branch=main&per_page=100",
        "--paginate",
        "--slurp",
    )
    if not isinstance(pages, list) or not pages:
        raise CloudDeployError("GitHub returned an invalid deployment run listing")
    runs = []
    totals = []
    for page in pages:
        if (
            not isinstance(page, dict)
            or type(page.get("total_count")) is not int
            or page["total_count"] < 0
            or not isinstance(page.get("workflow_runs"), list)
        ):
            raise CloudDeployError("GitHub returned an incomplete deployment run listing")
        totals.append(page["total_count"])
        runs.extend(page["workflow_runs"])
    if len(runs) < max(totals) or any(not isinstance(run, dict) for run in runs):
        raise CloudDeployError("GitHub deployment run listing was truncated")
    matches = [run for run in runs if run.get("display_title") == run_title(request_id, source_commit)]
    if len(matches) > 1:
        raise CloudDeployError("Multiple Rhizome Cloud runs match the same request_id")
    return validate_run(matches[0], request_id, source_commit, expected_workflow) if matches else None


def deploy_cloud(
    source_commit: str,
    *,
    request_id: str | None = None,
    runner=None,
    clock=None,
    sleep=None,
    output=print,
) -> dict:
    if not SHA_RE.fullmatch(source_commit):
        raise CloudDeployError("source_commit must be a 40-char lowercase commit SHA")
    runner = runner or command
    clock = clock or time.monotonic
    sleep = sleep or time.sleep
    req_id = request_id or uuid.uuid4().hex
    if not re.fullmatch(r"[a-f0-9]{32}", req_id):
        raise CloudDeployError("request_id must be a 32-char lowercase hex string")

    expected_workflow = workflow_id(runner)
    runner(
        (
            "gh",
            "workflow",
            "run",
            WORKFLOW,
            "--repo",
            REPOSITORY,
            "--ref",
            "main",
            "-f",
            f"source_commit={source_commit}",
            "-f",
            f"request_id={req_id}",
        )
    )

    start = clock()
    run_id = None
    announced = False
    while clock() - start <= WAIT_SECONDS:
        if run_id is None:
            run = find_run(runner, req_id, source_commit, expected_workflow)
            if run is None:
                if clock() - start >= DISCOVERY_SECONDS:
                    raise CloudDeployError("No correlated Rhizome Cloud deployment run found")
                sleep(POLL_SECONDS)
                continue
            run_id = run["id"]
            if not announced:
                output(f"Rhizome Cloud deployment: {run['html_url']}")
                announced = True
        else:
            run = validate_run(api(runner, f"{API}/runs/{run_id}"), req_id, source_commit, expected_workflow)

        status = run.get("status")
        if status == "completed":
            if run.get("conclusion") != "success":
                raise CloudDeployError(f"Rhizome Cloud deployment failed ({run.get('conclusion') or 'unknown'})")
            return run
        if status not in {"queued", "in_progress", "waiting", "pending", "requested"}:
            raise CloudDeployError(f"Unknown Rhizome Cloud run status: {status}")
        sleep(POLL_SECONDS)
    raise CloudDeployError("Timed out waiting for Rhizome Cloud deployment")


def main(argv=None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--release-commit", required=True)
    parser.add_argument("--request-id", default=None)
    args = parser.parse_args(argv)
    try:
        deploy_cloud(args.release_commit, request_id=args.request_id)
    except CloudDeployError as error:
        print(f"error: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
