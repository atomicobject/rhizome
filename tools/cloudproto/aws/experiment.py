"""Run one bounded AWS comparison arm. Default mode is offline."""

import argparse
import json
import os
import re
import secrets
import signal
import sys
import tempfile
import time
from contextlib import ExitStack
from pathlib import Path

from safety import REGION, Limits, forecast, preflight, verify_account


def report(event, **fields):
    print(json.dumps({"event": event, **fields}, allow_nan=False), flush=True)


def settings(args):
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument(
        "operation",
        choices=["preview", "check", "run", "clean"],
        nargs="?",
        default="preview",
    )
    parser.add_argument("--account")
    parser.add_argument("--profile", default="rhizome")
    parser.add_argument("--runtime", choices=["managed", "direct"])
    parser.add_argument("--artifacts", type=Path)
    parser.add_argument("--run-id")
    opt = parser.parse_args(args)
    if opt.operation != "preview" and not opt.account:
        parser.error("provide the independently verified Rhizome account ID")
    if opt.operation in ("check", "run") and not opt.runtime:
        parser.error("choose a runtime")
    if opt.operation == "run" and not opt.artifacts:
        parser.error("supply a private artifact directory")
    if opt.operation == "clean" and not re.fullmatch(
        "rzm-[0-9a-f]{12}", opt.run_id or ""
    ):
        parser.error("clean requires an existing run ID")
    if opt.operation != "clean" and opt.run_id:
        parser.error("a new run always generates a new ID")
    return opt


def validate_artifacts(folder):
    for filename in (
        "cloudguest",
        "cloudpublish",
        "rzm-cli",
        "relay",
        "recipient",
        "ca-certificates.crt",
    ):
        source = folder / filename
        if not source.is_file() or source.is_symlink() or not source.stat().st_size:
            raise ValueError("missing or invalid artifact: " + filename)
        if filename in ("cloudguest", "relay", "recipient"):
            with source.open("rb") as binary:
                header = binary.read(20)
            if header[:6] != b"\x7fELF\x02\x01" or header[18:20] != b"\xb7\x00":
                raise ValueError("expected arm64 ELF: " + filename)


def interrupt(*_):
    raise KeyboardInterrupt


def close_guard(guard):
    from guard import ResidualResourcesError

    def inventory(result):
        report(
            "cleanup_inventory",
            guard_removed=result.guard_removed,
            residual=len(result.residual),
            errors=len(result.errors),
            pending_deletions=[
                {"state": item.state, "scheduled_deletion": item.deletion_date}
                for item in result.pending_deletions
            ],
        )

    try:
        result = guard.close()
    except ResidualResourcesError as exc:
        inventory(exc.report)
        raise
    inventory(result)


def execute(args):
    opt = settings(args)
    report(
        "forecast", region=REGION, usd=forecast(), total_usd=sum(forecast().values())
    )
    if opt.operation == "preview":
        return
    if opt.operation == "run":
        validate_artifacts(opt.artifacts)
    import boto3

    os.environ["AWS_IGNORE_CONFIGURED_ENDPOINT_URLS"] = "true"
    os.environ["AWS_EC2_METADATA_DISABLED"] = "true"
    session = boto3.Session(profile_name=opt.profile, region_name=REGION)
    if opt.operation == "clean":
        verify_account(session, opt.account)
        from guard import Guard

        close_guard(Guard(session, opt.run_id, opt.account))
        report("cleanup_finished")
        return
    principal = preflight(session, opt.account, opt.runtime)
    report("account_verified", runtime=opt.runtime)
    if opt.operation == "check":
        return

    from driver import exercise
    from guard import Guard
    from issuer import issuer_role

    if opt.runtime == "managed":
        from managed import Managed as Backend
    else:
        from direct import Direct as Backend

    run = "rzm-" + secrets.token_hex(6)
    limits = Limits(time.monotonic())
    report("starting", run_id=run)
    guard = Guard(session, run, opt.account)
    signal.signal(signal.SIGTERM, interrupt)
    signal.signal(signal.SIGALRM, interrupt)
    signal.alarm(105 * 60)
    try:
        with ExitStack() as cleanup:
            if opt.runtime == "managed":
                previous = os.environ.get("DOCKER_CONFIG")
                if previous is None:
                    cleanup.callback(os.environ.pop, "DOCKER_CONFIG", None)
                else:
                    cleanup.callback(os.environ.__setitem__, "DOCKER_CONFIG", previous)
                os.environ["DOCKER_CONFIG"] = cleanup.enter_context(
                    tempfile.TemporaryDirectory(prefix="rzm-ecr-")
                )
            cleanup.callback(close_guard, guard)
            guard.install()
            guard.rehearse()
            guard.create()
            options = {"cpu_overcommit": True} if opt.runtime == "direct" else {}
            backend = Backend(session, run, guard.bucket, guard.network, **options)
            arn = issuer_role(session, run, principal)
            exercise(
                session,
                run,
                guard,
                backend,
                opt.artifacts.resolve(),
                opt.runtime,
                arn,
                limits,
                report,
            )
    finally:
        signal.alarm(0)
    report("completed", run_id=run)


if __name__ == "__main__":
    try:
        execute(sys.argv[1:])
    except (Exception, KeyboardInterrupt) as exc:  # noqa: BLE001
        # SDK exception strings may embed identifiers, credentials or request bodies.
        report("failed", error=type(exc).__name__)
        raise SystemExit(1) from None
