"""Per-run KMS caller. The operator never assumes a workload identity."""

import json
import re


def issuer_template(run, principal):
    if not re.fullmatch(r"rzm-[0-9a-f]{12}", run):
        raise ValueError("invalid run ID")
    if not re.fullmatch(
        r"arn:aws:(?:sts::[0-9]{12}:assumed-role|iam::[0-9]{12}:user)/[\w+=,.@/-]+",
        principal,
    ):
        raise ValueError("unsupported operator principal")
    # A key's separate policy pins the exact vault, purpose and PCRs. This role
    # can never administer keys, change measurements or obtain plaintext.
    policy = {
        "Version": "2012-10-17",
        "Statement": [
            {
                "Effect": "Allow",
                "Action": ["kms:Decrypt"],
                "Resource": {
                    "Fn::Sub": "arn:aws:kms:${AWS::Region}:${AWS::AccountId}:key/*"
                },
                "Condition": {
                    "StringEquals": {"aws:ResourceTag/RunId": run},
                    "Null": {"kms:RecipientAttestation:PCR0": "false"},
                },
            }
        ],
    }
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
                    "AssumeRolePolicyDocument": {
                        "Version": "2012-10-17",
                        "Statement": [
                            {
                                "Effect": "Allow",
                                "Action": "sts:AssumeRole",
                                "Principal": {"AWS": principal},
                            }
                        ],
                    },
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
