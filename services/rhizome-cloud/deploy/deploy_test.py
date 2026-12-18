import json
from pathlib import Path
import sys
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import bootstrap
import deploy
import deployment_inputs


class DeploymentInputsTest(unittest.TestCase):
    def test_valid_source_and_image_modes(self):
        sha = "a" * 40
        req_id = "b" * 32
        src = deployment_inputs.validate_inputs("atomicobject/rhizome", "refs/heads/main", sha, req_id, "")
        self.assertEqual(src.mode, "source")
        self.assertEqual(src.image_tag, sha)

        img = deployment_inputs.validate_inputs("atomicobject/rhizome", "refs/heads/main", "", "", sha)
        self.assertEqual(img.mode, "image")
        self.assertEqual(img.image_tag, sha)

    def test_rejects_wrong_branch_or_mixed_inputs(self):
        sha = "a" * 40
        req_id = "b" * 32
        with self.assertRaises(ValueError):
            deployment_inputs.validate_inputs("atomicobject/rhizome", "refs/heads/feat", sha, req_id, "")
        with self.assertRaises(ValueError):
            deployment_inputs.validate_inputs("atomicobject/rhizome", "refs/heads/main", sha, req_id, sha)
        with self.assertRaises(ValueError):
            deployment_inputs.validate_inputs("atomicobject/rhizome", "refs/heads/main", "short", req_id, "")


class DeploySafetyTest(unittest.TestCase):
    def test_stack_template_fits_inline_cloudformation_limit(self):
        stack_path = Path(__file__).resolve().parent / "stack.yml"
        size = bootstrap.check_inline_template_limit(stack_path)
        self.assertLessEqual(size, bootstrap.CFN_INLINE_TEMPLATE_MAX_BYTES)

    def test_checked_changes_allows_in_place_compute_and_distribution_updates(self):
        deploy.checked_changes([
            {"ResourceChange": {"LogicalResourceId": "PolicyTaskDefinition", "Action": "Modify", "Replacement": "True"}},
            {"ResourceChange": {"LogicalResourceId": "PolicyService", "Action": "Modify", "Replacement": "False"}},
            {"ResourceChange": {"LogicalResourceId": "RouterTaskDefinition", "Action": "Modify", "Replacement": "True"}},
            {"ResourceChange": {"LogicalResourceId": "RouterService", "Action": "Modify", "Replacement": "False"}},
            {"ResourceChange": {"LogicalResourceId": "Distribution", "Action": "Modify", "Replacement": "False"}},
            {"ResourceChange": {"LogicalResourceId": "PublisherInstance", "Action": "Modify", "Replacement": "False"}},
        ])

    def test_checked_changes_blocks_stateful_replacement_or_removal_including_publisher(self):
        for logical in (
            "Distribution",
            "AssetsBucket",
            "ObjectsBucket",
            "PolicyStateTable",
            "AssignmentsTable",
            "OriginVerifySecret",
            "PolicySecrets",
            "PublisherInstance",
            "Vpc",
        ):
            with self.assertRaises(ValueError):
                deploy.checked_changes([
                    {"ResourceChange": {"LogicalResourceId": logical, "Action": "Modify", "Replacement": "True"}}
                ])
            with self.assertRaises(ValueError):
                deploy.checked_changes([
                    {"ResourceChange": {"LogicalResourceId": logical, "Action": "Remove", "Replacement": "False"}}
                ])

    def test_checked_changes_blocks_unexpected_iam_mutation(self):
        with self.assertRaises(ValueError):
            deploy.checked_changes([
                {"ResourceChange": {"LogicalResourceId": "RouterRole", "Action": "Modify", "Replacement": "False"}}
            ])

    def test_changeset_polling_timeout_raises_and_never_syncs_assets(self):
        sha = "c" * 40
        ticks = [0.0]

        def fake_clock():
            val = ticks[0]
            ticks[0] += 1000.0
            return val

        def fake_aws(*args):
            if args[:2] == ("cloudformation", "describe-stacks"):
                return {
                    "Stacks": [
                        {
                            "StackStatus": "UPDATE_COMPLETE",
                            "Parameters": [
                                {"ParameterKey": "ImageTag", "ParameterValue": "0" * 40},
                                {"ParameterKey": "DeploymentId", "ParameterValue": "old"},
                            ],
                            "Outputs": [{"OutputKey": "CloudFrontOrigin", "OutputValue": "https://d1.cloudfront.net"}],
                        }
                    ]
                }
            if args[:2] == ("cloudformation", "create-change-set"):
                return {}
            if args[:2] == ("cloudformation", "describe-change-set"):
                return {"Status": "CREATE_IN_PROGRESS"}
            raise AssertionError(f"unexpected aws call: {args}")

        with (
            mock.patch.object(deploy, "aws", side_effect=fake_aws),
            mock.patch.object(deploy, "sync_assets_and_invalidate") as sync_mock,
            mock.patch.object(deploy, "smoke_test_https") as smoke_mock,
        ):
            with self.assertRaises(TimeoutError):
                deploy.deploy_stack(
                    "rhizome-cloud",
                    sha,
                    "run-1",
                    assets_dir="/tmp/fake-dist",
                    timeout_minutes=1,
                    sleep=lambda _: None,
                    clock=fake_clock,
                )
            sync_mock.assert_not_called()
            smoke_mock.assert_not_called()

    def test_check_unchanged_requires_live_release_meta_and_https_health(self):
        sha = "d" * 40
        stack = {
            "Stacks": [
                {
                    "Parameters": [
                        {"ParameterKey": "ImageTag", "ParameterValue": sha},
                        {"ParameterKey": "EnableService", "ParameterValue": "true"},
                    ],
                    "Outputs": [
                        {"OutputKey": "AssetsBucketName", "OutputValue": "assets-bkt"},
                        {"OutputKey": "CloudFrontOrigin", "OutputValue": "https://d1.cloudfront.net"},
                    ],
                }
            ]
        }
        with (
            mock.patch.object(deploy, "aws", return_value=stack),
            mock.patch.object(deploy, "tree_fingerprint", return_value="fp-same"),
            mock.patch.object(deploy, "fetch_live_release_meta", return_value=None),
            mock.patch.object(deploy, "smoke_test_https") as smoke_mock,
        ):
            self.assertFalse(deploy.check_unchanged("rhizome-cloud", Path("."), sha, verifier_pubkey="pk"))
            smoke_mock.assert_not_called()

        valid_meta = {"image_tag": sha, "verifier_pubkey_sha256": deploy.verifier_key_hash("pk")}
        with (
            mock.patch.object(deploy, "aws", return_value=stack),
            mock.patch.object(deploy, "tree_fingerprint", return_value="fp-same"),
            mock.patch.object(deploy, "fetch_live_release_meta", return_value=valid_meta),
            mock.patch.object(deploy, "smoke_test_https", side_effect=RuntimeError("503")),
        ):
            self.assertFalse(deploy.check_unchanged("rhizome-cloud", Path("."), sha, verifier_pubkey="pk"))

        with (
            mock.patch.object(deploy, "aws", return_value=stack),
            mock.patch.object(deploy, "tree_fingerprint", return_value="fp-same"),
            mock.patch.object(deploy, "fetch_live_release_meta", return_value=valid_meta),
            mock.patch.object(deploy, "smoke_test_https", return_value=None),
        ):
            self.assertTrue(deploy.check_unchanged("rhizome-cloud", Path("."), sha, verifier_pubkey="pk"))

    def test_stack_policy_is_valid_json_and_protects_stateful_types(self):
        policy_path = Path(__file__).resolve().parent / "stack-policy.json"
        doc = json.loads(policy_path.read_text(encoding="utf-8"))
        denies = [s for s in doc["Statement"] if s["Effect"] == "Deny"]
        self.assertEqual(len(denies), 1)
        protected = set(denies[0]["Condition"]["StringEquals"]["ResourceType"])
        for rtype in ("AWS::CloudFront::Distribution", "AWS::DynamoDB::Table", "AWS::S3::Bucket", "AWS::KMS::Key"):
            self.assertIn(rtype, protected)

    def test_bootstrap_run_id_and_params(self):
        rid = bootstrap.generate_run_id()
        params = bootstrap.build_create_params(
            rid, False, "repo:atomicobject/rhizome:environment:rhizome-cloud", "ami-0123456789abcdef0"
        )
        by_key = {p["ParameterKey"]: p["ParameterValue"] for p in params}
        self.assertEqual(by_key["RunId"], rid)
        self.assertEqual(by_key["EnableService"], "false")
        self.assertEqual(by_key["PublisherAmiId"], "ami-0123456789abcdef0")
        with self.assertRaises(ValueError):
            bootstrap.build_create_params("bad-run", False, "repo:atomicobject/rhizome:environment:rhizome-cloud")
        with self.assertRaises(ValueError):
            bootstrap.build_create_params(rid, False, "repo:atomicobject/rhizome:environment:rhizome-cloud", "bad-ami")


if __name__ == "__main__":
    unittest.main()
