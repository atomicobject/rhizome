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
        self.assertLess(sum(forecast().values()), LIMIT)
        self.assertEqual(
            preflight(self.session, self.account, "managed"), self.caller["Arn"]
        )
        self.assertEqual(self.client.get_role.call_count, 2)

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
            Limits(time.monotonic(), requests=MAX_REQUESTS).check()
        with self.assertRaises(RuntimeError):
            Limits(time.monotonic()).check(size=MAX_BYTES + 1)
