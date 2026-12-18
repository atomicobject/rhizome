import json
from pathlib import Path
import sys
import unittest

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
    def test_checked_changes_allows_in_place_compute_and_distribution_updates(self):
        deploy.checked_changes([
            {"ResourceChange": {"LogicalResourceId": "PolicyTaskDefinition", "Action": "Modify", "Replacement": "True"}},
            {"ResourceChange": {"LogicalResourceId": "PolicyService", "Action": "Modify", "Replacement": "False"}},
            {"ResourceChange": {"LogicalResourceId": "RouterTaskDefinition", "Action": "Modify", "Replacement": "True"}},
            {"ResourceChange": {"LogicalResourceId": "RouterService", "Action": "Modify", "Replacement": "False"}},
            {"ResourceChange": {"LogicalResourceId": "Distribution", "Action": "Modify", "Replacement": "False"}},
        ])

    def test_checked_changes_blocks_stateful_replacement_or_removal(self):
        for logical in ("Distribution", "AssetsBucket", "ObjectsBucket", "PolicyStateTable", "AssignmentsTable", "PolicySecrets", "Vpc"):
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
        params = bootstrap.build_create_params(rid, False, "repo:atomicobject/rhizome:environment:rhizome-cloud")
        by_key = {p["ParameterKey"]: p["ParameterValue"] for p in params}
        self.assertEqual(by_key["RunId"], rid)
        self.assertEqual(by_key["EnableService"], "false")
        with self.assertRaises(ValueError):
            bootstrap.build_create_params("bad-run", False, "repo:atomicobject/rhizome:environment:rhizome-cloud")


if __name__ == "__main__":
    unittest.main()
