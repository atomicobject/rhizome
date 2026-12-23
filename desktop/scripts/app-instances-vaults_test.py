"""Exercise the installer's vault verifier with disposable desktop and runtime state."""

import hashlib
import json
import os
from pathlib import Path
import socketserver
import subprocess
import tempfile
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

SCRIPTS = Path(__file__).resolve().parent
VERSION = "v0.55.0"
STALE_BUILD = "1234567890123456"
BUNDLE_ID = "com.atomicobject.rhizome.app-instances-test"


def build_id(version, executable):
    # Use deterministic file metadata and the runtime's wire format.
    metadata = executable.stat()
    return hashlib.sha256(
        f"{version}|{metadata.st_size}|{metadata.st_mtime_ns}".encode()
    ).hexdigest()[:16]


def write_json(path, value):
    path.write_text(json.dumps(value), encoding="utf-8")


class RuntimeServer(BaseHTTPRequestHandler):
    def do_GET(self):
        if self.path != "/api/v1/runtime":
            self.send_error(404)
            return
        response = self.server.response()
        self.send_response(200)
        self.end_headers()
        try:
            self.wfile.write(json.dumps(response).encode())
        except BrokenPipeError:
            pass

    def log_message(self, *args):
        pass


class LoopbackServer(ThreadingHTTPServer):
    # HTTPServer.server_bind names the server with socket.getfqdn, a reverse DNS
    # lookup that can stall for tens of seconds on macOS CI runners.
    def server_bind(self):
        socketserver.TCPServer.server_bind(self)
        self.server_name, self.server_port = self.server_address[:2]


class RestoredVaultsTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name).resolve()
        self.data = self.root / "app data"
        self.data.mkdir()
        if os.uname().sysname == "Darwin":
            self.installed = self.root / "Fake.app"
            self.bundle_dir = self.installed / "Contents" / "MacOS"
        else:
            self.installed = self.root / "installed bin"
            self.bundle_dir = self.installed
        self.bundle_dir.mkdir(parents=True)
        self.executable = self.bundle_dir / "rzm"
        self.executable.write_text(
            """#!/usr/bin/env python3
import json, pathlib, sys
if sys.argv[1:] == ["--version"]:
    print("rzm version v0.55.0")
else:
    assert sys.argv[1:3] == ["desktop-bridge", "--state-dir"]
    req = json.load(sys.stdin)
    assert req["protocol"] == 1 and req["operation"] == "inspect"
    folder = pathlib.Path(req["folder"])
    rhizome = folder / ".rhizome"
    result = {"path": str(folder), "configured": (rhizome / "config.yml").exists(),
              "trustRequired": False, "authority": "global", "pinnedVersion": ""}
    inspection = rhizome / "inspection.json"
    if inspection.exists():
        result.update(json.loads(inspection.read_text()))
    print(json.dumps({"protocol": 1, "result": result}))
""",
            encoding="utf-8",
        )
        self.executable.chmod(0o755)
        # Keep nanoseconds beyond the precision of floating-point stat times.
        os.utime(self.executable, ns=(1_800_000_000_123_456_789,) * 2)
        self.expected_build = build_id(VERSION, self.executable)
        self.vault = self.root / "My vault"
        self.vault.mkdir()
        self.rhizome = self.vault / ".rhizome"
        self.rhizome.mkdir()
        self.config = self.rhizome / "config.yml"
        self.config.write_text("rhizome: {}\n", encoding="utf-8")
        self.window = {"repository": "a" * 64, "worktree": str(self.vault)}
        self.repository = {"id": self.window["repository"], "name": self.vault.name,
                           "root": str(self.vault)}
        self.library()

    def library(self, **fields):
        write_json(self.data / "library.json",
                   {"version": 3, "repositories": [self.repository], **fields})

    def session(self, *windows, **fields):
        write_json(self.data / "session.json", {"windows": list(windows), **fields})

    def runtime(self, version=VERSION, build=None, mode="headless", executable=None,
                ready=True, transition=False, wrong_identity=False, on_first_probe=None):
        self.probes = 0
        manifest_path = self.rhizome / "runtime.json"

        def response():
            self.probes += 1
            health = {key: manifest[key] for key in
                      ("vaultPath", "pid", "runId", "ready", "mode", "version", "buildId")}
            if on_first_probe and self.probes == 1:
                on_first_probe()
                manifest["ready"] = True
            if transition and self.probes == 1:
                manifest.update(runId="0123456789abcdef", version=VERSION,
                                buildId=self.expected_build)
                next_manifest = manifest_path.with_suffix(".next")
                write_json(next_manifest, manifest)
                next_manifest.replace(manifest_path)
            if wrong_identity:
                health["runId"] = "different-runtime"
            return health

        server = LoopbackServer(("127.0.0.1", 0), RuntimeServer)
        self.addCleanup(server.server_close)
        server.response = response
        thread = threading.Thread(target=server.serve_forever, kwargs={"poll_interval": 0.01},
                                  daemon=True)
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(server.shutdown)
        manifest = {
            "httpPort": server.server_port, "vaultPath": str(self.vault), "pid": os.getpid(),
            "runId": "abcdef1234567890", "ready": ready, "mode": mode, "version": version,
            "buildId": build or self.expected_build,
            "executable": str(executable or self.executable),
        }
        write_json(manifest_path, manifest)

    def verify(self, seconds="0.35", **overrides):
        env = {**os.environ, "APP_DATA_DIR": str(self.data), "APP_VAULT_VERIFY_SECONDS": seconds,
               "http_proxy": "http://127.0.0.1:1", "all_proxy": "http://127.0.0.1:1",
               "NO_PROXY": "", "no_proxy": "", "APP_OS": os.uname().sysname, **overrides}
        run = subprocess.run(
            ["bash", "-c", 'source "$1"; verify_restored_vaults "$2" "$3"', "_",
             str(SCRIPTS / "app-instances.sh"), BUNDLE_ID, str(self.installed)],
            check=False, stdout=subprocess.PIPE, stderr=subprocess.STDOUT, text=True, timeout=10,
            env=env,
        )
        return run.returncode, run.stdout

    def assert_verification(self, code, *messages):
        result, output = self.verify()
        self.assertEqual(result, code, output)
        for message in messages:
            self.assertIn(message, output)
        return output

    def test_no_session_and_no_restored_worktrees(self):
        self.assert_verification(0, "No saved window session")
        self.session({})
        self.assert_verification(0, "No restored vaults")

    def test_matching_bundled_build_and_duplicate_windows(self):
        self.session(self.window, self.window)
        self.runtime()
        output = self.assert_verification(0, f"OK: {self.vault}", self.expected_build)
        self.assertEqual(output.count("OK:"), 1, output)

    def test_restores_last_closed_window_when_no_windows_are_saved(self):
        self.session(closed=self.window)
        self.runtime()
        self.assert_verification(0, f"OK: {self.vault}")

    def test_stale_headless_build_with_same_version_fails(self):
        self.session(self.window)
        old_executable = self.root / "old rzm"
        self.runtime(build=STALE_BUILD, executable=old_executable)
        self.assert_verification(
            1, f"MISMATCH: {self.vault}", f"expected {VERSION} ({self.expected_build})",
            f"serving {VERSION} ({STALE_BUILD})", str(old_executable), f"PID {os.getpid()}",
        )

    def test_waits_for_stale_headless_build_to_change(self):
        self.session(self.window)
        self.runtime(build=STALE_BUILD, transition=True)
        result, output = self.verify(seconds="2")
        self.assertEqual(result, 0, output)
        self.assertIn(f"OK: {self.vault} serving {VERSION} ({self.expected_build})", output)
        self.assertGreaterEqual(self.probes, 2)

    def test_different_attached_build_reports_terminal_conflict(self):
        self.session(self.window)
        self.runtime(build=STALE_BUILD, mode="attached")
        output = self.assert_verification(0, "CONFLICT:", f"attached terminal PID {os.getpid()}",
                                          STALE_BUILD)
        self.assertNotIn("MISMATCH:", output)

    def test_health_must_match_the_manifest_identity(self):
        self.session(self.window)
        self.runtime(build=STALE_BUILD, wrong_identity=True)
        output = self.assert_verification(0, "UNREADY:", "identity")
        self.assertNotIn("MISMATCH:", output)

    def test_a_starting_runtime_is_not_reported_as_a_mismatch(self):
        self.session(self.window)
        self.runtime(build=STALE_BUILD, ready=False)
        output = self.assert_verification(0, "UNREADY:", self.expected_build, STALE_BUILD)
        self.assertNotIn("MISMATCH:", output)

    def test_missing_config_is_skipped(self):
        self.session(self.window)
        self.config.unlink()
        self.assert_verification(0, "SKIP:", "not configured")

    def test_removed_repository_is_skipped(self):
        self.session(self.window)
        self.library(repositories=[])
        self.runtime(build=STALE_BUILD)
        self.assert_verification(0, "SKIP:", "no repository entry")

    def test_untrusted_checkout_is_reported_separately(self):
        self.session(self.window)
        write_json(self.rhizome / "inspection.json", {"trustRequired": True})
        self.assert_verification(0, "UNVERIFIED:", "trust")

    def test_explicit_app_choice_overrides_a_pin_and_global_choice(self):
        self.session(self.window)
        self.repository["executables"] = {str(self.vault): str(self.executable)}
        self.library(globalExecutable=str(self.root / "other rzm"))
        write_json(self.rhizome / "inspection.json",
                   {"authority": "managed", "pinnedVersion": "v0.54.0"})
        self.config.write_text("rhizome: {version: v0.54.0}\n", encoding="utf-8")
        self.runtime()
        self.assert_verification(0, f"OK: {self.vault}", self.expected_build)

    def test_global_choice_can_identify_a_custom_executable_by_file(self):
        self.session(self.window)
        custom = self.root / "custom rzm"
        ran_custom = self.root / "ran_custom"
        custom.write_text(f'#!/bin/sh\ntouch "{ran_custom}"\n', encoding="utf-8")
        custom.chmod(0o755)
        symlink = self.root / "alias to rzm"
        symlink.symlink_to(custom)
        self.library(globalExecutable=str(symlink))
        expected = build_id(VERSION, custom)
        self.runtime(build=expected, executable=custom)
        self.assert_verification(0, f"OK: {self.vault}", expected)
        self.assertFalse(ran_custom.exists())

    def test_rebuilt_executable_is_reported_as_stale(self):
        self.session(self.window)
        executable = self.root / "custom rzm"
        executable.write_text("#!/bin/sh\nexit 99\n", encoding="utf-8")
        executable.chmod(0o755)
        self.repository["executables"] = {str(self.vault): str(executable)}
        self.library()
        previous_build = build_id(VERSION, executable)
        with executable.open("a", encoding="utf-8") as program:
            program.write("exit 98\n")
        self.runtime(build=previous_build, executable=executable)
        self.assert_verification(1, "MISMATCH:", str(executable), previous_build)

    def test_same_version_pin_without_a_local_binary_uses_the_bundle(self):
        self.session(self.window)
        write_json(self.rhizome / "inspection.json",
                   {"authority": "managed", "pinnedVersion": VERSION})
        self.config.write_text(f"rhizome: {{version: {VERSION}}}\n", encoding="utf-8")
        self.runtime()
        self.assert_verification(0, f"OK: {self.vault}", self.expected_build)

    def test_linux_flat_install_and_xdg_app_data(self):
        self.session(self.window)
        xdg = self.root / "XDG data"
        xdg.mkdir()
        self.data.rename(xdg / BUNDLE_ID)
        self.installed = self.bundle_dir
        self.runtime()
        result, output = self.verify(APP_OS="Linux", APP_DATA_DIR="", XDG_DATA_HOME=str(xdg),
                                     RHIZOME_DESKTOP_DATA_DIR="")
        self.assertEqual(result, 0, output)
        self.assertIn(f"OK: {self.vault} serving {VERSION} ({self.expected_build})", output)

    def linux_image(self):
        self.installed = self.bundle_dir
        root = self.root / "installation" / BUNDLE_ID
        staged = self.executable.read_bytes()
        image = root / "images" / hashlib.sha256(staged).hexdigest() / "rzm"
        image.parent.mkdir(parents=True)
        image.write_bytes(staged)
        image.chmod(0o755)
        os.utime(image, ns=(1_800_000_000_456_789_123,) * 2)
        return root, image

    def test_linux_verifies_the_immutable_image_build(self):
        self.session(self.window)
        root, image = self.linux_image()
        expected = build_id(VERSION, image)
        self.assertNotEqual(expected, self.expected_build)
        self.runtime(build=expected, executable=image)
        result, output = self.verify(APP_OS="Linux", APP_INSTALLATION_ROOT=str(root))
        self.assertEqual(result, 0, output)
        self.assertIn(f"OK: {self.vault} serving {VERSION} ({expected})", output)

        self.runtime(build=self.expected_build)
        result, output = self.verify(APP_OS="Linux", APP_INSTALLATION_ROOT=str(root))
        self.assertEqual(result, 1, output)
        self.assertIn(f"expected {VERSION} ({expected}) at {image}", output)
        self.assertIn(f"serving {VERSION} ({self.expected_build})", output)

    def test_linux_resolves_saved_app_choices_to_the_current_image(self):
        self.session(self.window)
        root, image = self.linux_image()
        expected = build_id(VERSION, image)
        legacy = root / "images" / ("a" * 64) / "rzm"
        other = self.root / "another app" / "rzm"
        self.runtime(build=expected, executable=image)
        write_json(self.rhizome / "inspection.json",
                   {"authority": "managed", "pinnedVersion": "v0.54.0"})
        self.config.write_text("rhizome: {version: v0.54.0}\n", encoding="utf-8")
        for chosen, follows_app in [(self.executable, True), (legacy, False), (other, True)]:
            with self.subTest(chosen=chosen, follows_app=follows_app):
                worktree = str(self.vault)
                self.repository["executables"] = {worktree: str(chosen)}
                self.repository["bundledExecutables"] = [worktree] if follows_app else []
                self.library(globalExecutable=str(self.root / "other global rzm"))
                result, output = self.verify(APP_OS="Linux", APP_INSTALLATION_ROOT=str(root))
                self.assertEqual(result, 0, output)
                self.assertIn(f"OK: {self.vault} serving {VERSION} ({expected})", output)

    def test_linux_explicit_staged_binary_verifies_staged_build(self):
        self.session(self.window)
        root, _image = self.linux_image()
        worktree = str(self.vault)
        self.repository["executables"] = {worktree: str(self.executable)}
        self.repository["bundledExecutables"] = []
        self.library(bundledExecutablesTracked=True)
        self.runtime(build=self.expected_build, executable=self.executable)
        result, output = self.verify(APP_OS="Linux", APP_INSTALLATION_ROOT=str(root))
        self.assertEqual(result, 0, output)
        self.assertIn(f"OK: {self.vault} serving {VERSION} ({self.expected_build})", output)

    def test_linux_waits_for_immutable_image_created_after_start(self):
        self.session(self.window)
        self.installed = self.bundle_dir
        root = self.root / "late installation"
        digest = hashlib.sha256(self.executable.read_bytes()).hexdigest()
        image = root / "images" / digest / "rzm"
        manifest_path = self.rhizome / "runtime.json"
        probes = 0
        expected_holder = []

        def response():
            nonlocal probes
            probes += 1
            manifest = json.loads(manifest_path.read_text(encoding="utf-8"))
            health = {
                key: manifest[key]
                for key in ("vaultPath", "pid", "runId", "ready", "mode", "version", "buildId")
            }
            if probes == 1:
                image.parent.mkdir(parents=True, exist_ok=True)
                image.write_bytes(self.executable.read_bytes())
                image.chmod(0o700)
                os.utime(image, ns=(1_800_000_000_987_654_321,) * 2)
                expected = build_id(VERSION, image)
                expected_holder.append(expected)
                manifest.update(buildId=expected, executable=str(image), runId="0123456789abcdef")
                next_manifest = manifest_path.with_suffix(".next")
                write_json(next_manifest, manifest)
                next_manifest.replace(manifest_path)
            return health

        server = LoopbackServer(("127.0.0.1", 0), RuntimeServer)
        self.addCleanup(server.server_close)
        server.response = response
        thread = threading.Thread(
            target=server.serve_forever, kwargs={"poll_interval": 0.01}, daemon=True
        )
        thread.start()
        self.addCleanup(thread.join)
        self.addCleanup(server.shutdown)
        write_json(
            manifest_path,
            {
                "httpPort": server.server_port,
                "vaultPath": str(self.vault),
                "pid": os.getpid(),
                "runId": "abcdef1234567890",
                "ready": True,
                "mode": "headless",
                "version": VERSION,
                "buildId": STALE_BUILD,
                "executable": str(self.executable),
            },
        )
        result, output = self.verify(seconds="2", APP_OS="Linux", APP_INSTALLATION_ROOT=str(root))
        self.assertEqual(result, 0, output)
        self.assertGreaterEqual(probes, 2)
        self.assertIn(f"OK: {self.vault} serving {VERSION} ({expected_holder[0]})", output)

    def test_linux_app_override_keeps_its_file_when_the_image_appears_later(self):
        self.session(self.window)
        self.installed = self.bundle_dir
        root = self.root / "late installation"
        digest = hashlib.sha256(self.executable.read_bytes()).hexdigest()
        image = root / "images" / digest / "rzm"
        write_json(self.rhizome / "inspection.json", {
            "authority": "local-override", "executable": str(self.executable),
            "override": {"mode": "dev-app", "target": str(self.executable)},
        })

        def publish_image():
            image.parent.mkdir(parents=True)
            image.write_bytes(self.executable.read_bytes())
            image.chmod(0o700)
            os.utime(image, ns=(1_800_000_000_987_654_321,) * 2)

        self.runtime(ready=False, on_first_probe=publish_image)
        result, output = self.verify(seconds="2", APP_OS="Linux", APP_INSTALLATION_ROOT=str(root))
        self.assertEqual(result, 0, output)
        self.assertGreaterEqual(self.probes, 2)
        self.assertIn(f"OK: {self.vault} serving {VERSION} ({self.expected_build})", output)

    def test_installed_pin_uses_its_marker_without_executing_binary(self):
        self.session(self.window)
        write_json(self.rhizome / "inspection.json",
                   {"authority": "managed", "pinnedVersion": "v0.54.0"})
        self.config.write_text(
            'rhizome: {version: v0.54.0, binaryPath: "scripts/other rzm"}\n',
            encoding="utf-8",
        )
        pinned = self.vault / "scripts" / "other rzm"
        pinned.parent.mkdir()
        ran_pin = self.root / "ran_pin"
        pinned.write_text(f'#!/bin/sh\ntouch "{ran_pin}"\n', encoding="utf-8")
        pinned.chmod(0o755)
        pinned.with_name(".version").write_text(" v0.54.0\n", encoding="utf-8")
        expected = build_id("0.54.0", pinned)
        self.runtime(version="0.54.0", build=expected, executable=pinned)
        self.assert_verification(0, f"OK: {self.vault} serving 0.54.0", expected)
        self.assertFalse(ran_pin.exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
