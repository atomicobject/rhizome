"""Per-run KMS caller. The operator never assumes a workload identity."""

import json
import re

from attest import issuer_permissions_boundary, issuer_trust_policy


def issuer_template(run, principal):
    if not re.fullmatch(r"rzm-[0-9a-f]{12}", run):
        raise ValueError("invalid run ID")
    if not re.fullmatch(
        r"arn:aws:(?:sts::[0-9]{12}:assumed-role|iam::[0-9]{12}:user)/[\w+=,.@/-]+",
        principal,
    ):
        raise ValueError("unsupported operator principal")
    # The boundary permits creation of a challenge. Each key policy separately
    # denies decrypt without matching measurements and vault context.
    policy = issuer_permissions_boundary(principal.split(":")[4], "us-east-1", run)
    name = run + "-issuer"
    return {
        "Resources": {
            "Boundary": {
                "Type": "AWS::IAM::ManagedPolicy",
                "Properties": {"ManagedPolicyName": name, "PolicyDocument": policy},
            },
            "Issuer": {
                "Type": "AWS::IAM::Role",
                "Properties": {
                    "RoleName": name,
                    "Tags": [{"Key": "RunId", "Value": run}],
                    "AssumeRolePolicyDocument": issuer_trust_policy(principal),
                    "PermissionsBoundary": {"Ref": "Boundary"},
                    "ManagedPolicyArns": [{"Ref": "Boundary"}],
                },
            },
        },
        "Outputs": {"IssuerArn": {"Value": {"Fn::GetAtt": ["Issuer", "Arn"]}}},
    }


def issuer_role(session, run, principal):
    cf = session.client("cloudformation")
    stack = cf.create_stack(
        StackName=run + "-issuer",
        TemplateBody=json.dumps(issuer_template(run, principal)),
        Capabilities=["CAPABILITY_NAMED_IAM"],
        ClientRequestToken=run + "-issuer",
        Tags=[{"Key": "RunId", "Value": run}],
        TimeoutInMinutes=5,
        OnFailure="DELETE",
    )["StackId"]
    cf.get_waiter("stack_create_complete").wait(
        StackName=stack, WaiterConfig={"Delay": 3, "MaxAttempts": 100}
    )
    created = cf.describe_stacks(StackName=stack)["Stacks"][0]
    return next(
        item["OutputValue"]
        for item in created["Outputs"]
        if item["OutputKey"] == "IssuerArn"
    )
