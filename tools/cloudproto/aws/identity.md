# AWS feasibility identity slice

This reference describes the SPEC-0149 batch 2 identity components under `tools/cloudproto/aws/`.

- `tools/cloudproto/aws/identity/identity.go` owns the `Identity` type, Go Lambda zip packaging, CloudFormation lifecycle, Cognito synthetic users, Verified Permissions policies, dual authorization, immediate revocation fencing, and negative probes.
- `tools/cloudproto/aws/identity-stack.yaml` defines the disposable `<run>-identity` CloudFormation stack.
- `tools/cloudproto/aws/authorizer/` is a nested Go module (`github.com/atomicobject/rhizome/tools/cloudproto/aws/authorizer`) compiled for `provided.al2023` in two build modes. The default build evaluates requests against Amazon Verified Permissions (`IsAuthorized`). The `cloudproto_always_allow` build forges `allow: true` for negative tests.
- `tools/cloudproto/aws/identity/identity_test.go` runs offline unit, concurrency, fault-handling, template, and Go cross-build checks without live AWS calls or credentials.

## Naming, tagging, and secret boundaries

Every run uses an identifier matching `^rzm-[0-9a-f]{12}$`.

- The CloudFormation stack name is `<run>-identity`.
- Every named AWS resource created by this slice starts with `<run>-`.
- The S3 bucket argument must be a private bucket owned by the verified STS account and prefixed with `<run>`.
- Lambda deployment archives upload to `s3://<bucket>/<run>/identity/authorizer-normal.zip` and `s3://<bucket>/<run>/identity/authorizer-always-allow.zip` with `Tagging="RunId=<run>"` and `ExpectedBucketOwner`.
- `RunId=<run>` is set directly in CloudFormation on the stack, `AWS::Cognito::UserPool` (`UserPoolTags`), `AWS::IAM::Role`, both `AWS::Lambda::Function` resources, and both `AWS::Logs::LogGroup` resources.
- CloudFormation [tags the policy store at creation](https://docs.aws.amazon.com/AWSCloudFormation/latest/TemplateReference/aws-resource-verifiedpermissions-policystore.html#cfn-verifiedpermissions-policystore-tags) so the cleanup role can remove it after an interrupted deployment. `Identity.Create(ctx, vaults)` tags the IAM boundary via `iam:TagPolicy` after stack deployment.
- `AWS::Cognito::UserPoolClient`, `AWS::VerifiedPermissions::IdentitySource`, and individual Verified Permissions Cedar policies do not support AWS resource tags. Deleting their parent user pool or policy store removes them automatically.
- No real user data is created. Synthetic Cognito users are `<run>-u1`, `<run>-u2`, and `<run>-u3` with `MessageAction="SUPPRESS"` and no email or phone attributes.
- No passwords, Cognito tokens, or client secrets appear in CloudFormation parameters, CloudFormation outputs, Lambda payloads, `Identity.outputs`, `formatted identity values`, `Probes(ctx)` reports, logs, or raised error messages. The Cognito app client sets `GenerateSecret: false`, `AccessTokenValidity: 120` minutes, and `IdTokenValidity: 120` minutes (`RefreshTokenValidity: 1` day) so synthetic tokens cover the full 105-minute experiment runtime bound without mid-run expiration, and user passwords stay ephemeral in memory during `Create(ctx, vaults)`.

## Go API

Use the [identity module](identity/identity.go) from the experiment driver. Construct it with `identity.New(cfg, run, account, bucket, awsDir)`. The account is an independently verified 12-digit ID. The constructor makes no service calls.

- `Create(ctx, vaults)` prepares the synthetic users and policies. The first user can read every fixture. The second shares the first vault. The third can read the second vault.
- `Authorize(ctx, subject, vault, operation)` requires a matching normal Lambda decision and an independent access-token decision. Both must allow the linked principal, vault and action. Malformed replies and evaluation failures deny.
- `Revoke(ctx, subject)` fences pending work immediately. It adds a forbid policy, removes permits, disables the user and signs them out. It retains the unexpired token only to verify independent remote denials, then clears it. Failed proof leaves the local fence in place.
- `Probes(ctx)` exercises the forged allow, unauthorized operations and the Lambda role boundary.
- `Close(ctx)` fences all users, checks ownership and removes the stack and packages. Calls are retryable.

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

Run the identity simulation and SDK wire checks with no AWS credentials.

```sh
(cd tools/cloudproto/aws/identity && go vet ./... && go test -race -count=1 ./...)
```
