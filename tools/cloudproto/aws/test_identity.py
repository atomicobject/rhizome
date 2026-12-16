"""Offline behavioral, security, concurrency, and fault tests for tools/cloudproto/aws/identity.py."""

from __future__ import annotations

import base64
import contextlib
import io
import json
import logging
import re
import struct
import sys
import threading
import time
import traceback
import unittest
import urllib.parse
import uuid
import zipfile
from pathlib import Path
from typing import Any
from unittest.mock import patch

import boto3
import botocore.session
from botocore.exceptions import (
    ClientError,
    ConnectTimeoutError,
    ReadTimeoutError,
    WaiterError,
)
from botocore.validate import ParamValidator

AWS_DIR = Path(__file__).resolve().parent
if str(AWS_DIR) not in sys.path:
    sys.path.insert(0, str(AWS_DIR))

import identity as idmod
from identity import (
    STACK_TEMPLATE_PATH,
    Identity,
    ProbeFailureError,
    build_authorizer_zip,
)

TEST_RUN = "rzm-0123456789ab"
TEST_BUCKET = f"{TEST_RUN}-artifacts"
TEST_ACCOUNT = "111122223333"
TEST_REGION = "us-east-1"

_BOTOCORE_SESSION = botocore.session.get_session()
_SERVICE_MODELS = {
    svc: _BOTOCORE_SESSION.get_service_model(svc)
    for svc in ("sts", "s3", "cloudformation", "verifiedpermissions", "iam", "cognito-idp", "lambda")
}


def _client_error(operation: str, code: str, message: str) -> ClientError:
    return ClientError({"Error": {"Code": code, "Message": message}}, operation)


def _validate_boto_params(service: str, op_name: str, kwargs: dict[str, Any]) -> None:
    model = _SERVICE_MODELS[service]
    op_model = model.operation_model(op_name)
    report = ParamValidator().validate(kwargs, op_model.input_shape)
    if report.has_errors():
        raise AssertionError(f"botocore parameter validation failed for {service}.{op_name}: {report.generate_report()}")


def _make_jwt(payload: dict[str, Any], header: dict[str, Any] | None = None) -> str:
    hdr = header or {"alg": "RS256", "kid": "synthetic-key-1"}
    h_b64 = base64.urlsafe_b64encode(json.dumps(hdr, separators=(",", ":")).encode()).rstrip(b"=").decode()
    p_b64 = base64.urlsafe_b64encode(json.dumps(payload, separators=(",", ":")).encode()).rstrip(b"=").decode()
    sig_b64 = base64.urlsafe_b64encode(b"synthetic-signature-bytes").rstrip(b"=").decode()
    return f"{h_b64}.{p_b64}.{sig_b64}"


def _dummy_zip_builder(always_allow: bool, architecture: str) -> bytes:
    tag = b"always" if always_allow else b"normal"
    return idmod._package_bootstrap_zip(b"stub-binary-" + tag + b"-" + architecture.encode())


_PERMIT_RE = re.compile(
    r'permit\(\s*principal == RhizomeCloud::User::"([^"]+)",\s*'
    r'action in \[RhizomeCloud::Action::"search", RhizomeCloud::Action::"read"\],\s*'
    r'resource == RhizomeCloud::Vault::"([^"]+)"\s*\);',
    re.MULTILINE,
)
_FORBID_RE = re.compile(
    r'forbid\(\s*principal == RhizomeCloud::User::"([^"]+)",\s*action,\s*resource\s*\);',
    re.MULTILINE,
)


class _FakeWaiter:
    def __init__(self, cfn: _FakeCloudFormationClient, waiter_name: str) -> None:
        self._cfn = cfn
        self._waiter_name = waiter_name

    def wait(self, *, StackName: str, WaiterConfig: dict[str, Any] | None = None) -> None:
        env = self._cfn.env
        stack = env.stacks.get(StackName)
        expected = {
            "stack_create_complete": "CREATE_COMPLETE",
            "stack_update_complete": "UPDATE_COMPLETE",
            "stack_delete_complete": "DELETE_COMPLETE",
        }[self._waiter_name]
        if (stack["StackStatus"] if stack else "DELETE_COMPLETE") != expected:
            raise WaiterError(
                name=self._waiter_name,
                reason="Waiter encountered a terminal failure state",
                last_response={"Stacks": [stack] if stack else []},
            )


class _FakeSTSClient:
    def __init__(self, env: FakeAWSEnvironment) -> None:
        self.env = env

    def get_caller_identity(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("sts", "GetCallerIdentity", kwargs)
        return {
            "UserId": "AIDATESTUSER000000001",
            "Account": self.env.account_id,
            "Arn": f"arn:aws:iam::{self.env.account_id}:user/synthetic-operator",
        }


class _FakeS3Client:
    def __init__(self, env: FakeAWSEnvironment) -> None:
        self.env = env

    def put_object(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("s3", "PutObject", kwargs)
        if kwargs.get("ExpectedBucketOwner") != self.env.account_id:
            raise _client_error("PutObject", "AccessDenied", "Bucket owner mismatch")
        self.env.s3_objects[(kwargs["Bucket"], kwargs["Key"])] = {
            "Body": kwargs["Body"],
            "Tagging": kwargs.get("Tagging", ""),
            "ContentType": kwargs.get("ContentType", ""),
        }
        return {"ETag": '"synthetic-etag"'}

    def delete_object(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("s3", "DeleteObject", kwargs)
        if kwargs.get("ExpectedBucketOwner") != self.env.account_id:
            raise _client_error("DeleteObject", "AccessDenied", "Bucket owner mismatch")
        self.env.s3_delete_calls.append((kwargs["Bucket"], kwargs["Key"]))
        self.env.s3_objects.pop((kwargs["Bucket"], kwargs["Key"]), None)
        return {}


class _FakeCloudFormationClient:
    def __init__(self, env: FakeAWSEnvironment) -> None:
        self.env = env

    def get_waiter(self, waiter_name: str) -> _FakeWaiter:
        return _FakeWaiter(self, waiter_name)

    def describe_stacks(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cloudformation", "DescribeStacks", kwargs)
        name = kwargs["StackName"]
        stack = self.env.stacks.get(name)
        if stack is None or stack["StackStatus"] == "DELETE_COMPLETE":
            raise _client_error("DescribeStacks", "ValidationError", f"Stack with id {name} does not exist")
        return {"Stacks": [stack]}

    def describe_stack_events(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cloudformation", "DescribeStackEvents", kwargs)
        return {"StackEvents": list(self.env.stack_events.get(kwargs["StackName"], []))}

    def create_stack(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cloudformation", "CreateStack", kwargs)
        name = kwargs["StackName"]
        self.env.cfn_create_calls.append(kwargs)
        existing = self.env.stacks.get(name)
        if existing is not None and existing["StackStatus"] != "DELETE_COMPLETE":
            raise _client_error("CreateStack", "AlreadyExistsException", f"Stack [{name}] already exists")

        params = {p["ParameterKey"]: p["ParameterValue"] for p in kwargs.get("Parameters", [])}
        run_id = params["RunId"]
        if self.env.fail_next_create_stack:
            self.env.fail_next_create_stack = False
            self.env.stacks[name] = {
                "StackName": name,
                "StackStatus": "ROLLBACK_COMPLETE",
                "Tags": kwargs.get("Tags", []),
                "Outputs": [],
            }
            self.env.stack_events[name] = [
                {
                    "LogicalResourceId": "PolicyStore",
                    "ResourceStatus": "CREATE_FAILED",
                    "ResourceStatusReason": "Simulated policy store quota error",
                }
            ]
            return {"StackId": f"arn:aws:cloudformation:{self.env.region}:{self.env.account_id}:stack/{name}/failed"}

        outputs = self.env.build_stack_outputs(run_id)
        self.env.stacks[name] = {
            "StackName": name,
            "StackStatus": "CREATE_COMPLETE",
            "Tags": kwargs.get("Tags", []),
            "Parameters": kwargs.get("Parameters", []),
            "Capabilities": kwargs.get("Capabilities", []),
            "Outputs": [{"OutputKey": k, "OutputValue": v} for k, v in outputs.items()],
        }
        return {"StackId": f"arn:aws:cloudformation:{self.env.region}:{self.env.account_id}:stack/{name}/ok"}

    def update_stack(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cloudformation", "UpdateStack", kwargs)
        raise _client_error("UpdateStack", "ValidationError", "No updates are to be performed.")

    def delete_stack(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cloudformation", "DeleteStack", kwargs)
        name = kwargs["StackName"]
        self.env.cfn_delete_calls.append(name)
        if name not in self.env.stacks:
            return {}
        if self.env.fail_next_delete_stack:
            self.env.fail_next_delete_stack = False
            self.env.stacks[name]["StackStatus"] = "DELETE_FAILED"
            self.env.stack_events[name] = [
                {
                    "LogicalResourceId": "PolicyStore",
                    "ResourceStatus": "DELETE_FAILED",
                    "ResourceStatusReason": "Simulated deletion protection failure",
                }
            ]
            return {}
        self.env.stacks[name]["StackStatus"] = "DELETE_COMPLETE"
        return {}


class _FakeCognitoClient:
    def __init__(self, env: FakeAWSEnvironment) -> None:
        self.env = env

    def admin_create_user(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cognito-idp", "AdminCreateUser", kwargs)
        pool_id = kwargs["UserPoolId"]
        username = kwargs["Username"]
        key = (pool_id, username)
        if key in self.env.cognito_users:
            raise _client_error("AdminCreateUser", "UsernameExistsException", "User already exists")
        sub = str(uuid.uuid4())
        user = {"Username": username, "sub": sub, "enabled": True, "password": None, "signout_count": 0}
        self.env.cognito_users[key] = user
        return {"User": {"Username": username, "Attributes": [{"Name": "sub", "Value": sub}]}}

    def admin_enable_user(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cognito-idp", "AdminEnableUser", kwargs)
        key = (kwargs["UserPoolId"], kwargs["Username"])
        self.env.cognito_users[key]["enabled"] = True
        return {}

    def admin_get_user(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cognito-idp", "AdminGetUser", kwargs)
        key = (kwargs["UserPoolId"], kwargs["Username"])
        user = self.env.cognito_users[key]
        return {
            "Username": user["Username"],
            "Enabled": user["enabled"],
            "UserAttributes": [{"Name": "sub", "Value": user["sub"]}],
        }

    def admin_set_user_password(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cognito-idp", "AdminSetUserPassword", kwargs)
        password = kwargs["Password"]
        if (
            len(password) < 16
            or not any(c.isupper() for c in password)
            or not any(c.islower() for c in password)
            or not any(c.isdigit() for c in password)
            or not any(not c.isalnum() for c in password)
        ):
            raise _client_error("AdminSetUserPassword", "InvalidPasswordException", "Password does not conform to policy")
        self.env.recorded_secrets.add(password)
        key = (kwargs["UserPoolId"], kwargs["Username"])
        self.env.cognito_users[key]["password"] = password
        return {}

    def admin_initiate_auth(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cognito-idp", "AdminInitiateAuth", kwargs)
        pool_id = kwargs["UserPoolId"]
        client_id = kwargs["ClientId"]
        params = kwargs["AuthParameters"]
        username = params["USERNAME"]
        password = params["PASSWORD"]
        self.env.recorded_secrets.add(password)
        user = self.env.cognito_users[(pool_id, username)]
        if not user["enabled"] or user["password"] != password:
            raise _client_error("AdminInitiateAuth", "NotAuthorizedException", "Incorrect username or password")
        token_claims = {
            "sub": user["sub"],
            "iss": f"https://cognito-idp.{self.env.region}.amazonaws.com/{pool_id}",
            "client_id": client_id,
            "token_use": "access",
            "username": username,
            "exp": int(time.time()) + 7200,
        }
        if self.env.token_claims_hook is not None:
            token_claims = self.env.token_claims_hook(username, token_claims)
        access_token = _make_jwt(token_claims)
        self.env.recorded_secrets.add(access_token)
        return {"AuthenticationResult": {"AccessToken": access_token, "TokenType": "Bearer", "ExpiresIn": 7200}}

    def admin_disable_user(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cognito-idp", "AdminDisableUser", kwargs)
        key = (kwargs["UserPoolId"], kwargs["Username"])
        self.env.cognito_users[key]["enabled"] = False
        return {}

    def admin_user_global_sign_out(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("cognito-idp", "AdminUserGlobalSignOut", kwargs)
        key = (kwargs["UserPoolId"], kwargs["Username"])
        self.env.cognito_users[key]["signout_count"] += 1
        return {}


class _FakeAVPClient:
    def __init__(self, env: FakeAWSEnvironment) -> None:
        self.env = env

    def tag_resource(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("verifiedpermissions", "TagResource", kwargs)
        self.env.avp_tags[kwargs["resourceArn"]] = dict(kwargs["tags"])
        return {}

    def list_policies(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("verifiedpermissions", "ListPolicies", kwargs)
        store_id = kwargs["policyStoreId"]
        items = [
            {"policyStoreId": store_id, "policyId": pid, "policyType": "STATIC"}
            for pid in list(self.env.avp_policies.get(store_id, {}))
        ]
        return {"policies": items}

    def create_policy(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("verifiedpermissions", "CreatePolicy", kwargs)
        store_id = kwargs["policyStoreId"]
        statement = kwargs["definition"]["static"]["statement"]
        if not (_PERMIT_RE.fullmatch(statement.strip()) or _FORBID_RE.fullmatch(statement.strip())):
            raise _client_error("CreatePolicy", "ValidationException", "Invalid Cedar policy syntax")
        policy_id = f"pol-{uuid.uuid4().hex[:12]}"
        self.env.avp_policies.setdefault(store_id, {})[policy_id] = statement.strip()
        return {"policyStoreId": store_id, "policyId": policy_id, "policyType": "STATIC"}

    def delete_policy(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("verifiedpermissions", "DeletePolicy", kwargs)
        store_id = kwargs["policyStoreId"]
        policy_id = kwargs["policyId"]
        if policy_id not in self.env.avp_policies.get(store_id, {}):
            raise _client_error("DeletePolicy", "ResourceNotFoundException", "Policy not found")
        del self.env.avp_policies[store_id][policy_id]
        return {}

    def is_authorized_with_token(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("verifiedpermissions", "IsAuthorizedWithToken", kwargs)
        self.env.avp_token_calls.append(dict(kwargs))
        if self.env.avp_token_hook is not None:
            override = self.env.avp_token_hook(kwargs)
            if override is not None:
                return override

        store_id = kwargs["policyStoreId"]
        token = kwargs["accessToken"]
        claims = idmod._decode_jwt_claims(token)
        if claims.get("token_use") != "access" or claims.get("exp", 0) <= time.time():
            raise _client_error("IsAuthorizedWithToken", "ValidationException", "Invalid or expired access token")
        iss = str(claims.get("iss", ""))
        pool_id = iss.rsplit("/", 1)[-1]
        sub = str(claims.get("sub", ""))
        principal_id = f"{pool_id}|{sub}"
        action_id = kwargs["action"]["actionId"]
        vault_id = kwargs["resource"]["entityId"]

        decision, determining = self.env.evaluate_cedar(store_id, principal_id, action_id, vault_id)
        return {
            "decision": decision,
            "determiningPolicies": [{"policyId": pid} for pid in determining],
            "errors": [],
            "principal": {"entityType": "RhizomeCloud::User", "entityId": principal_id},
        }


class _FakeLambdaClient:
    def __init__(self, env: FakeAWSEnvironment) -> None:
        self.env = env

    def invoke(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("lambda", "Invoke", kwargs)
        fn_name = kwargs["FunctionName"]
        raw_payload = kwargs["Payload"]
        if isinstance(raw_payload, bytes):
            payload_bytes = raw_payload
        else:
            payload_bytes = bytes(raw_payload)
        self.env.lambda_invocations.append((fn_name, payload_bytes))

        if self.env.lambda_invoke_hook is not None:
            override = self.env.lambda_invoke_hook(fn_name, payload_bytes)
            if override is not None:
                return override

        req = json.loads(payload_bytes.decode("utf-8"))
        if set(req.keys()) != {"principal", "action", "resource", "correlation_id"}:
            return {
                "StatusCode": 200,
                "FunctionError": "Unhandled",
                "Payload": io.BytesIO(b'{"errorMessage":"invalid authorization request"}'),
            }

        if fn_name.endswith("-authorizer-always-allow"):
            allow = True
        else:
            store_id = self.env.policy_store_id
            decision, determining = self.env.evaluate_cedar(
                store_id,
                req["principal"],
                req["action"],
                req["resource"],
            )
            allow = decision == "ALLOW" and len(determining) > 0

        reply = json.dumps(
            {
                "principal": req["principal"],
                "action": req["action"],
                "resource": req["resource"],
                "correlation_id": req["correlation_id"],
                "allow": allow,
            },
            separators=(",", ":"),
        ).encode("utf-8")
        return {"StatusCode": 200, "Payload": io.BytesIO(reply)}


class _FakeIAMClient:
    def __init__(self, env: FakeAWSEnvironment) -> None:
        self.env = env

    def tag_policy(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("iam", "TagPolicy", kwargs)
        self.env.iam_policy_tags[kwargs["PolicyArn"]] = list(kwargs["Tags"])
        return {}

    def get_role(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("iam", "GetRole", kwargs)
        trust = self.env.iam_trust_override or {
            "Version": "2012-10-17",
            "Statement": [
                {
                    "Sid": "AllowLambdaServiceFromAccount",
                    "Effect": "Allow",
                    "Principal": {"Service": "lambda.amazonaws.com"},
                    "Action": "sts:AssumeRole",
                    "Condition": {"StringEquals": {"aws:SourceAccount": self.env.account_id}},
                }
            ],
        }
        role: dict[str, Any] = {
            "RoleName": kwargs["RoleName"],
            "Arn": f"arn:aws:iam::{self.env.account_id}:role/{kwargs['RoleName']}",
            "AssumeRolePolicyDocument": urllib.parse.quote(json.dumps(trust)),
        }
        if not self.env.iam_omit_boundary:
            role["PermissionsBoundary"] = {
                "PermissionsBoundaryType": "Policy",
                "PermissionsBoundaryArn": self.env.boundary_arn,
            }
        return {"Role": role}

    def simulate_principal_policy(self, **kwargs: Any) -> dict[str, Any]:
        _validate_boto_params("iam", "SimulatePrincipalPolicy", kwargs)
        actions = list(kwargs["ActionNames"])
        resources = list(kwargs.get("ResourceArns") or ["*"])
        pairs = [(a, r) for a in actions for r in resources]
        start = int(kwargs["Marker"]) if kwargs.get("Marker") else 0
        page_size = self.env.iam_page_size or len(pairs) or 1
        chunk = pairs[start : start + page_size]

        eval_results = []
        for action, resource in chunk:
            if (action, resource) in self.env.iam_decision_overrides:
                decision = self.env.iam_decision_overrides[(action, resource)]
            elif action in self.env.iam_allowed_actions_override or action == "verifiedpermissions:IsAuthorized" and resource == self.env.policy_store_arn:
                decision = "allowed"
            else:
                decision = "implicitDeny"
            eval_results.append(
                {
                    "EvalActionName": action,
                    "EvalResourceName": resource,
                    "EvalDecision": decision,
                }
            )
        next_idx = start + len(chunk)
        resp: dict[str, Any] = {"EvaluationResults": eval_results, "IsTruncated": next_idx < len(pairs)}
        if resp["IsTruncated"]:
            resp["Marker"] = str(next_idx)
        return resp


class FakeAWSEnvironment:
    def __init__(self, *, run: str = TEST_RUN, account_id: str = TEST_ACCOUNT, region: str = TEST_REGION) -> None:
        self.run = run
        self.account_id = account_id
        self.region = region
        self.user_pool_id = f"{region}_SynthPool1"
        self.policy_store_id = "PS1234567890abcdef"
        self.policy_store_arn = f"arn:aws:verifiedpermissions::{account_id}:policy-store/{self.policy_store_id}"
        self.boundary_arn = f"arn:aws:iam::{account_id}:policy/{run}-authorizer-boundary"

        self.s3_objects: dict[tuple[str, str], dict[str, Any]] = {}
        self.s3_delete_calls: list[tuple[str, str]] = []
        self.stacks: dict[str, dict[str, Any]] = {}
        self.stack_events: dict[str, list[dict[str, Any]]] = {}
        self.cfn_create_calls: list[dict[str, Any]] = []
        self.cfn_delete_calls: list[str] = []
        self.cognito_users: dict[tuple[str, str], dict[str, Any]] = {}
        self.avp_policies: dict[str, dict[str, str]] = {}
        self.avp_tags: dict[str, dict[str, str]] = {}
        self.iam_policy_tags: dict[str, list[dict[str, str]]] = {}
        self.lambda_invocations: list[tuple[str, bytes]] = []
        self.avp_token_calls: list[dict[str, Any]] = []
        self.recorded_secrets: set[str] = set()

        self.fail_next_create_stack = False
        self.fail_next_delete_stack = False
        self.token_claims_hook: Any = None
        self.lambda_invoke_hook: Any = None
        self.avp_token_hook: Any = None
        self.iam_omit_boundary = False
        self.iam_trust_override: dict[str, Any] | None = None
        self.iam_decision_overrides: dict[tuple[str, str], str] = {}
        self.iam_allowed_actions_override: set[str] = set()
        self.iam_page_size: int | None = None

        self._clients = {
            "sts": _FakeSTSClient(self),
            "s3": _FakeS3Client(self),
            "cloudformation": _FakeCloudFormationClient(self),
            "cognito-idp": _FakeCognitoClient(self),
            "verifiedpermissions": _FakeAVPClient(self),
            "lambda": _FakeLambdaClient(self),
            "iam": _FakeIAMClient(self),
        }

    def build_stack_outputs(self, run_id: str) -> dict[str, str]:
        return {
            "RunId": run_id,
            "UserPoolId": self.user_pool_id,
            "UserPoolArn": f"arn:aws:cognito-idp:{self.region}:{self.account_id}:userpool/{self.user_pool_id}",
            "UserPoolClientId": "syntheticclientid123456",
            "PolicyStoreId": self.policy_store_id,
            "PolicyStoreArn": self.policy_store_arn,
            "IdentitySourceId": "IDS1234567890abcdef",
            "AuthorizerFunctionName": f"{run_id}-authorizer",
            "AuthorizerFunctionArn": f"arn:aws:lambda:{self.region}:{self.account_id}:function:{run_id}-authorizer",
            "AlwaysAllowFunctionName": f"{run_id}-authorizer-always-allow",
            "AlwaysAllowFunctionArn": f"arn:aws:lambda:{self.region}:{self.account_id}:function:{run_id}-authorizer-always-allow",
            "AuthorizerRoleName": f"{run_id}-authorizer-role",
            "AuthorizerRoleArn": f"arn:aws:iam::{self.account_id}:role/{run_id}-authorizer-role",
            "AuthorizerBoundaryArn": self.boundary_arn,
            "AuthorizerLogGroupName": f"{run_id}-authorizer-logs",
            "AlwaysAllowLogGroupName": f"{run_id}-authorizer-always-allow-logs",
        }

    def evaluate_cedar(self, store_id: str, principal_id: str, action_id: str, vault_id: str) -> tuple[str, list[str]]:
        if action_id not in ("search", "read"):
            return "DENY", []
        forbids: list[str] = []
        permits: list[str] = []
        for pid, stmt in self.env_policies(store_id).items():
            f_match = _FORBID_RE.fullmatch(stmt)
            if f_match and f_match.group(1) == principal_id:
                forbids.append(pid)
                continue
            p_match = _PERMIT_RE.fullmatch(stmt)
            if p_match and p_match.group(1) == principal_id and p_match.group(2) == vault_id:
                permits.append(pid)
        if forbids:
            return "DENY", forbids
        if permits:
            return "ALLOW", permits
        return "DENY", []

    def env_policies(self, store_id: str) -> dict[str, str]:
        return self.avp_policies.get(store_id, {})

    def session(self) -> boto3.Session:
        env = self

        class _OfflineSession(boto3.Session):
            def client(self, service_name: str, *args: Any, **kwargs: Any) -> Any:
                return env._clients[service_name]

        return _OfflineSession(
            region_name=self.region,
            aws_access_key_id="offline-testing-key",
            aws_secret_access_key="offline-testing-secret",
        )


def _new_identity(
    env: FakeAWSEnvironment,
    *,
    run: str = TEST_RUN,
    bucket: str = TEST_BUCKET,
    revocation_verify_max_attempts: int = 5,
    revocation_verify_delay_seconds: float = 0.0,
    revocation_verify_timeout_seconds: float = 5.0,
) -> Identity:
    return Identity(
        env.session(),
        run,
        bucket,
        authorizer_zip_builder=_dummy_zip_builder,
        waiter_delay=0,
        waiter_max_attempts=2,
        revocation_verify_max_attempts=revocation_verify_max_attempts,
        revocation_verify_delay_seconds=revocation_verify_delay_seconds,
        revocation_verify_timeout_seconds=revocation_verify_timeout_seconds,
    )


class TestIdentityLifecycleAndPermissions(unittest.TestCase):
    def test_constructor_validation_makes_no_aws_calls(self) -> None:
        env = FakeAWSEnvironment()
        session = env.session()

        for bad_run in ("", "rzm-123", "rzm-0123456789AB", "other-0123456789ab", "rzm-0123456789abc"):
            with self.assertRaises(ValueError):
                Identity(session, bad_run, f"{bad_run}-bucket")

        for bad_bucket in ("shared-bucket", "rzm-ffffffffffff-bucket", f"{TEST_RUN}..bad", "UPPER"):
            with self.assertRaises(ValueError):
                Identity(session, TEST_RUN, bad_bucket)

        with self.assertRaises(ValueError):
            Identity(None, TEST_RUN, TEST_BUCKET)  # type: ignore[arg-type]

        with self.assertRaises(ValueError):
            Identity(session, TEST_RUN, TEST_BUCKET, architecture="mips")

        for bad_attempts in (0, -1, True):
            with self.assertRaises(ValueError):
                Identity(session, TEST_RUN, TEST_BUCKET, revocation_verify_max_attempts=bad_attempts)  # type: ignore[arg-type]

        for bad_delay in (-0.1, float("nan"), float("inf"), True):
            with self.assertRaises(ValueError):
                Identity(session, TEST_RUN, TEST_BUCKET, revocation_verify_delay_seconds=bad_delay)  # type: ignore[arg-type]

        for bad_timeout in (0.0, -1.0, float("nan"), float("inf"), False):
            with self.assertRaises(ValueError):
                Identity(session, TEST_RUN, TEST_BUCKET, revocation_verify_timeout_seconds=bad_timeout)  # type: ignore[arg-type]

        default_ident = Identity(session, TEST_RUN, TEST_BUCKET)
        self.assertEqual(default_ident.stack_name, f"{TEST_RUN}-identity")

        ident = _new_identity(env)
        self.assertEqual(ident.stack_name, f"{TEST_RUN}-identity")
        self.assertEqual(ident.outputs, {})
        self.assertEqual(env.cfn_create_calls, [])
        self.assertEqual(env.s3_objects, {})

    def test_create_validates_vaults(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)

        with self.assertRaises(TypeError):
            ident.create("v0")  # type: ignore[arg-type]
        for bad_vaults in ([], ["only-one"], ["dup", "dup"], ["ok", "bad space"]):
            with self.assertRaises(ValueError):
                ident.create(bad_vaults)  # type: ignore[arg-type]

    def test_full_matrix_shared_vault_tags_and_clean_close(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        outputs = ident.create(["vault-0", "vault-1", "vault-2"])

        self.assertEqual(outputs["RunId"], TEST_RUN)
        self.assertEqual(outputs["AuthorizerFunctionName"], f"{TEST_RUN}-authorizer")
        self.assertEqual(outputs["AlwaysAllowFunctionName"], f"{TEST_RUN}-authorizer-always-allow")
        self.assertEqual(len(env.cfn_create_calls), 1)
        self.assertEqual(env.cfn_create_calls[0]["StackName"], f"{TEST_RUN}-identity")
        self.assertEqual(env.cfn_create_calls[0]["Capabilities"], ["CAPABILITY_NAMED_IAM"])
        self.assertEqual(env.cfn_create_calls[0]["Tags"], [{"Key": "RunId", "Value": TEST_RUN}])

        self.assertEqual(env.s3_objects[(TEST_BUCKET, ident.normal_zip_key)]["Tagging"], f"RunId={TEST_RUN}")
        self.assertEqual(env.s3_objects[(TEST_BUCKET, ident.always_allow_zip_key)]["Tagging"], f"RunId={TEST_RUN}")
        self.assertEqual(env.avp_tags[outputs["PolicyStoreArn"]], {"RunId": TEST_RUN})
        self.assertEqual(env.iam_policy_tags[outputs["AuthorizerBoundaryArn"]], [{"Key": "RunId", "Value": TEST_RUN}])

        for vault in ("vault-0", "vault-1", "vault-2"):
            for op in ("search", "read"):
                ident.authorize("u1", vault, op)

        for op in ("search", "read"):
            ident.authorize("u2", "vault-0", op)
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-1", op)
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-2", op)

            ident.authorize("u3", "vault-1", op)
            with self.assertRaises(PermissionError):
                ident.authorize("u3", "vault-0", op)
            with self.assertRaises(PermissionError):
                ident.authorize("u3", "vault-2", op)

        with self.assertRaises(PermissionError):
            ident.authorize("u1", "vault-0", "write")
        with self.assertRaises(PermissionError):
            ident.authorize("u4", "vault-0", "read")
        with self.assertRaises(PermissionError):
            ident.authorize("u1", "vault-missing", "search")

        self.assertGreater(len(env.lambda_invocations), 0)
        for _, payload_bytes in env.lambda_invocations:
            parsed = json.loads(payload_bytes.decode("utf-8"))
            self.assertEqual(set(parsed.keys()), {"principal", "action", "resource", "correlation_id"})
            self.assertNotIn(".", parsed["principal"])

        ident.close()
        self.assertEqual(env.cfn_delete_calls, [f"{TEST_RUN}-identity"])
        self.assertEqual(env.s3_objects, {})
        with self.assertRaises(PermissionError):
            ident.authorize("u1", "vault-0", "read")

        ident.close()
        self.assertEqual(env.s3_objects, {})


class TestRevocationAndInFlightFencing(unittest.TestCase):
    def test_revoke_blocks_unexpired_jwt_and_preserves_shared_vault_peer(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        outputs = ident.create(["vault-shared", "vault-other"])

        ident.authorize("u1", "vault-shared", "read")
        ident.authorize("u2", "vault-shared", "read")

        u2_binding = ident._subjects["u2"]
        u2_unexpired_token = u2_binding.access_token
        u2_principal = u2_binding.principal_id
        self.assertTrue(u2_unexpired_token)

        lambda_before = len(env.lambda_invocations)
        avp_before = len(env.avp_token_calls)

        ident.revoke("u2")

        # Verify revoke() itself proved explicit remote denial on BOTH normal Go Lambda and AVP IsAuthorizedWithToken.
        revoke_lambdas = env.lambda_invocations[lambda_before:]
        self.assertEqual(len(revoke_lambdas), 1)
        fn_name, raw_payload = revoke_lambdas[0]
        self.assertEqual(fn_name, outputs["AuthorizerFunctionName"])
        payload = json.loads(raw_payload.decode("utf-8"))
        self.assertEqual(set(payload.keys()), {"principal", "action", "resource", "correlation_id"})
        self.assertEqual(payload["principal"], u2_principal)
        self.assertEqual(payload["action"], "read")
        self.assertEqual(payload["resource"], "vault-shared")
        self.assertNotIn(u2_unexpired_token, raw_payload.decode("utf-8"))

        revoke_avp_calls = env.avp_token_calls[avp_before:]
        self.assertEqual(len(revoke_avp_calls), 1)
        self.assertEqual(revoke_avp_calls[0]["policyStoreId"], outputs["PolicyStoreId"])
        self.assertEqual(revoke_avp_calls[0]["accessToken"], u2_unexpired_token)
        self.assertEqual(revoke_avp_calls[0]["action"], {"actionType": "RhizomeCloud::Action", "actionId": "read"})
        self.assertEqual(
            revoke_avp_calls[0]["resource"],
            {"entityType": "RhizomeCloud::Vault", "entityId": "vault-shared"},
        )

        # Retained token is wiped after proof succeeds.
        self.assertEqual(u2_binding.access_token, "")
        self.assertEqual(u2_binding.revocation_token, "")
        self.assertTrue(u2_binding.remote_denial_verified)

        with self.assertRaises(PermissionError):
            ident.authorize("u2", "vault-shared", "read")
        with self.assertRaises(PermissionError):
            ident.authorize("u2", "vault-shared", "search")

        avp_resp = env._clients["verifiedpermissions"].is_authorized_with_token(
            policyStoreId=outputs["PolicyStoreId"],
            accessToken=u2_unexpired_token,
            action={"actionType": "RhizomeCloud::Action", "actionId": "read"},
            resource={"entityType": "RhizomeCloud::Vault", "entityId": "vault-shared"},
        )
        self.assertEqual(avp_resp["decision"], "DENY")
        self.assertEqual(avp_resp["determiningPolicies"], [{"policyId": u2_binding.forbid_policy_id}])

        u2_user = env.cognito_users[(outputs["UserPoolId"], f"{TEST_RUN}-u2")]
        self.assertFalse(u2_user["enabled"])
        self.assertGreaterEqual(u2_user["signout_count"], 1)

        ident.authorize("u1", "vault-shared", "search")
        ident.authorize("u1", "vault-shared", "read")

        policy_count_before = len(env.avp_policies[outputs["PolicyStoreId"]])
        ident.revoke("u2")
        self.assertEqual(len(env.avp_policies[outputs["PolicyStoreId"]]), policy_count_before)

    def test_inflight_revocation_during_lambda_fails_closed(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        ident.create(["vault-0", "vault-1"])

        entered_lambda = threading.Event()
        release_lambda = threading.Event()
        worker_avp_called = threading.Event()
        worker_thread_id: list[int] = []

        def lambda_hook(_fn: str, payload: bytes) -> dict[str, Any] | None:
            if worker_thread_id and threading.get_ident() == worker_thread_id[0]:
                entered_lambda.set()
                release_lambda.wait(timeout=5)
                req = json.loads(payload.decode("utf-8"))
                req["allow"] = True
                return {"StatusCode": 200, "Payload": io.BytesIO(json.dumps(req).encode("utf-8"))}
            return None

        def avp_hook(_kwargs: dict[str, Any]) -> None:
            if worker_thread_id and threading.get_ident() == worker_thread_id[0]:
                worker_avp_called.set()

        env.lambda_invoke_hook = lambda_hook
        env.avp_token_hook = avp_hook

        result: list[BaseException | None] = []

        def worker() -> None:
            worker_thread_id.append(threading.get_ident())
            try:
                ident.authorize("u2", "vault-0", "read")
                result.append(None)
            except PermissionError as exc:
                result.append(exc)

        t = threading.Thread(target=worker)
        t.start()
        self.assertTrue(entered_lambda.wait(timeout=5))

        ident.revoke("u2")
        release_lambda.set()
        t.join(timeout=5)

        self.assertEqual(len(result), 1)
        self.assertIsInstance(result[0], PermissionError)
        self.assertFalse(worker_avp_called.is_set())

    def test_inflight_revocation_during_avp_token_check_fails_closed(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        ident.create(["vault-0", "vault-1"])

        entered_avp = threading.Event()
        release_avp = threading.Event()
        u2_principal = ident._subjects["u2"].principal_id
        worker_thread_id: list[int] = []

        def avp_hook(_kwargs: dict[str, Any]) -> dict[str, Any] | None:
            if worker_thread_id and threading.get_ident() == worker_thread_id[0]:
                entered_avp.set()
                release_avp.wait(timeout=5)
                return {
                    "decision": "ALLOW",
                    "determiningPolicies": [{"policyId": "stale-pol"}],
                    "errors": [],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": u2_principal},
                }
            return None

        env.avp_token_hook = avp_hook

        result: list[BaseException | None] = []

        def worker() -> None:
            worker_thread_id.append(threading.get_ident())
            try:
                ident.authorize("u2", "vault-0", "read")
                result.append(None)
            except PermissionError as exc:
                result.append(exc)

        t = threading.Thread(target=worker)
        t.start()
        self.assertTrue(entered_avp.wait(timeout=5))

        ident.revoke("u2")
        release_avp.set()
        t.join(timeout=5)

        self.assertEqual(len(result), 1)
        self.assertIsInstance(result[0], PermissionError)

    def test_revoke_converges_across_bounded_retries_for_lambda_and_avp(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(
            env,
            revocation_verify_max_attempts=6,
            revocation_verify_delay_seconds=0.25,
            revocation_verify_timeout_seconds=10.0,
        )
        ident.create(["vault-shared", "vault-other"])
        u2_principal = ident._subjects["u2"].principal_id

        lambda_calls = {"count": 0}
        avp_calls = {"count": 0}
        fenced_before_first_remote_probe: list[bool] = []

        def flaky_lambda(_fn: str, payload: bytes) -> dict[str, Any] | None:
            lambda_calls["count"] += 1
            if lambda_calls["count"] == 1:
                # Confirm the immediate local fence is active before the first remote proof call.
                try:
                    ident.authorize("u2", "vault-shared", "read")
                    fenced_before_first_remote_probe.append(False)
                except PermissionError:
                    fenced_before_first_remote_probe.append(True)
            if lambda_calls["count"] <= 2:
                req = json.loads(payload.decode("utf-8"))
                req["allow"] = True
                return {"StatusCode": 200, "Payload": io.BytesIO(json.dumps(req).encode("utf-8"))}
            return None

        def flaky_avp(_kwargs: dict[str, Any]) -> dict[str, Any] | None:
            avp_calls["count"] += 1
            if avp_calls["count"] == 1:
                return {
                    "decision": "ALLOW",
                    "determiningPolicies": [{"policyId": "stale-permit"}],
                    "errors": [],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": u2_principal},
                }
            if avp_calls["count"] == 2:
                # Default/implicit DENY before forbid policy propagates.
                return {
                    "decision": "DENY",
                    "determiningPolicies": [],
                    "errors": [],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": u2_principal},
                }
            return None

        env.lambda_invoke_hook = flaky_lambda
        env.avp_token_hook = flaky_avp

        with patch("identity.time.sleep") as sleep_mock:
            ident.revoke("u2")

        self.assertEqual(fenced_before_first_remote_probe, [True])
        self.assertEqual(lambda_calls["count"], 5)
        self.assertEqual(avp_calls["count"], 3)
        self.assertEqual(sleep_mock.call_count, 4)
        for call in sleep_mock.call_args_list:
            self.assertAlmostEqual(call.args[0], 0.25)
        self.assertTrue(ident._subjects["u2"].remote_denial_verified)
        self.assertEqual(ident._subjects["u2"].revocation_token, "")

    def test_revoke_fails_after_bounded_retries_and_recovers_while_preserving_local_fence(self) -> None:
        with self.subTest("normal Lambda persistently allows"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env, revocation_verify_max_attempts=3)
            outputs = ident.create(["vault-0", "vault-1"])
            env.lambda_invoke_hook = lambda _fn, p: {
                "StatusCode": 200,
                "Payload": io.BytesIO(json.dumps({**json.loads(p), "allow": True}).encode()),
            }

            with self.assertRaisesRegex(RuntimeError, "authorizer Lambda continued to allow"):
                ident.revoke("u2")

            self.assertEqual(len(env.lambda_invocations), 3)
            self.assertEqual(len(env.avp_token_calls), 0)
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")
            self.assertTrue(ident._subjects["u2"].revocation_token)
            self.assertFalse(ident._subjects["u2"].remote_denial_verified)

            # Clearing the fault allows a retry of revoke() to succeed without duplicate forbid policies.
            env.lambda_invoke_hook = None
            ident.revoke("u2")
            forbid_count = sum(
                1 for stmt in env.avp_policies[outputs["PolicyStoreId"]].values() if stmt.startswith("forbid(")
            )
            self.assertEqual(forbid_count, 1)
            self.assertTrue(ident._subjects["u2"].remote_denial_verified)
            self.assertEqual(ident._subjects["u2"].revocation_token, "")

        with self.subTest("AVP persistently allows"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env, revocation_verify_max_attempts=3)
            ident.create(["vault-0", "vault-1"])
            u2_principal = ident._subjects["u2"].principal_id
            env.avp_token_hook = lambda _kw: {
                "decision": "ALLOW",
                "determiningPolicies": [{"policyId": "stale-permit"}],
                "errors": [],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": u2_principal},
            }

            with self.assertRaisesRegex(RuntimeError, "Verified Permissions continued to allow"):
                ident.revoke("u2")

            self.assertEqual(len(env.lambda_invocations), 3)
            self.assertEqual(len(env.avp_token_calls), 3)
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

            env.avp_token_hook = None
            ident.revoke("u2")
            self.assertTrue(ident._subjects["u2"].remote_denial_verified)

        with self.subTest("AVP implicit deny without forbid policy"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env, revocation_verify_max_attempts=3)
            ident.create(["vault-0", "vault-1"])
            u2_principal = ident._subjects["u2"].principal_id
            env.avp_token_hook = lambda _kw: {
                "decision": "DENY",
                "determiningPolicies": [],
                "errors": [],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": u2_principal},
            }

            with self.assertRaisesRegex(RuntimeError, "did not cite revoke forbid policy"):
                ident.revoke("u2")
            self.assertEqual(len(env.avp_token_calls), 3)
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

        with self.subTest("AVP deny cites unrelated policy id"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env, revocation_verify_max_attempts=2)
            ident.create(["vault-0", "vault-1"])
            u2_principal = ident._subjects["u2"].principal_id
            env.avp_token_hook = lambda _kw: {
                "decision": "DENY",
                "determiningPolicies": [{"policyId": "pol-unrelated"}],
                "errors": [],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": u2_principal},
            }

            with self.assertRaisesRegex(RuntimeError, "did not cite revoke forbid policy"):
                ident.revoke("u2")
            self.assertEqual(len(env.avp_token_calls), 2)

        with self.subTest("convergence deadline exceeded before max_attempts"):
            env = FakeAWSEnvironment()
            ident = _new_identity(
                env,
                revocation_verify_max_attempts=10,
                revocation_verify_delay_seconds=0.5,
                revocation_verify_timeout_seconds=1.0,
            )
            ident.create(["vault-0", "vault-1"])
            env.lambda_invoke_hook = lambda _fn, p: {
                "StatusCode": 200,
                "Payload": io.BytesIO(json.dumps({**json.loads(p), "allow": True}).encode()),
            }

            monotonic_values = iter([100.0, 100.4, 101.2])
            with (
                patch("identity.time.monotonic", side_effect=lambda: next(monotonic_values)),
                patch("identity.time.sleep") as sleep_mock,
                self.assertRaisesRegex(RuntimeError, "before convergence deadline"),
            ):
                ident.revoke("u2")

            self.assertEqual(len(env.lambda_invocations), 2)
            self.assertEqual(sleep_mock.call_count, 1)

    def test_revoke_fails_immediately_on_expired_token_error_timeout_and_indeterminate(self) -> None:
        with self.subTest("retained token already expired before revoke"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env, revocation_verify_max_attempts=5)
            outputs = ident.create(["vault-0", "vault-1"])
            u2 = ident._subjects["u2"]
            u2.access_token = _make_jwt(
                {
                    "sub": u2.cognito_sub,
                    "iss": f"https://cognito-idp.{TEST_REGION}.amazonaws.com/{env.user_pool_id}",
                    "client_id": outputs["UserPoolClientId"],
                    "token_use": "access",
                    "username": u2.username,
                    "exp": int(time.time()) - 5,
                }
            )

            with self.assertRaisesRegex(RuntimeError, "access token expired"):
                ident.revoke("u2")

            self.assertEqual(len(env.lambda_invocations), 0)
            self.assertEqual(len(env.avp_token_calls), 0)
            # Local fence and remote policy/Cognito revocation still took effect.
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")
            self.assertIsNotNone(u2.forbid_policy_id)
            self.assertEqual(u2.policy_ids, [])
            self.assertFalse(env.cognito_users[(outputs["UserPoolId"], u2.username)]["enabled"])

        with self.subTest("retained token expires mid-convergence retry"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env, revocation_verify_max_attempts=5)
            outputs = ident.create(["vault-0", "vault-1"])
            u2 = ident._subjects["u2"]
            exp_ts = 2_000_000_000
            u2.access_token = _make_jwt(
                {
                    "sub": u2.cognito_sub,
                    "iss": f"https://cognito-idp.{TEST_REGION}.amazonaws.com/{env.user_pool_id}",
                    "client_id": outputs["UserPoolClientId"],
                    "token_use": "access",
                    "username": u2.username,
                    "exp": exp_ts,
                }
            )
            clock = {"now": float(exp_ts - 1)}

            def allow_once_then_expire(_fn: str, payload: bytes) -> dict[str, Any]:
                clock["now"] = float(exp_ts + 1)
                return {
                    "StatusCode": 200,
                    "Payload": io.BytesIO(json.dumps({**json.loads(payload), "allow": True}).encode()),
                }

            env.lambda_invoke_hook = allow_once_then_expire
            with (
                patch("identity.time.time", side_effect=lambda: clock["now"]),
                self.assertRaisesRegex(RuntimeError, "access token expired"),
            ):
                ident.revoke("u2")
            self.assertEqual(len(env.lambda_invocations), 1)
            self.assertEqual(len(env.avp_token_calls), 0)

        with self.subTest("retained token is ID token instead of access token"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env, revocation_verify_max_attempts=5)
            outputs = ident.create(["vault-0", "vault-1"])
            u2 = ident._subjects["u2"]
            u2.access_token = _make_jwt(
                {
                    "sub": u2.cognito_sub,
                    "iss": f"https://cognito-idp.{TEST_REGION}.amazonaws.com/{env.user_pool_id}",
                    "client_id": outputs["UserPoolClientId"],
                    "token_use": "id",
                    "username": u2.username,
                    "exp": int(time.time()) + 7200,
                }
            )
            with self.assertRaisesRegex(RuntimeError, "not a Cognito access token"):
                ident.revoke("u2")
            self.assertEqual(len(env.lambda_invocations), 0)

        lambda_faults: list[tuple[str, Any, str]] = [
            (
                "lambda read timeout",
                lambda _fn, _p: (_ for _ in ()).throw(
                    ReadTimeoutError(endpoint_url="https://lambda.us-east-1.amazonaws.com")
                ),
                "timed out",
            ),
            (
                "lambda connect timeout",
                lambda _fn, _p: (_ for _ in ()).throw(
                    ConnectTimeoutError(endpoint_url="https://lambda.us-east-1.amazonaws.com")
                ),
                "timed out",
            ),
            (
                "lambda client error",
                lambda _fn, _p: (_ for _ in ()).throw(_client_error("Invoke", "ServiceException", "throttle")),
                "invocation failed",
            ),
            (
                "lambda function error",
                lambda _fn, _p: {"StatusCode": 200, "FunctionError": "Unhandled", "Payload": io.BytesIO(b"{}")},
                "function error",
            ),
            (
                "lambda HTTP 500",
                lambda _fn, _p: {"StatusCode": 500, "Payload": io.BytesIO(b"{}")},
                "function error",
            ),
            (
                "lambda malformed JSON",
                lambda _fn, _p: {"StatusCode": 200, "Payload": io.BytesIO(b"not-json")},
                "malformed",
            ),
            (
                "lambda non-boolean allow",
                lambda _fn, p: {
                    "StatusCode": 200,
                    "Payload": io.BytesIO(json.dumps({**json.loads(p), "allow": "false"}).encode()),
                },
                "boolean",
            ),
            (
                "lambda correlation mismatch",
                lambda _fn, p: {
                    "StatusCode": 200,
                    "Payload": io.BytesIO(json.dumps({**json.loads(p), "correlation_id": "wrong", "allow": False}).encode()),
                },
                "correlation mismatch",
            ),
        ]
        for label, hook, expected_msg in lambda_faults:
            with self.subTest(label):
                env = FakeAWSEnvironment()
                ident = _new_identity(env, revocation_verify_max_attempts=5)
                ident.create(["vault-0", "vault-1"])
                env.lambda_invoke_hook = hook
                with self.assertRaisesRegex(RuntimeError, expected_msg):
                    ident.revoke("u2")
                self.assertEqual(len(env.lambda_invocations), 1)
                self.assertEqual(len(env.avp_token_calls), 0)
                with self.assertRaises(PermissionError):
                    ident.authorize("u2", "vault-0", "read")

        avp_faults: list[tuple[str, Any, str]] = [
            (
                "AVP read timeout",
                lambda _kw, _p, _u1: (_ for _ in ()).throw(
                    ReadTimeoutError(endpoint_url="https://verifiedpermissions.us-east-1.amazonaws.com")
                ),
                "timed out",
            ),
            (
                "AVP ValidationException expired token",
                lambda _kw, _p, _u1: (_ for _ in ()).throw(
                    _client_error("IsAuthorizedWithToken", "ValidationException", "Token is expired")
                ),
                "token check failed",
            ),
            (
                "AVP evaluation errors on DENY",
                lambda _kw, p, _u1: {
                    "decision": "DENY",
                    "determiningPolicies": [{"policyId": "pol-forbid"}],
                    "errors": [{"errorDescription": "partial error"}],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": p},
                },
                "evaluation errors",
            ),
            (
                "AVP missing principal on DENY",
                lambda _kw, _p, _u1: {
                    "decision": "DENY",
                    "determiningPolicies": [{"policyId": "pol-forbid"}],
                    "errors": [],
                },
                "missing principal",
            ),
            (
                "AVP wrong principal entityType",
                lambda _kw, p, _u1: {
                    "decision": "DENY",
                    "determiningPolicies": [{"policyId": "pol-forbid"}],
                    "errors": [],
                    "principal": {"entityType": "Other::User", "entityId": p},
                },
                "entityType mismatch",
            ),
            (
                "AVP wrong subject principal",
                lambda _kw, _p, u1: {
                    "decision": "DENY",
                    "determiningPolicies": [{"policyId": "pol-forbid"}],
                    "errors": [],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": u1},
                },
                "principal mismatch",
            ),
            (
                "AVP indeterminate decision",
                lambda _kw, p, _u1: {
                    "decision": "INDETERMINATE",
                    "determiningPolicies": [],
                    "errors": [],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": p},
                },
                "indeterminate decision",
            ),
            (
                "AVP malformed determiningPolicies",
                lambda _kw, p, _u1: {
                    "decision": "DENY",
                    "determiningPolicies": [{}],
                    "errors": [],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": p},
                },
                "determiningPolicies malformed",
            ),
            (
                "AVP non-dict response",
                lambda _kw, _p, _u1: ["unexpected"],
                "invalid Verified Permissions response",
            ),
        ]
        for label, hook_factory, expected_msg in avp_faults:
            with self.subTest(label):
                env = FakeAWSEnvironment()
                ident = _new_identity(env, revocation_verify_max_attempts=5)
                ident.create(["vault-0", "vault-1"])
                u2_principal = ident._subjects["u2"].principal_id
                u1_principal = ident._subjects["u1"].principal_id
                env.avp_token_hook = lambda kw, f=hook_factory, p=u2_principal, u1=u1_principal: f(kw, p, u1)
                with self.assertRaisesRegex(RuntimeError, expected_msg):
                    ident.revoke("u2")
                self.assertEqual(len(env.lambda_invocations), 1)
                self.assertEqual(len(env.avp_token_calls), 1)
                with self.assertRaises(PermissionError):
                    ident.authorize("u2", "vault-0", "read")

    def test_revoke_concurrent_calls_and_concurrent_close(self) -> None:
        with self.subTest("concurrent revoke creates single forbid policy"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env)
            outputs = ident.create(["vault-0", "vault-1"])

            barrier = threading.Barrier(2)
            errors: list[BaseException] = []

            def run_revoke() -> None:
                try:
                    barrier.wait(timeout=5)
                    ident.revoke("u2")
                except BaseException as exc:  # noqa: BLE001
                    errors.append(exc)

            threads = [threading.Thread(target=run_revoke) for _ in range(2)]
            for t in threads:
                t.start()
            for t in threads:
                t.join(timeout=5)

            self.assertEqual(errors, [])
            forbid_count = sum(
                1 for stmt in env.avp_policies[outputs["PolicyStoreId"]].values() if stmt.startswith("forbid(")
            )
            self.assertEqual(forbid_count, 1)
            self.assertTrue(ident._subjects["u2"].remote_denial_verified)
            self.assertEqual(ident._subjects["u2"].revocation_token, "")

        with self.subTest("close during revoke convergence stops cleanly and clears token"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env, revocation_verify_max_attempts=5)
            ident.create(["vault-0", "vault-1"])
            u2 = ident._subjects["u2"]

            entered_probe = threading.Event()
            release_probe = threading.Event()

            def close_mid_retry(_fn: str, payload: bytes) -> dict[str, Any]:
                entered_probe.set()
                release_probe.wait(timeout=5)
                return {
                    "StatusCode": 200,
                    "Payload": io.BytesIO(json.dumps({**json.loads(payload), "allow": True}).encode()),
                }

            env.lambda_invoke_hook = close_mid_retry
            result: list[BaseException | None] = []

            def run_revoke() -> None:
                try:
                    ident.revoke("u2")
                    result.append(None)
                except BaseException as exc:  # noqa: BLE001
                    result.append(exc)

            t = threading.Thread(target=run_revoke)
            t.start()
            self.assertTrue(entered_probe.wait(timeout=5))
            ident.close()
            release_probe.set()
            t.join(timeout=5)

            self.assertEqual(len(result), 1)
            self.assertIsInstance(result[0], RuntimeError)
            self.assertIn("closed during revocation", str(result[0]))
            self.assertEqual(u2.access_token, "")
            self.assertEqual(u2.revocation_token, "")

    def test_revoke_never_logs_or_leaks_tokens_or_identifiers(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env, revocation_verify_max_attempts=2)
        outputs = ident.create(["vault-secret-0", "vault-secret-1"])
        u2 = ident._subjects["u2"]
        u2_token = u2.access_token
        u2_sub = u2.cognito_sub
        u2_principal = u2.principal_id
        u2_username = u2.username

        captured_logs: list[logging.LogRecord] = []

        class _CaptureHandler(logging.Handler):
            def emit(self, record: logging.LogRecord) -> None:
                captured_logs.append(record)

        root_logger = logging.getLogger()
        handler = _CaptureHandler()
        root_logger.addHandler(handler)
        self.addCleanup(root_logger.removeHandler, handler)

        # Inject an AWS SDK error containing every sensitive token and identifier to verify sanitization.
        sensitive_sdk_message = (
            f"token={u2_token} sub={u2_sub} principal={u2_principal} user={u2_username} "
            f"pool={outputs['UserPoolId']} store={outputs['PolicyStoreId']} run={TEST_RUN} vault=vault-secret-0"
        )
        env.avp_token_hook = lambda _kw: (_ for _ in ()).throw(
            _client_error("IsAuthorizedWithToken", "ValidationException", sensitive_sdk_message)
        )

        target_subject = "u2"
        stdout_buf = io.StringIO()
        stderr_buf = io.StringIO()
        error_texts: list[str] = []
        formatted_tbs: list[str] = []
        with contextlib.redirect_stdout(stdout_buf), contextlib.redirect_stderr(stderr_buf):
            # 1. Unknown subject error must not echo arbitrary caller identifier.
            try:
                ident.revoke("secret-caller-subject-id")
                self.fail("expected ValueError on unknown subject")
            except ValueError as exc:
                error_texts.append(str(exc))

            # 2. AVP SDK error containing token and all identifiers must be fully sanitized.
            try:
                ident.revoke(target_subject)
                self.fail("expected RuntimeError on AVP client error")
            except RuntimeError as exc:
                error_texts.append(str(exc))
                formatted_tbs.append(traceback.format_exc())

            # 3. Lambda SDK error containing token and all identifiers must be fully sanitized.
            env.avp_token_hook = None
            env.lambda_invoke_hook = lambda _fn, _p: (_ for _ in ()).throw(
                _client_error("Invoke", "ServiceException", sensitive_sdk_message)
            )
            try:
                ident.revoke(target_subject)
                self.fail("expected RuntimeError on Lambda client error")
            except RuntimeError as exc:
                error_texts.append(str(exc))
                formatted_tbs.append(traceback.format_exc())

            # 4. Successful retry path produces no logs or token leaks.
            env.lambda_invoke_hook = None
            ident.revoke(target_subject)

        self.assertEqual(captured_logs, [])
        self.assertEqual(stdout_buf.getvalue(), "")
        self.assertEqual(stderr_buf.getvalue(), "")

        combined_errors = "\n".join(error_texts)
        combined_tbs = "\n".join(formatted_tbs)
        forbid_id = u2.forbid_policy_id or ""
        self.assertTrue(forbid_id)
        for forbidden_value in (
            u2_token,
            u2_sub,
            u2_principal,
            u2_username,
            outputs["UserPoolId"],
            outputs["UserPoolClientId"],
            outputs["PolicyStoreId"],
            forbid_id,
            TEST_RUN,
            "vault-secret-0",
            "secret-caller-subject-id",
            target_subject,
        ):
            self.assertNotIn(forbidden_value, combined_errors)
            self.assertNotIn(forbidden_value, combined_tbs)

        for secret in env.recorded_secrets:
            self.assertNotIn(secret, repr(ident))
            self.assertNotIn(secret, repr(u2))
            self.assertNotIn(secret, "\n".join(p.decode("utf-8") for _, p in env.lambda_invocations))

    def test_inflight_close_during_authorize_fails_closed(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        ident.create(["vault-0", "vault-1"])

        entered_avp = threading.Event()
        release_avp = threading.Event()
        u1_principal = ident._subjects["u1"].principal_id

        def avp_hook(_kwargs: dict[str, Any]) -> dict[str, Any]:
            entered_avp.set()
            release_avp.wait(timeout=5)
            return {
                "decision": "ALLOW",
                "determiningPolicies": [{"policyId": "pol-1"}],
                "errors": [],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": u1_principal},
            }

        env.avp_token_hook = avp_hook
        result: list[BaseException | None] = []

        def worker() -> None:
            try:
                ident.authorize("u1", "vault-0", "search")
                result.append(None)
            except PermissionError as exc:
                result.append(exc)

        t = threading.Thread(target=worker)
        t.start()
        self.assertTrue(entered_avp.wait(timeout=5))

        ident.close()
        release_avp.set()
        t.join(timeout=5)

        self.assertEqual(len(result), 1)
        self.assertIsInstance(result[0], PermissionError)


class TestTokenBindingAndFailClosedFaults(unittest.TestCase):
    def test_avp_principal_mismatch_and_token_binding_checks(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        ident.create(["vault-0", "vault-1"])

        u1_principal = ident._subjects["u1"].principal_id
        u2_sub = ident._subjects["u2"].cognito_sub

        with self.subTest("wrong subject principal"):
            env.avp_token_hook = lambda _kw: {
                "decision": "ALLOW",
                "determiningPolicies": [{"policyId": "pol-1"}],
                "errors": [],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": u1_principal},
            }
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

        with self.subTest("wrong Cognito user pool"):
            env.avp_token_hook = lambda _kw: {
                "decision": "ALLOW",
                "determiningPolicies": [{"policyId": "pol-1"}],
                "errors": [],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": f"us-east-1_OtherPool|{u2_sub}"},
            }
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

        with self.subTest("missing principal"):
            env.avp_token_hook = lambda _kw: {
                "decision": "ALLOW",
                "determiningPolicies": [{"policyId": "pol-1"}],
                "errors": [],
            }
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

        with self.subTest("empty determiningPolicies"):
            env.avp_token_hook = lambda _kw: {
                "decision": "ALLOW",
                "determiningPolicies": [],
                "errors": [],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": ident._subjects["u2"].principal_id},
            }
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

        with self.subTest("evaluation errors on allow"):
            env.avp_token_hook = lambda _kw: {
                "decision": "ALLOW",
                "determiningPolicies": [{"policyId": "pol-1"}],
                "errors": [{"errorDescription": "partial error"}],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": ident._subjects["u2"].principal_id},
            }
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

        with self.subTest("AVP read timeout"):
            def raise_timeout(_kw: dict[str, Any]) -> Any:
                raise ReadTimeoutError(endpoint_url="https://verifiedpermissions.us-east-1.amazonaws.com")

            env.avp_token_hook = raise_timeout
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

        env.avp_token_hook = None
        with self.subTest("expired access token"):
            expired_token = _make_jwt(
                {
                    "sub": u2_sub,
                    "iss": f"https://cognito-idp.{TEST_REGION}.amazonaws.com/{env.user_pool_id}",
                    "client_id": "syntheticclientid123456",
                    "token_use": "access",
                    "username": f"{TEST_RUN}-u2",
                    "exp": int(time.time()) - 10,
                }
            )
            ident._subjects["u2"].access_token = expired_token
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

        with self.subTest("id token rejected as access token"):
            id_token_instead = _make_jwt(
                {
                    "sub": u2_sub,
                    "iss": f"https://cognito-idp.{TEST_REGION}.amazonaws.com/{env.user_pool_id}",
                    "client_id": "syntheticclientid123456",
                    "token_use": "id",
                    "username": f"{TEST_RUN}-u2",
                    "exp": int(time.time()) + 3600,
                }
            )
            ident._subjects["u2"].access_token = id_token_instead
            with self.assertRaises(PermissionError):
                ident.authorize("u2", "vault-0", "read")

    def test_lambda_malformed_mismatched_and_fault_replies_fail_closed(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        ident.create(["vault-0", "vault-1"])

        faults: list[Any] = [
            lambda _fn, _p: {"StatusCode": 200, "Payload": io.BytesIO(b"not-json")},
            lambda _fn, _p: {"StatusCode": 200, "Payload": io.BytesIO(b" " * (idmod.MAX_LAMBDA_REPLY_BYTES + 10))},
            lambda _fn, p: {
                "StatusCode": 200,
                "Payload": io.BytesIO(json.dumps({**json.loads(p), "allow": True, "extra": 1}).encode()),
            },
            lambda _fn, p: {
                "StatusCode": 200,
                "Payload": io.BytesIO(
                    (
                        '{"principal":"'
                        + json.loads(p)["principal"]
                        + '","action":"read","resource":"vault-0","correlation_id":"'
                        + json.loads(p)["correlation_id"]
                        + '","allow":false,"allow":true}'
                    ).encode()
                ),
            },
            lambda _fn, p: {
                "StatusCode": 200,
                "Payload": io.BytesIO(json.dumps({**json.loads(p), "allow": "true"}).encode()),
            },
            lambda _fn, p: {
                "StatusCode": 200,
                "Payload": io.BytesIO(json.dumps({**json.loads(p), "correlation_id": "wrong", "allow": True}).encode()),
            },
            lambda _fn, p: {
                "StatusCode": 200,
                "Payload": io.BytesIO(json.dumps({**json.loads(p), "resource": "vault-1", "allow": True}).encode()),
            },
            lambda _fn, _p: {"StatusCode": 200, "FunctionError": "Unhandled", "Payload": io.BytesIO(b"{}")},
            lambda _fn, _p: {"StatusCode": 500, "Payload": io.BytesIO(b"{}")},
            lambda _fn, _p: (_ for _ in ()).throw(ReadTimeoutError(endpoint_url="https://lambda.us-east-1.amazonaws.com")),
            lambda _fn, _p: (_ for _ in ()).throw(_client_error("Invoke", "ServiceException", "throttle")),
        ]

        for hook in faults:
            env.lambda_invoke_hook = hook
            with self.assertRaises(PermissionError):
                ident.authorize("u1", "vault-0", "read")


class TestProbesAndRecovery(unittest.TestCase):
    def test_probes_pass_with_pagination_and_after_peer_revocation(self) -> None:
        env = FakeAWSEnvironment()
        env.iam_page_size = 2
        ident = _new_identity(env)
        ident.create(["vault-0", "vault-1"])

        report = ident.probes()
        self.assertTrue(report["passed"])
        self.assertTrue(report["always_allow_insufficient_access"]["always_allow_forged_allow"])
        self.assertTrue(report["always_allow_insufficient_access"]["issuer_blocked"])
        self.assertTrue(report["denial"]["passed"])
        self.assertTrue(report["role_restrictions"]["passed"])

        ident.revoke("u2")
        report_after = ident.probes()
        self.assertTrue(report_after["passed"])
        self.assertEqual(report_after["always_allow_insufficient_access"]["subject"], "u3")
        self.assertTrue(report_after["always_allow_insufficient_access"]["revoked_subjects_blocked"])

    def test_probes_detect_role_escalation_and_always_allow_regressions(self) -> None:
        for bad_action in (
            "s3:GetObject",
            "kms:Decrypt",
            "verifiedpermissions:CreatePolicy",
            "verifiedpermissions:IsAuthorizedWithToken",
            "secretsmanager:GetSecretValue",
            "cognito-idp:AdminInitiateAuth",
            "iam:PutRolePolicy",
        ):
            env = FakeAWSEnvironment()
            ident = _new_identity(env)
            ident.create(["vault-0", "vault-1"])
            env.iam_allowed_actions_override.add(bad_action)
            with self.assertRaises(ProbeFailureError) as ctx:
                ident.probes()
            self.assertFalse(ctx.exception.report["role_restrictions"]["passed"])

        with self.subTest("missing permissions boundary"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env)
            ident.create(["vault-0", "vault-1"])
            env.iam_omit_boundary = True
            with self.assertRaises(ProbeFailureError) as ctx:
                ident.probes()
            self.assertFalse(ctx.exception.report["role_restrictions"]["passed"])

        with self.subTest("missing SourceAccount condition"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env)
            ident.create(["vault-0", "vault-1"])
            env.iam_trust_override = {
                "Version": "2012-10-17",
                "Statement": [
                    {"Effect": "Allow", "Principal": {"Service": "lambda.amazonaws.com"}, "Action": "sts:AssumeRole"}
                ],
            }
            with self.assertRaises(ProbeFailureError) as ctx:
                ident.probes()
            self.assertFalse(ctx.exception.report["role_restrictions"]["passed"])

        with self.subTest("non-vacuous always-allow forgery check"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env)
            ident.create(["vault-0", "vault-1"])
            env.lambda_invoke_hook = lambda fn, p: (
                {
                    "StatusCode": 200,
                    "Payload": io.BytesIO(json.dumps({**json.loads(p), "allow": False}).encode()),
                }
                if fn.endswith("-always-allow")
                else None
            )
            with self.assertRaises(ProbeFailureError) as ctx:
                ident.probes()
            self.assertFalse(ctx.exception.report["always_allow_insufficient_access"]["passed"])

        with self.subTest("AVP failing to block forged allow"):
            env = FakeAWSEnvironment()
            ident = _new_identity(env)
            ident.create(["vault-0", "vault-1"])
            u2_principal = ident._subjects["u2"].principal_id
            env.avp_token_hook = lambda _kw: {
                "decision": "ALLOW",
                "determiningPolicies": [{"policyId": "bad-allow"}],
                "errors": [],
                "principal": {"entityType": "RhizomeCloud::User", "entityId": u2_principal},
            }
            with self.assertRaises(ProbeFailureError) as ctx:
                ident.probes()
            self.assertFalse(ctx.exception.report["always_allow_insufficient_access"]["issuer_blocked"])

    def test_partial_revoke_failure_keeps_local_fence_and_recovers_on_retry(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        outputs = ident.create(["vault-0", "vault-1"])

        vp_client = env._clients["verifiedpermissions"]
        real_delete = vp_client.delete_policy
        fail_once = {"remaining": 1}

        def flaky_delete(**kwargs: Any) -> dict[str, Any]:
            if fail_once["remaining"] > 0:
                fail_once["remaining"] -= 1
                raise _client_error("DeletePolicy", "InternalServerException", "transient avp failure")
            return real_delete(**kwargs)

        vp_client.delete_policy = flaky_delete  # type: ignore[method-assign]
        with self.assertRaises(ClientError):
            ident.revoke("u1")

        with self.assertRaises(PermissionError):
            ident.authorize("u1", "vault-0", "read")
        forbid_count_after_first = sum(
            1 for stmt in env.avp_policies[outputs["PolicyStoreId"]].values() if stmt.startswith("forbid(")
        )
        self.assertEqual(forbid_count_after_first, 1)

        ident.revoke("u1")
        forbid_count_after_retry = sum(
            1 for stmt in env.avp_policies[outputs["PolicyStoreId"]].values() if stmt.startswith("forbid(")
        )
        self.assertEqual(forbid_count_after_retry, 1)
        self.assertEqual(ident._subjects["u1"].policy_ids, [])
        self.assertTrue(ident._subjects["u1"].remote_denial_verified)
        self.assertEqual(ident._subjects["u1"].revocation_token, "")
        self.assertGreaterEqual(len(env.lambda_invocations), 1)
        self.assertGreaterEqual(len(env.avp_token_calls), 1)
        self.assertFalse(env.cognito_users[(outputs["UserPoolId"], f"{TEST_RUN}-u1")]["enabled"])

    def test_partial_cognito_create_failure_recovers_on_retry(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        cognito_client = env._clients["cognito-idp"]
        real_create = cognito_client.admin_create_user
        calls = {"count": 0}

        def flaky_create(**kwargs: Any) -> dict[str, Any]:
            calls["count"] += 1
            if calls["count"] == 2:
                raise _client_error("AdminCreateUser", "TooManyRequestsException", "throttled")
            return real_create(**kwargs)

        cognito_client.admin_create_user = flaky_create  # type: ignore[method-assign]
        with self.assertRaises(ClientError):
            ident.create(["vault-0", "vault-1"])
        self.assertEqual(ident.outputs, {})
        with self.assertRaises(PermissionError):
            ident.authorize("u1", "vault-0", "read")

        outputs = ident.create(["vault-0", "vault-1"])
        self.assertEqual(outputs["RunId"], TEST_RUN)
        ident.authorize("u1", "vault-0", "read")
        ident.authorize("u2", "vault-0", "search")
        ident.authorize("u3", "vault-1", "read")

    def test_real_boto3_session_client_wiring_with_stubber(self) -> None:
        from botocore.stub import ANY, Stubber

        real_session = boto3.Session(
            region_name=TEST_REGION,
            aws_access_key_id="offline-testing-key",
            aws_secret_access_key="offline-testing-secret",
        )
        ident = Identity(
            real_session,
            TEST_RUN,
            TEST_BUCKET,
            authorizer_zip_builder=_dummy_zip_builder,
            waiter_delay=0,
            waiter_max_attempts=1,
        )

        lam = ident._client("lambda")
        vp = ident._client("verifiedpermissions")
        sub = "11111111-2222-3333-4444-555555555555"
        pool_id = f"{TEST_REGION}_StubPool1"
        principal_id = f"{pool_id}|{sub}"
        token = _make_jwt(
            {
                "sub": sub,
                "iss": f"https://cognito-idp.{TEST_REGION}.amazonaws.com/{pool_id}",
                "client_id": "stubclient123",
                "token_use": "access",
                "username": f"{TEST_RUN}-u1",
                "exp": int(time.time()) + 3600,
            }
        )
        outputs = idmod.StackOutputs.from_cfn_outputs(
            [
                {"OutputKey": k, "OutputValue": v}
                for k, v in FakeAWSEnvironment().build_stack_outputs(TEST_RUN).items()
            ],
            TEST_RUN,
        )
        outputs = idmod.StackOutputs(
            **{
                **{f: getattr(outputs, f) for f in outputs.__slots__},
                "user_pool_id": pool_id,
                "user_pool_arn": f"arn:aws:cognito-idp:{TEST_REGION}:{TEST_ACCOUNT}:userpool/{pool_id}",
                "user_pool_client_id": "stubclient123",
            }
        )
        ident._outputs = outputs
        ident._vaults = ("vault-0", "vault-1")
        ident._subjects = {
            "u1": idmod._SubjectBinding(
                subject="u1",
                username=f"{TEST_RUN}-u1",
                user_pool_id=pool_id,
                cognito_sub=sub,
                principal_id=principal_id,
                access_token=token,
                allowed_vaults=("vault-0", "vault-1"),
                policy_ids=["pol-1"],
            )
        }
        ident._state = idmod.IdentityLifecycle.READY

        with Stubber(lam) as lam_stub:
            lam_stub.add_response(
                "invoke",
                {
                    "StatusCode": 200,
                    "Payload": io.BytesIO(b'{"invalid":true}'),
                },
                {
                    "FunctionName": outputs.authorizer_function_name,
                    "InvocationType": "RequestResponse",
                    "Payload": ANY,
                },
            )
            with self.assertRaises(PermissionError):
                ident.authorize("u1", "vault-0", "read")

        with Stubber(vp) as vp_stub:
            vp_stub.add_response(
                "is_authorized_with_token",
                {
                    "decision": "ALLOW",
                    "determiningPolicies": [{"policyId": "pol-1"}],
                    "errors": [],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": principal_id},
                },
                {
                    "policyStoreId": outputs.policy_store_id,
                    "accessToken": token,
                    "action": {"actionType": "RhizomeCloud::Action", "actionId": "read"},
                    "resource": {"entityType": "RhizomeCloud::Vault", "entityId": "vault-0"},
                },
            )
            snap = ident._snapshot_for_authorize("u1", None)
            ident._check_avp_with_token(snap, "vault-0", "read")

        cog = ident._client("cognito-idp")
        with Stubber(vp) as vp_stub, Stubber(cog) as cog_stub, patch.object(
            ident, "_invoke_authorizer", return_value=False
        ) as mock_lambda:
            vp_stub.add_response(
                "create_policy",
                {
                    "policyStoreId": outputs.policy_store_id,
                    "policyId": "pol-forbid-stub",
                    "policyType": "STATIC",
                    "createdDate": "2026-12-16T00:00:00Z",
                    "lastUpdatedDate": "2026-12-16T00:00:00Z",
                },
                {
                    "policyStoreId": outputs.policy_store_id,
                    "definition": {
                        "static": {
                            "description": f"{TEST_RUN}-u1-revoked",
                            "statement": idmod.build_forbid_statement(principal_id),
                        }
                    },
                },
            )
            vp_stub.add_response(
                "delete_policy",
                {},
                {"policyStoreId": outputs.policy_store_id, "policyId": "pol-1"},
            )
            cog_stub.add_response(
                "admin_disable_user",
                {},
                {"UserPoolId": pool_id, "Username": f"{TEST_RUN}-u1"},
            )
            cog_stub.add_response(
                "admin_user_global_sign_out",
                {},
                {"UserPoolId": pool_id, "Username": f"{TEST_RUN}-u1"},
            )
            vp_stub.add_response(
                "is_authorized_with_token",
                {
                    "decision": "DENY",
                    "determiningPolicies": [{"policyId": "pol-forbid-stub"}],
                    "errors": [],
                    "principal": {"entityType": "RhizomeCloud::User", "entityId": principal_id},
                },
                {
                    "policyStoreId": outputs.policy_store_id,
                    "accessToken": token,
                    "action": {"actionType": "RhizomeCloud::Action", "actionId": "read"},
                    "resource": {"entityType": "RhizomeCloud::Vault", "entityId": "vault-0"},
                },
            )
            ident.revoke("u1")
            mock_lambda.assert_called_once()
            called_snapshot, called_vault, called_op = mock_lambda.call_args.args
            self.assertEqual(called_snapshot.function_name, outputs.authorizer_function_name)
            self.assertEqual(called_vault, "vault-0")
            self.assertEqual(called_op, "read")
            self.assertTrue(ident._subjects["u1"].remote_denial_verified)
            self.assertEqual(ident._subjects["u1"].revocation_token, "")

    def test_partial_create_rollback_recovery_and_crash_close(self) -> None:
        env = FakeAWSEnvironment()
        env.fail_next_create_stack = True
        ident = _new_identity(env)

        with self.assertRaises(RuntimeError) as ctx:
            ident.create(["vault-0", "vault-1"])
        self.assertIn("Simulated policy store quota error", str(ctx.exception))
        self.assertEqual(ident.outputs, {})

        outputs = ident.create(["vault-0", "vault-1"])
        self.assertEqual(outputs["RunId"], TEST_RUN)
        self.assertEqual(env.cfn_delete_calls, [f"{TEST_RUN}-identity"])

        recovery = _new_identity(env)
        recovery.close()
        self.assertEqual(env.s3_objects, {})
        self.assertEqual(env.cfn_delete_calls, [f"{TEST_RUN}-identity", f"{TEST_RUN}-identity"])

    def test_no_deletion_after_stack_ownership_changes(self):
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        ident.create(["vault-0", "vault-1"])
        stack = env.stacks[f"{TEST_RUN}-identity"]
        stack["Tags"] = [{"Key": "RunId", "Value": "other"}]
        stack["StackStatus"] = "ROLLBACK_COMPLETE"
        with self.assertRaisesRegex(RuntimeError, "RunId"):
            ident.close()
        self.assertFalse(env.cfn_delete_calls)
        self.assertFalse(env.s3_delete_calls)

    def test_close_refuses_account_mismatch_and_surfaces_delete_failed(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        ident.create(["vault-0", "vault-1"])

        env.account_id = "999988887777"
        with self.assertRaises(RuntimeError) as ctx:
            ident.close()
        self.assertIn("account mismatch", str(ctx.exception))
        self.assertEqual(env.cfn_delete_calls, [])
        self.assertEqual(len(env.s3_objects), 2)

        env.account_id = TEST_ACCOUNT
        env.fail_next_delete_stack = True
        with self.assertRaises(RuntimeError) as ctx:
            ident.close()
        self.assertIn("Simulated deletion protection failure", str(ctx.exception))

    def test_no_generated_secrets_leak_in_outputs_probes_cfn_lambda_or_errors(self) -> None:
        env = FakeAWSEnvironment()
        ident = _new_identity(env)
        outputs = ident.create(["vault-0", "vault-1"])
        report = ident.probes()

        error_messages: list[str] = []
        for fn in (
            lambda: ident.authorize("u2", "vault-1", "read"),
            lambda: ident.authorize("u1", "vault-0", "write"),
        ):
            try:
                fn()
            except PermissionError as exc:
                error_messages.append(str(exc))

        ident.revoke("u2")
        try:
            ident.authorize("u2", "vault-0", "read")
        except PermissionError as exc:
            error_messages.append(str(exc))

        surfaces = [
            json.dumps(outputs),
            repr(ident),
            json.dumps(report),
            json.dumps(env.cfn_create_calls),
            "\n".join(p.decode("utf-8") for _, p in env.lambda_invocations),
            "\n".join(error_messages),
        ]
        combined = "\n".join(surfaces)

        self.assertGreaterEqual(len(env.recorded_secrets), 6)
        for secret in env.recorded_secrets:
            self.assertNotIn(secret, combined)


class TestCloudFormationTemplateAndGoZipBuild(unittest.TestCase):
    def test_cloudformation_template_invariants(self) -> None:
        text = STACK_TEMPLATE_PATH.read_text(encoding="utf-8")

        for required_snippet in (
            'AllowedPattern: "^rzm-[0-9a-f]{12}$"',
            "DeletionProtection: INACTIVE",
            "Mode: DISABLED",
            "Mode: STRICT",
            "GenerateSecret: false",
            "AccessTokenValidity: 120",
            "IdTokenValidity: 120",
            "ALLOW_ADMIN_USER_PASSWORD_AUTH",
            "PrincipalEntityType: RhizomeCloud::User",
            "Runtime: provided.al2023",
            "Handler: bootstrap",
            "PermissionsBoundary: !Ref AuthorizerBoundaryPolicy",
            "aws:SourceAccount: !Ref AWS::AccountId",
            "verifiedpermissions:IsAuthorized",
            'UserPoolName: !Sub "${RunId}-user-pool"',
            'ClientName: !Sub "${RunId}-user-pool-client"',
            'Description: !Sub "${RunId}-policy-store"',
            'ManagedPolicyName: !Sub "${RunId}-authorizer-boundary"',
            'RoleName: !Sub "${RunId}-authorizer-role"',
            'FunctionName: !Sub "${RunId}-authorizer"',
            'FunctionName: !Sub "${RunId}-authorizer-always-allow"',
            'LogGroupName: !Sub "${RunId}-authorizer-logs"',
            'LogGroupName: !Sub "${RunId}-authorizer-always-allow-logs"',
        ):
            self.assertIn(required_snippet, text)

        for forbidden_snippet in (
            "verifiedpermissions:IsAuthorizedWithToken",
            "verifiedpermissions:CreatePolicy",
            "verifiedpermissions:DeletePolicy",
            "s3:GetObject",
            "kms:Decrypt",
            "secretsmanager:",
            "cognito-idp:",
            "Password:",
            "AccessToken",
        ):
            if forbidden_snippet == "AccessToken":
                self.assertNotIn("AccessToken:", text.replace("AccessToken: minutes", ""))
                continue
            self.assertNotIn(forbidden_snippet, text)

        match = re.search(r"CedarJson:\s*\|\n((?:[ ]{10}.*\n)+)", text)
        self.assertIsNotNone(match, "CedarJson block missing from identity-stack.yaml")
        schema = json.loads(match.group(1))
        self.assertIn("RhizomeCloud", schema)
        self.assertEqual(set(schema["RhizomeCloud"]["entityTypes"].keys()), {"User", "Vault"})
        self.assertEqual(set(schema["RhizomeCloud"]["actions"].keys()), {"search", "read"})

        try:
            import yaml
        except ImportError:
            return

        class _CFNLoader(yaml.SafeLoader):
            pass

        for tag in ("!Ref", "!Sub", "!GetAtt"):
            _CFNLoader.add_constructor(tag, lambda loader, node, t=tag: {t: loader.construct_scalar(node)})

        parsed = yaml.load(text, Loader=_CFNLoader)
        resources = parsed["Resources"]
        self.assertEqual(resources["UserPool"]["Properties"]["DeletionProtection"], "INACTIVE")
        client_props = resources["UserPoolClient"]["Properties"]
        self.assertEqual(client_props["AccessTokenValidity"], 120)
        self.assertEqual(client_props["IdTokenValidity"], 120)
        self.assertEqual(
            client_props["TokenValidityUnits"],
            {"AccessToken": "minutes", "IdToken": "minutes", "RefreshToken": "days"},
        )
        self.assertGreaterEqual(client_props["AccessTokenValidity"], 105)
        self.assertGreaterEqual(client_props["IdTokenValidity"], 105)
        self.assertEqual(resources["PolicyStore"]["Properties"]["DeletionProtection"], {"Mode": "DISABLED"})
        self.assertEqual(resources["AuthorizerRole"]["Properties"]["PermissionsBoundary"], {"!Ref": "AuthorizerBoundaryPolicy"})

        for name in ("AuthorizerRole", "AuthorizerFunction", "AlwaysAllowFunction", "AuthorizerLogGroup", "AlwaysAllowLogGroup"):
            tags = resources[name]["Properties"]["Tags"]
            self.assertIn({"Key": "RunId", "Value": {"!Ref": "RunId"}}, tags)
        self.assertEqual(resources["UserPool"]["Properties"]["UserPoolTags"], {"RunId": {"!Ref": "RunId"}})

        for out_key in (
            "RunId",
            "UserPoolId",
            "UserPoolArn",
            "UserPoolClientId",
            "PolicyStoreId",
            "PolicyStoreArn",
            "IdentitySourceId",
            "AuthorizerFunctionName",
            "AuthorizerFunctionArn",
            "AlwaysAllowFunctionName",
            "AlwaysAllowFunctionArn",
            "AuthorizerRoleName",
            "AuthorizerRoleArn",
            "AuthorizerBoundaryArn",
            "AuthorizerLogGroupName",
            "AlwaysAllowLogGroupName",
        ):
            self.assertIn(out_key, parsed["Outputs"])

    def test_real_go_authorizer_zip_builds_valid_arm64_lambda_archives(self) -> None:
        normal_zip = build_authorizer_zip(always_allow=False, architecture="arm64")
        always_zip = build_authorizer_zip(always_allow=True, architecture="arm64")
        self.assertNotEqual(normal_zip, always_zip)

        for archive in (normal_zip, always_zip):
            with zipfile.ZipFile(io.BytesIO(archive), "r") as zf:
                self.assertEqual(zf.namelist(), ["bootstrap"])
                info = zf.getinfo("bootstrap")
                self.assertEqual((info.external_attr >> 16) & 0o777, 0o755)
                elf = zf.read("bootstrap")
                self.assertEqual(elf[:4], b"\x7fELF")
                e_machine = struct.unpack("<H", elf[18:20])[0]
                self.assertEqual(e_machine, 183)


if __name__ == "__main__":
    unittest.main()
