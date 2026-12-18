import hashlib
import json
from pathlib import Path
import subprocess
import sys
import tempfile
import unittest
from unittest import mock

sys.path.insert(0, str(Path(__file__).resolve().parent))
import bootstrap
import deploy
import deployment_inputs


def make_test_dist(root: Path, index_html="<html><body>v1</body></html>", js_body="console.log(1);"):
    assets = root / "assets"
    assets.mkdir(parents=True, exist_ok=True)
    (assets / "app-abc.js").write_text(js_body, encoding="utf-8")
    (root / "index.html").write_text(index_html, encoding="utf-8")
    files = []
    h = hashlib.sha256()
    for rel in ("assets/app-abc.js", "index.html"):
        data = (root / rel).read_bytes()
        sha = hashlib.sha256(data).hexdigest()
        files.append({"path": rel, "sha256": sha, "bytes": len(data)})
        h.update(rel.encode("utf-8"))
        h.update(b"\x00")
        h.update(sha.encode("utf-8"))
        h.update(b"\n")
    digest = "sha256:" + h.hexdigest()
    (root / "bundle-manifest.json").write_text(
        json.dumps({"bundle_digest": digest, "files": files}, indent=2) + "\n", encoding="utf-8"
    )
    return digest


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

    def test_cloud_input_paths_include_pkg_and_vendor(self):
        self.assertIn("pkg", deploy.CLOUD_INPUT_PATHS)
        self.assertIn("vendor", deploy.CLOUD_INPUT_PATHS)

    def test_checked_changes_allows_in_place_compute_and_distribution_updates(self):
        deploy.checked_changes([
            {"ResourceChange": {"LogicalResourceId": "PolicyTaskDefinition", "Action": "Modify", "Replacement": "True"}},
            {"ResourceChange": {"LogicalResourceId": "PolicyService", "Action": "Modify", "Replacement": "False"}},
            {"ResourceChange": {"LogicalResourceId": "RouterTaskDefinition", "Action": "Modify", "Replacement": "True"}},
            {"ResourceChange": {"LogicalResourceId": "RouterService", "Action": "Modify", "Replacement": "False"}},
            {"ResourceChange": {"LogicalResourceId": "Distribution", "Action": "Modify", "Replacement": "False"}},
        ])

    def test_checked_changes_blocks_stateful_replacement_or_publisher_mutation(self):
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
        # S28: Even an in-place Modify on PublisherInstance is rejected by deployment change-set guard.
        with self.assertRaises(ValueError):
            deploy.checked_changes([
                {"ResourceChange": {"LogicalResourceId": "PublisherInstance", "Action": "Modify", "Replacement": "False"}}
            ])

    def test_checked_changes_blocks_unexpected_iam_mutation(self):
        with self.assertRaises(ValueError):
            deploy.checked_changes([
                {"ResourceChange": {"LogicalResourceId": "RouterRole", "Action": "Modify", "Replacement": "False"}}
            ])

    def test_bundle_digest_pin_mismatch_fails_closed(self):
        outputs = {"PolicyConfigParam": "pol-cfg", "PublisherConfigParam": "pub-cfg"}
        pinned = "sha256:" + "1" * 64
        different = "sha256:" + "2" * 64

        def fake_aws(*args):
            if args[:2] == ("ssm", "get-parameter"):
                return {"Parameter": {"Value": json.dumps({"bundle_digest": pinned})}}
            raise AssertionError(args)

        with mock.patch.object(deploy, "aws", side_effect=fake_aws):
            deploy.verify_bundle_digest_pin(outputs, pinned)
            with self.assertRaises(ValueError):
                deploy.verify_bundle_digest_pin(outputs, different)

    def test_publish_order_uploads_assets_before_entry_and_meta_last(self):
        with tempfile.TemporaryDirectory() as td:
            dist = Path(td)
            digest = make_test_dist(dist)
            manifest, got_digest, paths = deploy.load_and_verify_bundle_manifest(dist)
            self.assertEqual(got_digest, digest)
            uploaded = []

            def fake_put(local_path, s3_uri, cache_control=None):
                uploaded.append((s3_uri, cache_control))

            with mock.patch.object(deploy, "s3_put_file", side_effect=fake_put):
                deploy.publish_verified_directory(dist, paths, "assets-bkt", {"bundle_digest": digest})

            uris = [u for u, _ in uploaded]
            self.assertEqual(
                uris,
                [
                    "s3://assets-bkt/assets/app-abc.js",
                    "s3://assets-bkt/bundle-manifest.json",
                    "s3://assets-bkt/index.html",
                    "s3://assets-bkt/release-meta.json",
                ],
            )

    def test_rollout_publisher_uses_restricted_document_and_retries_invocation_not_found(self):
        sha = "e" * 40
        outputs = {"PublisherInstanceId": "i-1234", "PublisherRolloutDocumentName": "rhizome-rollout-doc"}
        calls = []

        def fake_aws(*args):
            calls.append(args)
            if args[:2] == ("ssm", "send-command"):
                self.assertIn("rhizome-rollout-doc", args)
                self.assertNotIn("AWS-RunShellScript", args)
                return {"Command": {"CommandId": "cmd-1"}}
            if args[:2] == ("ssm", "get-command-invocation"):
                if len([c for c in calls if c[:2] == ("ssm", "get-command-invocation")]) == 1:
                    raise subprocess.CalledProcessError(255, "aws", stderr="An error occurred (InvocationDoesNotExist)")
                return {"Status": "Success"}
            raise AssertionError(args)

        with mock.patch.object(deploy, "aws", side_effect=fake_aws):
            deploy.rollout_publisher_in_place(outputs, sha, deadline=100.0, sleep=lambda _: None, clock=lambda: 10.0)
        self.assertEqual(len([c for c in calls if c[:2] == ("ssm", "get-command-invocation")]), 2)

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

        with tempfile.TemporaryDirectory() as td:
            make_test_dist(Path(td))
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
                        assets_dir=td,
                        timeout_minutes=1,
                        sleep=lambda _: None,
                        clock=fake_clock,
                    )
                sync_mock.assert_not_called()
                smoke_mock.assert_not_called()

    def test_check_unchanged_requires_bundle_digest_and_live_https_match(self):
        sha = "d" * 40
        digest = "sha256:" + "9" * 64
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
        # S32: Missing bundle_digest in release-meta.json MUST return unchanged=False!
        meta_missing_digest = {"image_tag": sha, "verifier_pubkey_sha256": deploy.verifier_key_hash("pk")}
        with (
            mock.patch.object(deploy, "aws", return_value=stack),
            mock.patch.object(deploy, "tree_fingerprint", return_value="fp-same"),
            mock.patch.object(deploy, "fetch_live_release_meta", return_value=meta_missing_digest),
            mock.patch.object(deploy, "smoke_test_https") as smoke_mock,
        ):
            self.assertFalse(deploy.check_unchanged("rhizome-cloud", Path("."), sha, verifier_pubkey="pk"))
            smoke_mock.assert_not_called()

        valid_meta = {
            "image_tag": sha,
            "bundle_digest": digest,
            "verifier_pubkey_sha256": deploy.verifier_key_hash("pk"),
        }
        with (
            mock.patch.object(deploy, "aws", return_value=stack),
            mock.patch.object(deploy, "tree_fingerprint", return_value="fp-same"),
            mock.patch.object(deploy, "fetch_live_release_meta", return_value=valid_meta),
            mock.patch.object(deploy, "smoke_test_https", side_effect=ValueError("digest mismatch")),
        ):
            self.assertFalse(deploy.check_unchanged("rhizome-cloud", Path("."), sha, verifier_pubkey="pk"))

        with (
            mock.patch.object(deploy, "aws", return_value=stack),
            mock.patch.object(deploy, "tree_fingerprint", return_value="fp-same"),
            mock.patch.object(deploy, "fetch_live_release_meta", return_value=valid_meta),
            mock.patch.object(deploy, "smoke_test_https", return_value=None) as smoke_ok,
        ):
            self.assertTrue(deploy.check_unchanged("rhizome-cloud", Path("."), sha, verifier_pubkey="pk"))
            smoke_ok.assert_called_once_with("https://d1.cloudfront.net", expected_bundle_digest=digest)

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
