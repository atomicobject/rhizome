from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

from deploy import (
    checked_changes, configure_alb, deploy, gateway_fingerprint,
    live_matches_source, verify_unchanged, wait_for_revision,
    wait_for_stack, wait_until_settled,
)


class DeploymentSafetyTest(unittest.TestCase):
    def test_rejects_service_replacement_and_unrelated_resources(self):
        for logical, action, replacement in [("Gateway", "Modify", "True"), ("Gateway", "Modify", "Conditional"), ("Gateway", "Remove", "False"), ("StateTable", "Modify", "False"), ("DeployRole", "Modify", "False")]:
            with self.subTest(logical=logical, action=action, replacement=replacement):
                with self.assertRaises(ValueError):
                    checked_changes([{"ResourceChange": {"LogicalResourceId": logical, "Action": action, "Replacement": replacement}}])
        checked_changes([{"ResourceChange": {"LogicalResourceId": "Gateway", "Action": "Modify", "Replacement": "False"}}, {"ResourceChange": {"LogicalResourceId": "TaskDefinition", "Action": "Modify", "Replacement": "True"}}])

    def test_timeout_readback_must_match(self):
        attrs = {"Attributes": [{"Key":"idle_timeout.timeout_seconds", "Value":"60"}]}
        with patch("deploy.aws", side_effect=[{}, attrs]) as cli:
            with self.assertRaisesRegex(ValueError, "verification failed"):
                configure_alb("synthetic-alb")
            self.assertIn("Key=idle_timeout.timeout_seconds,Value=300", cli.call_args_list[0].args)

    def test_success_requires_target_revision_and_single_task(self):
        express = {"service": {"activeConfigurations": [{"taskDefinitionArn":"new", "serviceRevisionArn":"revision-new"}]}}
        history = {"serviceDeployments": [{"targetServiceRevisionArn":"revision-new", "status":"SUCCESSFUL", "createdAt":"2026-11-01T12:00:00Z"}]}
        service = {"services": [{"currentServiceRevisions":[{"arn":"revision-new", "runningTaskCount":1, "pendingTaskCount":0}], "desiredCount":1, "runningCount":1, "pendingCount":0}]}
        with patch("deploy.aws", side_effect=[express, history, service]):
            wait_for_revision("arn:aws:ecs:region:account:service/default/test", "new", float("inf"))
        history["serviceDeployments"][0]["status"] = "ROLLBACK_SUCCESSFUL"
        with patch("deploy.aws", side_effect=[express, history]):
            with self.assertRaisesRegex(ValueError,"rolled back"):
                wait_for_revision("arn:aws:ecs:region:account:service/default/test", "new", float("inf"))

    def test_successful_history_cannot_hide_a_different_running_revision(self):
        express = {"service": {"activeConfigurations": [{"taskDefinitionArn":"new", "serviceRevisionArn":"revision-new"}]}}
        history = {"serviceDeployments": [{"targetServiceRevisionArn":"revision-new", "status":"SUCCESSFUL", "createdAt":"2026-11-01T12:00:00Z"}]}
        service = {"services": [{"currentServiceRevisions":[{"arn":"revision-old"}], "desiredCount":1, "runningCount":1, "pendingCount":0}]}
        with patch("deploy.aws", side_effect=[express, history, service]), patch("deploy.time.sleep"), patch("deploy.time.monotonic", side_effect=[0, 2]):
            with self.assertRaises(TimeoutError):
                wait_for_revision("arn:aws:ecs:region:account:service/default/test", "new", 1)

    def test_automatic_rollback_is_not_success(self):
        service={"services":[{"taskDefinition":"old", "runningCount":1, "pendingCount":0, "deployments":[{"rolloutState":"COMPLETED"}]}]}
        express={"service":{"activeConfigurations":[{"taskDefinitionArn":"old"}]}}
        with patch("deploy.aws", side_effect=[express]):
            with self.assertRaisesRegex(ValueError,"rolled back"):
                wait_for_revision("arn:aws:ecs:region:account:service/default/test", "new", float("inf"))

    def test_failed_update_still_restores_surviving_alb(self):
        outputs = {"RepositoryUri":"123456789012.dkr.ecr.us-east-2.amazonaws.com/synthetic", "LoadBalancerArn":"synthetic-alb", "Endpoint":"https://synthetic.invalid", "ServiceArn":"arn:aws:ecs:region:account:service/default/test"}
        stack = {"Stacks":[{"Parameters":[], "Outputs":[{"OutputKey":k,"OutputValue":v} for k,v in outputs.items()]}]}
        def cli(*args):
            if args[:2] == ("cloudformation", "describe-stacks"):
                return stack
            if args[:3] == ("cloudformation", "wait", "stack-update-complete"):
                raise RuntimeError("failed deployment")
            if args[:2] == ("ecs", "list-service-deployments"):
                return {"serviceDeployments":[{"status":"ROLLBACK_SUCCESSFUL"}]}
            if args[:2] == ("cloudformation", "describe-change-set"):
                return {"Changes":[{"ResourceChange":{"LogicalResourceId":"Gateway", "Action":"Modify", "Replacement":"False"}}]}
            return {}
        with patch("deploy.aws", side_effect=cli), patch("deploy.configure_alb") as alb, patch("deploy.verify_ingress"), patch("deploy.smoke") as health:
            with self.assertRaisesRegex(RuntimeError, "failed deployment"):
                deploy("synthetic-stack", "a" * 40, "synthetic-run")
            alb.assert_called_once_with("synthetic-alb")
            health.assert_called_once_with("https://synthetic.invalid")

    def test_alb_waits_for_ecs_rollback_to_finish(self):
        rolling = {"serviceDeployments":[{"status":"ROLLBACK_IN_PROGRESS"}]}
        done = {"serviceDeployments":[{"status":"ROLLBACK_SUCCESSFUL"}, {"status":"SUCCESSFUL"}]}
        with patch("deploy.aws", side_effect=[rolling, done]) as cli, patch("deploy.time.sleep"):
            wait_until_settled("arn:aws:ecs:region:account:service/default/test", float("inf"))
            self.assertEqual(2, cli.call_count)

    def test_update_rollback_is_polled_until_it_finishes(self):
        rolling = {"Stacks":[{"StackStatus":"UPDATE_ROLLBACK_IN_PROGRESS"}]}
        cleanup = {"Stacks":[{"StackStatus":"UPDATE_ROLLBACK_COMPLETE_CLEANUP_IN_PROGRESS"}]}
        done = {"Stacks":[{"StackStatus":"UPDATE_ROLLBACK_COMPLETE", "Outputs":[]}]}
        with patch("deploy.aws", side_effect=[rolling, cleanup, done]) as cli, patch("deploy.time.sleep"):
            self.assertEqual("UPDATE_ROLLBACK_COMPLETE", wait_for_stack("synthetic-stack", float("inf"))["StackStatus"])
            self.assertTrue(all(c.args[:2] == ("cloudformation", "describe-stacks") for c in cli.call_args_list))

    def test_verify_unchanged_skips_canary_when_live_service_matches_inputs(self):
        old_sha, new_sha = "1" * 40, "2" * 40
        outputs = {
            "RepositoryUri": "123456789012.dkr.ecr.us-east-2.amazonaws.com/synthetic",
            "LoadBalancerArn": "synthetic-alb",
            "Endpoint": "https://synthetic.invalid",
            "ServiceArn": "arn:aws:ecs:region:account:service/default/test",
            "ServiceSecurityGroups": "sg-1234",
        }
        stack = {"Stacks": [{
            "StackStatus": "UPDATE_COMPLETE",
            "Parameters": [{"ParameterKey": "EnableService", "ParameterValue": "true"},
                           {"ParameterKey": "ImageTag", "ParameterValue": old_sha}],
            "Outputs": [{"OutputKey": k, "OutputValue": v} for k, v in outputs.items()],
        }]}

        def cli(*args):
            if args[:2] == ("cloudformation", "describe-stacks"):
                return stack
            if args[:2] == ("cloudformation", "describe-stack-resource"):
                return {"StackResourceDetail": {"PhysicalResourceId": "arn:task:1"}}
            if args[:2] == ("ecs", "describe-task-definition"):
                return {"taskDefinition": {"containerDefinitions": [{"name": "Main", "image": f"{outputs['RepositoryUri']}:{old_sha}"}]}}
            if args[:2] == ("ecs", "list-service-deployments"):
                return {"serviceDeployments": [{"status": "SUCCESSFUL"}]}
            if args[:2] == ("ecs", "describe-express-gateway-service"):
                return {"service": {"activeConfigurations": [{"taskDefinitionArn": "arn:task:1", "serviceRevisionArn": "rev-1"}]}}
            if args[:2] == ("ecs", "describe-services"):
                return {"services": [{"currentServiceRevisions": [{"arn": "rev-1"}], "desiredCount": 1, "runningCount": 1, "pendingCount": 0}]}
            raise AssertionError(args)

        with (patch("deploy.aws", side_effect=cli),
              patch("deploy.gateway_fingerprint", return_value="f" * 64),
              patch("deploy.configure_alb") as alb,
              patch("deploy.verify_ingress") as ingress,
              patch("deploy.smoke") as health):
            self.assertTrue(verify_unchanged("synthetic-stack", Path("."), new_sha))
            alb.assert_called_once_with("synthetic-alb")
            ingress.assert_called_once()
            health.assert_called_once_with("https://synthetic.invalid")

    def test_live_matches_source_rejects_changed_fingerprint_or_unsettled_ecs(self):
        old_sha, new_sha = "1" * 40, "2" * 40
        outputs = {
            "RepositoryUri": "123456789012.dkr.ecr.us-east-2.amazonaws.com/synthetic",
            "LoadBalancerArn": "synthetic-alb",
            "Endpoint": "https://synthetic.invalid",
            "ServiceArn": "arn:aws:ecs:region:account:service/default/test",
            "ServiceSecurityGroups": "sg-1234",
        }
        stack = {"Stacks": [{
            "StackStatus": "UPDATE_COMPLETE",
            "Parameters": [{"ParameterKey": "EnableService", "ParameterValue": "true"},
                           {"ParameterKey": "ImageTag", "ParameterValue": old_sha}],
            "Outputs": [{"OutputKey": k, "OutputValue": v} for k, v in outputs.items()],
        }]}
        with (patch("deploy.aws", return_value=stack),
              patch("deploy.gateway_fingerprint", side_effect=lambda _r, sha: "a" * 64 if sha == new_sha else "b" * 64)):
            matched, _ = live_matches_source("synthetic-stack", Path("."), new_sha)
            self.assertFalse(matched)

        def unsettled_cli(*args):
            if args[:2] == ("cloudformation", "describe-stacks"):
                return stack
            if args[:2] == ("cloudformation", "describe-stack-resource"):
                return {"StackResourceDetail": {"PhysicalResourceId": "arn:task:1"}}
            if args[:2] == ("ecs", "describe-task-definition"):
                return {"taskDefinition": {"containerDefinitions": [{"name": "Main", "image": f"{outputs['RepositoryUri']}:{old_sha}"}]}}
            if args[:2] == ("ecs", "list-service-deployments"):
                return {"serviceDeployments": [{"status": "IN_PROGRESS"}]}
            raise AssertionError(args)

        with patch("deploy.aws", side_effect=unsettled_cli), patch("deploy.gateway_fingerprint", return_value="f" * 64):
            matched, _ = live_matches_source("synthetic-stack", Path("."), new_sha)
            self.assertFalse(matched)

    def test_gateway_fingerprint_tracks_build_inputs_and_ignores_unrelated_files(self):
        with tempfile.TemporaryDirectory() as temporary:
            repo = Path(temporary)
            git = lambda *args: subprocess.check_output(["git", "-C", str(repo), *args], text=True).strip()
            git("init", "-q")
            git("config", "user.email", "test@example.invalid")
            git("config", "user.name", "Test")
            for rel, content in [
                ("go.mod", "module example.invalid/test\n"),
                ("go.sum", "\n"),
                ("pkg/diagnostics/a.go", "package diagnostics\n"),
                ("pkg/fileio/a.go", "package fileio\n"),
                ("pkg/typesafe/a.go", "package typesafe\n"),
                ("pkg/teamapi/wire/a.go", "package wire\n"),
                ("services/team-api/Dockerfile", "FROM scratch\n"),
                ("README.md", "v1\n"),
            ]:
                p = repo / rel
                p.parent.mkdir(parents=True, exist_ok=True)
                p.write_text(content)
            git("add", ".")
            git("commit", "-q", "-m", "base")
            c1 = git("rev-parse", "HEAD")
            fp1 = gateway_fingerprint(repo, c1)
            self.assertIsNotNone(fp1)
            self.assertIsNone(gateway_fingerprint(repo, "0" * 40))

            # Unrelated file change preserves the gateway fingerprint.
            (repo / "README.md").write_text("v2\n")
            git("add", "README.md")
            git("commit", "-q", "-m", "unrelated")
            c2 = git("rev-parse", "HEAD")
            self.assertEqual(fp1, gateway_fingerprint(repo, c2))

            # Changing a copied gateway file, Dockerfile, or .dockerignore changes the fingerprint.
            (repo / "services/team-api/Dockerfile").write_text("FROM scratch\n# updated\n")
            git("add", "services/team-api/Dockerfile")
            git("commit", "-q", "-m", "dockerfile")
            c3 = git("rev-parse", "HEAD")
            fp3 = gateway_fingerprint(repo, c3)
            self.assertNotEqual(fp1, fp3)

            (repo / ".dockerignore").write_text("*.tmp\n")
            git("add", ".dockerignore")
            git("commit", "-q", "-m", "dockerignore")
            c4 = git("rev-parse", "HEAD")
            self.assertNotEqual(fp3, gateway_fingerprint(repo, c4))
