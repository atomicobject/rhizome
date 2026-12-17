from __future__ import annotations

import hashlib
import importlib.util
import io
import json
import re
import socket
import stat
import struct
import subprocess
import sys
import tempfile
import threading
from pathlib import Path
from typing import Any

import pytest

AWS_DIR = Path(__file__).resolve().parent
DIRECT_DIR = AWS_DIR / "direct"
RELAY_SRC_DIR = AWS_DIR / "relay"

if str(AWS_DIR) not in sys.path:
    sys.path.insert(0, str(AWS_DIR))

import direct as direct_mod
from direct import Direct, DirectCapacityError, DirectError
from warm_relay import (
    MAX_CONTROL_FRAME_BYTES,
    MAX_OBJECT_BYTES,
    OBJECT_REF_HEADER,
    OBJECT_REF_WIRE_BYTES,
    ObjectWriter,
    WarmRelayIntegrityError,
    WarmRelayStateError,
    WarmRelayValidationError,
    build_relay_command,
    encode_frame,
    encode_object_ref,
    read_frame,
)


def _load_sub(name: str, path: Path):
    spec = importlib.util.spec_from_file_location(name, path)
    assert spec is not None and spec.loader is not None
    mod = importlib.util.module_from_spec(spec)
    sys.modules[spec.name] = mod
    spec.loader.exec_module(mod)
    return mod


eif_mod = _load_sub("_test_warm_eif", DIRECT_DIR / "eif.py")
host_agent_mod = _load_sub("_test_warm_host_agent", DIRECT_DIR / "host_agent.py")
test_direct_mod = _load_sub("_test_warm_direct_helpers", AWS_DIR / "test_direct.py")


@pytest.fixture(scope="module")
def relay_binary(tmp_path_factory: pytest.TempPathFactory) -> Path:
    out_dir = tmp_path_factory.mktemp("relay-bin")
    bin_path = out_dir / "relay"
    proc = subprocess.run(
        ["go", "build", "-o", str(bin_path), "."],
        cwd=str(RELAY_SRC_DIR),
        capture_output=True,
        text=True,
        check=False,
    )
    assert proc.returncode == 0, f"go build relay failed: {proc.stderr}"
    return bin_path


@pytest.fixture
def spawn(request):
    popen = subprocess.Popen

    def start(*args, **kwargs):
        proc = popen(*args, **kwargs)

        def reap():
            with proc:
                if proc.poll() is None:
                    proc.kill()

        request.addfinalizer(reap)
        return proc

    return start


class _CountingStream:
    """Thin proxy over a binary stream that counts raw wire bytes written."""

    def __init__(self, inner: Any) -> None:
        self._inner = inner
        self.wire_bytes_written = 0

    def write(self, data: bytes | bytearray | memoryview) -> int:
        n = self._inner.write(data)
        self.wire_bytes_written += n
        return n

    def flush(self) -> None:
        self._inner.flush()

    def close(self) -> None:
        self._inner.close()


def _sock_recv_exact(sock: socket.socket, count: int) -> bytes:
    buf = bytearray()
    while len(buf) < count:
        chunk = sock.recv(count - len(buf))
        if not chunk:
            break
        buf.extend(chunk)
    return bytes(buf)


def _sock_read_frame(sock: socket.socket) -> bytes | None:
    hdr = _sock_recv_exact(sock, 4)
    if len(hdr) == 0:
        return None
    if len(hdr) < 4:
        raise EOFError("truncated frame header")
    (length,) = struct.unpack(">I", hdr)
    payload = _sock_recv_exact(sock, length)
    if len(payload) < length:
        raise EOFError("truncated frame payload")
    return payload


def _sock_write_frame(sock: socket.socket, payload: bytes) -> None:
    sock.sendall(struct.pack(">I", len(payload)) + payload)


# ---------------------------------------------------------------------------
# ObjectWriter unit tests
# ---------------------------------------------------------------------------


def test_object_writer_publish_and_substitution_patterns(tmp_path: Path):
    obj_dir = tmp_path / "objects"
    buf = io.BytesIO()
    writer = ObjectWriter(buf, obj_dir)

    snap_a = b"RCSP\x01" + b"A" * 4091  # 4096 bytes
    snap_b = b"RCSP\x01" + b"B" * 4091  # exact same length (4096 bytes), different digest
    same_len_non_snap = b"{" + b"x" * 4094 + b"}"  # same length (4096 bytes), NOT published
    ctrl_msg = b'{"op":"open","seq":1}'

    dig_a = writer.publish(snap_a)
    dig_a_dup = writer.publish(snap_a)
    dig_b = writer.publish(snap_b)

    assert dig_a == hashlib.sha256(snap_a).hexdigest()
    assert dig_a_dup == dig_a
    assert dig_b == hashlib.sha256(snap_b).hexdigest()
    assert writer.publish_writes == 2
    assert writer.publish_dedup_hits == 1
    assert (obj_dir / dig_a).read_bytes() == snap_a
    assert stat.S_IMODE((obj_dir / dig_a).stat().st_mode) == 0o600

    # 1. Single write(hdr + payload) matching snap_a.
    f_a = encode_frame(snap_a)
    assert writer.write(f_a) == len(f_a)

    # 2. Split write(hdr) then write(payload) matching snap_b.
    f_b = encode_frame(snap_b)
    assert writer.write(f_b[:4]) == 4
    assert writer.write(f_b[4:]) == len(snap_b)

    # 3. Byte-by-byte / small-chunked write matching snap_a.
    for offset in range(0, len(f_a), 113):
        chunk = f_a[offset : offset + 113]
        assert writer.write(chunk) == len(chunk)

    # 4. Concatenated write containing control frame + same-length non-matching frame + snap_b.
    combined = encode_frame(ctrl_msg) + encode_frame(same_len_non_snap) + f_b
    assert writer.write(combined) == len(combined)

    # 5. Chunked same-length non-matching frame passes through verbatim.
    f_non = encode_frame(same_len_non_snap)
    assert writer.write(f_non[:2]) == 2
    assert writer.write(f_non[2:500]) == 498
    assert writer.write(f_non[500:]) == len(f_non) - 500
    writer.flush()

    expected_wire = (
        encode_object_ref(dig_a, len(snap_a))
        + encode_object_ref(dig_b, len(snap_b))
        + encode_object_ref(dig_a, len(snap_a))
        + encode_frame(ctrl_msg)
        + encode_frame(same_len_non_snap)
        + encode_object_ref(dig_b, len(snap_b))
        + encode_frame(same_len_non_snap)
    )
    assert buf.getvalue() == expected_wire
    assert writer.substituted_frames == 4
    assert writer.substituted_bytes == 4 * 4096
    assert writer.passthrough_frames == 3

    writer.close()
    assert writer.closed is True
    assert writer.writable() is False
    # Idempotent close.
    writer.close()
    with pytest.raises(ValueError, match="closed"):
        writer.write(encode_frame(b"x"))
    with pytest.raises(ValueError, match="closed"):
        writer.flush()


def test_object_writer_large_chunked_streaming_match_and_diverge(tmp_path: Path):
    """Exercise >16 MiB chunked candidate matching and divergence replay without RAM buffering."""
    obj_dir = tmp_path / "large_objects"
    buf = io.BytesIO()
    writer = ObjectWriter(buf, obj_dir)

    size = 17 * 1024 * 1024  # > _SMALL_CANDIDATE_BUF_BYTES (16 MiB)
    snap = (b"RCSP\x01LARGE_BLOCK" * (size // 16 + 1))[:size]
    digest = writer.publish(snap)

    # Chunked exact match emits only 44 bytes on the wire.
    hdr = struct.pack(">I", size)
    assert writer.write(hdr) == 4
    step = 4 * 1024 * 1024
    for offset in range(0, size, step):
        part = snap[offset : offset + step]
        assert writer.write(part) == len(part)
    assert buf.getvalue() == encode_object_ref(digest, size)

    # Chunked diverging payload (matches first 4 MiB, differs in second chunk) replays full frame verbatim.
    buf.seek(0)
    buf.truncate(0)
    divergent = bytearray(snap)
    divergent[5 * 1024 * 1024] ^= 0xFF
    divergent_bytes = bytes(divergent)
    assert writer.write(hdr) == 4
    for offset in range(0, size, step):
        part = divergent_bytes[offset : offset + step]
        assert writer.write(part) == len(part)
    assert buf.getvalue() == hdr + divergent_bytes
    writer.close()


def test_object_writer_rejects_tampered_files_symlinks_and_forged_headers(tmp_path: Path):
    # Symlink directory rejected.
    real_dir = tmp_path / "real"
    real_dir.mkdir()
    sym_dir = tmp_path / "sym"
    sym_dir.symlink_to(real_dir)
    with pytest.raises(WarmRelayValidationError, match="symlink"):
        ObjectWriter(io.BytesIO(), sym_dir)

    # Regular file as directory rejected.
    not_dir = tmp_path / "file.txt"
    not_dir.write_bytes(b"x")
    with pytest.raises(WarmRelayValidationError, match="directory"):
        ObjectWriter(io.BytesIO(), not_dir)

    # Pre-existing tampered object file at digest path rejected.
    payload = b"legit-sealed-snapshot"
    digest = hashlib.sha256(payload).hexdigest()
    (real_dir / digest).write_bytes(b"forged-sealed-snapsho")
    w = ObjectWriter(io.BytesIO(), real_dir)
    with pytest.raises(WarmRelayIntegrityError, match="mismatch"):
        w.publish(payload)

    # Pre-existing symlink at digest path rejected.
    payload2 = b"another-snapshot-payload"
    digest2 = hashlib.sha256(payload2).hexdigest()
    outside = tmp_path / "outside.bin"
    outside.write_bytes(payload2)
    (real_dir / digest2).symlink_to(outside)
    with pytest.raises(WarmRelayIntegrityError, match="symlink"):
        w.publish(payload2)

    # Forged reserved header 0xFFFFFFFF rejected and poisons writer.
    out_buf = io.BytesIO()
    w2 = ObjectWriter(out_buf, tmp_path / "ok_dir")
    with pytest.raises(WarmRelayValidationError):
        w2.write(struct.pack(">I", OBJECT_REF_HEADER) + b"RZO\x01" + b"\x00" * 36)
    assert out_buf.getvalue() == b""
    with pytest.raises(WarmRelayStateError, match="poisoned"):
        w2.write(encode_frame(b"after-poison"))

    # Zero-length and >128 MiB frames rejected.
    w3 = ObjectWriter(io.BytesIO(), tmp_path / "ok_dir2")
    with pytest.raises(WarmRelayValidationError):
        w3.write(struct.pack(">I", 0))
    w4 = ObjectWriter(io.BytesIO(), tmp_path / "ok_dir3")
    with pytest.raises(WarmRelayValidationError):
        w4.write(struct.pack(">I", MAX_OBJECT_BYTES + 1))

    # Empty or oversized publish rejected.
    w5 = ObjectWriter(io.BytesIO(), tmp_path / "ok_dir4", max_object_bytes=16)
    with pytest.raises(WarmRelayValidationError):
        w5.publish(b"")
    with pytest.raises(WarmRelayValidationError):
        w5.publish(b"x" * 17)


# ---------------------------------------------------------------------------
# End-to-end Go relay --pooled + ObjectWriter integration tests
# ---------------------------------------------------------------------------


def test_popen_pooled_relay_with_object_writer_multiplex_and_raw_substitution(
    spawn, relay_binary: Path, tmp_path: Path
):
    """Exact parent integration pattern: Popen relay --pooled --socket <UDS> --objects <dir> + ObjectWriter."""
    obj_dir = tmp_path / "objects"
    obj_dir.mkdir(mode=0o700)

    snapshot_bytes = (b"RCSP\x01SEALED_SNAPSHOT_BYTES_" * 4096)  # ~100 KiB
    snap_digest = hashlib.sha256(snapshot_bytes).hexdigest()

    with tempfile.TemporaryDirectory(prefix="rzm-uds-", dir="/tmp") as sock_td:
        sock_path = Path(sock_td) / "guest.sock"
        srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        srv.bind(str(sock_path))
        srv.listen(4)

        guest_errors: list[str] = []
        guest_received: list[bytes] = []

        def mock_guest():
            try:
                conn, _ = srv.accept()
                with conn:
                    conn.settimeout(5.0)
                    # Receive control + substituted raw snapshot + 8 concurrent control frames before replying.
                    for _ in range(10):
                        frame = _sock_read_frame(conn)
                        assert frame is not None
                        guest_received.append(frame)
                    # Reply in reverse order to prove bidirectional multiplexing.
                    for idx in range(len(guest_received) - 1, -1, -1):
                        f = guest_received[idx]
                        reply = json.dumps(
                            {
                                "idx": idx,
                                "len": len(f),
                                "sha256": hashlib.sha256(f).hexdigest(),
                            }
                        ).encode("utf-8")
                        _sock_write_frame(conn, reply)
                    # Wait for clean EOF after controller closes stdin.
                    assert _sock_read_frame(conn) is None
            except Exception as exc:  # noqa: BLE001
                guest_errors.append(repr(exc))
            finally:
                srv.close()

        t = threading.Thread(target=mock_guest, daemon=True)
        t.start()

        cmd = build_relay_command(
            relay_binary,
            socket_path=sock_path,
            objects_dir=obj_dir,
            idle_timeout="10s",
        )
        assert cmd[:6] == [
            str(relay_binary),
            "--pooled",
            "--socket",
            str(sock_path),
            "--objects",
            str(obj_dir),
        ]

        proc = spawn(
            cmd,
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None
        counting_stdin = _CountingStream(proc.stdin)
        writer = ObjectWriter(counting_stdin, obj_dir)

        published = writer.publish(snapshot_bytes)
        assert published == snap_digest

        open_ctrl = b'{"op":"open","vault":"v1","generation":1}'
        writer.write(encode_frame(open_ctrl))
        # Write raw sealed snapshot in two calls (header then payload) like a framing writer.
        writer.write(struct.pack(">I", len(snapshot_bytes)))
        writer.write(snapshot_bytes)
        for i in range(8):
            writer.write(encode_frame(json.dumps({"op": "search", "seq": i}).encode("utf-8")))
        writer.flush()
        writer.close()

        # Confirm raw snapshot NEVER crossed proc.stdin (only the 44-byte opaque ref did!).
        assert writer.substituted_frames == 1
        assert counting_stdin.wire_bytes_written < len(snapshot_bytes) // 10
        assert counting_stdin.wire_bytes_written >= OBJECT_REF_WIRE_BYTES

        replies = []
        while True:
            reply_bytes = read_frame(proc.stdout, max_bytes=MAX_CONTROL_FRAME_BYTES)
            if reply_bytes is None:
                break
            replies.append(json.loads(reply_bytes.decode("utf-8")))

        stderr_text = proc.stderr.read().decode("utf-8", errors="replace")
        rc = proc.wait(timeout=5)
        t.join(timeout=5)

        assert rc == 0, f"relay exited {rc}: {stderr_text}"
        assert guest_errors == []
        assert len(guest_received) == 10
        assert guest_received[0] == open_ctrl
        assert guest_received[1] == snapshot_bytes  # Exact unmodified raw bytes!
        assert len(replies) == 10
        assert [r["idx"] for r in replies] == list(range(9, -1, -1))
        snap_reply = next(r for r in replies if r["idx"] == 1)
        assert snap_reply == {"idx": 1, "len": len(snapshot_bytes), "sha256": snap_digest}


def test_popen_pooled_relay_tampered_missing_symlink_and_oversized_guest_fail_closed(
    spawn, relay_binary: Path, tmp_path: Path
):
    # Case 1: Tampered object bytes on disk after publish -> guest never gets complete frame, relay rc != 0.
    obj_dir = tmp_path / "tamper_objs"
    obj_dir.mkdir(mode=0o700)
    snap = b"RCSP\x01GENUINE_CIPHERTEXT_" * 512

    with tempfile.TemporaryDirectory(prefix="rzm-tamp-", dir="/tmp") as sock_td:
        sock_path = Path(sock_td) / "guest.sock"
        srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        srv.bind(str(sock_path))
        srv.listen(4)
        guest_completed = {"ok": False}

        def mock_guest():
            try:
                conn, _ = srv.accept()
                with conn:
                    conn.settimeout(5.0)
                    frame = _sock_read_frame(conn)
                    if frame is not None:
                        guest_completed["ok"] = True
            except EOFError:
                pass
            finally:
                srv.close()

        t = threading.Thread(target=mock_guest, daemon=True)
        t.start()

        proc = spawn(
            [str(relay_binary), "--pooled", "--socket", str(sock_path), "--objects", str(obj_dir)],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None
        writer = ObjectWriter(proc.stdin, obj_dir)
        dig = writer.publish(snap)

        # Corrupt the staged file in place while preserving exact length.
        corrupted = bytearray(snap)
        corrupted[-1] ^= 0x01
        (obj_dir / dig).write_bytes(bytes(corrupted))

        writer.write(encode_frame(snap))
        writer.flush()
        writer.close()

        assert read_frame(proc.stdout) is None
        rc = proc.wait(timeout=5)
        stderr_text = proc.stderr.read().decode("utf-8", errors="replace")
        t.join(timeout=5)
        assert rc != 0
        assert "sha256 mismatch" in stderr_text
        assert guest_completed["ok"] is False

    # Case 2: Symlink substitution on disk after publish -> relay refuses path escape.
    obj_dir2 = tmp_path / "sym_objs"
    obj_dir2.mkdir(mode=0o700)
    outside = tmp_path / "outside_secret.bin"
    outside.write_bytes(snap)

    with tempfile.TemporaryDirectory(prefix="rzm-sym-", dir="/tmp") as sock_td:
        sock_path = Path(sock_td) / "guest.sock"
        srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        srv.bind(str(sock_path))
        srv.listen(4)

        def accept_and_drain():
            try:
                conn, _ = srv.accept()
                with conn:
                    conn.recv(1024)
            finally:
                srv.close()

        t = threading.Thread(target=accept_and_drain, daemon=True)
        t.start()

        proc = spawn(
            [str(relay_binary), "--pooled", "--socket", str(sock_path), "--objects", str(obj_dir2)],
            stdin=subprocess.PIPE,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
        )
        assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None
        writer = ObjectWriter(proc.stdin, obj_dir2)
        dig = writer.publish(snap)
        (obj_dir2 / dig).unlink()
        (obj_dir2 / dig).symlink_to(outside)

        writer.write(encode_frame(snap))
        writer.flush()
        writer.close()

        assert read_frame(proc.stdout) is None
        rc = proc.wait(timeout=5)
        t.join(timeout=5)
        assert rc != 0

    # Case 3: Hostile guest sends oversized frame (>10 MiB) or reserved 0xFFFFFFFF header -> relay fails closed.
    for bad_hdr in (MAX_CONTROL_FRAME_BYTES + 1, OBJECT_REF_HEADER):
        with tempfile.TemporaryDirectory(prefix="rzm-badg-", dir="/tmp") as sock_td:
            sock_path = Path(sock_td) / "guest.sock"
            srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
            srv.bind(str(sock_path))
            srv.listen(4)

            def hostile_guest(hdr_val=bad_hdr, srv=srv):
                try:
                    conn, _ = srv.accept()
                    with conn:
                        conn.sendall(struct.pack(">I", hdr_val) + b"abcd")
                finally:
                    srv.close()

            t = threading.Thread(target=hostile_guest, daemon=True)
            t.start()

            proc = spawn(
                [str(relay_binary), "--pooled", "--socket", str(sock_path)],
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
            )
            assert proc.stdin is not None and proc.stdout is not None
            assert read_frame(proc.stdout) is None
            proc.stdin.close()
            rc = proc.wait(timeout=5)
            t.join(timeout=5)
            assert rc != 0


# ---------------------------------------------------------------------------
# Pooled Firecracker adapter (Direct + eif + host_agent) tests
# ---------------------------------------------------------------------------


def test_direct_prepare_pool_and_start_pooled_vault_free_and_packing(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch
):
    artifacts = tmp_path / "artifacts"
    artifacts.mkdir()
    (artifacts / "relay").write_bytes(test_direct_mod.make_static_arm64_elf(b"relay-bin"))
    (artifacts / "cloudguest").write_bytes(test_direct_mod.make_static_arm64_elf(b"cloudguest-bin"))
    (artifacts / "recipient").write_bytes(test_direct_mod.make_static_arm64_elf(b"recipient-bin"))
    (artifacts / "ca-certificates.crt").write_text(
        "-----BEGIN CERTIFICATE-----\nMIIB\n-----END CERTIFICATE-----\n",
        encoding="utf-8",
    )

    kdir = tmp_path / "kernel"
    mdir = kdir / "modules"
    mdir.mkdir(parents=True)
    kernel_path = kdir / "vmlinuz"
    kernel_path.write_bytes(test_direct_mod.make_arm64_efi_kernel(b"al2023-6.18-dmb-nsm"))
    modules = {}
    for mod_name, _ in eif_mod.REQUIRED_GUEST_MODULES:
        p = mdir / mod_name
        p.write_bytes(test_direct_mod.make_arm64_ko(mod_name, include_dmb=True))
        modules[mod_name] = p
    kernel_assets = eif_mod.GuestKernelAssets(
        kernel_path=kernel_path,
        modules=modules,
        kernel_version=eif_mod.AL2023_KERNEL_VERSION,
    )

    fc_tgz = tmp_path / "firecracker-v1.18.0-aarch64.tgz"
    fc_tgz.write_bytes(b"synthetic-firecracker-v1.18.0-arm64-tarball")
    monkeypatch.setattr(direct_mod._eif, "FIRECRACKER_ARM64_SHA256", eif_mod.sha256_file(fc_tgz))

    guest_init = tmp_path / "guestinit"
    guest_init.write_bytes(test_direct_mod.make_static_arm64_elf(b"guestinit-bin"))

    state = test_direct_mod.FakeAWSState()
    state.host_ready_payload = {
        "ok": True,
        "error": None,
        "kernel": eif_mod.AL2023_KERNEL_VERSION,
        "mempool_arg_present": True,
        "mempool_total_bytes": 6144 * 1024 * 1024,
        "mempool_free_bytes": 6144 * 1024 * 1024,
        "cpu_pool_total": 1,
        "cpu_pool_free": 1,
        "pcie_slots": 4,
        "pcie_slots_total": 16,
        "pcie_slots_in_use": 0,
        "supported_flags": eif_mod.SANDBOX_OVERCOMMIT_MATCHED_FLAGS,
        "cpu_overcommit_supported": True,
        "firecracker_version": "Firecracker v1.18.0",
    }
    session = test_direct_mod.FakeSession(state)

    # Extend FakeSSM to handle start-pooled while preserving v1 commands.
    orig_send = session._clients["ssm"].send_command

    def send_command_with_pooled(
        InstanceIds: list[str],
        DocumentName: str,
        Parameters: dict[str, list[str]],
        TimeoutSeconds: int = 60,
    ) -> dict[str, Any]:
        command = Parameters["commands"][0]
        if "host_agent.py start-pooled " in command:
            state.command_counter += 1
            cmd_id = f"cmd-{state.command_counter:08d}"
            m_h = re.search(r"--handle\s+(\S+)", command)
            assert m_h
            # Pooled boot must carry neither --vault nor --issuer!
            assert "--vault" not in command
            assert "--issuer" not in command
            handle = m_h.group(1).strip("'\"")
            for iid in InstanceIds:
                state.ssm_history.append((iid, command))
                state.host_sandboxes.setdefault(iid, {})[handle] = {
                    "pooled": True,
                    "cmd": command,
                }
                state.commands[(cmd_id, iid)] = {
                    "Status": "Success",
                    "StandardOutputContent": json.dumps({"ok": True, "handle": handle}),
                    "StandardErrorContent": "",
                }
            return {"Command": {"CommandId": cmd_id}}
        return orig_send(
            InstanceIds=InstanceIds,
            DocumentName=DocumentName,
            Parameters=Parameters,
            TimeoutSeconds=TimeoutSeconds,
        )

    monkeypatch.setattr(session._clients["ssm"], "send_command", send_command_with_pooled)

    d = Direct(
        session,
        state.run,
        state.bucket,
        state.network,
        state_dir=tmp_path / "state",
        cache_dir=tmp_path / "cache",
        cpu_overcommit=True,
        kernel_assets=kernel_assets,
        firecracker_tarball=fc_tgz,
        guest_init_bin=guest_init,
        poll_interval=0.0,
    )
    d.create(artifacts)

    # start_pooled before prepare_pool fails closed.
    with pytest.raises(DirectError, match="prepare_pool"):
        d.start_pooled()

    issuer = "ab" * 32
    with pytest.raises(ValueError, match="64 lowercase hex"):
        d.prepare_pool("abcd")

    p1 = d.prepare_pool(issuer)
    p2 = d.prepare_pool(issuer)
    assert p1["pcr0"] == p2["pcr0"]
    assert re.fullmatch(r"[0-9a-f]{96}", p1["pcr0"])

    # Pooled EIF PCR0 is distinct from v1 vault-bound EIF PCR0.
    v1_p = d.prepare("vault-a", issuer)
    assert p1["pcr0"] != v1_p["pcr0"]

    # Inspect pooled initramfs: zero shell, pooled=true, NO vault, NO creds.
    pool_info = d.prepared_pool_info()
    eif_bytes = state.buckets[state.bucket][pool_info.eif_s3_key]
    parsed = eif_mod.parse_eif(eif_bytes)
    assert parsed.measurements.pcr0 == p1["pcr0"]
    ramdisks = [pl for stype, pl in parsed.sections if stype == eif_mod.EIF_SECTION_RAMDISK]
    assert len(ramdisks) == 1
    entries = eif_mod.parse_cpio_gz_entries(ramdisks[0])
    guest_cfg = json.loads(entries["etc/rhizome-guest.json"].decode("utf-8"))
    assert guest_cfg["pooled"] is True
    assert "vault" not in guest_cfg
    assert guest_cfg["issuer_hex"] == issuer
    assert guest_cfg["vsock_port"] == 5000
    assert guest_cfg["health_port"] == 5001
    assert guest_cfg["max_in_frame_bytes"] == 128 * 1024 * 1024
    assert guest_cfg["max_out_frame_bytes"] == 10 * 1024 * 1024
    for forbidden in ("bin/sh", "bin/bash", "sh", "bash"):
        assert forbidden not in entries

    # With two hosts up and 1 VM on host 2, start_pooled packs onto the fullest suitable host (host 2).
    d.floor(2)
    h_ids = d.hosts()
    assert len(h_ids) == 2

    sb1 = d.start_pooled(host_id=h_ids[1])
    sb2 = d.start_pooled()
    sb3 = d.start_pooled()
    sb4 = d.start_pooled()
    # All 4 pack onto h_ids[1] (fullest suitable host up to 4 PCIe slots).
    for h in (sb1, sb2, sb3, sb4):
        rec = d.sandbox_info(h)
        assert rec.pooled is True
        assert rec.vault == ""
        assert rec.host_id == h_ids[1]
        assert d.healthy(h) is True

    # 5th pooled VM spills cleanly onto h_ids[0].
    sb5 = d.start_pooled()
    assert d.sandbox_info(sb5).host_id == h_ids[0]
    assert d.healthy(sb5) is True

    # Verify ledger persistence round-trip.
    d_reloaded = Direct(
        session,
        state.run,
        state.bucket,
        state.network,
        state_dir=tmp_path / "state",
        cache_dir=tmp_path / "cache",
        cpu_overcommit=True,
        kernel_assets=kernel_assets,
        firecracker_tarball=fc_tgz,
        guest_init_bin=guest_init,
        poll_interval=0.0,
    )
    assert d_reloaded.prepared_pool_info().pcr0 == p1["pcr0"]
    assert d_reloaded.sandbox_info(sb1).pooled is True

    for h in (sb1, sb2, sb3, sb4, sb5):
        d.stop(h)
        assert d.healthy(h) is False

    # Confirm cap enforcement when both hosts are full (8 sandboxes across 2 hosts).
    handles = [d.start_pooled() for _ in range(8)]
    with pytest.raises(DirectCapacityError, match="cap"):
        d.start_pooled()
    for h in handles:
        d.stop(h)

    d.close()
    assert d.hosts() == []
    assert not d.ledger_path.exists()


def test_host_agent_start_pooled_firecracker_connect_5000_end_to_end(
    spawn, relay_binary: Path, tmp_path: Path, monkeypatch: pytest.MonkeyPatch
):
    """End-to-end local mock Firecracker: host_agent start-pooled -> health -> relay CONNECT 5000 -> ObjectWriter -> stop."""
    # Mock Firecracker executable that reads --config-file, binds vsock UDS, serves health:5001 and single-conn data:5000.
    mock_fc = tmp_path / "mock_firecracker.py"
    mock_fc.write_text(
        f"""#!{sys.executable}
import json, os, signal, socket, struct, sys, threading

cfg_path = sys.argv[sys.argv.index("--config-file") + 1]
cfg = json.loads(open(cfg_path, encoding="utf-8").read())
assert cfg["enclave"] == {{"debug_mode": False, "direct_mode": False, "cpu_overcommit": False}}
assert cfg["drives"] == []
uds_path = cfg["vsock"]["uds_path"]

srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
srv.bind(uds_path)
srv.listen(8)

claimed = False
lock = threading.Lock()
stop_ev = threading.Event()

def handle_sig(_s, _f):
    stop_ev.set()
    try:
        srv.close()
    except OSError:
        pass
    sys.exit(0)

signal.signal(signal.SIGTERM, handle_sig)

def recv_line(c):
    buf = bytearray()
    while len(buf) < 128:
        b = c.recv(1)
        if not b:
            break
        buf.extend(b)
        if b == b"\\n":
            return bytes(buf)
    return bytes(buf)

def recv_exact(c, n):
    buf = bytearray()
    while len(buf) < n:
        ch = c.recv(n - len(buf))
        if not ch:
            break
        buf.extend(ch)
    return bytes(buf)

def handle_conn(c):
    global claimed
    try:
        line = recv_line(c)
        if line == b"CONNECT 5001\\n":
            c.sendall(b"OK 1073741825\\n")
            with lock:
                is_claimed = claimed
            doc = json.dumps({{"status": "ok", "nsm": True, "cloudguest_alive": True, "pooled": True, "claimed": is_claimed}}).encode()
            c.sendall(doc + b"\\n")
        elif line == b"CONNECT 5000\\n":
            with lock:
                if claimed:
                    c.sendall(b"ERR already_claimed\\n")
                    return
                claimed = True
            c.sendall(b"OK 1073741824\\n")
            while True:
                hdr = recv_exact(c, 4)
                if len(hdr) == 0:
                    break
                if len(hdr) < 4:
                    break
                (n,) = struct.unpack(">I", hdr)
                payload = recv_exact(c, n)
                if len(payload) < n:
                    break
                reply = json.dumps({{"len": len(payload), "sha256": __import__("hashlib").sha256(payload).hexdigest()}}).encode()
                c.sendall(struct.pack(">I", len(reply)) + reply)
        else:
            c.sendall(b"ERR unknown_port\\n")
    finally:
        c.close()

while not stop_ev.is_set():
    try:
        conn, _ = srv.accept()
    except OSError:
        break
    threading.Thread(target=handle_conn, args=(conn,), daemon=True).start()
""",
        encoding="utf-8",
    )
    mock_fc.chmod(0o755)

    eif_file = tmp_path / "pool.eif"
    eif_file.write_bytes(b".eif-synthetic-pooled-image")
    eif_sha = hashlib.sha256(eif_file.read_bytes()).hexdigest()

    host_cfg = tmp_path / "host-config.json"
    host_cfg.write_text("{}", encoding="utf-8")

    # Use short /tmp dir for UNIX socket path length limit on macOS.
    with tempfile.TemporaryDirectory(prefix="rzm-run-", dir="/tmp") as run_td:
        run_dir = Path(run_td)
        monkeypatch.setattr(host_agent_mod, "RUN_DIR", run_dir)
        monkeypatch.setattr(host_agent_mod, "STATE_DIR", tmp_path / "state")
        monkeypatch.setattr(host_agent_mod, "FIRECRACKER_BIN", mock_fc)
        monkeypatch.setattr(
            host_agent_mod,
            "run_preflight",
            lambda _cfg: {
                "ok": True,
                "mempool_free_bytes": 4 * 1024 * 1024 * 1024,
                "cpu_pool_free": 2,
            },
        )

        handle = "rzm-0123456789ab-p-01"
        args = type(
            "Args",
            (),
            {
                "host_config": str(host_cfg),
                "handle": handle,
                "eif_path": str(eif_file),
                "eif_s3_key": "",
                "eif_sha256": eif_sha,
                "mem_mib": 1024,
                "vcpu_count": 1,
                "cpu_overcommit": 0,
                "bucket": "",
                "region": "",
                "boot_timeout": 5.0,
            },
        )()

        try:
            # The real host agent exits after launch. This test remains the mock VM's parent.
            with monkeypatch.context() as scope:
                scope.setattr(host_agent_mod.subprocess, "Popen", spawn)
                res = host_agent_mod.start_pooled_sandbox(args)
            assert res["ok"] is True
            state_doc = res["state"]
            assert state_doc["pooled"] is True
            assert "vault" not in state_doc
            assert "relay_pid" not in state_doc
            assert "bridge_pid" not in state_doc
            vsock_uds = state_doc["vsock_uds"]

            health_before = host_agent_mod.health_sandbox(handle)
            assert health_before == {"healthy": True, "handle": handle, "pooled": True, "claimed": False}

            # Connect Go relay --pooled --socket <v.sock> --vsock-port 5000 --objects <dir>.
            obj_dir = tmp_path / "fc_objs"
            obj_dir.mkdir(mode=0o700)
            snap = b"RCSP\x01FIRECRACKER_VSOCK_SNAPSHOT" * 256
            snap_sha = hashlib.sha256(snap).hexdigest()

            cmd = build_relay_command(
                relay_binary,
                socket_path=vsock_uds,
                vsock_port=5000,
                objects_dir=obj_dir,
                idle_timeout="5s",
            )
            proc = spawn(
                cmd,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
            )
            assert proc.stdin is not None and proc.stdout is not None and proc.stderr is not None
            writer = ObjectWriter(proc.stdin, obj_dir)
            assert writer.publish(snap) == snap_sha

            writer.write(encode_frame(snap))
            writer.flush()
            reply1 = json.loads(read_frame(proc.stdout).decode("utf-8"))
            assert reply1 == {"len": len(snap), "sha256": snap_sha}

            # Health now reports claimed=True.
            health_after = host_agent_mod.health_sandbox(handle)
            assert health_after["healthy"] is True and health_after["claimed"] is True

            # Second relay attempting CONNECT 5000 on the same pooled sandbox fails closed!
            proc2 = spawn(
                cmd,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                stderr=subprocess.PIPE,
            )
            assert proc2.stdin is not None and proc2.stdout is not None
            proc2.stdin.close()
            assert proc2.wait(timeout=5) != 0

            writer.close()
            assert read_frame(proc.stdout) is None
            assert proc.wait(timeout=5) == 0
        finally:
            stop_res = host_agent_mod.stop_sandbox(handle)
            assert stop_res["ok"] is True
            assert host_agent_mod.health_sandbox(handle)["healthy"] is False


def test_host_agent_start_pooled_rejects_bad_digest_and_vault_flag(
    tmp_path: Path, monkeypatch: pytest.MonkeyPatch, capsys: pytest.CaptureFixture[str]
):
    cfg = tmp_path / "host-config.json"
    cfg.write_text("{}", encoding="utf-8")
    eif_file = tmp_path / "pool.eif"
    eif_file.write_bytes(b"actual-bytes")
    monkeypatch.setattr(
        host_agent_mod,
        "run_preflight",
        lambda _cfg: {"ok": True, "mempool_free_bytes": 4 * 1024 * 1024 * 1024, "cpu_pool_free": 2},
    )

    rc = host_agent_mod.main(
        [
            "start-pooled",
            "--host-config",
            str(cfg),
            "--handle",
            "rzm-0123456789ab-p-02",
            "--eif-path",
            str(eif_file),
            "--eif-sha256",
            "0" * 64,
            "--mem-mib",
            "1024",
            "--vcpu-count",
            "1",
        ]
    )
    out = capsys.readouterr()
    assert rc == 1
    assert json.loads(out.out) == {"ok": False, "error": "image_digest"}

    # start-pooled does not accept --vault.
    with pytest.raises(SystemExit) as exc_info:
        host_agent_mod.main(
            [
                "start-pooled",
                "--handle",
                "rzm-0123456789ab-p-03",
                "--vault",
                "vault-a",
                "--eif-sha256",
                "0" * 64,
                "--mem-mib",
                "1024",
                "--vcpu-count",
                "1",
            ]
        )
    assert exc_info.value.code == 2
