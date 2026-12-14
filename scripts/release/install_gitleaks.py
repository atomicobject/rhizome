#!/usr/bin/env python3
"""Download and SHA256-verify the pinned gitleaks release binary."""
from __future__ import annotations

import argparse
import hashlib
import os
from pathlib import Path
import platform
import sys
import tarfile
import tempfile
import time
from urllib.error import HTTPError, URLError
from urllib.request import Request, urlopen

VERSION = "8.30.1"
BASE_URL = f"https://github.com/gitleaks/gitleaks/releases/download/v{VERSION}"
# Pinned from gitleaks/gitleaks v8.30.1 release asset digests.
TARGETS: dict[str, tuple[str, str]] = {
    "darwin-arm64": (
        f"gitleaks_{VERSION}_darwin_arm64.tar.gz",
        "b40ab0ae55c505963e365f271a8d3846efbc170aa17f2607f13df610a9aeb6a5",
    ),
    "linux-amd64": (
        f"gitleaks_{VERSION}_linux_x64.tar.gz",
        "551f6fc83ea457d62a0d98237cbad105af8d557003051f41f3e7ca7b3f2470eb",
    ),
    "linux-arm64": (
        f"gitleaks_{VERSION}_linux_arm64.tar.gz",
        "e4a487ee7ccd7d3a7f7ec08657610aa3606637dab924210b3aee62570fb4b080",
    ),
}
MAX_ARCHIVE_BYTES = 64 * 1024 * 1024
RETRY_DELAYS = (2, 5, 10)


class InstallError(RuntimeError):
    """Pinned gitleaks binary could not be downloaded or verified."""


def host_platform() -> str:
    system = platform.system().lower()
    machine = platform.machine().lower()
    arch = {"x86_64": "amd64", "amd64": "amd64", "arm64": "arm64", "aarch64": "arm64"}.get(machine, machine)
    key = f"{system}-{arch}"
    if key not in TARGETS:
        raise InstallError(f"unsupported gitleaks host platform: {key}")
    return key


def _download(url: str, *, opener=urlopen, sleep=time.sleep) -> bytes:
    request = Request(url, headers={"User-Agent": "rhizome-release-ci"})
    last_error: Exception | None = None
    for attempt in range(len(RETRY_DELAYS) + 1):
        try:
            with opener(request, timeout=60) as response:
                data = response.read(MAX_ARCHIVE_BYTES + 1)
            if len(data) > MAX_ARCHIVE_BYTES:
                raise InstallError("gitleaks archive exceeded maximum size limit")
            return data
        except (HTTPError, URLError, OSError) as error:
            last_error = error
            if attempt < len(RETRY_DELAYS):
                sleep(RETRY_DELAYS[attempt])
                continue
            break
    raise InstallError(f"failed to download gitleaks {VERSION}: {last_error}") from last_error


def install(target: str, output: Path, *, opener=urlopen, sleep=time.sleep) -> Path:
    if target not in TARGETS:
        raise InstallError(f"unsupported gitleaks target: {target}")
    filename, expected_sha256 = TARGETS[target]
    url = f"{BASE_URL}/{filename}"
    archive_bytes = _download(url, opener=opener, sleep=sleep)
    actual_sha256 = hashlib.sha256(archive_bytes).hexdigest()
    if actual_sha256 != expected_sha256:
        raise InstallError(
            f"gitleaks checksum mismatch for {filename}: expected {expected_sha256}, got {actual_sha256}"
        )
    output = Path(output).resolve()
    output.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory(prefix=".gitleaks-install-", dir=output.parent) as temporary:
        archive_path = Path(temporary) / filename
        archive_path.write_bytes(archive_bytes)
        with tarfile.open(archive_path, "r:gz") as bundle:
            matches = [member for member in bundle.getmembers() if member.name in {"gitleaks", "./gitleaks"}]
            if len(matches) != 1 or not matches[0].isfile():
                raise InstallError(f"gitleaks archive {filename} did not contain a regular gitleaks binary")
            stream = bundle.extractfile(matches[0])
            if stream is None:
                raise InstallError(f"could not extract gitleaks binary from {filename}")
            staged = Path(temporary) / "gitleaks"
            staged.write_bytes(stream.read())
            staged.chmod(0o755)
            os.replace(staged, output)
    return output


def main(argv: list[str] | None = None) -> int:
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--platform", choices=sorted(TARGETS), default=None)
    parser.add_argument("--output", type=Path, required=True)
    args = parser.parse_args(argv)
    try:
        target = args.platform or host_platform()
        installed = install(target, args.output)
        print(installed)
    except (InstallError, OSError, tarfile.TarError) as error:
        print(f"gitleaks install: {error}", file=sys.stderr)
        return 1
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
