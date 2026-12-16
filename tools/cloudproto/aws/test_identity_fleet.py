"""Exercise both sides of the authorization boundary before and after placement."""

import io
import json
import unittest
from unittest.mock import Mock

from fleet import Fleet
from test_identity import FakeAWSEnvironment, _new_identity


class IdentityFleetTests(unittest.TestCase):
    def test_forged_allow_cannot_activate_or_use_a_resident_reader(self):
        aws = FakeAWSEnvironment()
        identity = _new_identity(aws)
        self.addCleanup(identity.close)
        identity.create(["alpha", "beta"])

        def forge(_, payload):
            reply = json.loads(payload)
            reply["allow"] = True
            return {"StatusCode": 200, "Payload": io.BytesIO(json.dumps(reply).encode())}

        aws.lambda_invoke_hook = forge
        reader = Mock()
        backend = Mock()
        connect = Mock(return_value=reader)
        fleet = Fleet(backend, identity, ["alpha", "beta"], connect)
        with self.assertRaises(PermissionError):
            fleet.request("u2", "beta", "search", "term")
        self.assertEqual(len(aws.lambda_invocations), 1)
        backend.start.assert_not_called()
        connect.assert_not_called()

        reader.request.return_value = ["opaque"]
        self.assertEqual(fleet.request("u1", "beta", "search", "term"), ["opaque"])
        count = len(aws.lambda_invocations)
        with self.assertRaises(PermissionError):
            fleet.request("u2", "beta", "read", "opaque")
        self.assertEqual(len(aws.lambda_invocations), count + 1)
        reader.request.assert_called_once()

        with self.assertRaisesRegex(RuntimeError, "authorizer Lambda continued to allow"):
            fleet.revoke("u1")
        count = len(aws.lambda_invocations)
        with self.assertRaises(PermissionError):
            fleet.request("u1", "beta", "read", "opaque")
        self.assertEqual(len(aws.lambda_invocations), count)
        reader.request.assert_called_once()

        aws.lambda_invoke_hook = None
        fleet.revoke("u1")
        with self.assertRaises(PermissionError):
            fleet.request("u1", "beta", "read", "opaque")
        reader.request.return_value = b"synthetic"
        self.assertEqual(fleet.request("u3", "beta", "read", "opaque"), b"synthetic")
        backend.start.assert_called_once_with("beta")
        fleet.drain("beta")
