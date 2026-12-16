# Temporary AWS safety guard reference

This directory holds the CloudFormation templates, cleanup Lambda source, and manual teardown script used by `tools/cloudproto/aws/guard.py` for SPEC-0149 feasibility runs.

## Boundaries and invariants

- **Account and region lock.** `Guard(session, run, account)` accepts only a `boto3.Session` configured for `us-east-1`, a `run` matching `^rzm-[0-9a-f]{12}$`, and a 12-digit AWS `account`. Every mutating method and every cleanup pass re-runs `sts:GetCallerIdentity` against `account` before calling other APIs.
- **Run ownership.** Every created resource carries the tag `RunId=<run>` and a `<run>` name prefix. Cleanup deletes only resources that match both ownership checks (and customer-managed KMS keys tagged `RunId=<run>`, plus KMS aliases whose verified target key is owned by `<run>`). Schedules, guard roles, and Lambda functions undergo exact target/role/tag ownership verification before install replacement or deletion; ambiguous ownership fails closed. Unowned resources and other runs stay untouched.
- **No shared account changes.** The templates never create or modify AWS service-linked roles or account defaults. `GuardPermissionsBoundary` explicitly denies `iam:CreateServiceLinkedRole`, `iam:DeleteServiceLinkedRole`, `s3:PutAccountPublicAccessBlock`, `organizations:*`, `account:*`, `budgets:*`, and default EBS or IMDS account changes. Lambda discovery addresses only the three known function names. No account-wide `lambda:ListFunctions`, `lambda:GetFunction` or `scheduler:GetSchedule` read is permitted; Lambda and schedule inspection/deletion are scoped to `${RunId}-*`, `kms:DeleteAlias` requires both the run-prefixed alias and a `RunId`-tagged target key, and `verifiedpermissions:DeleteIdentitySource` is run-scoped for CloudFormation teardown. Call `guard.verify_service_linked_roles()` to confirm required roles such as `AWSServiceRoleForECS` already exist before enabling ECS.
- **Event authentication and runtime bound.** `SchedulerExecutionRole` trusts the exact default EventBridge Scheduler schedule-group ARN (`arn:aws:scheduler:us-east-1:<account>:schedule-group/default`) with `aws:SourceAccount`, and invokes only `<run>-expiry-cleanup` tagged `RunId=<run>`. The independent EventBridge Scheduler deadline accepts a TTL between 60 seconds and 7200 seconds (2 hours). Lambda events require an HMAC-SHA256 signature (`EVENT_AUTH_SECRET`), reject premature expiry before `DEADLINE_UTC`, and reject expired rehearsal events.

## Assets in this directory

- `guard_stack.json` defines `<run>-guard`: the least-privilege permissions boundary (`<run>-guard-boundary`), the cleanup Lambda execution role (`<run>-expiry-cleanup-role`), the EventBridge Scheduler invocation role (`<run>-expiry-scheduler-role`), and the `/aws/lambda/<run>-expiry-cleanup` log group with 7-day retention.
- `cleanup_lambda.py` implements the dependency-ordered cleanup engine, residue inventory, AWS Lambda entrypoint (`lambda_handler`), and standalone CLI. `guard.py` imports this module directly and zips the exact file for `<run>-expiry-cleanup` so local teardown and independent expiry teardown run identical logic.
- `network_stack.json` defines `<run>-network`: the private work bucket (`<run>-<account>-work`) with all four Block Public Access settings, AES256 encryption, versioning, `BucketOwnerEnforced`, and TLS-only bucket policy, plus the disposable `10.99.0.0/22` VPC in one `us-east-1` Availability Zone.
- `rehearsal_stack.json` defines `<run>-rehearsal`: a minimal VPC, `/28` subnet, and no-inbound security group that `guard.rehearse()` pairs with an orphaned detached ENI, a populated versioned S3 bucket, and a disposable KMS key to test partial-failure cleanup.
- `cleanup.sh` invokes `cleanup_lambda.py` with `AWS_REGION=us-east-1` for manual recovery or residue checks.

## Network topology and AWS-01 cap

`guard.create()` deploys `<run>-network` and exposes `guard.bucket` and `guard.network` with exact keys `HostSubnet`, `TaskSubnet`, `SecurityGroup`, and `VpcId`.

| Subnet | CIDR | Role | Route |
| --- | --- | --- | --- |
| `HostSubnet` | `10.99.0.0/28` | Private IPv4-only ECS/EC2 host cap | NAT Gateway + S3 Gateway Endpoint |
| `TaskSubnet` | `10.99.1.0/24` | Private IPv4-only task and endpoint subnet | NAT Gateway + S3 Gateway Endpoint |
| `PublicSubnet` | `10.99.2.0/28` | Single-AZ NAT Gateway subnet only | Internet Gateway |

A `/28` subnet has 16 IPv4 addresses. AWS reserves 5 addresses, leaving 11 usable addresses. `network_stack.json` allocates 9 detached run-owned ENIs (`10.99.0.4` through `10.99.0.12`, tagged `Purpose=host-subnet-ip-reservation`) inside `HostSubnet`. `guard.create()` queries EC2 and S3 after stack creation and fails unless:

1. `HostSubnet` is `/28`, IPv4-only, private, and reports `AvailableIpAddressCount == 2`.
2. Exactly 9 detached run-owned reservation ENIs occupy `HostSubnet`, with no other ENIs present.
3. The VPC contains only `HostSubnet`, `TaskSubnet`, and `PublicSubnet` in the same Availability Zone.
4. `SecurityGroup` has zero inbound rules (`IpPermissions == []`).
5. Both `HostSubnet` and `TaskSubnet` route `0.0.0.0/0` through the single-AZ NAT Gateway and attach to the S3 Gateway Endpoint (`com.amazonaws.us-east-1.s3`).
6. `guard.bucket` blocks all public access and carries `RunId=<run>`.

## Lifecycle order

1. `guard = Guard(session, run, account)` validates arguments and verifies STS identity.
2. `guard.install()` creates `<run>-guard`, zips and deploys `<run>-expiry-cleanup`, and arms the recurring EventBridge schedule `<run>-expiry-cleanup` at the absolute UTC deadline. It retries every 20 minutes until clean teardown removes the schedule.
3. `guard.rehearse()` seeds `<run>-rehearsal`, an orphaned ENI outside CloudFormation, a versioned S3 bucket with multiple versions, a delete marker, and an open multipart upload, plus a test KMS key with an alias, all tagged `Purpose=guard-rehearsal` and a unique `RehearsalId`. It triggers `<run>-expiry-cleanup` through EventBridge Scheduler with a signed `reason="rehearsal"` payload (`keep_guard=True`, `rehearsal_id`, `not_after_utc`). Rehearsal mode cleans only resources matching that rehearsal's `Purpose` and `RehearsalId` so duplicate or delayed rehearsal deliveries can never touch active workloads. `guard.rehearse()` waits for the Lambda to clear every seeded resource, repeats rehearsal cleanup for idempotency, verifies the KMS key entered `PendingDeletion` with a recorded deletion date, and confirms the main expiry guard stays armed.
4. `guard.create()` verifies the expiry guard is armed in AWS, creates `<run>-network`, verifies all bucket and AWS-01 network invariants, and populates `guard.bucket` and `guard.network`.
5. `guard.close()` cleans all run-owned resources in dependency order and verifies zero residue. You can call `guard.close()` from a fresh `Guard(session, run, account)` instance after an interrupted run, and you can retry it safely.

The operator needs [permission to tag the S3 bucket on creation](https://docs.aws.amazon.com/AmazonS3/latest/API/API_CreateBucketConfiguration.html). The signed rehearsal performs read-only workload inventory using the deployed Lambda SDK before removing its markers. Missing managed-resource visibility or discovery permissions stop the trial before workload creation.

## Cleanup dependency order and KMS pending deletion

Both `guard.close()` and `<run>-expiry-cleanup` execute these phases in order:

1. Re-verify `sts:GetCallerIdentity` against `account` in `us-east-1`.
2. Set the desired count to zero, stop tasks and delete services. Wait for ECS to retire the hosts before deleting the managed capacity provider and cluster. If stopping tasks or retiring hosts fails, preserve the managed stack and its IAM roles for the next cleanup pass. Only the workstation deregisters active task definitions, because AWS requires regional wildcard authority to deregister them. The expiry Lambda reports those revisions as residue and keeps the schedule armed for the operator's final cleanup.
3. Terminate owned direct EC2 instances (`RunId=<run>`, `Name` prefixed with `<run>`, and no ECS-managed tags) and wait for `terminated`.
4. Empty owned ECR repositories and owned S3 buckets (abort multipart uploads, remove all object versions and delete markers).
5. Delete non-reservation detached ENIs, then delete workload stacks in order: `<run>-issuer`, `<run>-managed`, `<run>-direct`, `<run>-rehearsal`, other `<run>-*` workload stacks, and `<run>-identity`. The 9 host-subnet reservation ENIs remain intact until ECS and `<run>-managed` are gone.
6. Sweep any remaining owned ECR repositories, direct EC2 instances, verified non-guard Lambdas and schedules, log groups, IAM roles and policies, Cognito user pools (deleting any user pool domain first), and Verified Permissions policy stores. Delete `alias/<run>*` only when the target KMS key is owned by `<run>`, disable active owned KMS keys, and schedule deletion at `PendingWindowInDays=7`.
7. Re-empty owned S3 buckets, delete `<run>-network` (removing the 9 reservation ENIs, NAT Gateway, EIP, S3 endpoint, subnets, security group, IGW, VPC, and work bucket), and sweep any orphaned owned network resources or buckets (revoking cross-group security group rules before deleting security groups).
8. Reconcile task definition revisions after removing the network so a pending deletion cannot retain the NAT gateway. Run `collect_inventory(exclude_guard=True)` (failing closed on `AccessDenied` for account list APIs and run-prefixed resources; only KMS key-policy `AccessDenied` on unrelated keys is skipped). If any non-guard residual resource, ambiguous ownership, or cleanup error remains, keep the expiry guard armed and fail with `ResidualResourcesError`.
9. Verify the schedules and cleanup function belong to this run before removing them. The cleanup role and its permissions boundary explicitly deny deletion of the guard IAM roles and policy. Missing boundaries block teardown. Only the workstation removes the guard stack and log group and verifies the complete inventory. The Lambda leaves its own execution role stack for this final step.

The managed reservation rehearsal uses a signed event naming one task. The handler checks its ARN, task definition, tags, starter and group, and rejects events older than two minutes. It cannot trigger workload teardown.

KMS keys in `PendingDeletion` are never reported as deleted. They are returned in `pending_deletions` with their `key_id`, `arn`, `state="PendingDeletion"`, and scheduled UTC `deletion_date`. Active or disabled KMS keys fail inventory verification as residual resources.

## Manual inventory and recovery commands

Run from the repository root after authenticating to the verified Rhizome AWS account:

```sh
tools/cloudproto/aws/guard_assets/cleanup.sh --run rzm-0123456789ab --account <12-digit-account> --inventory-only
tools/cloudproto/aws/guard_assets/cleanup.sh --run rzm-0123456789ab --account <12-digit-account>
```

Run offline tests without AWS credentials:

```sh
uv run --offline --python 3.12 --with boto3 --with pytest pytest tools/cloudproto/aws/test_guard.py
```
