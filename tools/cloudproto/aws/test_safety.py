import time
import unittest
from unittest.mock import Mock

from safety import LIMIT, MAX_BYTES, MAX_REQUESTS, REGION, Limits, forecast, preflight


class SafetyTests(unittest.TestCase):
    def setUp(self):
        self.session = Mock(region_name=REGION)
        self.account = "0" * 12
        self.client = self.session.client.return_value
        self.client.meta.endpoint_url = f"https://sts.{REGION}.amazonaws.com"
        self.caller = {
            "Account": self.account,
            "Arn": "arn:aws:iam::000000000000:user/test",
        }
        self.client.get_caller_identity.return_value = self.caller
        self.client.describe_instance_types.return_value = {
            "InstanceTypes": [
                {
                    "InstanceType": "m6g.large",
                    "NitroEnclavesSupport": "supported",
                    "ProcessorInfo": {"SupportedArchitectures": ["arm64"]},
                }
            ]
        }

    def test_admission(self):
        self.assertLess(2 * sum(forecast().values()), LIMIT)
        self.assertEqual(
            preflight(self.session, self.account, "managed"), self.caller["Arn"]
        )
        self.assertEqual(self.client.get_role.call_count, 2)

    def test_opt_in_only_relaxes_the_compute_prerequisite(self):
        preflight(self.session, self.account, "managed", allow_ecs_compute_role=True)
        self.client.get_role.assert_called_once_with(RoleName="AWSServiceRoleForECS")

    def test_wrong_account_and_root(self):
        with self.assertRaises(PermissionError):
            preflight(self.session, "1" * 12, "managed")
        self.caller["Arn"] = "arn:aws:iam::000000000000:root"
        with self.assertRaises(PermissionError):
            preflight(self.session, self.account, "managed")
        self.client.get_role.assert_not_called()

    def test_no_endpoint_override(self):
        self.client.meta.endpoint_url = "https://example.invalid"
        with self.assertRaises(ValueError):
            preflight(self.session, self.account, "managed")
        self.client.get_caller_identity.assert_not_called()

    def test_deadline_and_budget(self):
        with self.assertRaises(TimeoutError):
            Limits(time.monotonic() - 7200).check()
        with self.assertRaises(RuntimeError):
            Limits(time.monotonic(), requests=MAX_REQUESTS).check(attempt=True)
        with self.assertRaises(RuntimeError):
            Limits(time.monotonic()).check(size=MAX_BYTES + 1)

    def test_cross_client_attempts_and_transfer_share_one_budget(self):
        from io import BytesIO

        import boto3
        from botocore.awsrequest import AWSResponse

        class Raw(BytesIO):
            def stream(self):
                yield self.read()

        limits = Limits(time.monotonic(), requests=MAX_REQUESTS - 2)
        session = limits.bind(
            boto3.Session(
                region_name=REGION,
                aws_access_key_id="synthetic",
                aws_secret_access_key="synthetic",
            )
        )

        def fake(request, **kwargs):
            return AWSResponse(request.url, 200, {"content-length": "2"}, Raw(b"ok"))

        sessions = [session.client("s3") for _ in range(2)]
        for client in sessions:
            client.meta.events.register("before-send", fake)
            client.get_object(Bucket="synthetic", Key="a")
        self.assertEqual(limits.requests, MAX_REQUESTS)
        self.assertEqual(limits.transferred, 4)
        with self.assertRaises(RuntimeError):
            sessions[0].get_object(Bucket="synthetic", Key="b")
        limits.begin_cleanup()
        sessions[1].get_object(Bucket="synthetic", Key="b")
