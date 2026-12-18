#!/usr/bin/env python3
"""Unit tests for opt-in Rhizome Cloud release deployment dispatch and correlation."""

import json
import sys
from pathlib import Path
import unittest

sys.path.insert(0, str(Path(__file__).resolve().parent))

import release_cloud  # noqa: E402


COMMIT = "a" * 40
REQ_ID = "0123456789abcdef0123456789abcdef"


def fake_run(run_id=77, status="completed", conclusion="success", title=None, branch="main", wf_id=999):
    return {
        "id": run_id,
        "display_title": title or release_cloud.run_title(REQ_ID, COMMIT),
        "event": "workflow_dispatch",
        "head_branch": branch,
        "workflow_id": wf_id,
        "path": release_cloud.WORKFLOW_PATH,
        "repository": {"full_name": release_cloud.REPOSITORY},
        "html_url": f"https://github.com/{release_cloud.REPOSITORY}/actions/runs/{run_id}",
        "status": status,
        "conclusion": conclusion,
    }


class ReleaseCloudTest(unittest.TestCase):
    def test_deploy_cloud_dispatches_correlates_and_waits(self):
        calls = []
        poll_count = [0]

        def runner(argv):
            calls.append(argv)
            if argv[:2] == ("gh", "workflow"):
                return ""
            if argv[2].endswith(f"/workflows/{release_cloud.WORKFLOW}"):
                return json.dumps({"id": 999, "path": release_cloud.WORKFLOW_PATH})
            if "/runs?event=workflow_dispatch" in argv[2]:
                return json.dumps([{"total_count": 1, "workflow_runs": [fake_run(status="in_progress", conclusion=None)]}])
            if argv[2].endswith("/runs/77"):
                poll_count[0] += 1
                return json.dumps(fake_run(status="completed", conclusion="success"))
            raise AssertionError(f"unexpected command: {argv}")

        now = [0.0]

        def clock():
            return now[0]

        def sleep(seconds):
            now[0] += seconds

        logged = []
        run = release_cloud.deploy_cloud(
            COMMIT, request_id=REQ_ID, runner=runner, clock=clock, sleep=sleep, output=logged.append
        )
        self.assertEqual(run["id"], 77)
        self.assertEqual(poll_count[0], 1)
        self.assertTrue(any("actions/runs/77" in line for line in logged))
        dispatch = [c for c in calls if c[:2] == ("gh", "workflow")][0]
        self.assertIn(f"source_commit={COMMIT}", dispatch)
        self.assertIn(f"request_id={REQ_ID}", dispatch)

    def test_rejects_wrong_branch_identity(self):
        with self.assertRaises(release_cloud.CloudDeployError):
            release_cloud.validate_run(fake_run(branch="feature"), REQ_ID, COMMIT, 999)

    def test_rejects_failed_run(self):
        def runner(argv):
            if argv[:2] == ("gh", "workflow"):
                return ""
            if argv[2].endswith(f"/workflows/{release_cloud.WORKFLOW}"):
                return json.dumps({"id": 999, "path": release_cloud.WORKFLOW_PATH})
            return json.dumps([{"total_count": 1, "workflow_runs": [fake_run(status="completed", conclusion="failure")]}])

        with self.assertRaises(release_cloud.CloudDeployError):
            release_cloud.deploy_cloud(COMMIT, request_id=REQ_ID, runner=runner, clock=lambda: 0.0, sleep=lambda _: None)

    def test_rejects_invalid_commit(self):
        with self.assertRaises(release_cloud.CloudDeployError):
            release_cloud.deploy_cloud("not-a-sha", runner=lambda _: "")


if __name__ == "__main__":
    unittest.main()
