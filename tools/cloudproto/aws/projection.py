"""Keep a private Rhizome watcher running across verified Git publications."""

from __future__ import annotations

import json
import os
import select
import subprocess
import tempfile
from pathlib import Path
from threading import Lock

from publication import private_file

_CONFIG = b"""notes:
  includes: ["notes/**/*.md"]
code: {enabled: false}
noteEmbeddings: {enabled: false}
codeEmbeddings: {enabled: false}
compression: {enabled: false}
runtime: {autostart: false}
"""


class Projection:
    def __init__(self, root: Path, checkout, binaries: Path, vault: str, fetch):
        self.root = root
        self.checkout = checkout
        self.fetch = fetch
        self.vault = vault
        self.bin = binaries.resolve()
        self.lock = Lock()
        self.watcher = None
        for folder in (root, root / ".rhizome", root / "notes", root / "temp"):
            folder.mkdir(mode=0o700, exist_ok=True)
            if (
                folder.is_symlink()
                or folder.stat().st_mode & 0o077
                or folder.stat().st_uid != os.getuid()
            ):
                raise PermissionError("insecure projection directory")
        config = root / ".rhizome/config.yml"
        if not config.exists():
            private_file(config, _CONFIG)
        if config.is_symlink() or config.read_bytes() != _CONFIG:
            raise PermissionError("unexpected projection settings")
        ignore = root / ".rhizome/ignore"
        if not ignore.exists():
            private_file(ignore, b"/temp/\n")
        if ignore.is_symlink() or ignore.read_bytes() != b"/temp/\n":
            raise PermissionError("unexpected projection ignore rules")
        self.env = {
            "HOME": str(root / "temp"),
            "TMPDIR": str(root / "temp"),
            "PATH": "/usr/bin:/bin",
            "GIT_CONFIG_NOSYSTEM": "1",
            "RZM_SKIP_REPO_DELEGATE": "1",
        }

    def _sync(self):
        if self.watcher is None:
            self.watcher = subprocess.Popen(
                [self.bin / "projectionwatch"],
                cwd=self.root,
                env=self.env,
                stdin=subprocess.PIPE,
                stdout=subprocess.PIPE,
                stderr=subprocess.DEVNULL,
            )
        proc = self.watcher
        try:
            proc.stdin.write(b"sync\n")
            proc.stdin.flush()
            if (
                not select.select([proc.stdout], [], [], 65)[0]
                or proc.stdout.readline(32) != b"ready\n"
            ):
                raise RuntimeError("projection failed to synchronize")
        except BaseException:
            self._stop()
            raise

    def build(self, revision: str, published_manifest):
        with self.lock, tempfile.TemporaryDirectory(dir=self.root / "temp") as work:
            entries = self.checkout.project(
                revision, self.root, published_manifest=published_manifest
            )
            self._sync()
            manifest = Path(work) / "manifest.json"
            private_file(manifest, json.dumps(entries).encode())
            out = Path(work) / "sealed"
            subprocess.run(
                [
                    self.bin / "cloudseal",
                    "--root",
                    self.root,
                    "--vault",
                    self.vault,
                    "--revision",
                    revision,
                    "--manifest",
                    manifest,
                    "--out",
                    out,
                ],
                check=True,
                timeout=90,
                env=self.env,
                cwd=self.root,
                stdin=subprocess.DEVNULL,
                stdout=subprocess.DEVNULL,
                stderr=subprocess.DEVNULL,
            )
            return (
                (out / "key.bin").read_bytes(),
                (out / "ciphertext.bin").read_bytes(),
                entries,
            )

    def _stop(self):
        proc, self.watcher = self.watcher, None
        if proc is not None:
            proc.stdin.close()
            try:
                proc.wait(timeout=8)
            except subprocess.TimeoutExpired:
                proc.kill()
                proc.wait()
            finally:
                proc.stdout.close()

    def close(self):
        with self.lock:
            self._stop()
