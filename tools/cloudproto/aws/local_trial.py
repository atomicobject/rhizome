"""Reproducible synthetic integration. No AWS session, GitHub login or real vault."""

from __future__ import annotations

import hashlib
import hmac
import http.client
import json
import os
import secrets
import select
import subprocess
import sys
import tempfile
import time
import uuid
from contextlib import ExitStack
from pathlib import Path

from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey

from checkout import Checkout
from github_fixture import GitHubFixture
from github_sync import Binding, Webhook
from hosted import HostedVault
from hosted_web import serve
from local_guest import DockerReader, benchmark_candidate
from projection import Projection
from publication import Journal
from test_identity import FakeAWSEnvironment, _new_identity
from warm_pool import Pool

VAULT = "alpha"
BRANCH = "main"


class Origin:
    def __init__(self, root):
        self.source = root / "source"
        self.source.mkdir()
        self.git("init", "-b", BRANCH)
        self.remote = root / "mirror.git"
        self.git("init", "--bare", "-b", BRANCH, str(self.remote))

    def git(self, *args):
        result = subprocess.run(
            [
                "git",
                "-c",
                "user.name=Fixture",
                "-c",
                "user.email=test@example.invalid",
                "-c",
                "core.hooksPath=/dev/null",
                *args,
            ],
            cwd=self.source,
            capture_output=True,
            text=True,
            check=True,
            timeout=15,
            env={
                "HOME": str(self.source.parent),
                "GIT_CONFIG_NOSYSTEM": "1",
                "GIT_CONFIG_GLOBAL": "/dev/null",
                "GIT_ALLOW_PROTOCOL": "file",
                "PATH": os.environ["PATH"],
            },
        )
        return result.stdout.strip()

    def push(self):
        self.git("add", "--all")
        self.git("commit", "-m", "Update fixture")
        self.git("push", str(self.remote), BRANCH)
        return self.git("rev-parse", "HEAD")


def signed_push(port, secret, before, after):
    body = json.dumps(
        {
            "ref": "refs/heads/main",
            "before": before,
            "after": after,
            "repository": {"id": 33, "owner": {"id": 22}},
            "installation": {"id": 11},
            "deleted": False,
            "forced": False,
        }
    ).encode()
    headers = {
        "X-GitHub-Delivery": str(uuid.uuid4()),
        "X-GitHub-Event": "push",
        "Content-Type": "application/json",
        "X-Hub-Signature-256": "sha256="
        + hmac.digest(secret, body, hashlib.sha256).hex(),
    }
    connection = http.client.HTTPConnection("127.0.0.1", port, timeout=8)
    try:
        connection.request("POST", "/webhook", body, headers)
        response = connection.getresponse()
        if not 200 <= response.status < 300:
            raise RuntimeError(f"delivery rejected ({response.status})")
        response.read()
    finally:
        connection.close()


def expect(browser, event):
    if not select.select([browser.stdout], [], [], 45)[0]:
        raise TimeoutError("browser timed out")
    if browser.stdout.readline().strip() != event:
        raise RuntimeError(f"browser failed at {event}")


def trial(artifacts, image):
    with ExitStack() as stack:
        root = Path(stack.enter_context(tempfile.TemporaryDirectory()))
        origin = Origin(root)
        note = origin.source / "overview.md"
        note.write_text("# Overview\n\norchard firstmarker\n")
        area = origin.source / "research/area.md"
        area.parent.mkdir()
        area.write_text("100m²\n")
        vendor = origin.source / "vendor"
        vendor.mkdir()
        (vendor / "ignored.md").write_text("ignoredvendorcanary\n")
        initial = origin.push()
        binding = Binding(11, 22, 33, BRANCH)
        fixture = stack.enter_context(GitHubFixture(binding, origin_dir=origin.remote))
        fixture.add_user("u1", 1001)
        fixture.add_user("u2", 1002)
        github = fixture.client()
        mirror = root / "authorized.git"
        github.fetch_mirror(mirror, expected_revision=initial)
        identity = _new_identity(FakeAWSEnvironment())
        stack.callback(identity.close)
        identity.create([VAULT, "beta"])
        checkout = Checkout(root / "checkout", mirror, BRANCH)
        stack.enter_context(checkout.watch())
        projection = Projection(
            root / "projection",
            checkout,
            artifacts,
            VAULT,
            lambda sha: github.fetch_mirror(mirror, expected_revision=sha),
        )
        journal = Journal(root / "controller", f"{VAULT}:11:22:33:{BRANCH}")
        stack.callback(journal.close)
        signer = Ed25519PrivateKey.generate()
        run = "rzm-" + secrets.token_hex(6)
        pool = Pool(
            lambda host, slot: DockerReader(artifacts, image, signer, run),
            lambda reader: reader.close(),
        )
        stack.callback(pool.close)
        service = HostedVault(
            journal,
            VAULT,
            github,
            identity,
            projection,
            pool,
            linked_users={"u1": 1001, "u2": 1002},
        )
        stack.callback(service.close)
        pool.maintain()
        service.status("u1")
        service.start()
        token = secrets.token_hex(32)
        secret = os.urandom(32)
        server = serve(
            service,
            {token: "u1"},
            Webhook(binding, secret, service.enqueue, None),
        )
        stack.callback(server.server_close)
        stack.callback(server.shutdown)
        browser = stack.enter_context(
            subprocess.Popen(
                ["node", Path(__file__).with_name("trial_browser.mjs")],
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                text=True,
                bufsize=1,
            )
        )
        stack.callback(browser.terminate)
        print(
            json.dumps({"port": server.server_port, "token": token}),
            file=browser.stdin,
            flush=True,
        )
        expect(browser, "opened")
        generation = service.status("u1")["generation"]
        handles = service.search("u2", generation, "firstmarker")
        github.reset_metrics()
        if (
            len(handles) != 1
            or service.read("u2", generation, handles[0]) != note.read_bytes()
        ):
            raise AssertionError("initial read mismatch")
        access_calls = github.metrics_snapshot().calls_by_endpoint
        if service.search("u1", generation, "ignoredvendorcanary"):
            raise AssertionError("infrastructure content was published")
        if not service.search("u1", generation, "area"):
            raise AssertionError("projected nested Markdown was ignored")
        watcher = projection.watcher
        local = checkout.tree / "overview.md"
        timings = {}
        for step in ("edited", "renamed", "deleted"):
            if step == "edited":
                area.unlink()
                note.write_text("# Overview\n\norchard secondmarker\n")
            elif step == "renamed":
                local.write_text("unpublished privatecanary\n")
                checkout.wait_for_status("dirty")
                note = note.rename(origin.source / "renamed.md")
            else:
                note.unlink()
            new = origin.push()
            started = time.monotonic()
            signed_push(server.server_port, secret, initial, new)
            expect(browser, step)
            timings[step] = round((time.monotonic() - started) * 1000, 2)
            status = service.status("u1")
            current = status["generation"]
            if status["revision"] != new or current != generation + 1:
                raise AssertionError("publication mismatch")
            if projection.watcher is not watcher or watcher.poll() is not None:
                raise AssertionError("watcher restarted")
            if step == "edited":
                if (
                    local.read_bytes() != note.read_bytes()
                    or checkout.status != "clean"
                ):
                    raise AssertionError("clean checkout did not fast-forward")
            elif local.read_text() != "unpublished privatecanary\n":
                raise AssertionError("local work lost")
            if any(
                service.search("u1", current, term)
                for term in ("privatecanary", "firstmarker")
            ):
                raise AssertionError("unpublished or obsolete content exposed")
            hits = service.search("u1", current, "secondmarker")
            if step == "deleted":
                if hits:
                    raise AssertionError("deletion missing")
            elif (
                len(hits) != 1
                or service.read("u1", current, hits[0]) != note.read_bytes()
            ):
                raise AssertionError("updated read mismatch")
            initial, generation = new, current
        fixture.revoke_user("u2")
        try:
            service.search("u2", generation, "orchard")
        except PermissionError:
            pass
        else:
            raise AssertionError("unlinked reader retained access")
        fixture.set_user_permission("u2", pull=True)
        service.revoke("u2")
        try:
            service.status("u2")
        except PermissionError:
            pass
        else:
            raise AssertionError("access continued after revocation")
        service.status("u1")
        if browser.wait(timeout=15):
            raise RuntimeError("browser failed")
        print(
            json.dumps(
                {
                    "result": "verified",
                    "push_to_view_ms": timings,
                    "published_generation": generation,
                    "github_calls_during_read": access_calls,
                    "mode": "local-docker",
                }
            )
        )


if __name__ == "__main__":
    mode, path, tag = sys.argv[1:]
    if mode == "bench":
        from compare_readers import compare

        print(
            json.dumps(compare(Path(path), tag, benchmark_candidate(Path(path), tag)))
        )
    elif mode == "test":
        trial(Path(path), tag)
    else:
        raise SystemExit(2)
