# AWS feasibility identity slice

This reference describes the SPEC-0149 batch 2 identity components under `tools/cloudproto/aws/`.

- `tools/cloudproto/aws/identity.py` owns the `Identity` class, Go Lambda zip packaging, CloudFormation lifecycle, Cognito synthetic users, Verified Permissions policies, dual authorization, immediate revocation fencing, and negative probes.
- `tools/cloudproto/aws/identity-stack.yaml` defines the disposable `<run>-identity` CloudFormation stack.
- `tools/cloudproto/aws/authorizer/` is a nested Go module (`github.com/atomicobject/rhizome/tools/cloudproto/aws/authorizer`) compiled for `provided.al2023` in two build modes. The default build evaluates requests against Amazon Verified Permissions (`IsAuthorized`). The `cloudproto_always_allow` build forges `allow: true` for negative tests.
- `tools/cloudproto/aws/test_identity.py` runs offline unit, concurrency, fault-handling, template, and Go cross-build checks without live AWS calls or credentials.

## Naming, tagging, and secret boundaries

Every run uses an identifier matching `^rzm-[0-9a-f]{12}$`.

- The CloudFormation stack name is `<run>-identity`.
- Every named AWS resource created by this slice starts with `<run>-`.
- The S3 bucket argument must be a private bucket owned by the verified STS account and prefixed with `<run>`.
- Lambda deployment archives upload to `s3://<bucket>/<run>/identity/authorizer-normal.zip` and `s3://<bucket>/<run>/identity/authorizer-always-allow.zip` with `Tagging="RunId=<run>"` and `ExpectedBucketOwner`.
- `RunId=<run>` is set directly in CloudFormation on the stack, `AWS::Cognito::UserPool` (`UserPoolTags`), `AWS::IAM::Role`, both `AWS::Lambda::Function` resources, and both `AWS::Logs::LogGroup` resources.
- CloudFormation [tags the policy store at creation](https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-verifiedpermissions-policystore.html#cfn-verifiedpermissions-policystore-tags) so the cleanup role can remove it after an interrupted deployment. `Identity.create()` tags the IAM boundary via `iam:TagPolicy` after stack deployment.
- `AWS::Cognito::UserPoolClient`, `AWS::VerifiedPermissions::IdentitySource`, and individual Verified Permissions Cedar policies do not support AWS resource tags. Deleting their parent user pool or policy store removes them automatically.
- No real user data is created. Synthetic Cognito users are `<run>-u1`, `<run>-u2`, and `<run>-u3` with `MessageAction="SUPPRESS"` and no email or phone attributes.
- No passwords, Cognito tokens, or client secrets appear in CloudFormation parameters, CloudFormation outputs, Lambda payloads, `Identity.outputs`, `repr(identity)`, `probes()` reports, logs, or raised error messages. The Cognito app client sets `GenerateSecret: false`, `AccessTokenValidity: 120` minutes, and `IdTokenValidity: 120` minutes (`RefreshTokenValidity: 1` day) so synthetic tokens cover the full 105-minute experiment runtime bound without mid-run expiration, and user passwords stay ephemeral in memory during `create()`.

## Python API

`Identity(session, run: str, bucket: str)` requires a `boto3.Session`, a valid `<run>` identifier, and a same-run private S3 bucket name. Construction performs validation only and makes no AWS calls.

- `create(vaults: list[str]) -> dict[str, str]` requires at least two distinct opaque vault identifiers matching `^[A-Za-z0-9._:-]{1,128}$`. It verifies STS caller account identity, builds and uploads both Go Lambda zips, deploys `<run>-identity`, tags the policy store and permissions boundary, provisions synthetic users and Cognito access tokens, and writes Cedar `permit` policies for `search` and `read`.
  - `u1` can access all vaults in `vaults`.
  - `u2` can access only `vaults[0]` (shared with `u1`).
  - `u3` can access only `vaults[1]`.
- `authorize(subject: str, vault: str, operation: str) -> None` checks both authorization boundaries and raises `PermissionError` on any failure.
  1. Validates inputs and snapshots the subject's local generation and Cognito access token under a lock.
  2. Verifies local access token claims (`token_use == "access"`, `sub`, `client_id`, `iss`, `username`, and `exp`).
  3. Invokes `<run>-authorizer` with only opaque fields (`principal`, `action`, `resource`, `correlation_id`). Rejects timeouts, function errors, oversized replies, duplicate or extra JSON keys, non-boolean `allow`, and echoed correlation mismatches.
  4. Rechecks local revocation state and generation under the lock.
  5. Independently calls `verifiedpermissions:IsAuthorizedWithToken` with the subject's Cognito access token. Requires `decision == "ALLOW"`, empty `errors`, non-empty `determiningPolicies`, and a returned `principal` whose `entityType` (`RhizomeCloud::User`) and `entityId` (`<userPoolId>|<sub>`) match the Cognito pool and subject sent to the Lambda.
  6. Rechecks local revocation state and generation under the lock before returning `None`.
- `revoke(subject: str) -> None` preserves immediate local fencing and proves explicit remote denial on the retained still-unexpired access token before returning:
  1. Immediately marks `subject` revoked, increments its generation, moves the active access token into a non-`repr` internal revocation-proof slot, and clears the active in-memory authorization token under the lock before making any remote calls. New and in-flight `authorize()` calls for `subject` fail closed immediately at the next fence check.
  2. Serialized per subject (without holding the authorization lock), creates a Cedar `forbid` policy (`forbid(principal == RhizomeCloud::User::"<userPoolId>|<sub>", action, resource);`) in Verified Permissions (reusing the recorded forbid policy ID on retry), deletes the subject's `permit` policies, disables the Cognito user (`AdminDisableUser`), and runs `AdminUserGlobalSignOut`. Peers sharing `vaults[0]` remain unaffected.
  3. Following the policy change, proves explicit remote denial for a previously permitted target (`allowed_vaults[0]`, operation `"read"`) via **both** remote authorization boundaries within bounded convergence retries (`revocation_verify_max_attempts`, `revocation_verify_delay_seconds`, `revocation_verify_timeout_seconds`; defaults: 10 attempts, 0.5 s delay, 30 s deadline):
     - **Unexpired token binding check**: Verifies locally (before Lambda, before Verified Permissions, and after Verified Permissions confirms denial) that the retained token is still a valid, unexpired Cognito access token matching `user_pool_id`, `client_id`, `sub`, `username`, and `iss`. Missing, malformed, mismatched, or expired tokens fail immediately with `RuntimeError`.
     - **Normal Go Lambda policy check**: Invokes `<run>-authorizer` (never `<run>-authorizer-always-allow`) with only opaque fields (`principal`, `action`, `resource`, `correlation_id` — never sending any token) and requires HTTP 200, no `FunctionError`, a bounded strict JSON reply with exact keys and correlation match, and explicit `allow: false`. Any Lambda client error, timeout, function error, malformed reply, or correlation mismatch fails immediately with `RuntimeError` (never treated as denial). A valid `allow: true` retries until convergence or fails after bounded retries/deadline.
     - **Verified Permissions `IsAuthorizedWithToken` check**: Calls `verifiedpermissions:IsAuthorizedWithToken` directly with the retained still-unexpired access token for `RhizomeCloud::Action::"read"` on `RhizomeCloud::Vault::<allowed_vaults[0]>` and requires `decision == "DENY"`, empty `errors`, a verified returned `principal` matching `RhizomeCloud::User` and `<userPoolId>|<sub>`, and the created `forbid` policy ID present in `determiningPolicies`. Any client error, timeout, evaluation error, missing or mismatched principal, malformed `determiningPolicies`, or non-`ALLOW`/`DENY` decision fails immediately with `RuntimeError`. `ALLOW` or implicit `DENY` without the `forbid` policy ID retries until convergence or fails after bounded retries/deadline.
  4. Once both remote checks confirm explicit denial while the token remains unexpired and `Identity` remains `READY`, marks remote denial verified and wipes the retained revocation token from memory. If verification fails, the immediate local fence remains active and the token remains retained only until a successful retry of `revoke()` or `close()` clears it. Verification failures emit no logs and raise sanitized static `RuntimeError` messages (`from None`) without tokens, SDK error bodies, or resource/user identifiers. Repeated calls after a completed revocation remain idempotent.
- `probes() -> dict[str, Any]` runs three checks and raises `ProbeFailureError` (with `.report`) if any check fails.
  - `always_allow_insufficient_access` invokes `<run>-authorizer-always-allow` for an active restricted subject (`u2` on `vaults[1]`, or `u3` on `vaults[0]` if `u2` is revoked), verifies the malicious Lambda forges `allow: true`, and verifies the issuer's independent token check blocks it with `PermissionError`. It also verifies any revoked subject stays blocked against the always-allow Lambda.
  - `denial` verifies that `<run>-authorizer` and `authorize()` deny unauthorized vaults and unsupported operations (`write`).
  - `role_restrictions` inspects `iam:GetRole` and runs paginated `iam:SimulatePrincipalPolicy` against `<run>-authorizer-role`. It verifies that `<run>-authorizer-boundary` is attached, that the trust policy restricts `sts:AssumeRole` to `lambda.amazonaws.com` with `aws:SourceAccount`, that `verifiedpermissions:IsAuthorized` is allowed on the run policy store ARN, and that AVP mutations, `verifiedpermissions:IsAuthorizedWithToken`, cross-store AVP access, S3 bucket and object access, KMS decrypt and key generation, Secrets Manager, SSM Parameter Store, Cognito admin calls, Lambda code retrieval and mutation, and IAM escalation are denied.
- `close() -> None` immediately fences all subjects, verifies that STS `Account` still matches the account recorded at `create()`, deletes the `<run>-identity` CloudFormation stack and waits for `DELETE_COMPLETE`, and deletes both Lambda zip objects from `bucket`. Cleanup errors raise `RuntimeError`. Repeated calls and fresh crash-recovery instances converge idempotently.

## CloudFormation stack outputs

Every output of `<run>-identity` is a non-secret identifier or ARN.

| OutputKey | Value |
| --- | --- |
| `RunId` | Run identifier (`rzm-<12 lowercase hex>`). |
| `UserPoolId` | Cognito user pool ID (`<region>_...`). |
| `UserPoolArn` | Cognito user pool ARN. |
| `UserPoolClientId` | Cognito public app client ID (`GenerateSecret: false`). |
| `PolicyStoreId` | Verified Permissions policy store ID. |
| `PolicyStoreArn` | Verified Permissions policy store ARN. |
| `IdentitySourceId` | Verified Permissions Cognito identity source ID. |
| `AuthorizerFunctionName` | Normal Go AVP authorizer Lambda name (`<run>-authorizer`). |
| `AuthorizerFunctionArn` | Normal Go AVP authorizer Lambda ARN. |
| `AlwaysAllowFunctionName` | Negative-test Lambda name (`<run>-authorizer-always-allow`). |
| `AlwaysAllowFunctionArn` | Negative-test Lambda ARN. |
| `AuthorizerRoleName` | Shared least-privilege Lambda execution role name (`<run>-authorizer-role`). |
| `AuthorizerRoleArn` | Shared least-privilege Lambda execution role ARN. |
| `AuthorizerBoundaryArn` | Run-scoped IAM permissions boundary ARN (`<run>-authorizer-boundary`). |
| `AuthorizerLogGroupName` | CloudWatch log group for `<run>-authorizer` (`<run>-authorizer-logs`). |
| `AlwaysAllowLogGroupName` | CloudWatch log group for `<run>-authorizer-always-allow` (`<run>-authorizer-always-allow-logs`). |

## Expiry guard and cleanup contract

The `<run>-identity` stack is structured for single-stack teardown by the run's independent EventBridge Scheduler expiry cleanup Lambda.

1. Both `UserPool` (`DeletionProtection: INACTIVE`) and `PolicyStore` (`DeletionProtection.Mode: DISABLED`) allow unattended deletion. Deleting the Cognito user pool removes all synthetic users created after stack deployment, and deleting the Verified Permissions policy store removes all Cedar `permit` and `forbid` policies created after stack deployment.
2. Both CloudWatch log groups are declared in the stack with `DeletionPolicy: Delete` and `DependsOn` from the Lambda functions, so CloudFormation deletes the functions before deleting the log groups and leaves no orphaned log groups.
3. The expiry guard must delete the `<run>-identity` stack before emptying and deleting the run's S3 bucket. Deleting the stack removes all Cognito, Verified Permissions, IAM, Lambda, and CloudWatch Logs resources created by this slice. Deleting the `<run>/identity/authorizer-*.zip` objects (or emptying the run bucket) removes the remaining S3 objects.
4. Minimum IAM permissions required by the expiry guard to delete `<run>-identity`:
   - `cloudformation:DescribeStacks`, `cloudformation:DescribeStackEvents`, `cloudformation:DeleteStack` on `arn:aws:cloudformation:<region>:<account>:stack/<run>-identity/*`
   - `lambda:DeleteFunction`, `lambda:GetFunction` on `arn:aws:lambda:<region>:<account>:function:<run>-authorizer*`
   - `logs:DeleteLogGroup`, `logs:DescribeLogGroups` on `arn:aws:logs:<region>:<account>:log-group:<run>-authorizer*`
   - `iam:DeleteRole`, `iam:DeleteRolePolicy`, `iam:DeletePolicy`, `iam:GetRole`, `iam:GetPolicy`, `iam:ListPolicyVersions`, `iam:DeleteRolePermissionsBoundary` on `<run>-authorizer-*` resources
   - `verifiedpermissions:DeleteIdentitySource`, `verifiedpermissions:DeletePolicyStore`, `verifiedpermissions:GetIdentitySource`, `verifiedpermissions:GetPolicyStore` on the run policy store
   - `cognito-idp:DeleteUserPoolClient`, `cognito-idp:DeleteUserPool`, `cognito-idp:DescribeUserPool`, `cognito-idp:DescribeUserPoolClient` on the run user pool
   - `s3:DeleteObject` on `arn:aws:s3:::<bucket>/<run>/identity/*`
5. Amazon Cognito retains deleted user pools in an inactive state internally for 14 days after `DeleteUserPool` succeeds, during which the pool is not visible or usable in the account. The expiry guard does not need extra steps for that retention window, and `DeleteStack` reports `DELETE_COMPLETE` immediately.

## Offline verification commands

Run the nested Go authorizer checks and cross-build check from the repository root.

```sh
(cd tools/cloudproto/aws/authorizer && go vet ./... && go test -race -count=1 ./... && go vet -tags cloudproto_always_allow ./... && go test -tags cloudproto_always_allow -race -count=1 ./...)
```

Run the Python offline suite with `boto3` (and optionally `pyyaml` for full YAML AST verification of `identity-stack.yaml`).

```sh
uv run --python 3.12 --with boto3 --with pyyaml --with pytest pytest -v tools/cloudproto/aws/test_identity.py
```
