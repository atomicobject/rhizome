"""Local SPEC-0150 integration only. The test recipient cannot attest hardware."""

import secrets
import socket
import subprocess
import tempfile
import time
from contextlib import ExitStack, contextmanager
from pathlib import Path

from cryptography.hazmat.primitives.asymmetric.ed25519 import Ed25519PrivateKey
from protocol import ProtocolError, StaleHandleError, issuer_public_key_hex
from warm_protocol import PooledGuest
from warm_protocol_fixture import callbacks
from warm_relay import ObjectWriter


def _reap(proc):
    if proc.stdin:
        proc.stdin.close()
    if proc.stdout:
        proc.stdout.close()
    try:
        proc.wait(timeout=5)
    except subprocess.TimeoutExpired:
        proc.kill()
        proc.wait()


def _remove(name):
    result = subprocess.run(
        ["docker", "rm", "-f", name],
        stdout=subprocess.DEVNULL,
        stderr=subprocess.PIPE,
        timeout=15,
        check=False,
    )
    if result.returncode and b"No such container" not in result.stderr:
        raise RuntimeError("Docker cleanup failed")


class DockerReader:
    """The accepted socket substitutes for the Firecracker vsock in local tests."""

    def __init__(self, artifacts, image, signer, run):
        self.run = run
        self._stages = {"ready_vm_hit": True}
        started = time.monotonic()
        with ExitStack() as stack:
            root = Path(stack.enter_context(tempfile.TemporaryDirectory(dir="/tmp")))
            objects = root / "objects"
            objects.mkdir(mode=0o700)
            path = str(root / "guest.sock")
            with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as listener:
                listener.bind(path)
                listener.listen(1)
                listener.settimeout(10)
                relay = subprocess.Popen(
                    [
                        artifacts / "relay",
                        "--pooled",
                        "--socket",
                        path,
                        "--objects",
                        objects,
                    ],
                    stdin=subprocess.PIPE,
                    stdout=subprocess.PIPE,
                    stderr=subprocess.DEVNULL,
                )
                stack.callback(_reap, relay)
                sock, _ = listener.accept()
            with sock:
                name = "rzm-local-reader-" + secrets.token_hex(12)
                proc = subprocess.Popen(
                    [
                        "docker",
                        "run",
                        "--name",
                        name,
                        "-i",
                        "--pull=never",
                        "--platform",
                        "linux/arm64",
                        "--read-only",
                        "--network=none",
                        "--cap-drop=ALL",
                        "--log-driver=none",
                        "--security-opt=no-new-privileges:true",
                        "--pids-limit=96",
                        "--memory=1g",
                        "--memory-swap=1g",
                        "--user=65532:65532",
                        "--tmpfs",
                        "/tmp:rw,noexec,nosuid,size=128m",
                        "-e",
                        "TMPDIR=/tmp",
                        "-e",
                        "GOMEMLIMIT=640MiB",
                        image,
                        "--pooled",
                        "--issuer",
                        issuer_public_key_hex(signer),
                    ],
                    stdin=sock,
                    stdout=sock,
                    stderr=subprocess.DEVNULL,
                )
                stack.callback(_reap, proc)
                stack.callback(_remove, name)
            self._relay, self._docker = relay, proc
            self._writer = ObjectWriter(relay.stdin, objects)
            self._session = PooledGuest(relay.stdout, self._writer, signer)
            stack.callback(self._session.close)
            self.fingerprint = self._session.fingerprint
            self.challenge = self._session.challenge
            self._resources = stack.pop_all()
        self._stages["preboot_ms"] = (time.monotonic() - started) * 1000

    def is_alive(self):
        return self._relay.poll() is None and self._docker.poll() is None and not self._session.closed

    def open(self, vault, revision, generation, lease, key, data, authorize):
        self._writer.publish(data)
        self._start(vault, revision, generation, lease, key, data, authorize)

    def _start(self, vault, revision, generation, lease, key, data, authorize):
        attest, wrap = callbacks(self.run, vault, key)
        started = time.monotonic()
        self._session.start(
            self.run, vault, revision, generation, lease, data, attest, wrap, authorize
        )
        if (
            self._writer.substituted_frames != 1
            or self._writer.substituted_bytes != len(data)
        ):
            raise RuntimeError("snapshot did not use the object channel")
        for name, metric in (("open_ms", "guest_open_ms"), ("peak_rss_kib", "reader_peak_rss_at_open_kib")):
            value = getattr(self._session, name, None)
            if isinstance(value, (float, int)):
                self._stages[metric] = value
        self._stages["object_bytes"] = self._writer.substituted_bytes
        self._stages["guest_start_ms"] = (time.monotonic() - started) * 1000

    def request(self, subject, operation, value, authorize):
        try:
            return self._session.request(subject, operation, value, authorize)
        except StaleHandleError:
            raise LookupError("stale handle") from None
        except ProtocolError as exc:
            if self._session.closed:
                raise ConnectionError("guest session retired") from exc
            raise RuntimeError("guest request rejected") from exc

    def close(self):
        self._resources.close()

    def metrics(self):
        return dict(self._stages)


def benchmark_candidate(artifacts, image):
    signer = Ed25519PrivateKey.generate()

    @contextmanager
    def candidate(vault, revision, key, ciphertext):
        reader = DockerReader(artifacts, image, signer, "rzm-" + secrets.token_hex(6))
        try:
            reader._writer.publish(ciphertext)
            reader.claim = lambda: reader._start(
                vault, revision, 1, secrets.token_hex(16), key, ciphertext, lambda: None
            )
            yield reader
        finally:
            reader.close()

    return candidate
