#!/usr/bin/env python3
"""Tests for pinned SHA256-verified gitleaks installation."""
from __future__ import annotations

import hashlib
import io
from pathlib import Path
import tarfile
import tempfile
import unittest
from unittest.mock import patch

import install_gitleaks


def _tar_gz_bytes(files: dict[str, bytes]) -> bytes:
    buffer = io.BytesIO()
    with tarfile.open(fileobj=buffer, mode="w:gz") as bundle:
        for name, content in files.items():
            info = tarfile.TarInfo(name)
            info.size = len(content)
            info.mode = 0o755
            bundle.addfile(info, io.BytesIO(content))
    return buffer.getvalue()


class _FakeResponse(io.BytesIO):
    def __enter__(self):
        return self

    def __exit__(self, *_args):
        self.close()


class InstallGitleaksTest(unittest.TestCase):
    def test_installs_verified_binary(self):
        payload = _tar_gz_bytes({"gitleaks": b"#!/bin/sh\necho ok\n"})
        digest = hashlib.sha256(payload).hexdigest()
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "bin" / "gitleaks"
            with patch.dict(install_gitleaks.TARGETS, {"linux-amd64": ("test.tar.gz", digest)}):
                installed = install_gitleaks.install(
                    "linux-amd64",
                    output,
                    opener=lambda _req, timeout=60: _FakeResponse(payload),
                    sleep=lambda _s: None,
                )
            self.assertEqual(output.resolve(), installed)
            self.assertEqual(b"#!/bin/sh\necho ok\n", output.read_bytes())
            self.assertTrue(output.stat().st_mode & 0o111)

    def test_rejects_checksum_mismatch(self):
        payload = _tar_gz_bytes({"gitleaks": b"bad"})
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "gitleaks"
            with self.assertRaisesRegex(install_gitleaks.InstallError, "checksum mismatch"):
                install_gitleaks.install(
                    "linux-amd64",
                    output,
                    opener=lambda _req, timeout=60: _FakeResponse(payload),
                    sleep=lambda _s: None,
                )
            self.assertFalse(output.exists())

    def test_rejects_missing_binary_in_archive(self):
        payload = _tar_gz_bytes({"other": b"nope"})
        digest = hashlib.sha256(payload).hexdigest()
        with tempfile.TemporaryDirectory() as temporary:
            output = Path(temporary) / "gitleaks"
            with patch.dict(install_gitleaks.TARGETS, {"linux-arm64": ("test.tar.gz", digest)}):
                with self.assertRaisesRegex(install_gitleaks.InstallError, "regular gitleaks binary"):
                    install_gitleaks.install(
                        "linux-arm64",
                        output,
                        opener=lambda _req, timeout=60: _FakeResponse(payload),
                        sleep=lambda _s: None,
                    )


if __name__ == "__main__":
    unittest.main()
