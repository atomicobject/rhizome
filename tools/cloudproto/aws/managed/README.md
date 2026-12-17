# Amazon ECS Managed Instances confidential sandbox adapter

`github.com/atomicobject/rhizome/tools/cloudproto/aws/managed` (`package managed`) implements the `CONFIDENTIAL_SANDBOX` launch, scaling, retirement rehearsal, and teardown adapter for SPEC-0149 on Amazon ECS Managed Instances using pinned AWS Go SDK v2 clients. `tools/cloudproto/aws/managed.py` remains beside it as the earlier Python reference until parity retirement completes. All AWS resources carry the `<run>` prefix (`rzm-<12 lowercase hex>`) and the tag `RunId=<run>`.

## Go module API and embedded assets

The nested Go module in `tools/cloudproto/aws/managed/go.mod` embeds the untouched template and asset files (`stack.yaml`, `Dockerfile.reader`, `Dockerfile.pause`, `Dockerfile.genpolicy`, `pause.go`, and `nitro-sandboxes-runtime-v1.pub`) with `//go:embed`. It calls AWS services directly through pinned AWS Go SDK v2 interfaces (`STSAPI`, `IAMAPI`, `EC2API`, `CFNAPI`, `ECRAPI`, `ECSAPI`, `LambdaAPI`) without shelling out to the AWS CLI or Python.

Primary adapter API:

- `New(cfg aws.Config, run, account, bucket string, network map[string]string, artifactsDir string, opts ...Option) (*Managed, error)` validates inputs and builds the run-scoped adapter.
- `(*Managed).Create(ctx)` validates static Linux ARM64 artifacts, checks STS account ownership and service-linked roles, verifies the R2 `/28` host subnet cap, selects an eligible Graviton Nitro instance type, creates or reconciles `<run>-managed`, verifies the capacity provider and stack role boundaries, and builds and pushes digest-pinned reader and pause images.
- `(*Managed).Prepare(ctx, vault, issuerHex)` reconciles the vault-scoped IAM role and permissions boundary, runs the verified `ecs-nitro-sandbox-genpolicy` container, registers the `CONFIDENTIAL_SANDBOX` task definition, verifies AWS-returned invariants, and returns `{"pcr17", "pcr8_service_name"}`.
- `(*Managed).Start(ctx, vault)`, `Stop(ctx, handle)`, `Healthy(ctx, handle)`, `Floor(ctx, n)`, `Hosts(ctx)`, and `Close(ctx)` manage task execution, host-floor reservation tasks, health checks, and dependency-ordered cleanup.
- `CheckServiceLinkedRoles`, `PhysicalHostCount`, `VerifyGenpolicyBundle`, `ValidateArtifactsDir`, `RetireReservation`, and `(*Managed).RehearseRetirement` expose prerequisite checks and scoped reservation retirement rehearsal.

Run the offline test suite from this directory:

```sh
cd tools/cloudproto/aws/managed
go test -race -v ./...
```

## Prerequisites

By default, the adapter requires both service-linked roles. The [operator runbook](../README.md) describes the opt-in for ECS to create the compute role. The base role is always required.

- `AWSServiceRoleForECS` under `/aws-service-role/`
- `AWSServiceRoleForECSCompute` under `/aws-service-role/`

The external network layer supplies four inputs in the `network` dictionary:

- `VpcId`: disposable experiment VPC ID.
- `HostSubnet`: dedicated IPv4-only `/28` subnet in `VpcId` with no NAT gateway, VPC endpoint, or foreign ENIs.
- `TaskSubnet`: separate private subnet in `VpcId` and in the same Availability Zone as `HostSubnet`, with at least four available IP addresses.
- `SecurityGroup`: run-scoped VPC security group in `VpcId`.

The target Availability Zone must offer at least one non-bare-metal ARM64 Graviton instance type with `NitroEnclavesSupport=supported`, at least 2 vCPUs, and at least 4096 MiB memory. The adapter checks `m6g.large`, `c6g.large`, `m7g.large`, `c7g.large`, `m6g.xlarge`, `c6g.xlarge`, `m7g.xlarge`, and `c7g.xlarge` in order and fails closed if none qualifies.

## R2 host subnet cap

Amazon ECS Managed Instances exposes no instance-count ceiling. To cap the fleet at two hosts, `create` enforces `AWS-01` before creating the CloudFormation stack `<run>-managed`:

1. Verifies `HostSubnet` is IPv4-only, has prefix length `/28` (11 usable addresses after AWS reserves 5), and contains zero foreign ENIs.
2. Checks the nine detached ENIs that the network guard created with the run ID and `Purpose=host-subnet-ip-reservation`.
3. Re-describes `HostSubnet` and verifies `AvailableIpAddressCount` equals 2 (or `AvailableIpAddressCount + owned_host_enis == 2` on an idempotent re-run) before enabling the capacity provider.
4. Creates `AWS::ECS::CapacityProvider` `<run>-managed-cp` with `NitroEnclavesEnabled: true`, `Subnets: [HostSubnet]` only, `LocalStorage: excluded`, `PropagateTags: CAPACITY_PROVIDER`, and `ScaleInAfter` between 0 and 60 seconds (default 30).
5. Places every task ENI in `TaskSubnet` with `assignPublicIp=DISABLED`, never in `HostSubnet`.

`start` and `floor` re-check both the host subnet cap and the observed ECS container instance count (`<= 2`) and fail closed with `HostCapError` if either limit is violated. `floor(count)` rejects any count outside `0..2`.

## Verified `ecs-nitro-sandbox-genpolicy` bundle

`prepare` and `floor` generate task attestation policies using the official AWS `ecs-nitro-sandbox-genpolicy` tool. Download and verify the Linux release bundle before running live trials:

```sh
tools/cloudproto/aws/managed/verify_genpolicy.sh \
	--download \
	--arch aarch64 \
	--bundle-dir /path/to/genpolicy-bundle
```

Pass `/path/to/genpolicy-bundle` via `genpolicy_bundle_dir` or `RZM_GENPOLICY_DIR`. Before executing `ecs-nitro-sandbox-genpolicy`, `managed.py` verifies:

1. `SHA256SUM.sig` over `SHA256SUM` with OpenSSL SHA-384 against the pinned official AWS P-384 key in `tools/cloudproto/aws/managed/nitro-sandboxes-runtime-v1.pub` (requires `Verified OK`).
2. `nitro-sandboxes-runtime.tar.gz` SHA-256 against `SHA256SUM`.
3. Extracted `ecs-nitro-sandbox-genpolicy` regular-file safety, SHA-256 against `SHA256SUM` (when listed), and ELF64 header.

The verified generator runs inside a read-only container built from the pinned Amazon Linux image in `Dockerfile.genpolicy`. It reads the task definition and a private, temporary Docker login for the run's ECR registry via read-only file mounts. No AWS session credentials are passed into the container. Keep the ECR login private. It inherits the caller's ECR permissions. Registry access is required for the generator to pin the image configuration.

## Confidentiality and scratch invariants

- **Stock trusted guest image.** The capacity provider uses the stock AWS-signed ECS Nitro Sandbox guest runtime. `parse_genpolicy_pcrs` fails closed if `kms:RecipientAttestation:PCR8:ServiceName` is present and differs from `ecs.amazonaws.com`, and requires a 96-character SHA-384 hex `PCR17` value.
- **No plaintext fallback.** Every reader and reservation task definition uses `trustedExecutionConfiguration.isolationMode=CONFIDENTIAL_SANDBOX` with a verified base64 `attestationPolicy`. `start`, `floor`, and `healthy` reject tasks whose `trustedExecutionSummary` reports any other isolation mode or an unconfigured policy.
- **Immutable scratch images.** `create(artifacts)` validates that `relay`, `cloudguest`, and `recipient` are statically linked Linux ARM64 ELF64 binaries and that `ca-certificates.crt` is a PEM bundle. It builds `Dockerfile.reader` (`FROM scratch`) and `Dockerfile.pause` (`FROM scratch`, built from `pause.go`), pushes both to the run's `IMMUTABLE` ECR repository `<run>`, and pins every task definition to `@sha256:<digest>`.
- **Verified tmpfs scratch.** Reader containers set `readonlyRootFilesystem: true`, `TMPDIR=/tmp`, `capabilities.drop=["ALL"]`, and a `linuxParameters.tmpfs` mount at `/tmp` of at least `128` MiB with `rw`, `nosuid`, `nodev`, `noexec`. Both pre-registration and AWS-returned task definitions are checked against this invariant.
- **Stable measured command.** Reader tasks invoke entrypoint `/relay` with exact arguments `--vault <ID> --issuer <HEX> --bucket <NAME> --region <REGION>` and no launch ID, no container log driver, and no task overrides.
- **Scoped task role and permissions boundaries.** Every managed IAM role carries a run-scoped permissions boundary: stack roles `<run>-ecs-instance-role`, `<run>-ecs-infra-role`, and `<run>-ecs-exec-role` attach `<run>-ecs-instance-boundary`, `<run>-ecs-infra-boundary` (excluding `iam:CreateServiceLinkedRole`, locking `iam:PassRole` to `<run>-ecs-instance-role`, and locking EC2 compute placement to `HostSubnet` and `SecurityGroup`), and `<run>-ecs-exec-boundary` (locking ECR pulls to repository `<run>`). `prepare(vault, issuer_hex)` creates `<run>-task-<slug>` with both an inline policy and a dedicated permissions boundary `<run>-task-<slug>-boundary` allowing only `s3:GetObject` on `objects/<vault>/*` and `mail/<vault>/in/*`, and `s3:PutObject` on `mail/<vault>/out/*`. The task role has no KMS permissions, no bucket listing permissions, and no cross-vault access.
- **Data-free reservation floor.** `floor(count)` reconciles `<run>-reserve` tasks using `Dockerfile.pause`, `CONFIDENTIAL_SANDBOX`, no `taskRoleArn`, and `placementConstraints=[{"type": "distinctInstance"}]`. Calling `floor(0)` stops all reservation tasks so ECS Managed Instances scales the fleet to zero after `ScaleInAfter`.

## Resource inventory for `<run>`

| Resource | Name or identifier | Owner |
| --- | --- | --- |
| CloudFormation stack | `<run>-managed` | `create` / `close` |
| ECS cluster | `<run>` | Stack `<run>-managed` |
| ECS capacity provider | `<run>-managed-cp` | Stack `<run>-managed` |
| Private ECR repository | `<run>` | Stack `<run>-managed` |
| ECS infrastructure role & boundary | `<run>-ecs-infra-role`, `<run>-ecs-infra-boundary` | Stack `<run>-managed` |
| ECS instance role, boundary & profile | `<run>-ecs-instance-role`, `<run>-ecs-instance-boundary`, `<run>-ecs-instance-profile` | Stack `<run>-managed` |
| Task execution role & boundary | `<run>-ecs-exec-role`, `<run>-ecs-exec-boundary` | Stack `<run>-managed` |
| Per-vault task IAM roles & boundaries | `<run>-task-<slug>`, `<run>-task-<slug>-boundary` | `prepare` / `close` |
| Reader task definitions | `<run>-reader-<slug>:<rev>` | `prepare` / `close` |
| Reservation task definitions | `<run>-reserve:<rev>` | `floor` / `close` |
| Running tasks | Cluster `<run>` tasks | `start` / `floor` / `stop` / `close` |
| Host-cap reservation ENIs | Nine detached ENIs in the private host subnet | Network guard |

## Cleanup order

The operator performs the full sequence below. The expiry Lambda can retire hosts and remove storage and networking. It leaves active task definitions for the operator because [ECS requires account-wide regional permission to deregister them](https://docs.aws.amazon.com/service-authorization/latest/reference/list_ecs.html). The guard reports those revisions as residue and stays armed until the operator runs cleanup.

Run teardown in this exact dependency order for a single verified account, region, and `run`. Never call `ec2:TerminateInstances` on ECS Managed Instances, never modify shared IAM roles or service-linked roles, and never delete the nine host-subnet reservation ENIs until the `<run>-managed` stack and capacity provider are confirmed deleted.

1. **Stop every ECS task in cluster `<run>`.**
	- Paginate `ecs:ListTasks(cluster=<run>, desiredStatus="RUNNING")` and `desiredStatus="PENDING"`. Ignore `ClusterNotFoundException`.
	- Call `ecs:StopTask(cluster=<run>, task=<arn>, reason="expiry cleanup")` for every returned task ARN (covers both reader tasks and `<run>-reserve` tasks).
	- Poll `ecs:ListTasks` across `RUNNING` and `PENDING` until both lists are empty.

2. **Wait for ECS Managed Instances provider-managed host retirement.**
	- Check both container instances and EC2 instances in the dedicated subnet with `IncludeManagedResources=True`. Retain the stack if task shutdown fails or either inventory remains nonempty.
	- Paginate `ecs:ListContainerInstances(cluster=<run>, status=S)` for `S` in `ACTIVE`, `REGISTERING`, `DRAINING`, `DEREGISTERING`. Ignore `ClusterNotFoundException`.
	- Poll until zero container instances remain. With `ScaleInAfter <= 60`, ECS terminates the managed hosts automatically after all tasks stop.
	- Do not call `ec2:TerminateInstances`; fail the cleanup if managed instances refuse to retire before the deadline.

3. **Deregister and delete all owned `<run>` / `<run>-*` ECS task definitions.**
	- Paginate `ecs:ListTaskDefinitionFamilies(familyPrefix="<run>", status="ALL")` and exact-filter families to `family == <run>` or `family.startswith("<run>-")`. Never pass a partial family prefix to `ecs:ListTaskDefinitions` (which requires a full family name).
	- For each matched full family, paginate `ecs:ListTaskDefinitions(familyPrefix=<family>, status="ACTIVE")` and verify ARN account/region and `ecs:ListTagsForResource` tag `RunId=<run>` before calling `ecs:DeregisterTaskDefinition(taskDefinition=<arn>)`.
	- For each matched full family, paginate `ecs:ListTaskDefinitions(familyPrefix=<family>, status="INACTIVE")`, verify ownership, and call `ecs:DeleteTaskDefinitions(taskDefinitions=<batch>)` in batches of at most 10 ARNs. Check the `failures` array on each response and fail cleanup if any deletion fails.
	- Enumerate `DELETE_IN_PROGRESS` revisions via both full-family `ecs:ListTaskDefinitions(familyPrefix=<family>, status="DELETE_IN_PROGRESS")` and account-wide `ecs:ListTaskDefinitions(status="DELETE_IN_PROGRESS")` (exact-filtering family before `ecs:ListTagsForResource`), wait for async ECS deletion to finish, and retain explicit `DELETE_IN_PROGRESS` evidence and fail cleanup if any owned revision remains `DELETE_IN_PROGRESS`.

4. **Delete all per-vault task IAM roles (`<run>-task-*`) and their boundary policies (`<run>-task-*-boundary`).**
	- Paginate `iam:ListRoles` and select only roles whose `RoleName` starts with `<run>-task-` and carry `RunId=<run>` and `Role=reader-task`.
	- For each role, paginate `iam:ListRolePolicies` and call `iam:DeleteRolePolicy`, paginate `iam:ListAttachedRolePolicies` and call `iam:DetachRolePolicy`, then call `iam:DeleteRole`. Ignore `NoSuchEntity`.
	- After the roles are deleted, paginate `iam:ListPolicies(Scope="Local")`, verify `RunId=<run>` and `Role=reader-task-boundary` via `iam:GetPolicy`, delete non-default versions via `iam:DeletePolicyVersion`, and call `iam:DeletePolicy`.

5. **Empty the private ECR repository `<run>`.**
	- Paginate `ecr:ListImages(repositoryName=<run>)`. Ignore `RepositoryNotFoundException`.
	- Call `ecr:BatchDeleteImage(repositoryName=<run>, imageIds=<batch>)` in batches of at most 100 image identifiers (preferring `{"imageDigest": ...}`). Check the `failures` array and fail cleanup if any image fails to delete.
	- If the stack is already gone or stuck in `DELETE_FAILED` on the repository, call `ecr:DeleteRepository(repositoryName=<run>, force=True)` only for repository `<run>`.

6. **Delete CloudFormation stack `<run>-managed` and wait for `DELETE_COMPLETE`.**
	- Call `cloudformation:DescribeStacks(StackName="<run>-managed")`. If the stack does not exist, treat this step as complete.
	- Otherwise call `cloudformation:DeleteStack(StackName="<run>-managed")` (unless already `DELETE_IN_PROGRESS`) and poll `DescribeStacks` until `DELETE_COMPLETE` or stack-not-found.
	- Deleting `<run>-managed` removes the capacity provider `<run>-managed-cp`, ECS cluster `<run>`, ECR repository `<run>`, and the three stack IAM roles (`<run>-ecs-infra-role`, `<run>-ecs-instance-role` with profile, `<run>-ecs-exec-role`).
	- If stack deletion enters `DELETE_FAILED`, stop and report the failure; do not proceed to step 7 while `<run>-managed-cp` may still exist.

7. Let the guard remove the nine reservations with its network stack after step 6 succeeds.

8. **Verify zero managed residue.**
	- Confirm `cloudformation:DescribeStacks(StackName="<run>-managed")` reports does-not-exist.
	- Confirm no owned task definitions remain in `ACTIVE`, `INACTIVE`, or `DELETE_IN_PROGRESS` (enumerated via `ecs:ListTaskDefinitionFamilies(familyPrefix="<run>", status="ALL")` + full-family `ecs:ListTaskDefinitions`, plus exact-filtered `ecs:ListTaskDefinitions(status="DELETE_IN_PROGRESS")`).
	- Confirm `ecr:DescribeRepositories(repositoryNames=[<run>])` reports `RepositoryNotFoundException`.
	- Confirm no IAM role or customer-managed boundary policy starts with `<run>-`.
	- Confirm `ec2:DescribeNetworkInterfaces` for `tag:RunId=<run>` in `HostSubnet` returns an empty list.
