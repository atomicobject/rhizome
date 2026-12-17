# Temporary AWS safety guard reference

This directory holds the Go `guard` module (`github.com/atomicobject/rhizome/tools/cloudproto/aws/guard_assets`), the CloudFormation templates it embeds, the Go cleanup Lambda bootstrap, and the Go recovery CLI for SPEC-0149 trials. The earlier Python files (`cleanup_lambda.py`, `cleanup.sh`, and `../guard.py`) remain in place until full Go parity is proven across all adjacent modules.

## Boundaries and invariants

- **Account and region lock.** `guard.New(cfg, run, account)` accepts only an `aws.Config` set to `us-east-1`, a `run` matching `^rzm-[0-9a-f]{12}$`, and a 12-digit AWS `account`. Every context-taking method and every cleanup pass runs `sts:GetCallerIdentity` against `account` before calling any other AWS API.
- **Run ownership.** Every created resource carries the tag `RunId=<run>` and a `<run>` name prefix. Cleanup deletes only resources that pass both checks, plus customer-managed KMS keys tagged `RunId=<run>` and KMS aliases whose target key is owned by `<run>`. Guard roles, cleanup Lambda functions, and EventBridge schedules pass exact ARN, role, boundary, environment, and tag verification before replacement or deletion. Ambiguous ownership fails closed, and unowned resources or other runs stay untouched.
- **No shared account changes.** The CloudFormation templates never create or modify AWS service-linked roles or account defaults. `GuardPermissionsBoundary` denies `iam:CreateServiceLinkedRole`, `iam:DeleteServiceLinkedRole`, `s3:PutAccountPublicAccessBlock`, `organizations:*`, `account:*`, `budgets:*`, and default EBS or IMDS account changes. Narrow Go SDK v2 interfaces omit `lambda:ListFunctions` and `ec2:DeleteFleets` at compile time. Call `g.VerifyServiceLinkedRoles(ctx)` to confirm required roles such as `AWSServiceRoleForECS` already exist before enabling ECS.
- **Event authentication and runtime bound.** `SchedulerExecutionRole` trusts the exact default EventBridge Scheduler schedule-group ARN (`arn:aws:scheduler:us-east-1:<account>:schedule-group/default`) with `aws:SourceAccount` and invokes only `<run>-expiry-cleanup` tagged `RunId=<run>`. The independent EventBridge schedule accepts a TTL between 60 seconds and 7200 seconds (2 hours). Lambda events require an HMAC-SHA256 signature (`EVENT_AUTH_SECRET`), reject premature expiry before `DEADLINE_UTC`, reject expired rehearsal events, and reject expired or unowned reservation retirement events.

## Go module layout and assets

- `go.mod` and `go.sum` pin official AWS SDK v2 service modules and `github.com/aws/aws-lambda-go`.
- `guard_stack.json`, `network_stack.json`, and `rehearsal_stack.json` are embedded untouched into package `guard` with `//go:embed`.
- `cmd/cleanup-lambda` builds the static Linux `arm64` Go `bootstrap` binary for `provided.al2023` Lambda execution (`<run>-expiry-cleanup`).
- `cmd/guard-cleanup` runs standalone run-scoped inventory and dependency-ordered cleanup from the command line.
- `guard_stack.json` defines `<run>-guard`: the least-privilege permissions boundary (`<run>-guard-boundary`), the cleanup Lambda execution role (`<run>-expiry-cleanup-role`), the EventBridge Scheduler invocation role (`<run>-expiry-scheduler-role`), and the `/aws/lambda/<run>-expiry-cleanup` log group with 7-day retention.
- `network_stack.json` defines `<run>-network`: the private work bucket (`<run>-<account>-work`) with all four Block Public Access settings, AES256 encryption, versioning, `BucketOwnerEnforced`, and a TLS-only bucket policy, plus the disposable `10.99.0.0/22` VPC in one `us-east-1` Availability Zone.
- `rehearsal_stack.json` defines `<run>-rehearsal`: a minimal VPC, `/28` subnet, and no-inbound security group paired during `g.Rehearse(ctx)` with an orphaned detached ENI, a versioned S3 bucket, and a disposable KMS key.

## Go integration API

Import `github.com/atomicobject/rhizome/tools/cloudproto/aws/guard_assets` as package `guard`:

1. `g, err := guard.New(cfg, run, account)` validates `cfg.Region == "us-east-1"`, `run`, and `account` without network I/O. Use `guard.NewWithOptions` or `guard.NewWithClients` to inject custom options or narrow fake clients.
2. `err := g.Install(ctx, bootstrapPath)` validates that `bootstrapPath` is a non-symlink Linux `arm64` ELF64 binary, packages it into a deterministic `bootstrap` zip with mode `0755`, creates `<run>-guard`, deploys `<run>-expiry-cleanup` on `provided.al2023` (`arm64`, handler `bootstrap`), and arms the `rate(20 minutes)` EventBridge schedule starting at the UTC deadline. Inspect evidence with `g.Installation()` and `g.Deadline()`.
3. `err := g.Rehearse(ctx)` seeds `<run>-rehearsal`, a detached ENI outside CloudFormation, a populated versioned S3 bucket with a delete marker and open multipart upload, and a disposable KMS key and alias tagged `Purpose=guard-rehearsal` and a unique `RehearsalId`. It triggers `<run>-expiry-cleanup` through EventBridge Scheduler with a signed `reason="rehearsal"` payload (`keep_guard=true`, `rehearsal_id`, `not_after_utc`), verifies cleanup and repeat idempotency, verifies the KMS key entered `PendingDeletion` with a scheduled date, and confirms the main expiry guard stays armed. Inspect evidence with `g.RehearsalReport()`.
4. `err := g.Create(ctx)` verifies the expiry guard is armed, creates `<run>-network`, verifies all bucket and AWS-01 network invariants, and populates `g.Bucket()`, `g.Network()` (keys `HostSubnet`, `TaskSubnet`, `SecurityGroup`, `VpcId`), `g.NetworkDetails()`, and `g.Created()`.
5. `inv, err := g.Inventory(ctx)` enumerates run-owned residual resources and pending KMS deletions without mutating AWS.
6. `err := g.Close(ctx)` cleans all run-owned resources in dependency order, verifies zero residue, and records `g.CloseReport()`. On residual errors, `errors.As(err, &resErr)` exposes `*guard.ResidualResourcesError` with the full `CleanupReport`.

## Network topology and AWS-01 cap

`g.Create(ctx)` deploys `<run>-network` and exposes `g.Bucket()` and `g.Network()` with exact keys `HostSubnet`, `TaskSubnet`, `SecurityGroup`, and `VpcId`.

| Subnet | CIDR | Role | Route |
| --- | --- | --- | --- |
| `HostSubnet` | `10.99.0.0/28` | Private IPv4-only ECS or EC2 host cap | NAT Gateway and S3 Gateway Endpoint |
| `TaskSubnet` | `10.99.1.0/24` | Private IPv4-only task and endpoint subnet | NAT Gateway and S3 Gateway Endpoint |
| `PublicSubnet` | `10.99.2.0/28` | Single-AZ NAT Gateway subnet only | Internet Gateway |

A `/28` subnet has 16 IPv4 addresses. AWS reserves 5 addresses, leaving 11 usable addresses. `network_stack.json` allocates 9 detached run-owned ENIs (`10.99.0.4` through `10.99.0.12`, tagged `Purpose=host-subnet-ip-reservation`) inside `HostSubnet`. `g.Create(ctx)` queries EC2 and S3 after stack creation and fails unless:

1. `HostSubnet` is `/28`, IPv4-only, private, and reports `AvailableIpAddressCount == 2`.
2. Exactly 9 detached run-owned reservation ENIs occupy `HostSubnet`, with no other ENIs present.
3. The VPC contains only `HostSubnet`, `TaskSubnet`, and `PublicSubnet` in the same Availability Zone.
4. `SecurityGroup` has zero inbound rules.
5. Both `HostSubnet` and `TaskSubnet` route `0.0.0.0/0` through the single-AZ NAT Gateway and attach to the S3 Gateway Endpoint (`com.amazonaws.us-east-1.s3`).
6. `g.Bucket()` blocks all public access and carries `RunId=<run>`.

## Cleanup dependency order and KMS pending deletion

Both `g.Close(ctx)` and `<run>-expiry-cleanup` run these phases in order:

1. Re-verify `sts:GetCallerIdentity` against `account` in `us-east-1`.
2. Set desired count to zero, stop tasks, and delete services. Wait for ECS to retire hosts before deleting the managed capacity provider and cluster. If stopping tasks or retiring hosts fails, preserve `<run>-managed` and IAM roles for the next cleanup pass. Only the workstation deregisters active task definitions, because AWS requires regional wildcard authority to deregister them. The expiry Lambda reports active revisions as residue and keeps the schedule armed for operator cleanup.
3. Terminate owned direct EC2 instances (`RunId=<run>`, `Name` prefixed with `<run>`, and no ECS-managed tags) and wait for `terminated`.
4. Empty owned ECR repositories and owned S3 buckets (abort multipart uploads, remove all object versions and delete markers).
5. Delete non-reservation detached ENIs, then delete workload stacks in order: `<run>-issuer`, `<run>-managed`, `<run>-direct`, `<run>-rehearsal`, any extra `<run>-*` workload stacks, and `<run>-identity`. The 9 host-subnet reservation ENIs remain intact until ECS and `<run>-managed` are gone.
6. Sweep any remaining owned ECR repositories, direct EC2 instances, verified non-guard Lambdas and schedules, log groups, IAM roles and policies, Cognito user pools (deleting any user pool domain first), and Verified Permissions policy stores. Delete `alias/<run>*` only when the target KMS key is owned by `<run>`, disable active owned KMS keys, and schedule deletion at `PendingWindowInDays=7`.
7. Re-empty owned S3 buckets, delete `<run>-network`, and sweep orphaned owned network resources or buckets (revoking cross-group security group rules before deleting security groups).
8. Reconcile task definition revisions after removing the network so a pending deletion cannot retain the NAT gateway. Run `CollectInventory(ctx, excludeGuard=true)`, failing closed on `AccessDenied` for account list APIs and run-prefixed resources (skipping only KMS key-policy `AccessDenied` on unrelated keys). If any non-guard residual resource, ambiguous ownership, or cleanup error remains, keep the expiry guard armed and fail with `*guard.ResidualResourcesError`.
9. Verify schedules and the cleanup function belong to this run before removing them. Only the workstation removes `<run>-guard` and `/aws/lambda/<run>-expiry-cleanup` and verifies the complete inventory.

KMS keys in `PendingDeletion` are never reported as deleted. They appear in `PendingDeletions` with `Identifier`, `ARN`, `State="PendingDeletion"`, and scheduled UTC `DeletionDate`. Active or disabled KMS keys fail inventory verification as residual resources.

## Build, CLI, and offline tests

Build the static Linux `arm64` Lambda bootstrap binary from `tools/cloudproto/aws/guard_assets`:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -tags lambda.norpc -ldflags='-s -w' -o bootstrap ./cmd/cleanup-lambda
```

Build the standalone recovery CLI:

```sh
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -mod=readonly -trimpath -ldflags='-s -w' -o guard-cleanup ./cmd/guard-cleanup
```

Run manual inventory or cleanup against an authorized account:

```sh
go run ./cmd/guard-cleanup --run rzm-0123456789ab --account <12-digit-account> --inventory-only
go run ./cmd/guard-cleanup --run rzm-0123456789ab --account <12-digit-account>
```

Run offline Go tests without AWS credentials:

```sh
go test -race -v ./...
```
