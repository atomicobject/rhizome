"""Trusted workstation driver for synthetic reads. No HTTP listener."""

import base64
import hashlib
import json
import secrets
import subprocess
import tempfile
import time
from contextlib import ExitStack, contextmanager
from dataclasses import dataclass
from pathlib import Path
from threading import Lock

from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from fleet import Fleet
from protocol import DEFAULT_CHUNK_BYTES, snapshot_chunks
from trials import Trials, decode_probes, duration, require

SCALE_OUT_FIXTURES = (4000,) + (16,) * 7


@dataclass(frozen=True)
class Revision:
    vault: str
    revision: str
    key: bytes
    ciphertext: bytes
    probes: list


def publish(artifacts, count):
    vault = "v" + secrets.token_hex(8)
    revision = "r" + secrets.token_hex(12)
    with tempfile.TemporaryDirectory() as folder:
        out = Path(folder) / "fixture"
        subprocess.run(
            [
                artifacts / "cloudpublish",
                "--cli",
                artifacts / "rzm-cli",
                "--vault",
                vault,
                "--revision",
                revision,
                "--count",
                str(count),
                "--out",
                out,
            ],
            check=True,
            timeout=180,
        )
        probes = decode_probes(json.loads((out / "probes.json").read_bytes()))
        require(len(probes) == count, "incomplete oracle")
        return Revision(
            vault,
            revision,
            (out / "key.bin").read_bytes(),
            (out / "ciphertext.bin").read_bytes(),
            probes,
        )


def check_transport(frame, canaries):
    data = json.dumps(frame, separators=(",", ":")).encode()
    for token in canaries:
        if token in data or base64.b64encode(token) in data:
            raise RuntimeError("canary in relay traffic")


def check_logs(session, run, fixtures):
    logs = session.client("logs")
    groups = (
        run + "-authorizer-logs",
        run + "-authorizer-always-allow-logs",
        "/aws/lambda/" + run + "-expiry-cleanup",
    )
    markers = [
        token
        for fixture in fixtures
        for token in (
            fixture.key,
            fixture.probes[0].body,
            fixture.probes[0].query.encode(),
        )
    ]
    scanned = 0
    for name in groups:
        groups_found = logs.describe_log_groups(logGroupNamePrefix=name)["logGroups"]
        (entry,) = [group for group in groups_found if group["logGroupName"] == name]
        tags = logs.list_tags_for_resource(resourceArn=entry["arn"].removesuffix(":*"))
        require(tags["tags"].get("RunId") == run, "unexpected log group owner")
        for page in logs.get_paginator("filter_log_events").paginate(logGroupName=name):
            for event in page["events"]:
                check_transport(event["message"], markers)
                scanned += 1
    return scanned


def publish_chunks(mailbox, ciphertext):
    for chunk in snapshot_chunks(ciphertext):
        mailbox.publish(chunk)


def checked_transfer_delta(before, after, expected_bytes):
    count = after.substituted_refs - before.substituted_refs
    size = after.substituted_bytes - before.substituted_bytes
    require(
        count == (expected_bytes + DEFAULT_CHUNK_BYTES - 1) // DEFAULT_CHUNK_BYTES
        and size == expected_bytes,
        "unexpected snapshot transfer",
    )
    return {
        field: getattr(after, field) - getattr(before, field)
        for field in (
            "exchanges",
            "s3_gets",
            "s3_puts",
            "bind_ms",
            "in_put_ms",
            "out_poll_ms",
            "substituted_bytes",
            "relay_guest_ms",
            "relay_object_fetch_ms",
            "relay_object_bytes",
            "relay_total_ms",
        )
    }


class Channel:
    def __init__(self, protocol, mailbox, revision, check, emit):
        self.protocol = protocol
        self.mailbox = mailbox
        self.check = check
        self.emit = emit
        self.canaries = [
            revision.key,
            revision.probes[0].query.encode(),
            revision.probes[0].body,
        ]
        self.recipient = None
        self.transport_ms = 0

    def exchange(self, request):
        self.check()
        check_transport(request, self.canaries)
        start = time.monotonic()
        reply = self.mailbox.exchange(request)
        self.transport_ms += duration(start)
        check_transport(reply, self.canaries)
        return reply

    def request(self, subject, operation, value, authorize):
        self.check()
        result = self.protocol.request(
            self.exchange, subject, operation, value, authorize
        )
        self.emit("guest_query", operation=operation, ms=self.protocol.query_ms)
        return result


class Connector:
    def __init__(self, run, signer, check, emit):
        self.run = run
        self.signer = signer
        self.check = check
        self.emit = emit
        self.registry_lock = Lock()
        self.used = set()
        self.targets = {}

    def __call__(self, vault, generation, authorize):
        import attest
        import protocol

        revision, mailbox, measurements, key = self.targets[vault]
        session = protocol.Session(
            vault, revision.revision, self.run, generation, self.signer
        )
        channel = Channel(session, mailbox, revision, self.check, self.emit)
        stages = {}

        def verify(nonce, document, public_key):
            start = time.monotonic()
            attest.verify(nonce, document, public_key, measurements)
            fingerprint = hashlib.sha256(public_key).digest()
            with self.registry_lock:
                if fingerprint in self.used or channel.recipient is not None:
                    raise PermissionError("repeated registration")
                self.used.add(fingerprint)
                channel.recipient = document
            stages["attestation_ms"] = duration(start)

        def wrap(document, secret):
            if channel.recipient is None or channel.recipient != document:
                raise PermissionError("unregistered recipient")
            challenged = "challenge_ms" in stages
            if "release_ms" in stages or challenged != (secret is None):
                raise PermissionError("out-of-order envelope")
            authorize()
            start = time.monotonic()
            envelope = key.wrap(document, secret)
            stages["release_ms" if secret is None else "challenge_ms"] = duration(start)
            authorize()
            return envelope

        authorize()
        start = time.monotonic()
        before = mailbox.metrics
        session.start(channel.exchange, verify, wrap, revision.ciphertext, authorize)
        transfer = checked_transfer_delta(
            before, mailbox.metrics, len(revision.ciphertext)
        )
        require(
            "release_ms" in stages and "challenge_ms" in stages, "incomplete bootstrap"
        )
        self.emit(
            "connected",
            session_ms=duration(start),
            relay_ms=channel.transport_ms,
            guest_open_ms=session.open_ms,
            reader_peak_rss_at_open_kib=session.peak_rss_kib,
            **stages,
            **transfer,
        )
        return channel


def close_key(key, emit):
    result = key.close()
    emit("key_cleanup", status=result.status, scheduled_deletion=result.deletion_date)


def rehearse_retirement(session, guard, trials):
    trials.set_floor(1)
    (task,) = trials.reservations
    payload = {
        "reason": "reservation",
        "task": task,
        "run": guard.run,
        "region": "us-east-1",
        "account": guard.account,
    }
    result = session.client("lambda").invoke(
        FunctionName=guard.guard_info.lambda_arn,
        InvocationType="RequestResponse",
        Payload=json.dumps(payload).encode(),
    )
    require(
        result["StatusCode"] == 200 and not result.get("FunctionError"),
        "reservation cleanup invocation failed",
    )
    require(
        json.loads(result["Payload"].read(2048)) == {"retired": task},
        "reservation cleanup mismatch",
    )
    trials.reservations = []
    trials._hosts(0)


@contextmanager
def workload_cleanup(limits):
    with ExitStack() as stack:
        try:
            yield stack
        finally:
            limits.begin_cleanup()


def exercise(session, run, guard, backend, artifacts, runtime, role_arn, limits, emit):
    from attest import VaultKey
    from identity import Identity
    from mailbox_transport import Mailbox

    signer = Ed25519PrivateKey.generate()
    issuer = signer.public_key().public_bytes_raw().hex()
    connector = Connector(run, signer, limits.check, emit)
    fixtures = [publish(artifacts, n) for n in SCALE_OUT_FIXTURES]
    probes = {r.vault: r.probes for r in fixtures}
    with workload_cleanup(limits) as cleanup:
        identity = Identity(session, run, guard.bucket)
        cleanup.callback(identity.close)
        identity.create(list(probes))
        identity.probes()
        limits.check()
        cleanup.callback(backend.close)
        backend.create(artifacts)

        def rendezvous(vault):
            limits.check(launch=True)
            connector.targets[vault][1].reset()

        fleet = Fleet(
            backend,
            identity,
            probes,
            connector,
            timeout=600,
            emit=emit,
            before_start=rendezvous,
        )
        for vault in probes:
            cleanup.callback(fleet.drain, vault)
        cleanup.enter_context(fleet.maintain())
        ec2 = session.client("ec2")

        def physical_hosts():
            # ECS may deregister a container instance before EC2 releases its host.
            response = ec2.describe_instances(
                IncludeManagedResources=True,
                Filters=[
                    {"Name": "subnet-id", "Values": [guard.network["HostSubnet"]]},
                    {
                        "Name": "instance-state-name",
                        "Values": [
                            "pending",
                            "running",
                            "stopping",
                            "stopped",
                            "shutting-down",
                        ],
                    },
                ],
            )
            require(not response.get("NextToken"), "unexpected instance inventory size")
            return sum(len(r["Instances"]) for r in response["Reservations"])

        trials = Trials(fleet, probes, emit, limits.check, host_count=physical_hosts)
        if runtime == "managed":
            rehearse_retirement(session, guard, trials)
        else:
            trials.set_floor(1)
            trials.set_floor(0)
        for rev in fixtures:
            limits.check()
            box = Mailbox(
                session,
                guard.bucket,
                rev.vault,
                bind_timeout_s=480,
                max_polls_per_exchange=2500,
            )
            publish_chunks(box, rev.ciphertext)
            start = time.monotonic()
            measurements = backend.prepare(rev.vault, issuer)
            emit("prepared", runtime=runtime, prepare_ms=duration(start))
            key = VaultKey(
                session,
                run,
                rev.vault,
                rev.revision,
                measurements,
                role_arn,
                assumed_session_factory=limits.issuer_session,
            )
            cleanup.callback(close_key, key, emit)
            key.create(rev.key)
            connector.targets[rev.vault] = (rev, box, measurements, key)
        first, second = fixtures[:2]
        # Use an independently attested, valid document for the other vault.
        trials._pair(second.vault, 0, "u3")
        other = fleet.leases[second.vault].reader.recipient
        trials._pair(first.vault, 0)
        current = fleet.leases[first.vault].reader.recipient
        results = connector.targets[first.vault][3].probe_negative_access(
            valid_document=current, wrong_measurement_document=other
        )
        emit("kms_denials", checked=len(results))
        fleet.drain(second.vault)
        fleet.drain(first.vault)
        trials.isolation()
        trials.scaling(runtime == "direct")
        for rev in fixtures[:2]:
            if len(rev.probes) == 4000:
                trials.cold(rev.vault, 0)
            trials.cold(rev.vault, 1)
            trials._pair(rev.vault, 0)
            mailbox = connector.targets[rev.vault][1]
            for clients in (1, 4):
                before = mailbox.metrics
                trials.warm(rev.vault, clients)
                emit(
                    "warm_transport",
                    clients=clients,
                    notes=len(rev.probes),
                    **checked_transfer_delta(before, mailbox.metrics, 0),
                )
            fleet.drain(rev.vault)
        trials.set_floor(0)
        emit("log_scan", events=check_logs(session, run, fixtures))
