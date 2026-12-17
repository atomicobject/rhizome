#!/usr/bin/env python3
from __future__ import annotations

import argparse
import fcntl
import hashlib
import json
import os
import platform
import re
import signal
import socket
import stat
import struct
import subprocess
import sys
import threading
import time
from pathlib import Path

NE_DEV_PATH = "/dev/nitro_enclaves"
NE_SYSFS_DIR = Path("/sys/class/misc/nitro_enclaves")
NE_GET_SUPPORTED_FLAGS_IOCTL = 0x8004AE29

NE_FLAG_PCIE = 1 << 6
NE_FLAG_PCIE_VIRTIO = 1 << 9
NE_FLAG_CPU_OVERCOMMIT = 1 << 11
REQUIRED_BASE_FLAGS = NE_FLAG_PCIE | NE_FLAG_PCIE_VIRTIO

MIN_HOST_KERNEL = (6, 18, 51, 120, 162)
VSOCK_DATA_PORT = 5000
VSOCK_HEALTH_PORT = 5001
VSOCK_DMB_MIB = 16
CONTROL_PAGE_MIB = 2
DEFAULT_MAX_LINE_BYTES = 192 * 1024 * 1024

RUN_DIR = Path("/run/rhizome-direct")
STATE_DIR = Path("/var/lib/rhizome-direct")
READY_PATH = RUN_DIR / "ready.json"
FIRECRACKER_BIN = Path("/usr/local/bin/firecracker")
RELAY_BIN = Path("/relay")

_KERNEL_RE = re.compile(r"^(\d+)\.(\d+)\.(\d+)-(\d+)\.(\d+)\.amzn2023")
_HANDLE_RE = re.compile(r"^[a-z0-9][a-z0-9_-]{2,96}$")
_SHA256_RE = re.compile(r"^[0-9a-f]{64}$")


class SandboxStartError(RuntimeError):
    """Only fixed stage identifiers may cross the SSM boundary."""


def parse_al2023_kernel_version(release: str) -> tuple[int, int, int, int, int] | None:
    match = _KERNEL_RE.match(release.strip())
    if not match:
        return None
    return (int(match[1]), int(match[2]), int(match[3]), int(match[4]), int(match[5]))


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while True:
            chunk = f.read(1024 * 1024)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def _read_int_file(path: Path) -> int | None:
    try:
        return int(path.read_text(encoding="utf-8").strip())
    except (OSError, ValueError):
        return None


def query_supported_flags(dev_path: str = NE_DEV_PATH) -> int:
    fd = os.open(dev_path, os.O_RDWR)
    try:
        buf = bytearray(4)
        fcntl.ioctl(fd, NE_GET_SUPPORTED_FLAGS_IOCTL, buf, True)
        return struct.unpack("<I", buf)[0]
    finally:
        os.close(fd)


def build_firecracker_config(
    *,
    eif_path: str,
    uds_path: str,
    mem_size_mib: int,
    vcpu_count: int,
    cpu_overcommit: bool,
    guest_cid: int = 3,
    vsock_dmb_mib: int = VSOCK_DMB_MIB,
) -> dict:
    if mem_size_mib < 64 or mem_size_mib % 2 != 0:
        raise ValueError(f"mem_size_mib must be an even value >= 64, got {mem_size_mib}")
    if vcpu_count < 1:
        raise ValueError(f"vcpu_count must be >= 1, got {vcpu_count}")
    if vsock_dmb_mib < 2 or vsock_dmb_mib > 256 or vsock_dmb_mib % 2 != 0:
        raise ValueError(f"vsock_dmb_mib must be even in 2..256, got {vsock_dmb_mib}")
    return {
        "boot-source": {
            "kernel_image_path": eif_path,
        },
        "drives": [],
        "machine-config": {
            "vcpu_count": vcpu_count,
            "mem_size_mib": mem_size_mib,
        },
        "vsock": {
            "guest_cid": guest_cid,
            "uds_path": uds_path,
            "dmb_size_mib": vsock_dmb_mib,
        },
        "enclave": {
            "debug_mode": False,
            "direct_mode": False,
            "cpu_overcommit": bool(cpu_overcommit),
        },
    }


def _atomic_write_json(path: Path, payload: dict) -> None:
    path.parent.mkdir(parents=True, exist_ok=True)
    tmp = path.with_suffix(path.suffix + ".tmp")
    tmp.write_text(json.dumps(payload, sort_keys=True, indent=2) + "\n", encoding="utf-8")
    os.replace(tmp, path)


def run_preflight(
    config: dict,
    *,
    kernel_release: str | None = None,
    proc_cmdline: str | None = None,
    dev_path: str = NE_DEV_PATH,
    sysfs_dir: Path = NE_SYSFS_DIR,
    firecracker_bin: Path = FIRECRACKER_BIN,
    relay_bin: Path = RELAY_BIN,
    flags_querier=query_supported_flags,
    ready_path: Path | None = READY_PATH,
) -> dict:
    errors: list[str] = []
    release = kernel_release if kernel_release is not None else platform.release()
    parsed_kernel = parse_al2023_kernel_version(release)
    if parsed_kernel is None:
        errors.append(
            f"unsupported host kernel {release!r}: requires AL2023 kernel6.18 >= 6.18.51-120.162.amzn2023"
        )
    elif parsed_kernel < MIN_HOST_KERNEL:
        errors.append(
            f"host kernel {release} is older than 6.18.51-120.162.amzn2023 required for Nitro Sandboxes"
        )

    cmdline = (
        proc_cmdline
        if proc_cmdline is not None
        else Path("/proc/cmdline").read_text(encoding="utf-8")
    )
    has_mempool_arg = "nitro_enclaves.mempool=" in cmdline
    if not has_mempool_arg:
        errors.append("missing boot parameter nitro_enclaves.mempool= in /proc/cmdline")

    dev_exists = False
    try:
        st = os.stat(dev_path)
        dev_exists = stat.S_ISCHR(st.st_mode)
    except OSError:
        dev_exists = False
    if not dev_exists:
        errors.append(f"{dev_path} character device missing (EnclaveOptions or driver unavailable)")

    mempool_total = _read_int_file(sysfs_dir / "mem_pool" / "total")
    mempool_free = _read_int_file(sysfs_dir / "mem_pool" / "free")
    cpu_pool_total = _read_int_file(sysfs_dir / "cpu_pool" / "total")
    cpu_pool_free = _read_int_file(sysfs_dir / "cpu_pool" / "free")
    pcie_slots = _read_int_file(sysfs_dir / "pcie_slots")
    pcie_slots_total = _read_int_file(sysfs_dir / "pcie_slots_total")
    pcie_slots_in_use = _read_int_file(sysfs_dir / "pcie_slots_in_use")

    min_mempool_bytes = int(config.get("min_mempool_mib", 1042)) * 1024 * 1024
    if mempool_total is None or mempool_total < min_mempool_bytes:
        errors.append(
            f"nitro_enclaves mem_pool/total={mempool_total} bytes is below required {min_mempool_bytes} bytes"
        )

    supported_flags = 0
    if dev_exists:
        try:
            supported_flags = int(flags_querier(dev_path))
        except OSError as exc:
            errors.append(
                f"NE_GET_SUPPORTED_FLAGS ioctl failed on {dev_path}: errno={exc.errno} ({exc.strerror})"
            )
        else:
            missing = REQUIRED_BASE_FLAGS & ~supported_flags
            if missing != 0:
                errors.append(
                    f"hypervisor missing required Nitro Sandbox flags: missing=0x{missing:04x}, supported=0x{supported_flags:04x}"
                )
            if config.get("require_cpu_overcommit") and not (
                supported_flags & NE_FLAG_CPU_OVERCOMMIT
            ):
                errors.append(
                    f"hypervisor does not advertise NE_ENCLAVE_CPU_OVERCOMMIT_MODE (0x0800); supported=0x{supported_flags:04x}"
                )

    expected_fc_sha = config.get("firecracker_sha256")
    expected_fc_ver = config.get("firecracker_version", "v1.18.0")
    fc_version_out = ""
    if not firecracker_bin.is_file():
        errors.append(f"Firecracker binary missing at {firecracker_bin}")
    else:
        if expected_fc_sha and sha256_file(firecracker_bin) != expected_fc_sha:
            errors.append("Firecracker binary SHA-256 mismatch")
        try:
            proc = subprocess.run(
                [str(firecracker_bin), "--version"],
                capture_output=True,
                text=True,
                timeout=5,
                check=False,
            )
            fc_version_out = (proc.stdout or proc.stderr).strip().splitlines()[0] if (proc.stdout or proc.stderr).strip() else ""
            if proc.returncode != 0 or expected_fc_ver.lstrip("v") not in fc_version_out:
                errors.append(
                    f"Firecracker version {fc_version_out!r} does not match pinned {expected_fc_ver}"
                )
        except OSError as exc:
            errors.append(f"failed to execute {firecracker_bin} --version: {exc}")

    expected_relay_sha = config.get("relay_sha256")
    if not relay_bin.is_file():
        errors.append(f"relay binary missing at {relay_bin}")
    elif expected_relay_sha and sha256_file(relay_bin) != expected_relay_sha:
        errors.append("relay binary SHA-256 mismatch")

    report = {
        "ok": len(errors) == 0,
        "error": "; ".join(errors) if errors else None,
        "errors": errors,
        "kernel": release,
        "mempool_arg_present": has_mempool_arg,
        "mempool_total_bytes": mempool_total or 0,
        "mempool_free_bytes": mempool_free or 0,
        "cpu_pool_total": cpu_pool_total or 0,
        "cpu_pool_free": cpu_pool_free or 0,
        "pcie_slots": pcie_slots or 0,
        "pcie_slots_total": pcie_slots_total or 0,
        "pcie_slots_in_use": pcie_slots_in_use or 0,
        "supported_flags": supported_flags,
        "cpu_overcommit_supported": bool(supported_flags & NE_FLAG_CPU_OVERCOMMIT),
        "firecracker_version": fc_version_out,
    }
    marker = Path("/var/lib/rhizome-direct/mempool-rebooted")
    if marker.is_file():
        report["reboot_to_preflight_ms"] = time.time_ns() // 1_000_000 - int(marker.read_text())
    if ready_path is not None:
        _atomic_write_json(ready_path, report)
    return report


def _recv_line_bounded(sock: socket.socket, max_bytes: int) -> bytes:
    buf = bytearray()
    while len(buf) < max_bytes:
        ch = sock.recv(1)
        if not ch:
            break
        buf.extend(ch)
        if ch == b"\n":
            return bytes(buf)
    if buf and buf[-1:] == b"\n":
        return bytes(buf)
    raise RuntimeError("vsock handshake line incomplete or exceeded bound")


def dial_firecracker_vsock(uds_path: str, port: int, timeout: float = 5.0) -> socket.socket:
    sock = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
    try:
        sock.settimeout(timeout)
        sock.connect(uds_path)
        sock.sendall(f"CONNECT {port}\n".encode("ascii"))
        reply = _recv_line_bounded(sock, 128)
        if not reply.startswith(b"OK "):
            raise RuntimeError(f"Firecracker vsock CONNECT {port} rejected: {reply!r}")
        sock.settimeout(None)
        return sock
    except Exception:
        sock.close()
        raise


def probe_guest_health(
    uds_path: str,
    port: int = VSOCK_HEALTH_PORT,
    timeout: float = 2.0,
) -> dict | None:
    try:
        with dial_firecracker_vsock(uds_path, port, timeout=timeout) as sock:
            sock.settimeout(timeout)
            raw = _recv_line_bounded(sock, 4096)
        data = json.loads(raw.decode("utf-8"))
        if isinstance(data, dict):
            return data
    except (OSError, ValueError, RuntimeError):
        return None
    return None


def _pump_bounded_lines(
    src: socket.socket,
    dst: socket.socket,
    max_line_bytes: int,
    stop_event: threading.Event,
) -> None:
    line_bytes = 0
    try:
        while not stop_event.is_set():
            chunk = src.recv(65536)
            if not chunk:
                break
            pos = 0
            length = len(chunk)
            while pos < length:
                nl = chunk.find(b"\n", pos)
                if nl < 0:
                    line_bytes += length - pos
                    if line_bytes > max_line_bytes:
                        return
                    break
                segment = nl - pos + 1
                if line_bytes + segment > max_line_bytes:
                    return
                line_bytes = 0
                pos = nl + 1
            dst.sendall(chunk)
    except OSError:
        pass
    finally:
        stop_event.set()
        try:
            dst.shutdown(socket.SHUT_WR)
        except OSError:
            pass


class VsockUnixBridge:
    """Accepts raw UNIX stream connections from /relay and splices them into Firecracker vsock."""

    def __init__(
        self,
        *,
        vsock_uds: str,
        vsock_port: int,
        listen_sock: str,
        max_line_bytes: int = DEFAULT_MAX_LINE_BYTES,
        connect_timeout: float = 5.0,
    ) -> None:
        self.vsock_uds = vsock_uds
        self.vsock_port = vsock_port
        self.listen_sock = Path(listen_sock)
        self.max_line_bytes = max_line_bytes
        self.connect_timeout = connect_timeout
        self._stop = threading.Event()
        self._server: socket.socket | None = None
        self._threads: list[threading.Thread] = []

    def bind(self) -> None:
        self.listen_sock.parent.mkdir(parents=True, exist_ok=True)
        self.listen_sock.unlink(missing_ok=True)
        srv = socket.socket(socket.AF_UNIX, socket.SOCK_STREAM)
        srv.bind(str(self.listen_sock))
        os.chmod(self.listen_sock, 0o600)
        srv.listen(8)
        srv.settimeout(0.2)
        self._server = srv

    def _handle_client(self, client: socket.socket) -> None:
        vsock: socket.socket | None = None
        try:
            vsock = dial_firecracker_vsock(
                self.vsock_uds, self.vsock_port, timeout=self.connect_timeout
            )
            stop_pair = threading.Event()
            t1 = threading.Thread(
                target=_pump_bounded_lines,
                args=(client, vsock, self.max_line_bytes, stop_pair),
                daemon=True,
            )
            t2 = threading.Thread(
                target=_pump_bounded_lines,
                args=(vsock, client, self.max_line_bytes, stop_pair),
                daemon=True,
            )
            t1.start()
            t2.start()
            t1.join()
            t2.join()
        except (OSError, RuntimeError):
            return
        finally:
            try:
                client.close()
            except OSError:
                pass
            if vsock is not None:
                try:
                    vsock.close()
                except OSError:
                    pass

    def serve_forever(self) -> None:
        if self._server is None:
            self.bind()
        assert self._server is not None
        while not self._stop.is_set():
            try:
                client, _ = self._server.accept()
            except socket.timeout:  # noqa: UP041 - AL2023 Python 3.9 uses a distinct exception.
                continue
            except OSError:
                break
            t = threading.Thread(target=self._handle_client, args=(client,), daemon=True)
            t.start()
            self._threads.append(t)

    def close(self) -> None:
        self._stop.set()
        if self._server is not None:
            try:
                self._server.close()
            except OSError:
                pass
            self._server = None
        self.listen_sock.unlink(missing_ok=True)


def _pid_alive(pid: int) -> bool:
    if pid <= 0:
        return False
    try:
        os.kill(pid, 0)
        return True
    except OSError:
        return False


def _kill_pid(pid: int, grace_seconds: float = 3.0) -> None:
    if not _pid_alive(pid):
        return
    try:
        os.kill(pid, signal.SIGTERM)
    except OSError:
        return
    deadline = time.monotonic() + grace_seconds
    while time.monotonic() < deadline:
        if not _pid_alive(pid):
            return
        time.sleep(0.05)
    try:
        os.kill(pid, signal.SIGKILL)
    except OSError:
        pass


def _download_eif(bucket: str, key: str, expected_sha256: str, region: str) -> Path:
    images_dir = STATE_DIR / "images"
    images_dir.mkdir(parents=True, exist_ok=True)
    target = images_dir / f"{expected_sha256}.eif"
    if target.is_file() and sha256_file(target) == expected_sha256:
        return target
    tmp = target.with_suffix(".tmp")
    proc = subprocess.run(
        [
            "aws",
            "s3api",
            "get-object",
            "--region",
            region,
            "--bucket",
            bucket,
            "--key",
            key,
            str(tmp),
        ],
        capture_output=True,
        text=True,
        check=False,
    )
    if proc.returncode != 0:
        tmp.unlink(missing_ok=True)
        raise SandboxStartError("image_fetch")
    actual = sha256_file(tmp)
    if actual != expected_sha256:
        tmp.unlink(missing_ok=True)
        raise SandboxStartError("image_digest")
    os.replace(tmp, target)
    return target


def _validate_handle(handle: str) -> None:
    if not _HANDLE_RE.fullmatch(handle):
        raise ValueError(f"invalid sandbox handle {handle!r}")


def _validate_sha256(digest: str) -> None:
    if not _SHA256_RE.fullmatch(digest):
        raise ValueError("invalid sha256 digest")


def _verify_local_eif(eif_path: str, expected_sha256: str) -> Path:
    _validate_sha256(expected_sha256)
    target = Path(eif_path)
    if target.is_symlink() or not target.is_file():
        raise SandboxStartError("image_fetch")
    if sha256_file(target) != expected_sha256:
        raise SandboxStartError("image_digest")
    return target


def start_sandbox(args: argparse.Namespace) -> dict:
    _validate_handle(args.handle)
    cfg_path = Path(args.host_config)
    host_cfg = json.loads(cfg_path.read_text(encoding="utf-8"))
    host_cfg["require_cpu_overcommit"] = bool(args.cpu_overcommit)
    pre = run_preflight(host_cfg)
    if not pre["ok"]:
        raise RuntimeError(f"preflight failed: {pre['error']}")

    needed_bytes = (args.mem_mib + CONTROL_PAGE_MIB + VSOCK_DMB_MIB) * 1024 * 1024
    if pre["mempool_free_bytes"] < needed_bytes:
        raise RuntimeError(
            f"insufficient mempool free bytes: free={pre['mempool_free_bytes']} needed={needed_bytes}"
        )
    if not args.cpu_overcommit and pre["cpu_pool_free"] < args.vcpu_count:
        raise RuntimeError(
            f"insufficient dedicated CPUs in pool: free={pre['cpu_pool_free']} needed={args.vcpu_count}"
        )

    eif_path = _download_eif(args.bucket, args.eif_s3_key, args.eif_sha256, args.region)

    sb_dir = RUN_DIR / args.handle
    sb_dir.mkdir(parents=True, exist_ok=True)
    os.chmod(sb_dir, 0o700)
    vsock_uds = str(sb_dir / "v.sock")
    relay_sock = str(sb_dir / "relay.sock")
    Path(vsock_uds).unlink(missing_ok=True)
    Path(relay_sock).unlink(missing_ok=True)

    fc_cfg = build_firecracker_config(
        eif_path=str(eif_path),
        uds_path=vsock_uds,
        mem_size_mib=args.mem_mib,
        vcpu_count=args.vcpu_count,
        cpu_overcommit=bool(args.cpu_overcommit),
    )
    fc_cfg_path = sb_dir / "sandbox.json"
    _atomic_write_json(fc_cfg_path, fc_cfg)

    started_pids: list[int] = []
    try:
        with open(os.devnull, "rb") as devnull_in, open(os.devnull, "wb") as devnull_out:
            fc_proc = subprocess.Popen(
                [str(FIRECRACKER_BIN), "--no-api", "--config-file", str(fc_cfg_path)],
                stdin=devnull_in,
                stdout=devnull_out,
                stderr=devnull_out,
                start_new_session=True,
                close_fds=True,
            )
            started_pids.append(fc_proc.pid)

            deadline = time.monotonic() + float(args.boot_timeout)
            health_doc: dict | None = None
            while time.monotonic() < deadline:
                if fc_proc.poll() is not None:
                    raise SandboxStartError("firecracker_exit")
                if Path(vsock_uds).exists():
                    health_doc = probe_guest_health(vsock_uds, VSOCK_HEALTH_PORT, timeout=1.0)
                    if (
                        health_doc
                        and health_doc.get("status") == "ok"
                        and health_doc.get("nsm") is True
                        and health_doc.get("cloudguest_alive") is True
                    ):
                        break
                time.sleep(0.1)
            else:
                raise SandboxStartError("guest_readiness_timeout")

            bridge_proc = subprocess.Popen(
                [
                    sys.executable,
                    str(Path(__file__).resolve()),
                    "bridge",
                    "--vsock-uds",
                    vsock_uds,
                    "--vsock-port",
                    str(VSOCK_DATA_PORT),
                    "--listen-sock",
                    relay_sock,
                ],
                stdin=devnull_in,
                stdout=devnull_out,
                stderr=devnull_out,
                start_new_session=True,
                close_fds=True,
            )
            started_pids.append(bridge_proc.pid)

            sock_deadline = time.monotonic() + 5.0
            while time.monotonic() < sock_deadline:
                if bridge_proc.poll() is not None:
                    raise RuntimeError(f"host bridge exited early (rc={bridge_proc.returncode})")
                if Path(relay_sock).exists():
                    break
                time.sleep(0.05)
            else:
                raise SandboxStartError("bridge_timeout")

            relay_proc = subprocess.Popen(
                [
                    str(RELAY_BIN),
                    "--vault",
                    args.vault,
                    "--issuer",
                    args.issuer,
                    "--bucket",
                    args.bucket,
                    "--region",
                    args.region,
                    "--socket",
                    relay_sock,
                ],
                stdin=devnull_in,
                stdout=devnull_out,
                stderr=devnull_out,
                start_new_session=True,
                close_fds=True,
            )
            started_pids.append(relay_proc.pid)
            time.sleep(0.2)
            if relay_proc.poll() is not None:
                raise SandboxStartError("relay_exit")

        state = {
            "handle": args.handle,
            "vault": args.vault,
            "eif_sha256": args.eif_sha256,
            "firecracker_pid": fc_proc.pid,
            "bridge_pid": bridge_proc.pid,
            "relay_pid": relay_proc.pid,
            "vsock_uds": vsock_uds,
            "relay_sock": relay_sock,
            "mem_mib": args.mem_mib,
            "vcpu_count": args.vcpu_count,
            "cpu_overcommit": bool(args.cpu_overcommit),
        }
        _atomic_write_json(sb_dir / "state.json", state)
        return {"ok": True, "state": state}
    except Exception:
        for pid in reversed(started_pids):
            _kill_pid(pid)
        for p in (relay_sock, vsock_uds, str(fc_cfg_path), str(sb_dir / "state.json")):
            Path(p).unlink(missing_ok=True)
        try:
            sb_dir.rmdir()
        except OSError:
            pass
        raise


def start_pooled_sandbox(args: argparse.Namespace) -> dict:
    """Boot a vault-free, credential-free pooled Firecracker Nitro Sandbox."""
    _validate_handle(args.handle)
    _validate_sha256(args.eif_sha256)
    cfg_path = Path(args.host_config)
    host_cfg = json.loads(cfg_path.read_text(encoding="utf-8"))
    host_cfg["require_cpu_overcommit"] = bool(args.cpu_overcommit)
    pre = run_preflight(host_cfg)
    if not pre["ok"]:
        raise RuntimeError(f"preflight failed: {pre['error']}")

    needed_bytes = (args.mem_mib + CONTROL_PAGE_MIB + VSOCK_DMB_MIB) * 1024 * 1024
    if pre["mempool_free_bytes"] < needed_bytes:
        raise RuntimeError(
            f"insufficient mempool free bytes: free={pre['mempool_free_bytes']} needed={needed_bytes}"
        )
    if not args.cpu_overcommit and pre["cpu_pool_free"] < args.vcpu_count:
        raise RuntimeError(
            f"insufficient dedicated CPUs in pool: free={pre['cpu_pool_free']} needed={args.vcpu_count}"
        )

    if getattr(args, "eif_path", None) and getattr(args, "eif_s3_key", None):
        raise ValueError("--eif-path and --eif-s3-key are mutually exclusive")
    if getattr(args, "eif_path", None):
        eif_path = _verify_local_eif(args.eif_path, args.eif_sha256)
    else:
        if not args.bucket or not args.region or not args.eif_s3_key:
            raise ValueError("either --eif-path or (--eif-s3-key, --bucket, --region) is required")
        eif_path = _download_eif(args.bucket, args.eif_s3_key, args.eif_sha256, args.region)

    sb_dir = RUN_DIR / args.handle
    sb_dir.mkdir(parents=True, exist_ok=True)
    os.chmod(sb_dir, 0o700)
    vsock_uds = str(sb_dir / "v.sock")
    Path(vsock_uds).unlink(missing_ok=True)

    fc_cfg = build_firecracker_config(
        eif_path=str(eif_path),
        uds_path=vsock_uds,
        mem_size_mib=args.mem_mib,
        vcpu_count=args.vcpu_count,
        cpu_overcommit=bool(args.cpu_overcommit),
    )
    fc_cfg_path = sb_dir / "sandbox.json"
    _atomic_write_json(fc_cfg_path, fc_cfg)

    started_pids: list[int] = []
    try:
        with open(os.devnull, "rb") as devnull_in, open(os.devnull, "wb") as devnull_out:
            fc_proc = subprocess.Popen(
                [str(FIRECRACKER_BIN), "--no-api", "--config-file", str(fc_cfg_path)],
                stdin=devnull_in,
                stdout=devnull_out,
                stderr=devnull_out,
                start_new_session=True,
                close_fds=True,
            )
            started_pids.append(fc_proc.pid)

            deadline = time.monotonic() + float(args.boot_timeout)
            health_doc: dict | None = None
            while time.monotonic() < deadline:
                if fc_proc.poll() is not None:
                    raise SandboxStartError("firecracker_exit")
                if Path(vsock_uds).exists():
                    health_doc = probe_guest_health(vsock_uds, VSOCK_HEALTH_PORT, timeout=1.0)
                    if (
                        health_doc
                        and health_doc.get("status") == "ok"
                        and health_doc.get("nsm") is True
                        and health_doc.get("cloudguest_alive") is True
                        and health_doc.get("pooled") is True
                    ):
                        break
                time.sleep(0.1)
            else:
                raise SandboxStartError("guest_readiness_timeout")

        state = {
            "handle": args.handle,
            "pooled": True,
            "eif_sha256": args.eif_sha256,
            "firecracker_pid": fc_proc.pid,
            "vsock_uds": vsock_uds,
            "vsock_port": VSOCK_DATA_PORT,
            "mem_mib": args.mem_mib,
            "vcpu_count": args.vcpu_count,
            "cpu_overcommit": bool(args.cpu_overcommit),
        }
        _atomic_write_json(sb_dir / "state.json", state)
        return {"ok": True, "state": state}
    except Exception:
        for pid in reversed(started_pids):
            _kill_pid(pid)
        for p in (vsock_uds, str(fc_cfg_path), str(sb_dir / "state.json")):
            Path(p).unlink(missing_ok=True)
        try:
            sb_dir.rmdir()
        except OSError:
            pass
        raise


def stop_sandbox(handle: str) -> dict:
    _validate_handle(handle)
    sb_dir = RUN_DIR / handle
    state_file = sb_dir / "state.json"
    if state_file.is_file():
        state = json.loads(state_file.read_text(encoding="utf-8"))
        for key in ("relay_pid", "bridge_pid", "firecracker_pid"):
            pid = int(state.get(key, 0))
            if pid > 0:
                _kill_pid(pid)
    if sb_dir.is_dir():
        for child in sb_dir.iterdir():
            child.unlink(missing_ok=True)
        try:
            sb_dir.rmdir()
        except OSError:
            pass
    return {"ok": True, "handle": handle}


def health_sandbox(handle: str) -> dict:
    _validate_handle(handle)
    state_file = RUN_DIR / handle / "state.json"
    if not state_file.is_file():
        return {"healthy": False, "reason": "unknown handle"}
    state = json.loads(state_file.read_text(encoding="utf-8"))
    if state.get("pooled") is True:
        if not _pid_alive(int(state.get("firecracker_pid", 0))):
            return {"healthy": False, "reason": "firecracker_pid not alive"}
        guest = probe_guest_health(state["vsock_uds"], VSOCK_HEALTH_PORT, timeout=2.0)
        if (
            not guest
            or guest.get("status") != "ok"
            or not guest.get("nsm")
            or not guest.get("cloudguest_alive")
            or guest.get("pooled") is not True
        ):
            return {"healthy": False, "reason": "guest health probe failed", "guest": guest}
        return {
            "healthy": True,
            "handle": handle,
            "pooled": True,
            "claimed": bool(guest.get("claimed", False)),
        }
    for key in ("firecracker_pid", "bridge_pid", "relay_pid"):
        if not _pid_alive(int(state.get(key, 0))):
            return {"healthy": False, "reason": f"{key} not alive"}
    guest = probe_guest_health(state["vsock_uds"], VSOCK_HEALTH_PORT, timeout=2.0)
    if not guest or guest.get("status") != "ok" or not guest.get("nsm") or not guest.get("cloudguest_alive"):
        return {"healthy": False, "reason": "guest health probe failed", "guest": guest}
    return {"healthy": True, "handle": handle}


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(prog="host_agent.py")
    sub = parser.add_subparsers(dest="cmd", required=True)

    p_pre = sub.add_parser("preflight")
    p_pre.add_argument("--config", required=True)

    p_start = sub.add_parser("start")
    p_start.add_argument("--host-config", default="/etc/rhizome-direct/host-config.json")
    p_start.add_argument("--handle", required=True)
    p_start.add_argument("--vault", required=True)
    p_start.add_argument("--issuer", required=True)
    p_start.add_argument("--eif-s3-key", required=True)
    p_start.add_argument("--eif-sha256", required=True)
    p_start.add_argument("--mem-mib", type=int, required=True)
    p_start.add_argument("--vcpu-count", type=int, required=True)
    p_start.add_argument("--cpu-overcommit", type=int, choices=[0, 1], default=0)
    p_start.add_argument("--bucket", required=True)
    p_start.add_argument("--region", required=True)
    p_start.add_argument("--boot-timeout", type=float, default=30.0)

    p_start_pooled = sub.add_parser("start-pooled")
    p_start_pooled.add_argument("--host-config", default="/etc/rhizome-direct/host-config.json")
    p_start_pooled.add_argument("--handle", required=True)
    p_start_pooled.add_argument("--eif-path", default="")
    p_start_pooled.add_argument("--eif-s3-key", default="")
    p_start_pooled.add_argument("--eif-sha256", required=True)
    p_start_pooled.add_argument("--mem-mib", type=int, required=True)
    p_start_pooled.add_argument("--vcpu-count", type=int, required=True)
    p_start_pooled.add_argument("--cpu-overcommit", type=int, choices=[0, 1], default=0)
    p_start_pooled.add_argument("--bucket", default="")
    p_start_pooled.add_argument("--region", default="")
    p_start_pooled.add_argument("--boot-timeout", type=float, default=30.0)

    p_stop = sub.add_parser("stop")
    p_stop.add_argument("--handle", required=True)

    p_health = sub.add_parser("health")
    p_health.add_argument("--handle", required=True)

    p_bridge = sub.add_parser("bridge")
    p_bridge.add_argument("--vsock-uds", required=True)
    p_bridge.add_argument("--vsock-port", type=int, default=VSOCK_DATA_PORT)
    p_bridge.add_argument("--listen-sock", required=True)
    p_bridge.add_argument("--max-line-bytes", type=int, default=DEFAULT_MAX_LINE_BYTES)

    args = parser.parse_args(argv)
    try:
        if args.cmd == "preflight":
            cfg = json.loads(Path(args.config).read_text(encoding="utf-8"))
            report = run_preflight(cfg)
            print(json.dumps(report))
            return 0 if report["ok"] else 1
        if args.cmd == "start":
            res = start_sandbox(args)
            print(json.dumps(res))
            return 0
        if args.cmd == "start-pooled":
            res = start_pooled_sandbox(args)
            print(json.dumps(res))
            return 0
        if args.cmd == "stop":
            res = stop_sandbox(args.handle)
            print(json.dumps(res))
            return 0
        if args.cmd == "health":
            res = health_sandbox(args.handle)
            print(json.dumps(res))
            return 0
        if args.cmd == "bridge":
            bridge = VsockUnixBridge(
                vsock_uds=args.vsock_uds,
                vsock_port=args.vsock_port,
                listen_sock=args.listen_sock,
                max_line_bytes=args.max_line_bytes,
            )

            def _handle_sig(_signum, _frame):
                bridge.close()

            signal.signal(signal.SIGTERM, _handle_sig)
            signal.signal(signal.SIGINT, _handle_sig)
            bridge.bind()
            bridge.serve_forever()
            return 0
    except SandboxStartError as exc:
        print(json.dumps({"ok": False, "error": str(exc)}))
        return 1
    except Exception as exc:  # noqa: BLE001 - redact arbitrary host failures
        print(json.dumps({"ok": False, "error": type(exc).__name__}))
        return 1
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
