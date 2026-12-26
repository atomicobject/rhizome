from pathlib import Path
import json
import os
import subprocess
import tempfile
import unittest
from unittest.mock import patch

import check


class IndexExportTest(unittest.TestCase):
    def setUp(self):
        temporary = tempfile.TemporaryDirectory()
        self.addCleanup(temporary.cleanup)
        self.root = Path(temporary.name)
        self.env = {"PATH": os.environ["PATH"], "HOME": str(self.root),
                    "GIT_CONFIG_SYSTEM": str(self.root / "system"),
                    "GIT_CONFIG_GLOBAL": str(self.root / "global")}
        self.git("init", "-q")

    def git(self, *args):
        subprocess.run(["git", *args], cwd=self.root, env=self.env, check=True)

    def export(self, platform="darwin", **env):
        with patch.object(check, "ROOT", self.root), patch.object(check.sys, "platform", platform), \
                patch.dict(os.environ, self.env, clear=True, **env), \
                patch.object(subprocess, "run", wraps=subprocess.run) as run:
            check.export_index(str(self.root / "export"))
        command, = [call.args[0] for call in run.call_args_list if "checkout-index" in call.args[0]]
        return command[:command.index("checkout-index")]

    def test_macos_exports_the_complete_index_with_two_workers(self):
        tracked = self.root / "tracked"
        tracked.write_text("unchanged")
        self.git("add", "tracked")
        self.git("-c", "user.name=Fixture", "-c", "user.email=test@example.org", "commit", "-qm", "fixture")
        changed = self.root / "changed"
        changed.write_text("staged")
        self.git("add", "changed")
        changed.write_text("working")
        tracked.unlink()
        (self.root / "untracked").touch()

        self.assertEqual(["git", "-c", "checkout.workers=2"], self.export())
        self.assertEqual({"tracked": "unchanged", "changed": "staged"},
                         {p.name: p.read_text() for p in (self.root / "export").iterdir()})

    def test_preserves_explicit_workers_and_other_platforms(self):
        config = "[checkout]\nworkers = 1\n"
        for scope in ("system", "global"):
            with self.subTest(scope=scope):
                path = self.root / scope
                path.write_text(config)
                self.assertEqual(["git"], self.export())
                path.unlink()
        self.assertEqual(["git"], self.export("linux"))
        self.assertEqual(["git"], self.export(GIT_CONFIG_COUNT="1", GIT_CONFIG_KEY_0="checkout.workers",
                                               GIT_CONFIG_VALUE_0="0"))
        self.git("config", "--local", "checkout.workers", "1")
        self.assertEqual(["git"], self.export())
        self.assertEqual(["git"], self.export(GIT_CONFIG=os.devnull))

    def test_git_errors_abort_export(self):
        (self.root / "global").write_text("[invalid")
        with self.assertRaises(subprocess.CalledProcessError) as error:
            self.export()
        self.assertIn("config", error.exception.cmd)
        (self.root / "global").unlink()
        (self.root / ".git/index").write_bytes(b"invalid")
        with self.assertRaises(subprocess.CalledProcessError) as error:
            self.export()
        self.assertIn("checkout-index", error.exception.cmd)


class HistoryRangeTest(unittest.TestCase):
    def test_uses_documented_floor_when_it_is_an_ancestor(self):
        completed = subprocess.CompletedProcess([], 0)
        with patch.object(check.subprocess, "run", return_value=completed):
            self.assertEqual(f"{check.HISTORY_FLOOR}..HEAD", check.history_log_opts())

    def test_scans_all_reachable_history_when_floor_is_absent(self):
        completed = subprocess.CompletedProcess([], 128)
        with patch.object(check.subprocess, "run", return_value=completed):
            self.assertEqual("--all", check.history_log_opts())


class LocalValueTest(unittest.TestCase):
    def test_blocks_env_file_and_environment_values_without_printing_them(self):
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            env_file = root / ".env"
            env_file.write_text("# comment\nexport VOYAGE_API_KEY='synthetic-voyage-value'\nRZM_REPO_DELEGATE=1\nRZM_INTERNAL_S3_LEGACY_SUFFIX=abcde12345\n")
            (root / "leak.go").write_text('key := "synthetic-voyage-value"')
            (root / "unlock.md").write_text("unlock: synthetic-unlock-value")
            (root / "clean.go").write_text("RZM_REPO_DELEGATE=1")
            (root / "mirror.sh").write_text("rhizome-arm64-darwin-abcde12345.tbz")
            environ = {"ATOMIC_RHIZOME_KEY": "synthetic-unlock-value", "RZM_INTERNAL_S3_BUCKET": "synthetic-bucket", "HOME": "/synthetic/home/directory"}
            (root / "bucket.md").write_text("mirror: synthetic-bucket")
            secrets = check.local_secret_values([env_file, root / "missing.env"], environ)
            findings = check.leaked_values(root, ["leak.go", "unlock.md", "clean.go", "mirror.sh", "bucket.md", "deleted.go"], secrets)
        self.assertEqual(["bucket.md (RZM_INTERNAL_S3_BUCKET)", "leak.go (VOYAGE_API_KEY)", "mirror.sh (RZM_INTERNAL_S3_LEGACY_SUFFIX)", "unlock.md (ATOMIC_RHIZOME_KEY)"], findings)
        self.assertFalse(any("synthetic" in finding for finding in findings))


class GeneratedFingerprintTest(unittest.TestCase):
    def test_only_manifest_checksum_rows_are_exempt_from_the_heuristic(self):
        fingerprint = "4d38d9619bc905e2"
        rows = [f"  .{agent}/skills/rhizome/references/custom-views/kit-api.md: {fingerprint}"
                for agent in ["agents", "claude"]]
        manifest = "version: 1\nwritten:\n" + "\n".join(rows) + "\n"
        with tempfile.TemporaryDirectory() as temporary:
            root = Path(temporary)
            declaration = root / ".rhizome/generated-files.yml"
            declaration.parent.mkdir()
            declaration.write_text(manifest + f"  API_KEY: {fingerprint * 2}\n" + rows[0] + "f\n")
            (root / "copied.yml").write_text(manifest)
            report = root / "findings.json"
            result = subprocess.run([
                "gitleaks", "dir", "--redact=100", "--no-banner", "--ignore-gitleaks-allow",
                "--config", str(check.ROOT / ".gitleaks.toml"),
                "--report-format", "json", "--report-path", str(report), str(root),
            ], capture_output=True, text=True)
            self.assertEqual(1, result.returncode, result.stderr)
            findings = {(Path(item["File"]).relative_to(root).as_posix(), item["StartLine"])
                        for item in json.loads(report.read_text())}
            self.assertEqual({(".rhizome/generated-files.yml", 5), (".rhizome/generated-files.yml", 6),
                              ("copied.yml", 3), ("copied.yml", 4)}, findings)
            self.assertEqual([".rhizome/generated-files.yml (SYNTHETIC_API_KEY)"],
                             check.leaked_values(root, [".rhizome/generated-files.yml"],
                                                 {fingerprint: "SYNTHETIC_API_KEY"}))


if __name__ == "__main__":
    unittest.main()
