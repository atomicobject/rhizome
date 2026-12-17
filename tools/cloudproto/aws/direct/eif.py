from __future__ import annotations

import gzip
import hashlib
import json
import os
import shutil
import stat
import struct
import subprocess
import tempfile
import urllib.request
import zlib
from dataclasses import dataclass
from pathlib import Path

EIF_MAGIC = b".eif"
EIF_VERSION = 4
EIF_MAX_SECTIONS = 32
EIF_HEADER_SIZE = 548
EIF_SECTION_HEADER_SIZE = 12
EIF_CRC32_OFFSET = 544

EIF_SECTION_INVALID = 0
EIF_SECTION_KERNEL = 1
EIF_SECTION_CMDLINE = 2
EIF_SECTION_RAMDISK = 3
EIF_SECTION_SIGNATURE = 4
EIF_SECTION_METADATA = 5

EIF_HDR_ARCH_ARM64 = 0x0001
EIF_HDR_FLAG_PCIE = 1 << 6
EIF_HDR_FLAG_PCIE_VSOCK = 1 << 7
EIF_HDR_FLAG_PCIE_HOTPLUG = 1 << 8
EIF_HDR_FLAG_PCIE_VIRTIO = 1 << 9
EIF_HDR_FLAG_CPU_OVERCOMMIT = 1 << 11
EIF_HDR_FLAG_CPU_ACCOUNTING = 1 << 12
EIF_HDR_FLAG_PCIE_NUMA = 1 << 13

SANDBOX_BASE_MATCHED_FLAGS = EIF_HDR_FLAG_PCIE | EIF_HDR_FLAG_PCIE_VIRTIO
SANDBOX_OVERCOMMIT_MATCHED_FLAGS = (
    SANDBOX_BASE_MATCHED_FLAGS | EIF_HDR_FLAG_CPU_OVERCOMMIT
)

DEFAULT_GUEST_CMDLINE = "panic=1 initcall_blacklist=i8042_init rdinit=/init"
DEFAULT_BUILD_TIME = "2026-12-16T00:00:00Z"

FIRECRACKER_VERSION = "v1.18.0"
FIRECRACKER_ARM64_URL = (
    "https://github.com/firecracker-microvm/firecracker/releases/download/"
    "v1.18.0/firecracker-v1.18.0-aarch64.tgz"
)
FIRECRACKER_ARM64_SHA256 = (
    "2a6130ff0338901ff9d7fbd73ce046c6b1c6123889dc84a34d678aa53bd0c0c2"
)

AL2023_KERNEL_VERSION = "6.18.65-133.195.amzn2023.aarch64"
AL2023_MIN_HOST_KERNEL = (6, 18, 51, 120, 162)
AL2023_KERNEL_RPM_URL = (
    "https://cdn.amazonlinux.com/al2023/blobstore/"
    "57e194a50e16b005edb343f71849b81053128ff1f47c72fac977e3476ab396f1/"
    "kernel6.18-6.18.65-133.195.amzn2023.aarch64.rpm"
)
AL2023_KERNEL_RPM_SHA256 = (
    "57e194a50e16b005edb343f71849b81053128ff1f47c72fac977e3476ab396f1"
)
AL2023_AMI_SSM_PARAMETER = (
    "/aws/service/ami-amazon-linux-latest/al2023-ami-kernel-6.18-arm64"
)

REQUIRED_GUEST_MODULES: tuple[tuple[str, str], ...] = (
    ("rng-core.ko", "kernel/drivers/char/hw_random/rng-core.ko.zst"),
    ("virtio_ring.ko", "kernel/drivers/virtio/virtio_ring.ko.zst"),
    ("virtio.ko", "kernel/drivers/virtio/virtio.ko.zst"),
    ("virtio_pci_legacy_dev.ko", "kernel/drivers/virtio/virtio_pci_legacy_dev.ko.zst"),
    ("virtio_pci_modern_dev.ko", "kernel/drivers/virtio/virtio_pci_modern_dev.ko.zst"),
    ("virtio_pci.ko", "kernel/drivers/virtio/virtio_pci.ko.zst"),
    ("vsock.ko", "kernel/net/vmw_vsock/vsock.ko.zst"),
    (
        "vmw_vsock_virtio_transport_common.ko",
        "kernel/net/vmw_vsock/vmw_vsock_virtio_transport_common.ko.zst",
    ),
    (
        "vmw_vsock_virtio_transport.ko",
        "kernel/net/vmw_vsock/vmw_vsock_virtio_transport.ko.zst",
    ),
    ("nsm.ko", "kernel/drivers/misc/nsm.ko.zst"),
)

DEFAULT_VSOCK_PORT = 5000
DEFAULT_HEALTH_PORT = 5001
DEFAULT_TMPFS_MIB = 128
DEFAULT_MAX_LINE_BYTES = 192 * 1024 * 1024
DEFAULT_POOLED_MAX_IN_FRAME_BYTES = 128 * 1024 * 1024
DEFAULT_POOLED_MAX_OUT_FRAME_BYTES = 10 * 1024 * 1024

_ELF_MAGIC = b"\x7fELF"
_ELFCLASS64 = 2
_ELFDATA2LSB = 1
_EM_AARCH64 = 183
_PT_INTERP = 3
_PE_MACHINE_ARM64 = 0xAA64


class EifFormatError(ValueError):
    """Raised when an EIF image, binary artifact, or kernel package is invalid."""


@dataclass(frozen=True)
class GuestKernelAssets:
    kernel_path: Path
    modules: dict[str, Path]
    kernel_version: str = AL2023_KERNEL_VERSION


@dataclass(frozen=True)
class EifMeasurements:
    pcr0: str
    pcr1: str
    pcr2: str
    pcr6: str | None


@dataclass(frozen=True)
class BuiltEif:
    data: bytes
    sha256: str
    flags: int
    measurements: EifMeasurements


@dataclass(frozen=True)
class ParsedEif:
    version: int
    flags: int
    default_mem: int
    default_cpus: int
    sections: tuple[tuple[int, bytes], ...]
    crc32: int
    measurements: EifMeasurements


def sha256_bytes(data: bytes) -> str:
    return hashlib.sha256(data).hexdigest()


def sha256_file(path: Path) -> str:
    h = hashlib.sha256()
    with path.open("rb") as f:
        while True:
            chunk = f.read(1024 * 1024)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()


def validate_static_arm64_elf(path: Path, label: str) -> None:
    if not path.is_file():
        raise EifFormatError(f"{label} missing at {path}")
    data = path.read_bytes()
    if len(data) < 64:
        raise EifFormatError(f"{label} is too small to be a 64-bit ELF binary")
    if data[:4] != _ELF_MAGIC:
        raise EifFormatError(f"{label} is not an ELF binary")
    if data[4] != _ELFCLASS64 or data[5] != _ELFDATA2LSB:
        raise EifFormatError(f"{label} must be 64-bit little-endian ELF")
    e_type, e_machine = struct.unpack_from("<HH", data, 16)
    if e_type not in (2, 3):
        raise EifFormatError(f"{label} must be an ELF executable (got e_type={e_type})")
    if e_machine != _EM_AARCH64:
        raise EifFormatError(
            f"{label} must target Linux ARM64 (EM_AARCH64=183, got {e_machine})"
        )
    e_phoff = struct.unpack_from("<Q", data, 32)[0]
    e_phentsize, e_phnum = struct.unpack_from("<HH", data, 54)
    if e_phnum == 0 or e_phentsize < 4:
        return
    end = e_phoff + e_phentsize * e_phnum
    if end > len(data):
        raise EifFormatError(f"{label} has truncated ELF program headers")
    for idx in range(e_phnum):
        p_type = struct.unpack_from("<I", data, e_phoff + idx * e_phentsize)[0]
        if p_type == _PT_INTERP:
            raise EifFormatError(f"{label} must be statically linked (found PT_INTERP)")


def validate_arm64_efi_kernel(data: bytes) -> None:
    if len(data) < 0x40 or data[:2] != b"MZ":
        raise EifFormatError("guest kernel must be an EFI-stub PE32+ image (missing MZ header)")
    pe_offset = struct.unpack_from("<I", data, 0x3C)[0]
    if pe_offset + 6 > len(data) or data[pe_offset : pe_offset + 4] != b"PE\x00\x00":
        raise EifFormatError("guest kernel missing PE32+ header")
    machine = struct.unpack_from("<H", data, pe_offset + 4)[0]
    if machine != _PE_MACHINE_ARM64:
        raise EifFormatError(
            f"guest kernel must target ARM64 EFI (0xAA64), got 0x{machine:04x}"
        )


def validate_guest_kernel_assets(assets: GuestKernelAssets) -> None:
    if not assets.kernel_path.is_file():
        raise EifFormatError(f"guest kernel image missing at {assets.kernel_path}")
    validate_arm64_efi_kernel(assets.kernel_path.read_bytes())

    required_names = [name for name, _ in REQUIRED_GUEST_MODULES]
    missing = [name for name in required_names if name not in assets.modules]
    if missing:
        raise EifFormatError(f"guest kernel modules missing: {', '.join(missing)}")
    for name in required_names:
        mod_path = assets.modules[name]
        if not mod_path.is_file():
            raise EifFormatError(f"guest kernel module {name} missing at {mod_path}")
        mod_bytes = mod_path.read_bytes()
        if len(mod_bytes) < 64 or mod_bytes[:4] != _ELF_MAGIC:
            raise EifFormatError(f"guest kernel module {name} is not an uncompressed ELF .ko")
        e_machine = struct.unpack_from("<H", mod_bytes, 18)[0]
        if e_machine != _EM_AARCH64:
            raise EifFormatError(f"guest kernel module {name} is not ARM64")
        if name == "virtio_pci.ko" and b"Virtio DMB" not in mod_bytes:
            raise EifFormatError(
                "guest kernel virtio_pci.ko lacks AWS Device Memory Buffer (DMB) support"
            )


def pcr0_flag_fold_bytes(flags: int) -> bytes:
    if not (0 <= flags <= 0xFFFF):
        raise EifFormatError(f"EIF flags out of u16 range: {flags}")
    folded = flags & ~EIF_HDR_ARCH_ARM64
    if folded == 0:
        return b""
    return folded.to_bytes(2, "big")


def tpm_extend_zero_sha384(digest: bytes) -> str:
    return hashlib.sha384(b"\x00" * 48 + digest).hexdigest()


def compute_eif_measurements(
    kernel_bytes: bytes,
    cmdline_bytes: bytes,
    ramdisks: tuple[bytes, ...],
    flags: int,
    full_eif_bytes: bytes | None = None,
) -> EifMeasurements:
    image_hasher = hashlib.sha384()
    bootstrap_hasher = hashlib.sha384()
    app_hasher = hashlib.sha384()

    image_hasher.update(kernel_bytes)
    bootstrap_hasher.update(kernel_bytes)

    image_hasher.update(cmdline_bytes)
    bootstrap_hasher.update(cmdline_bytes)

    for index, ramdisk in enumerate(ramdisks):
        image_hasher.update(ramdisk)
        if index == 0:
            bootstrap_hasher.update(ramdisk)
        else:
            app_hasher.update(ramdisk)

    fold = pcr0_flag_fold_bytes(flags)
    if fold:
        image_hasher.update(fold)

    pcr0 = tpm_extend_zero_sha384(image_hasher.digest())
    pcr1 = tpm_extend_zero_sha384(bootstrap_hasher.digest())
    pcr2 = tpm_extend_zero_sha384(app_hasher.digest())
    pcr6: str | None = None
    if full_eif_bytes is not None and (flags & EIF_HDR_FLAG_PCIE):
        pcr6 = tpm_extend_zero_sha384(hashlib.sha384(full_eif_bytes).digest())
    return EifMeasurements(pcr0=pcr0, pcr1=pcr1, pcr2=pcr2, pcr6=pcr6)


def matched_flags_for_sandbox(cpu_overcommit: bool = False) -> int:
    if cpu_overcommit:
        return SANDBOX_OVERCOMMIT_MATCHED_FLAGS
    return SANDBOX_BASE_MATCHED_FLAGS


def build_eif(
    kernel_bytes: bytes,
    cmdline: str,
    ramdisks: tuple[bytes, ...],
    *,
    matched_flags: int = SANDBOX_BASE_MATCHED_FLAGS,
    arm64: bool = True,
    default_mem: int = 1024 * 1024 * 1024,
    default_cpus: int = 1,
    image_name: str = "rhizome-cloudguest",
    image_version: str = "1.0",
    kernel_version: str = AL2023_KERNEL_VERSION,
    build_time: str = DEFAULT_BUILD_TIME,
) -> BuiltEif:
    if not kernel_bytes:
        raise EifFormatError("kernel image must not be empty")
    if "\x00" in cmdline:
        raise EifFormatError("kernel command line must not contain NUL bytes")
    if not ramdisks:
        raise EifFormatError("at least one ramdisk is required")
    if matched_flags & EIF_HDR_ARCH_ARM64:
        raise EifFormatError("matched_flags must not include the architecture bit")

    flags = (EIF_HDR_ARCH_ARM64 if arm64 else 0) | matched_flags
    cmdline_bytes = cmdline.encode("ascii")
    metadata_obj = {
        "ImageName": image_name,
        "ImageVersion": image_version,
        "BuildMetadata": {
            "BuildTime": build_time,
            "BuildTool": "rhizome-direct-eif",
            "BuildToolVersion": "1.0",
            "OperatingSystem": "Linux",
            "KernelVersion": kernel_version,
        },
        "DockerInfo": None,
        "CustomMetadata": None,
    }
    metadata_bytes = json.dumps(
        metadata_obj, separators=(",", ":"), sort_keys=False
    ).encode("utf-8")

    sections: list[tuple[int, bytes]] = [
        (EIF_SECTION_KERNEL, kernel_bytes),
        (EIF_SECTION_CMDLINE, cmdline_bytes),
        (EIF_SECTION_METADATA, metadata_bytes),
    ]
    for ramdisk in ramdisks:
        sections.append((EIF_SECTION_RAMDISK, ramdisk))

    if len(sections) > EIF_MAX_SECTIONS:
        raise EifFormatError(f"section count {len(sections)} exceeds {EIF_MAX_SECTIONS}")

    offsets = [0] * EIF_MAX_SECTIONS
    sizes = [0] * EIF_MAX_SECTIONS
    cursor = EIF_HEADER_SIZE
    for idx, (_, payload) in enumerate(sections):
        offsets[idx] = cursor
        sizes[idx] = len(payload)
        cursor += EIF_SECTION_HEADER_SIZE + len(payload)

    if (flags & EIF_HDR_FLAG_PCIE) and cursor > 0xFFFFFFFF:
        raise EifFormatError(f"PCIE EIF extent {cursor} exceeds 4 GiB limit")

    header_without_crc = struct.pack(
        ">4sHHQQHH32Q32QI",
        EIF_MAGIC,
        EIF_VERSION,
        flags,
        default_mem,
        default_cpus,
        0,
        len(sections),
        *offsets,
        *sizes,
        0,
    )
    assert len(header_without_crc) == EIF_CRC32_OFFSET

    body_parts: list[bytes] = []
    for section_type, payload in sections:
        body_parts.append(struct.pack(">HHQ", section_type, 0, len(payload)))
        body_parts.append(payload)
    body = b"".join(body_parts)

    crc = zlib.crc32(header_without_crc)
    crc = zlib.crc32(body, crc) & 0xFFFFFFFF
    eif_bytes = header_without_crc + struct.pack(">I", crc) + body

    measurements = compute_eif_measurements(
        kernel_bytes=kernel_bytes,
        cmdline_bytes=cmdline_bytes,
        ramdisks=ramdisks,
        flags=flags,
        full_eif_bytes=eif_bytes,
    )
    return BuiltEif(
        data=eif_bytes,
        sha256=sha256_bytes(eif_bytes),
        flags=flags,
        measurements=measurements,
    )


def parse_eif(data: bytes) -> ParsedEif:
    if len(data) < EIF_HEADER_SIZE:
        raise EifFormatError("EIF data shorter than 548-byte header")
    unpacked = struct.unpack_from(">4sHHQQHH32Q32QII", data, 0)
    magic = unpacked[0]
    if magic != EIF_MAGIC:
        raise EifFormatError(f"invalid EIF magic {magic!r}")
    version = unpacked[1]
    flags = unpacked[2]
    default_mem = unpacked[3]
    default_cpus = unpacked[4]
    num_sections = unpacked[6]
    offsets = unpacked[7 : 7 + EIF_MAX_SECTIONS]
    sizes = unpacked[7 + EIF_MAX_SECTIONS : 7 + 2 * EIF_MAX_SECTIONS]
    stored_crc = unpacked[-1]

    if num_sections > EIF_MAX_SECTIONS:
        raise EifFormatError(f"invalid section count {num_sections}")

    computed_crc = zlib.crc32(data[:EIF_CRC32_OFFSET])
    computed_crc = zlib.crc32(data[EIF_HEADER_SIZE:], computed_crc) & 0xFFFFFFFF
    if computed_crc != stored_crc:
        raise EifFormatError(
            f"EIF CRC32 mismatch: stored 0x{stored_crc:08x}, computed 0x{computed_crc:08x}"
        )

    sections: list[tuple[int, bytes]] = []
    kernel_bytes = b""
    cmdline_bytes = b""
    ramdisks: list[bytes] = []
    extent = EIF_HEADER_SIZE

    for idx in range(num_sections):
        off = offsets[idx]
        sz = sizes[idx]
        if off + EIF_SECTION_HEADER_SIZE + sz > len(data):
            raise EifFormatError(f"EIF section {idx} extends past EOF")
        sec_type, _, sec_size = struct.unpack_from(">HHQ", data, off)
        if sec_size != sz:
            raise EifFormatError(
                f"EIF section {idx} size mismatch: header={sz}, section={sec_size}"
            )
        payload = data[off + EIF_SECTION_HEADER_SIZE : off + EIF_SECTION_HEADER_SIZE + sz]
        sections.append((sec_type, payload))
        extent = max(extent, off + EIF_SECTION_HEADER_SIZE + sz)
        if sec_type == EIF_SECTION_KERNEL:
            kernel_bytes = payload
        elif sec_type == EIF_SECTION_CMDLINE:
            cmdline_bytes = payload
        elif sec_type == EIF_SECTION_RAMDISK:
            ramdisks.append(payload)

    measurements = compute_eif_measurements(
        kernel_bytes=kernel_bytes,
        cmdline_bytes=cmdline_bytes,
        ramdisks=tuple(ramdisks),
        flags=flags,
        full_eif_bytes=data[:extent],
    )
    return ParsedEif(
        version=version,
        flags=flags,
        default_mem=default_mem,
        default_cpus=default_cpus,
        sections=tuple(sections),
        crc32=stored_crc,
        measurements=measurements,
    )


def _pad4(length: int) -> bytes:
    rem = length % 4
    return b"" if rem == 0 else b"\x00" * (4 - rem)


def _cpio_entry(
    ino: int,
    name: str,
    mode: int,
    data: bytes,
    nlink: int = 1,
) -> bytes:
    name_bytes = name.encode("utf-8") + b"\x00"
    header = (
        f"070701"
        f"{ino:08X}"
        f"{mode:08X}"
        f"{0:08X}"
        f"{0:08X}"
        f"{nlink:08X}"
        f"{0:08X}"
        f"{len(data):08X}"
        f"{0:08X}"
        f"{0:08X}"
        f"{0:08X}"
        f"{0:08X}"
        f"{len(name_bytes):08X}"
        f"{0:08X}"
    ).encode("ascii")
    return (
        header
        + name_bytes
        + _pad4(len(header) + len(name_bytes))
        + data
        + _pad4(len(data))
    )


@dataclass(frozen=True)
class InitramfsEntry:
    path: str
    mode: int
    data: bytes = b""
    nlink: int = 1


def build_deterministic_cpio_gz(entries: list[InitramfsEntry]) -> bytes:
    seen: set[str] = set()
    ordered = sorted(entries, key=lambda e: e.path)
    chunks: list[bytes] = []
    for ino, entry in enumerate(ordered, start=1):
        clean = entry.path.lstrip("/")
        if not clean or clean in seen:
            raise EifFormatError(f"invalid or duplicate initramfs path: {entry.path!r}")
        if ".." in Path(clean).parts:
            raise EifFormatError(f"path traversal not allowed in initramfs: {entry.path!r}")
        seen.add(clean)
        chunks.append(_cpio_entry(ino, clean, entry.mode, entry.data, entry.nlink))
    chunks.append(_cpio_entry(0, "TRAILER!!!", 0, b"", 1))
    cpio_bytes = b"".join(chunks)
    return gzip.compress(cpio_bytes, compresslevel=6, mtime=0)


def build_guest_initramfs(
    *,
    vault: str,
    issuer_hex: str,
    guest_init_bytes: bytes,
    cloudguest_bytes: bytes,
    recipient_bytes: bytes,
    ca_certs_bytes: bytes,
    kernel_modules: dict[str, bytes],
    vsock_port: int = DEFAULT_VSOCK_PORT,
    health_port: int = DEFAULT_HEALTH_PORT,
    tmpfs_mib: int = DEFAULT_TMPFS_MIB,
    max_line_bytes: int = DEFAULT_MAX_LINE_BYTES,
) -> bytes:
    required_names = [name for name, _ in REQUIRED_GUEST_MODULES]
    missing = [name for name in required_names if name not in kernel_modules]
    if missing:
        raise EifFormatError(f"missing guest kernel modules: {', '.join(missing)}")

    config_payload = json.dumps(
        {
            "vault": vault,
            "issuer_hex": issuer_hex,
            "vsock_port": vsock_port,
            "health_port": health_port,
            "tmpfs_mib": tmpfs_mib,
            "max_line_bytes": max_line_bytes,
            "modules": required_names,
        },
        separators=(",", ":"),
        sort_keys=True,
    ).encode("utf-8")

    entries: list[InitramfsEntry] = [
        InitramfsEntry("dev", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("proc", stat.S_IFDIR | 0o555, nlink=2),
        InitramfsEntry("sys", stat.S_IFDIR | 0o555, nlink=2),
        InitramfsEntry("tmp", stat.S_IFDIR | 0o1777, nlink=2),
        InitramfsEntry("etc", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("etc/ssl", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("etc/ssl/certs", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("modules", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("init", stat.S_IFREG | 0o755, guest_init_bytes),
        InitramfsEntry("cloudguest", stat.S_IFREG | 0o755, cloudguest_bytes),
        InitramfsEntry("recipient", stat.S_IFREG | 0o755, recipient_bytes),
        InitramfsEntry(
            "etc/ssl/certs/ca-certificates.crt",
            stat.S_IFREG | 0o444,
            ca_certs_bytes,
        ),
        InitramfsEntry(
            "ca-certificates.crt",
            stat.S_IFLNK | 0o777,
            b"/etc/ssl/certs/ca-certificates.crt",
        ),
        InitramfsEntry("etc/rhizome-guest.json", stat.S_IFREG | 0o444, config_payload),
    ]
    for name in required_names:
        entries.append(
            InitramfsEntry(
                f"modules/{name}",
                stat.S_IFREG | 0o444,
                kernel_modules[name],
            )
        )
    return build_deterministic_cpio_gz(entries)


def build_pooled_guest_initramfs(
    *,
    issuer_hex: str,
    guest_init_bytes: bytes,
    cloudguest_bytes: bytes,
    recipient_bytes: bytes,
    ca_certs_bytes: bytes,
    kernel_modules: dict[str, bytes],
    vsock_port: int = DEFAULT_VSOCK_PORT,
    health_port: int = DEFAULT_HEALTH_PORT,
    tmpfs_mib: int = DEFAULT_TMPFS_MIB,
    max_in_frame_bytes: int = DEFAULT_POOLED_MAX_IN_FRAME_BYTES,
    max_out_frame_bytes: int = DEFAULT_POOLED_MAX_OUT_FRAME_BYTES,
) -> bytes:
    """Build a deterministic vault-free zero-shell initramfs for prebooted pooled guests."""
    if (
        not isinstance(issuer_hex, str)
        or len(issuer_hex) != 64
        or any(ch not in "0123456789abcdef" for ch in issuer_hex)
    ):
        raise EifFormatError("pooled issuer_hex must be 64 lowercase hexadecimal characters")
    if vsock_port <= 0 or health_port <= 0 or vsock_port == health_port:
        raise EifFormatError("invalid vsock_port or health_port")
    if tmpfs_mib <= 0:
        raise EifFormatError("tmpfs_mib must be positive")
    if not (1 <= max_in_frame_bytes <= DEFAULT_POOLED_MAX_IN_FRAME_BYTES):
        raise EifFormatError("max_in_frame_bytes out of bounds")
    if not (1 <= max_out_frame_bytes <= DEFAULT_POOLED_MAX_OUT_FRAME_BYTES):
        raise EifFormatError("max_out_frame_bytes out of bounds")

    required_names = [name for name, _ in REQUIRED_GUEST_MODULES]
    missing = [name for name in required_names if name not in kernel_modules]
    if missing:
        raise EifFormatError(f"missing guest kernel modules: {', '.join(missing)}")

    config_payload = json.dumps(
        {
            "pooled": True,
            "issuer_hex": issuer_hex,
            "vsock_port": vsock_port,
            "health_port": health_port,
            "tmpfs_mib": tmpfs_mib,
            "max_in_frame_bytes": max_in_frame_bytes,
            "max_out_frame_bytes": max_out_frame_bytes,
            "modules": required_names,
        },
        separators=(",", ":"),
        sort_keys=True,
    ).encode("utf-8")

    entries: list[InitramfsEntry] = [
        InitramfsEntry("dev", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("proc", stat.S_IFDIR | 0o555, nlink=2),
        InitramfsEntry("sys", stat.S_IFDIR | 0o555, nlink=2),
        InitramfsEntry("tmp", stat.S_IFDIR | 0o1777, nlink=2),
        InitramfsEntry("etc", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("etc/ssl", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("etc/ssl/certs", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("modules", stat.S_IFDIR | 0o755, nlink=2),
        InitramfsEntry("init", stat.S_IFREG | 0o755, guest_init_bytes),
        InitramfsEntry("cloudguest", stat.S_IFREG | 0o755, cloudguest_bytes),
        InitramfsEntry("recipient", stat.S_IFREG | 0o755, recipient_bytes),
        InitramfsEntry(
            "etc/ssl/certs/ca-certificates.crt",
            stat.S_IFREG | 0o444,
            ca_certs_bytes,
        ),
        InitramfsEntry(
            "ca-certificates.crt",
            stat.S_IFLNK | 0o777,
            b"/etc/ssl/certs/ca-certificates.crt",
        ),
        InitramfsEntry("etc/rhizome-guest.json", stat.S_IFREG | 0o444, config_payload),
    ]
    for name in required_names:
        entries.append(
            InitramfsEntry(
                f"modules/{name}",
                stat.S_IFREG | 0o444,
                kernel_modules[name],
            )
        )
    return build_deterministic_cpio_gz(entries)


def parse_cpio_gz_entries(data: bytes) -> dict[str, bytes]:
    raw = gzip.decompress(data)
    offset = 0
    entries: dict[str, bytes] = {}
    while offset + 110 <= len(raw):
        magic = raw[offset : offset + 6]
        if magic != b"070701":
            raise EifFormatError(f"unexpected cpio magic {magic!r} at offset {offset}")
        filesize = int(raw[offset + 54 : offset + 62].decode("ascii"), 16)
        namesize = int(raw[offset + 94 : offset + 102].decode("ascii"), 16)
        name_start = offset + 110
        name_end = name_start + namesize
        name = raw[name_start : name_end - 1].decode("utf-8")
        data_start = name_end + ((4 - (name_end % 4)) % 4)
        data_end = data_start + filesize
        offset = data_end + ((4 - (data_end % 4)) % 4)
        if name == "TRAILER!!!":
            break
        entries[name] = raw[data_start:data_end]
    return entries


def parse_cpio_gz_paths(data: bytes) -> list[str]:
    return list(parse_cpio_gz_entries(data).keys())


def _download_verified(url: str, dest: Path, expected_sha256: str) -> Path:
    dest.parent.mkdir(parents=True, exist_ok=True)
    if dest.is_file() and sha256_file(dest) == expected_sha256:
        return dest
    tmp = dest.with_suffix(dest.suffix + ".tmp")
    req = urllib.request.Request(url, headers={"User-Agent": "rhizome-cloudproto-direct"})
    with urllib.request.urlopen(req, timeout=120) as resp, tmp.open("wb") as out:
        shutil.copyfileobj(resp, out)
    actual = sha256_file(tmp)
    if actual != expected_sha256:
        tmp.unlink(missing_ok=True)
        raise EifFormatError(
            f"SHA-256 mismatch for {url}: expected {expected_sha256}, got {actual}"
        )
    tmp.replace(dest)
    return dest


def ensure_firecracker_tarball(cache_dir: Path) -> Path:
    dest = cache_dir / f"firecracker-{FIRECRACKER_VERSION}-aarch64.tgz"
    return _download_verified(FIRECRACKER_ARM64_URL, dest, FIRECRACKER_ARM64_SHA256)


def ensure_guest_kernel_assets(cache_dir: Path) -> GuestKernelAssets:
    extracted = cache_dir / "guest-kernel" / AL2023_KERNEL_VERSION
    kernel_path = extracted / "vmlinuz"
    modules_dir = extracted / "modules"
    modules_map = {name: modules_dir / name for name, _ in REQUIRED_GUEST_MODULES}

    if kernel_path.is_file() and all(p.is_file() for p in modules_map.values()):
        assets = GuestKernelAssets(
            kernel_path=kernel_path,
            modules=modules_map,
            kernel_version=AL2023_KERNEL_VERSION,
        )
        validate_guest_kernel_assets(assets)
        return assets

    rpm_path = _download_verified(
        AL2023_KERNEL_RPM_URL,
        cache_dir / f"kernel6.18-{AL2023_KERNEL_VERSION}.rpm",
        AL2023_KERNEL_RPM_SHA256,
    )
    bsdtar = shutil.which("bsdtar") or shutil.which("tar")
    zstd = shutil.which("zstd")
    if not bsdtar or not zstd:
        raise EifFormatError(
            "extracting the AL2023 kernel6.18 RPM requires bsdtar and zstd on PATH "
            "(or pre-extracted guest-kernel/vmlinuz and guest-kernel/modules/*.ko)"
        )

    prefix = f"./lib/modules/{AL2023_KERNEL_VERSION}"
    members = [f"{prefix}/vmlinuz"] + [
        f"{prefix}/{rel}" for _, rel in REQUIRED_GUEST_MODULES
    ]
    with tempfile.TemporaryDirectory(prefix="rhizome-k618-") as tmpdir:
        tmp_root = Path(tmpdir)
        subprocess.run(
            [bsdtar, "-xf", str(rpm_path), "-C", str(tmp_root), *members],
            check=True,
            capture_output=True,
        )
        extracted.mkdir(parents=True, exist_ok=True)
        modules_dir.mkdir(parents=True, exist_ok=True)
        src_vmlinuz = tmp_root / "lib" / "modules" / AL2023_KERNEL_VERSION / "vmlinuz"
        shutil.copyfile(src_vmlinuz, kernel_path)
        for mod_name, rel in REQUIRED_GUEST_MODULES:
            src_zst = tmp_root / "lib" / "modules" / AL2023_KERNEL_VERSION / rel
            out_ko = modules_dir / mod_name
            decompressed = subprocess.check_output([zstd, "-dc", str(src_zst)])
            out_ko.write_bytes(decompressed)

    assets = GuestKernelAssets(
        kernel_path=kernel_path,
        modules=modules_map,
        kernel_version=AL2023_KERNEL_VERSION,
    )
    validate_guest_kernel_assets(assets)
    return assets


def compile_guest_init(source_dir: Path, cache_dir: Path) -> Path:
    go_bin = shutil.which("go")
    if not go_bin:
        raise EifFormatError(
            "go toolchain is required to cross-compile direct/guestinit for Linux ARM64"
        )
    source_files = sorted(
        p for p in source_dir.iterdir()
        if p.is_file() and (p.name == "go.mod" or (p.suffix == ".go" and not p.name.endswith("_test.go")))
    )
    if not source_files:
        raise EifFormatError(f"guestinit Go sources missing in {source_dir}")
    digest = hashlib.sha256()
    for sf in source_files:
        digest.update(sf.name.encode("utf-8"))
        digest.update(b"\x00")
        digest.update(sf.read_bytes())
    src_hash = digest.hexdigest()[:16]
    out_path = cache_dir / f"guestinit-linux-arm64-{src_hash}"
    if out_path.is_file():
        validate_static_arm64_elf(out_path, "guestinit")
        return out_path
    out_path.parent.mkdir(parents=True, exist_ok=True)
    tmp_out = out_path.with_suffix(".tmp")
    env = dict(os.environ)
    env.update(
        {
            "GOPATH": str(cache_dir / "gopath"),
            "GOCACHE": str(cache_dir / "gocache"),
            "CGO_ENABLED": "0",
            "GOOS": "linux",
            "GOARCH": "arm64",
        }
    )
    proc = subprocess.run(
        [
            go_bin,
            "build",
            "-trimpath",
            "-buildvcs=false",
            "-ldflags=-s -w -buildid=",
            "-o",
            str(tmp_out),
            ".",
        ],
        cwd=str(source_dir),
        check=False,
        env=env,
        capture_output=True,
        text=True,
    )
    if proc.returncode != 0:
        tmp_out.unlink(missing_ok=True)
        raise EifFormatError(f"failed to build guestinit: {proc.stderr.strip()}")
    validate_static_arm64_elf(tmp_out, "guestinit")
    tmp_out.replace(out_path)
    return out_path
