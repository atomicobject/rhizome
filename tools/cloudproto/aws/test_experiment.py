import io
import json
import os
import sys
import tempfile
import unittest
from contextlib import redirect_stdout
from pathlib import Path
from unittest.mock import Mock, patch

from experiment import close_guard, execute, isolated_docker


class ExperimentTests(unittest.TestCase):
    def setUp(self):
        root = tempfile.TemporaryDirectory()
        self.addCleanup(root.cleanup)
        self.home = Path(root.name)
        self.guard = Mock()
        self.guard.ResidualResourcesError = type(
            "ResidualResourcesError", (RuntimeError,), {}
        )
        self.sdk = Mock()
        self.exercise = Mock()
        self.session = self.sdk.Session.return_value
        self.instance = self.guard.Guard.return_value
        self.instance.rehearse.return_value.pending_deletions = []
        self.result = self.instance.close.return_value
        self.result.run = "rzm-000000000000"
        self.instance.deadline.isoformat.return_value = "2026-12-16T23:59:00Z"
        self.result.inventory.to_dict.return_value = {
            "pending_deletions": [],
            "residual": [],
        }
        self.result.guard_removed = True
        self.result.residual = self.result.errors = self.result.pending_deletions = ()
        self.args = [
            "run",
            "--account",
            "0" * 12,
            "--artifacts",
            ".",
            "--runtime",
            "managed",
        ]
        for context in (
            patch.dict(
                sys.modules,
                {
                    "boto3": self.sdk,
                    "guard": self.guard,
                    "driver": Mock(exercise=self.exercise),
                    "managed": Mock(),
                    "issuer": Mock(),
                },
            ),
            patch("experiment.Path.home", return_value=self.home),
            patch("experiment.signal"),
            patch("experiment.validate_artifacts"),
            patch("experiment.preflight"),
            redirect_stdout(io.StringIO()),
        ):
            context.__enter__()
            self.addCleanup(context.__exit__, None, None, None)

    def test_preview_has_no_cloud_side_effects(self):
        execute([])
        self.sdk.Session.assert_not_called()
        self.guard.Guard.assert_not_called()

    def test_buildx_available_without_importing_host_auth(self):
        source = self.home / "docker"
        plugins = source / "cli-plugins"
        plugins.mkdir(parents=True)
        binary = plugins / "docker-buildx"
        binary.touch(mode=0o700)
        (source / "config.json").write_text('{"credsStore":"host"}')
        with patch.dict(os.environ, DOCKER_CONFIG=str(source)):
            with self.assertRaises(KeyboardInterrupt), isolated_docker("0" * 12):
                root = Path(os.environ["DOCKER_CONFIG"])
                self.assertTrue((root / "cli-plugins/docker-buildx").samefile(binary))
                config = json.loads((root / "config.json").read_text())
                self.assertEqual(config, {"auths": {"000000000000.dkr.ecr.us-east-1.amazonaws.com": {}}})
                raise KeyboardInterrupt
            self.assertEqual(os.environ["DOCKER_CONFIG"], str(source))
            self.assertFalse(root.exists())

    def test_rehearsal_failure_prevents_workload(self):
        self.instance.rehearse.side_effect = RuntimeError
        with self.assertRaises(RuntimeError):
            execute(self.args)
        self.instance.create.assert_not_called()
        self.instance.close.assert_called_once()
        self.exercise.assert_not_called()

    def test_interrupted_driver_runs_guard(self):
        self.exercise.side_effect = KeyboardInterrupt
        with self.assertRaises(KeyboardInterrupt):
            execute(self.args)
        self.instance.close.assert_called_once()

    def test_cleanup_failure_is_failure(self):
        self.instance.close.side_effect = RuntimeError
        with self.assertRaises(RuntimeError):
            execute(self.args)

    def test_cleanup_inventory_excludes_identifiers_even_on_residue(self):
        self.result.pending_deletions = [
            Mock(
                identifier="sensitive",
                state="PendingDeletion",
                deletion_date="2026-12-23",
            )
        ]
        self.result.residual = [Mock(identifier="sensitive")]
        self.result.guard_removed = False
        failure = self.guard.ResidualResourcesError()
        failure.report = self.result
        self.instance.close.side_effect = failure
        with redirect_stdout(io.StringIO()) as stream, self.assertRaises(type(failure)):
            close_guard(self.instance)
        event = json.loads(stream.getvalue())
        self.assertFalse(event["guard_removed"])
        self.assertEqual(event["residual"], 1)
        self.assertEqual(
            event["pending_deletions"][0]["scheduled_deletion"], "2026-12-23"
        )
        self.assertNotIn("sensitive", stream.getvalue())
        (path,) = self.home.rglob("*.jsonl")
        self.assertEqual(path.stat().st_mode & 0o777, 0o600)
        self.assertIn("inventory", json.loads(path.read_text()))
