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
from contextlib import ExitStack, contextmanager
from pathlib import Path

from safety import REGION, Limits, forecast, preflight, verify_account


def report(event, **fields):
    print(json.dumps({"event": event, **fields}, allow_nan=False), flush=True)


@contextmanager
def isolated_docker(account):
    previous = os.environ.get("DOCKER_CONFIG")
    source = Path(previous) if previous else Path.home() / ".docker"
    with tempfile.TemporaryDirectory(prefix="rzm-ecr-") as directory:
        root = Path(directory)
        buildx = source / "cli-plugins" / "docker-buildx"
        if buildx.is_file() and os.access(buildx, os.X_OK):
            (root / "cli-plugins").mkdir(mode=0o700)
            (root / "cli-plugins/docker-buildx").symlink_to(buildx.resolve())
        # Docker auto-selects the host keychain when no registry is configured.
        registry = f"{account}.dkr.ecr.{REGION}.amazonaws.com"
        config = root / "config.json"
        config.write_text(json.dumps({"auths": {registry: {}}}))
        config.chmod(0o600)
        os.environ["DOCKER_CONFIG"] = directory
        try:
            yield
        finally:
            if previous is None:
                os.environ.pop("DOCKER_CONFIG", None)
            else:
                os.environ["DOCKER_CONFIG"] = previous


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
    parser.add_argument(
        "--allow-ecs-compute-role",
        action="store_true",
        help="Permit ECS to bootstrap its missing shared compute role",
    )
    opt = parser.parse_args(args)
    if opt.allow_ecs_compute_role and (
        opt.runtime != "managed" or opt.operation not in ("run", "check")
    ):
        parser.error("compute role bootstrap applies only to managed checks or trials")
    if opt.operation != "preview" and not opt.account:
        parser.error("provide the independently verified Rhizome account ID")
    if opt.operation in ("check", "run") and not opt.runtime:
        parser.error("choose a runtime")
    if opt.operation in ("check", "run") and not opt.artifacts:
        parser.error("supply a private artifact directory")
    if opt.operation == "clean" and not re.fullmatch(
        "rzm-[0-9a-f]{12}", opt.run_id or ""
    ):
        parser.error("clean requires an existing run ID")
    if opt.operation != "clean" and opt.run_id:
        parser.error("a new run always generates a new ID")
    return opt


class ArtifactError(ValueError):
    pass


def validate_artifacts(folder, runtime):
    if runtime == "managed":
        from managed import (
            GENPOLICY_PUBKEY_PATH,
            SubprocessRunner,
            verify_genpolicy_bundle,
        )

        bundle = os.environ.get("RZM_GENPOLICY_DIR")
        if not bundle:
            raise ArtifactError("missing_genpolicy_bundle")
        verify_genpolicy_bundle(Path(bundle), GENPOLICY_PUBKEY_PATH, SubprocessRunner())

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
            raise ArtifactError("missing_or_invalid_" + filename)
        if filename in ("cloudguest", "relay", "recipient"):
            with source.open("rb") as binary:
                header = binary.read(20)
            if header[:6] != b"\x7fELF\x02\x01" or header[18:20] != b"\xb7\x00":
                raise ArtifactError("expected_arm64_" + filename)


def interrupt(*_):
    raise KeyboardInterrupt


def record(run, **event):
    directory = Path.home() / ".local/state/rhizome/cloudproto"
    directory.mkdir(mode=0o700, parents=True, exist_ok=True)
    path = directory / (run + ".jsonl")
    flags = os.O_CREAT | os.O_APPEND | os.O_WRONLY | os.O_NOFOLLOW
    with os.fdopen(os.open(path, flags, 0o600), "a") as out:
        print(json.dumps({"run": run, "time": time.time(), **event}), file=out)
        out.flush()
        os.fsync(out.fileno())


def close_guard(guard):
    from guard import ResidualResourcesError

    def inventory(result):
        record(
            result.run, inventory=result.inventory.to_dict(), errors=len(result.errors)
        )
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
        "forecast",
        region=REGION,
        usd=forecast(),
        per_arm_usd=sum(forecast().values()),
        comparison_usd=2 * sum(forecast().values()),
    )
    if opt.operation == "preview":
        return
    if opt.operation in ("check", "run"):
        report("checking_artifacts", runtime=opt.runtime)
        validate_artifacts(opt.artifacts, opt.runtime)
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
    principal = preflight(
        session,
        opt.account,
        opt.runtime,
        allow_ecs_compute_role=opt.allow_ecs_compute_role,
    )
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
    record(
        run,
        account=opt.account,
        region=REGION,
        runtime=opt.runtime,
        forecast=forecast(),
        expiry_seconds=7200,
        allow_ecs_compute_role=opt.allow_ecs_compute_role,
    )
    limits.bind(session)
    report("starting", run_id=run)
    guard = Guard(session, run, opt.account)
    signal.signal(signal.SIGTERM, interrupt)
    signal.signal(signal.SIGALRM, interrupt)
    signal.alarm(105 * 60)
    try:
        with ExitStack() as cleanup:
            if opt.runtime == "managed":
                cleanup.enter_context(isolated_docker(opt.account))
            cleanup.callback(close_guard, guard)
            cleanup.callback(limits.begin_cleanup)
            cleanup.callback(signal.alarm, 0)
            guard.install()
            record(run, expiry=guard.deadline.isoformat())
            rehearsal = guard.rehearse()
            dates = [item.deletion_date for item in rehearsal.pending_deletions]
            record(run, rehearsal_key_deletion_dates=dates)
            report("rehearsed", key_deletion_dates=dates)
            guard.create()
            options = (
                {"cpu_overcommit": True, "emit": report}
                if opt.runtime == "direct"
                else {"allow_ecs_compute_role": opt.allow_ecs_compute_role}
            )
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
        report(
            "workload_budget",
            requests=limits.requests,
            payload_bytes=limits.transferred,
            launches=limits.launches,
        )
    report("completed", run_id=run)


if __name__ == "__main__":
    try:
        execute(sys.argv[1:])
    except ArtifactError as exc:
        report("failed", error="ArtifactError", reason=str(exc))
        raise SystemExit(1) from None
    except (Exception, KeyboardInterrupt) as exc:  # noqa: BLE001
        # SDK exception strings may embed identifiers, credentials or request bodies.
        report("failed", error=type(exc).__name__)
        raise SystemExit(1) from None
