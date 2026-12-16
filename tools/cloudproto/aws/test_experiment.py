import io
import sys
import unittest
from contextlib import redirect_stdout
from unittest.mock import Mock, patch

from experiment import execute


class ExperimentTests(unittest.TestCase):
    def setUp(self):
        self.guard = Mock()
        self.sdk = Mock()
        self.exercise = Mock()
        self.session = self.sdk.Session.return_value
        self.instance = self.guard.Guard.return_value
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
