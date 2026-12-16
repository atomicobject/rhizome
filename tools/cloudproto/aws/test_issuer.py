import unittest

from issuer import issuer_template


class IssuerTests(unittest.TestCase):
    def test_no_key_lifecycle_rights(self):
        principal = "arn:aws:sts::000000000000:assumed-role/Operator/test"
        run = "rzm-123456789abc"
        resources = issuer_template(run, principal)["Resources"]
        role = resources["Issuer"]["Properties"]
        self.assertEqual(role["PermissionsBoundary"], {"Ref": "Boundary"})
        self.assertEqual(role["ManagedPolicyArns"], [{"Ref": "Boundary"}])
        (trust,) = role["AssumeRolePolicyDocument"]["Statement"]
        self.assertEqual(trust["Principal"], {"AWS": principal})
        (rights,) = resources["Boundary"]["Properties"]["PolicyDocument"]["Statement"]
        self.assertEqual(rights["Action"], ["kms:Encrypt", "kms:Decrypt"])
        self.assertEqual(
            rights["Condition"]["StringEquals"]["aws:ResourceTag/RunId"], run
        )
        self.assertEqual(
            rights["Condition"]["StringEquals"]["kms:EncryptionContext:run"], run
        )

    def test_no_wildcard_trust(self):
        with self.assertRaises(ValueError):
            issuer_template("rzm-123456789abc", "*")
