---
type: EffortNote
id: "EFF-2026-12-16-16-26"
aliases: ["EFF-2026-12-16-16-26"]
name: "Rhizome Cloud AWS feasibility"
created-at: "2026-12-16T21:26:54Z"
status: active
summary: "Test confidential vault reads, autoscaling and recovery on temporary AWS infrastructure."
governing-specs: ["[[docs/specs/technical/rhizome-cloud-aws-feasibility|SPEC-0149]]"]
---

# Rhizome Cloud AWS feasibility

## Scope

Compare two confidential AWS readers and scale temporary hosts for synthetic workloads only. Exclude production traffic and writes.

## Spec Set (Frozen)

- [[docs/specs/technical/rhizome-cloud-aws-feasibility|SPEC-0149]] (last updated 2026-12-16)

## Stories In Scope (Frozen)

- [[docs/specs/technical/rhizome-cloud-aws-feasibility#^SPEC-0149-US1|SPEC-0149-US1]]: Authorized users share a confidential reader while other vaults stay private.
- [[docs/specs/technical/rhizome-cloud-aws-feasibility#^SPEC-0149-US2|SPEC-0149-US2]]: The operator can retain one ready host or let the reader fleet reach zero.
- [[docs/specs/technical/rhizome-cloud-aws-feasibility#^SPEC-0149-US3|SPEC-0149-US3]]: The operator can compare both runtimes and verify cleanup of all experiment resources.

## Spec Coverage Checklist

US1 covers batches 1–3. US2 covers batch 4. US3 covers batch 5 and cleanup across all batches.

## Plan

### Revision 2

The local harness pipes the key from a trusted parent. Replace that path for AWS. Keep the existing emulator and shipped CLI unchanged. Deliver a reproducible feasibility experiment under `tools/cloudproto` with a dedicated `aws` directory for cloud integrations. Use an external trusted test driver on the operator workstation as client and independent grant issuer. It stays available while the EC2 pool is empty. No general internet service or user-controlled inputs.

### Contracts fixed by this plan

- A run has an opaque random ID. A lease has a vault, revision, launch generation, runtime, expiry and state (absent, starting, ready, draining). A single controller serializes lease transitions. Coalesce simultaneous opens. Discard late completions. A lost owner must lose routing and authorization before replacement. The controller accepts only authorized demand, never tokens, queries or key material.
- Trust the synthetic publisher, independent issuer, AWS control plane and measured reader. Treat storage, network, placement, parent and Go authorization Lambda as untrusted for confidentiality. A compromised reader can see its own vault. Test containment across vaults. Exclude denial of service and AWS administrator compromise.
- Launch the same read-only guest binary with a stable measured configuration per vault. Pin the issuer's public key and vault. Use ECS generated admission policy with pinned digest and command, PCR17 and PCR8 service binding, or direct Firecracker confidential mode with measured kernel and initramfs (PCR0). Compute expected measurements independently before release. No parent-provided trust roots, debug, raw disk plaintext, shell or host secrets.
- The guest creates an ephemeral RSA recipient key internally and obtains an NSM attestation document. Only the issuer can request KMS Decrypt with Recipient for the selected wrapped key. Require the correct measurements and encryption context for vault and revision in KMS policy. Only the guest can unwrap the returned CMS envelope. Bind a single recipient per lease by a conditional registration and challenge using a fresh KMS-wrapped session secret. A second matching instance cannot claim an existing lease. A preempting identical copy can at most run the same measured logic and must not expose results to its launcher.
- The trusted client and guest protect requests and replies end to end using the session secret with independent direction keys, fresh nonces and authenticated request metadata. Require an issuer-time-limited signed, single-use grant per operation bound to caller, recipient, lease, vault, revision, request digest, nonce and operation. Check before decryption of the vault or warm access. Reject replay and wrong recipient. Use a bounded transport carrying opaque bytes. Use RAM-backed SQLite scratch and never log payloads or tokens.

### Delivery batches and exit evidence

1. Build the protocol, guest and synthetic publisher against the existing snapshot package. Test correct search and exact note bytes, tampering, swapped revisions, duplicate registrations, expired grants, replay, concurrent opens and stale handles. Cross-build Linux arm64 with CGO and FTS5. Exercise the real binary with a test-only recipient unavailable in live builds.
2. Provision only disposable identity and storage infrastructure. Cognito signs in synthetic identities. A dedicated Go Lambda with only Verified Permissions policy read access receives opaque principal, action, resource and correlation ID. The issuer independently checks the original access token with Verified Permissions for each request and the current revocation state. Require both decisions. Revoke access independently of JWT expiry. Denial, timeout, malformed reply, missing policy or stale generation fails closed. Verify a malicious always-allow Lambda cannot trigger a launch or release, even warm. Test role restrictions and storage denial. Keep the issuer authority separate from placement and the Lambda.
3. Compare two adapters for launch, health, drain and removal. First ECS Managed Instances confidential tasks. Then direct Nitro Sandboxes on dedicated temporary EC2 instances using Firecracker. Use private networking with no public reader listener. Exchange encrypted frames via a run-scoped relay. Keep guest and snapshot identical. Prove KMS rejects missing, debug, wrong-vault and modified measurements. Prove an allowed request and test two identities and two vaults. If an adapter cannot meet the contract, record the failing step, stop that path and test the other.
4. Start with one small compatible Graviton host (try m6g.large and c6g.large). Verify eligibility in-region. Keep one ready with a data-free reservation when needed. Admit by available CPU, memory and network capacity, include pending demands and limit to two reader hosts per sequential trial. Exercise a burst past one host, idle drain to one, zero floor with verified empty fleet, simultaneous wake and runtime-specific loss. Test session fencing across retries. No live migration. Measure restart separately from normal user reads.
5. Use fixed 16 and 4,000 note synthetic fixtures with varied one-hit and multi-hit queries and exact note verification. Measure client to first correct response from zero, a ready host and a warm vault. Split launch, policy, key, transfer, open, transport and query. Target three fresh trials per state per adapter and 100 warm samples each at concurrency 1 and 4. Report raw cold values, warm median and p95, timeouts, failures, memory, density, idle and incremental cost including management, networking and storage. Identify relay overhead. No latency claim from failed trials. Prefer managed if security passes and overhead is acceptable.

### Live safety and verification

Before any mutation verify STS against an independently confirmed Rhizome account and explicit region. Generate a private run manifest. Preview scoped resources. No shared changes or production data. Require a tested independent expiry cleanup before workload creation plus local cleanup on every exit. Bound runtime to two hours, forecast under USD 25 with conservative itemized rates, cap hosts, requests and payload sizes, and stop before exceeding forecast. No reliance on billing alerts. Remove ephemeral data, images, identities, roles, tasks, hosts, networking, logs and stacks in dependency order. Restrict cleanup to owned identifiers in the verified account. Disable and schedule KMS key deletion at the shortest allowed interval. Enumerate residue and deadlines after cleanup. Never represent scheduled deletion as completed.

Use fresh unit and race tests, static checks, simulated lifecycle faults, real Docker smoke, live negative and recovery trials, then repository validation, frozen-scope drift and full checks. Keep sanitized evidence and a runbook with the effort. Fable, Astra and Neon review the plan and implementation. Keep workers offline in separate checkouts. Only the lead runs provision and teardown.

### Implementation constraints from council

- AWS-01. Direct mode limits launches to two instances, including pending replacements. ECS has no host-count setting. Restrict its provider to a dedicated IPv4-only /28 host subnet in a disposable VPC. Reserve nine usable addresses with run-owned detached network interfaces before enabling the provider. Verify exactly two free addresses and no alternate subnet. Place tasks, NAT and other endpoints elsewhere. Keep reservations until provider deletion. If that configuration is unsupported, stop managed provisioning and report the constraint. Never relax a cap to accommodate a replacement.
- AWS-02. Verify prerequisite service-linked roles already exist before enabling a service. Do not create or modify shared roles. Test the expiry guard by terminating a disposable driver during partial creation with populated storage and a test key. Repeat cleanup, verify an empty inventory apart from pending keys and record their scheduled deletion dates. Verify the account again before cleanup. Cleanup errors fail the trial.
- AWS-03. Only the independent issuer can advance or invalidate a generation. Serialize final checks of current generation, revocation and outstanding challenge with key release and grant issuance. Reject stale completions after every remote call, including before returning results. Test revocation during startup and delayed requests after replacement. Never trust the parent clock. Use one challenge per session. Per-request sequences and issuer-side expiry checks protect subsequent reads. No new grants or accepted results after revocation. A previously delivered grant cannot be recalled from an offline guest.
- Verify memory-backed scratch and no swap before opening the snapshot. Use fresh unpredictable per-vault canaries in the encrypted payload for leak scans. Start cold timing before authorization and stop after exact-answer verification.
- B1–B3. Pin only static image, issuer public key and opaque vault ID. The guest verifies two domain-separated Ed25519 messages. The challenge binds the first CMS envelope hash, recipient key hash, run, vault, revision, lease generation and random session ID. After proof of possession and fresh authorization, the release binds those fields again plus the second CMS envelope hash. Verify each signature before using its envelope. Each grant names that session, includes a strictly increasing sequence and travels only inside the encrypted request. Serialize the entire exchange per vault, including sequence assignment. Four concurrent callers measure queueing and end-to-end latency. They do not show four parallel SQL operations. Reject repeated sequences even with a reset clock. Check deadlines on the trusted driver before signing and accepting results.
- B4. Keep the single driver on the workstation. Use the run's private S3 bucket as a mailbox for bounded encrypted messages with unique lease prefixes. Use a fixed per-vault mailbox rendezvous to discover each new lease. Treat discovery as untrusted until nonce, signature and recipient checks succeed. Never pass a changing lease through an ECS command or environment override. Give each ECS guest only scoped mailbox access. For self-managed confidential Firecracker an untrusted host agent forwards mailbox frames over vsock. Fetch the immutable sealed payload separately. Include polling and transfer time in end-to-end results, also measure guest processing time separately. No direct inbound connectivity. Report the cost of this experimental transport separately.
- B5. Use ECS task stop, service drain and provider-managed retirement, never direct EC2 termination of managed hosts. Rehearse retirement on an empty reservation task and through the expiry guard before any vault work. Force direct host loss and simulate managed reader loss via StopTask. Report actual managed host loss as unverified unless observed. Stop on an unexpected host count.
- Before workload trials, prove NSM access and Go CMS decoding with synthetic challenge data. Report self-managed Firecracker reboot or image preparation time separately. Deny KMS Decrypt without matching attestation even for account principals. Use opaque context values. Restrict run roles by scoped policies and permissions boundaries. Debug rejection applies to self-managed confidential Firecracker. In ECS, test a changed admission policy.

### Revision 2 implementation details

- N1–N2. Use a dedicated issuer KMS role with exact resource, recipient measurement and encryption context conditions. Reject malformed COSE, bad signatures, unexpected measurements, wrong challenge nonce or repeated recipient before release. Verify the signed NSM document locally against the pinned AWS root and driver time. Send a signed challenge envelope first. Only after proof and a final independent authorization check send the signed two-envelope transcript. Persist EC2 ClientToken and identical AZ and launch parameters before dispatch. Reconcile by ownership tags even when a response is lost.
- N3–N4. Use a private S3 gateway endpoint and bounded object GET in-region. Direct hosts stream encrypted snapshots to guests over vsock. Record workstation mailbox overhead. Start at 1 GiB guest memory, 128 MiB bounded tmpfs, explicit SQLite temporary path and mmap cap. Check statfs and swap. Linux arm64 tools run in Docker. Keep NSM, CMS and SDK dependencies out of root vendor and module changes.
- N5. Preflight the direct path with a pinned supported Firecracker release, compatible ARM64 host AMI with enclaves enabled, boot-time mempool, measured DMB kernel with NSM and independently calculated PCR0. Confirm CPU overcommit support before testing shared cores. Report any unsupported prerequisite and never substitute a conventional VM.
- N6–N8. Preflight actual ENI availability without changing account settings. Use a data-free pause task and short scaleInAfter (0–60 seconds). Stop it for zero. Use EventBridge Scheduler with an independent run-restricted cleanup Lambda, controlled by an absolute deadline. Repeat reconciliation until the owned inventory is empty apart from scheduled key deletion. Remove the guard last. If ECS cannot retire the reservation host, halt before running a vault and retain cleanup and inventory reporting. Test two users on one reader with one revoked and match Cognito pool plus subject between AVP calls. Scan captured transport and logs for canaries. Discard warmups. Limit zero-host trials to the larger fixture. Include actual ECS fee and KMS lifecycle in the forecast.

## Plan Approval

The user requested plan, council, build and temporary testing in the Rhizome AWS account, with teardown when done. No publication. Current user is unconfigured.

## Review Ledger

The plan council reviewed the trust split, measured configuration, resource limits and recovery. Round 1 required changes to all four. Round 2 approved implementation. The implementation council cleared bounded rehearsal after the fixes below. Ratings are for the reviewed revisions before live integration fixes.

| Reviewer | Plan rounds | Implementation rounds |
| --- | --- | --- |
| Astra 6.3 | 8, 9 | 5, 8.1, 9.4 |
| Fable | 6.5, 9 | 7, 8 with conditional approval at 9 after inventory rehearsal coverage |
| Neon | 6.5, 9 | 6.5, 7.5, 9.5 |

The first implementation review required fixes to cleanup, managed host visibility, credential lifetime, the Python 3.9 bridge, request budgets and recovery evidence. Rechecks identified interrupted-create and delayed-deletion cases. The expiry role can inspect only the three named functions and cannot delete its own guard stack or deregister arbitrary ECS task definitions.

## Original Intended Delivery

Rerunnable, isolated AWS reader trials with scaling and verified teardown.

## Actual Delivered

The [experiment and operator runbook](../../tools/cloudproto/aws/README.md) include the synthetic publisher, signed reader protocol, Go guest and recipient, Cognito and Verified Permissions stack, isolated Lambda, per-vault KMS policy, S3 mailbox, both runtime adapters and recovery tooling. Firecracker completed live authorization, scaling, recovery and timing checks. ECS proved reservation startup and retirement. Its first reader exited before attestation. The managed comparison remains partial.

## Execution Notes

- 2026-12-16T21:36:00Z. Council findings led to static measurements, two signed bootstrap stages, explicit run isolation, a two-address host limit and an expiry rehearsal.
- 2026-12-16T21:43:46Z. Driver checks passed locally (23 fresh Python tests). The existing emulator smoke passed with two vaults, independent denial, stale revision and revocation. Live testing awaits an authenticated Rhizome profile.

- 2026-12-16T22:37:00Z. The ARM64 guest ran against a separate test recipient over the compiled relay and local S3 test server. The 4,000-note fixture restored in chunks, searches returned the expected handles, and two subjects read exact Markdown without a second snapshot fetch. These checks use locally simulated identities and attestation.
- The revised offline Firecracker build produced the same PCR0 twice for one synthetic vault and a different PCR0 for a second vault. Both Docker and Go race suites passed, including the four nested modules and the always-allow test binary. The idle bridge survived repeated accept timeouts on Python 3.9.6.
- The revised trial waits for a healthy reservation and EC2 inventory, verifies loss and stale-handle rejection, records peak reader RSS through open and reports guest, queue, policy, relay and preparation times. A private journal records run ownership before provisioning. A separate cleanup pass must verify the entire inventory, including the guard stack and any pending KMS dates.

- 2026-12-16T23:01:00Z. The combined suite at b6002772a passed 155 tests and 46 subtests with Python and CloudFormation lint clean. The updated interruption tests verify tags on bucket creation, task-specific event signatures, deployed discovery calls during rehearsal, protection of foreign guard roles and network removal despite pending task-definition deletion. Identity tests cover a persistent forged allow, recovery and explicit dual denial while the token remains unexpired.
- The repository-wide `make check-full` run started at f5b20cb68 and passed. During that run, changes were confined to the AWS experiment's Python, templates and docs. The focused suite and repository validation were rerun after those changes. The frozen-scope check reported zero issues. No AWS services were provisioned.

- 2026-12-16T23:11:00Z. At f07f93905 the offline suite passed 158 tests and 48 subtests. Python and CloudFormation lint, repository validation and frozen-scope checks passed. The managed adapter and the guard retain infrastructure on failed task shutdown or physical EC2 retirement. The expiry guard refuses missing role boundaries, and its policies explicitly deny deletion of its own IAM resources. Five reproduced failure cases now pass.
- An independent account reference is available through the repository's production deployment role configuration. Only compare the account number. The experiment uses its own operator profile, synthetic fixtures and run-scoped resources.

- The council cleared the bounded rehearsal. After the last recheck, a new regression test reproduced a stop failure before the first EC2 host materialized. Cleanup now retains the capacity provider when a task fails to stop, and a second cleanup succeeds after the fault clears. The combined offline suite passed 159 tests and 48 subtests. Python and CloudFormation lint passed.

### Live trials

The operator profile matched the account in the repository's production deployment role configuration. The existing ECS service-linked role was present. The compute service-linked role was absent. Drew authorized ECS to create only `AWSServiceRoleForECSCompute` for this comparison and to remove it if unused after teardown. The opt-in applies only to the managed run. The cleanup Lambda still has no shared IAM authority.

The self-managed trial started first while the managed prerequisite was being resolved. The scheduled Lambda independently removed the rehearsal resources. AWS scheduled deletion of the rehearsal key for 2026-12-23T23:57:08Z. The private host subnet had two available addresses. Live identity probes passed before host provisioning, including denial with a forged authorizer allow.

On the first attempt, EC2 accepted an enclave-enabled m6g.large but the immediate DescribeInstances call returned InvalidInstanceID.NotFound. The driver terminated the host before a reader launched. Two cleanup passes returned zero errors and zero residual resources apart from the scheduled key deletion. The attempt used 1,110 SDK requests and 33,133,478 payload bytes. Commit 26632f4f0 handles [EC2 eventual consistency](https://docs.aws.amazon.com/ec2/latest/devguide/eventual-consistency.html) by retrying the same ID within the readiness deadline. A regression test confirms only one launch after two failed lookups.

The managed run passed its separate scheduled cleanup rehearsal. The rehearsal key is pending deletion on 2026-12-24T00:13:24Z. Docker Desktop installed Buildx under the user configuration directory. A fresh configuration hid it. The isolated configuration now links just the executable and uses a disposable registry entry. Verified with Docker Buildx v0.39.0. The updated AWS suite passed 163 tests and 48 subtests.

ECS created the shared compute role at 2026-12-17T00:21:38Z. CloudTrail recorded an InvalidParameterException before any reader launch. DescribeCapacityProviders rejected the combination of cluster and provider names. The adapter now asks for the cluster alone and checks the expected provider by name. All 23 managed tests passed. The first managed attempt used 1,207 SDK requests and 16,980,285 payload bytes. Two cleanup passes reported zero errors and no residue apart from the pending key. Across all 17 enabled regions, regional and cluster-specific inventory found no managed provider. IAM reported successful service-linked role deletion and GetRole confirmed absence.

The second direct run exposed a missing configuration field. The pinned Firecracker binary rejected the original JSON in an isolated local reproduction and accepted it with `"drives": []`, as required by [AWS](https://docs.aws.amazon.com/AWSEC2/latest/UserGuide/nitro-sandboxes-run-firecracker.html). The original live host returned a generic RuntimeError. The host now reports fixed startup stage codes without forwarding stderr. The second managed run reached policy generation. The generator expects Docker registry credentials in its own home directory. It now receives a temporary read-only ECR login in place of AWS session credentials. The second managed role was verified unused across all enabled regions, deleted and confirmed absent.

### Firecracker results

The third direct run completed in us-east-1 on 2026-12-17 UTC. See [sanitized samples and cleanup evidence](2026-12-16-16-26-rhizome-cloud-aws-feasibility/materials/aws-trials.jsonl). The workstation checked both search hits and exact note bytes. The comparison includes live authorization, SSM startup and S3 mailbox latency. The first two attempts produced no timing samples for the comparison.

| Notes | Empty hosts ready | Seconds to first verified search and note read, in run order | Median |
| ---: | ---: | --- | ---: |
| 4,000 | 0 | 103.05, 55.15, 103.71 | 103.05 s |
| 4,000 | 1 | 19.16, 17.73, 16.39 | 17.73 s |
| 16 | 1 | 11.04, 8.40, 8.77 | 8.77 s |

Each warm cell reports median / p95 milliseconds for 100 timed operations after eight warmup pairs. Four clients share one ordered session. All four warm series made zero snapshot fetches. They still used S3 for encrypted request and response messages.

| Notes | Clients | Search | Read |
| ---: | ---: | ---: | ---: |
| 4,000 | 1 | 706 / 954 | 578 / 758 |
| 4,000 | 4 | 2,710 / 3,146 | 2,697 / 3,283 |
| 16 | 1 | 689 / 773 | 615 / 772 |
| 16 | 4 | 2,441 / 3,090 | 2,284 / 3,063 |

For 4,000 notes, single-client median guest search was 1.81 ms. Median authorization time was 286 ms. Median queue time reached 1,995 ms with four clients. These medians do not add up to a latency decomposition. The first performance experiment for a hosted service should put the issuer in-region, replace S3 polling with a private authenticated stream and allow bounded independent in-flight requests with replay protection. Retain encrypted snapshots in S3 and SQLite in the reader.

One m6g.large ran four 1 GiB sandboxes under the configured four-slot limit with CPU sharing. The fifth vault triggered a second host. After draining back to one, the driver terminated the remaining host. A stale note handle failed and a replacement returned correct content in 103.05 seconds after loss injection completed. This run establishes placement and recovery with synthetic fixtures. It does not establish sustained capacity for four busy vaults.

Two people shared a reader. Revocation of one user through the local fence, Cognito, Cedar and both remote denial checks took 816 ms with the original token still unexpired. The other user retained access. Eight KMS negative checks passed, including plaintext decrypt attempts, different encryption contexts and a valid attestation from the wrong vault. No canary was detected in the 13,132 available log events. These checks do not cover delayed logs, every leak channel, debug-mode rejection or administration compromise.

### ECS results

The third managed attempt fetched the private images, then rejected the generator's PCR output. It starts with a KMS condition heading before a JSON fragment. Reproduced with a public image and the verified generator. Both reservation and reader examples parsed after accepting that exact heading. Unknown headings still fail.

The fourth attempt registered the confidential reservation and observed one m6g.large. The wait after requesting the reservation was 37.34 seconds. The independent cleanup Lambda stopped the reservation and the driver observed zero physical hosts after an 83.55 second wait. These are infrastructure checks. The reservation contains no vault.

On the first vault request, ECS started another m6g.large. DescribeTasks reported CONFIDENTIAL_SANDBOX and CONFIGURED. The essential container exited with code 1 before the relay wrote a hello response. Only the incoming boot message was present. No recipient was registered and the issuer released no session or vault key. The task definition requested a read-only root and 128 MiB tmpfs. Those settings alone do not prove what the guest could access. The reader has no plaintext log export or remote shell. The exit code cannot distinguish startup, memory-backed scratch validation and credential or transport failures. Stop this path at the failed attestation prerequisite. No managed vault latency, density, recovery or KMS equivalence claim follows from the reservation.

For a future managed investigation, first give the data-free probe fixed non-sensitive exit codes for scratch, NSM, credential acquisition and mailbox binding. Exercise that probe before building any vaults. Abort on an exited reader rather than spending the remaining bind timeout. Keep policy enforcement intact.

### Requirements for a hosted service

Drew specified GitHub as the authority for GitHub-backed repositories. Keep a vault bound to the GitHub installation, numeric owner and repository IDs and the published commit. Bind the verified GitHub user ID to the signed-in subject through an explicit [GitHub App authorization](https://docs.github.com/en/apps/creating-github-apps/authenticating-with-a-github-app/generating-a-user-access-token-for-a-github-app) with a single-use state value and PKCE. Never link by email or mutable login name. An installation token can fetch a snapshot, but cannot establish a person's right to open it.

For each grant, verify current [Contents read access](https://docs.github.com/en/rest/commits/commits#get-a-commit) with that person's GitHub App user token in an isolated service. Check the exact repository and revision. Cognito identifies the caller and Verified Permissions can further restrict access. Neither can override GitHub. Require fresh proof before launch, key release, warm reads, search and returning results. Deny on timeout, missing scope, rate limit or indeterminate response. [Signed webhooks](https://docs.github.com/en/webhooks/using-webhooks/validating-webhook-deliveries) can invalidate outstanding grants early. Test removal during launch and during a warm read while a second authorized person retains access. Repo access covers only published repo content. Keep personal sessions, credentials and other private state out of shared snapshots.

For Voyage embeddings and Jev, the proposed production boundary is a separate broker per provider. Each broker can read only its own [KMS-backed Secrets Manager secret](https://docs.aws.amazon.com/secretsmanager/latest/userguide/security-encryption.html). Limit each request to a signed, single-use authorization for the subject, repository, revision, operation, model and payload digest. Enforce request size, spend limits and fixed upstream destinations. Keep GitHub tokens and model keys out of readers and the authorization Lambda. A broker can still see submitted text and its own provider key. The AWS experiment exercises neither GitHub access nor paid model calls.

### Idle cost estimate

The 2026-12-17 AWS Price List for Linux on demand in us-east-1 gives the rates below. Estimates use 730 hours. They exclude volumes, storage, requests, traffic, identity, logs, secrets and model usage. These are planning inputs, not billed amounts or measured capacity.

| Ready hosts | EC2 per hour | ECS management per hour | EC2 per month | EC2 plus ECS per month |
| --- | ---: | ---: | ---: | ---: |
| None | $0 | $0 | $0 | $0 |
| One c6g.large, 4 GiB | $0.068 | $0.00816 | $49.64 | $55.60 |
| One m6g.large, 8 GiB | $0.077 | $0.00924 | $56.21 | $62.96 |

Keeping the experiment's single NAT gateway and public IPv4 address adds $36.50 per month even with zero hosts ($0.045 and $0.005 per hour). The direct host's 30 GB gp3 disk adds $2.40 per full month. A [customer-managed KMS key](https://aws.amazon.com/kms/pricing/) starts at $1 per month per vault. A hosted service should account for those costs separately from compute. The proposed default is one empty host with no resident vault after idle expiry. A zero-host floor trades that fixed compute cost for a full host boot on the next open. The experiment tears down both floors.

### Verification and teardown

The seven sequential attempts ran on synthetic data only. Each scheduled cleanup rehearsal succeeded. These rehearsals created partial state and left its removal to the independent Lambda. They did not kill a live workload process. Each run had a second cleanup pass. The original inventory missed two instant fleet requests in the final ECS run. The samples preserve the original results. The last managed attempt initially reported nine task definitions in DELETE_IN_PROGRESS. The guard remained installed while AWS retired them. The next cleanup removed the guard, and a fresh inventory verified zero remaining task definitions, guard stacks, schedules or run log groups.

The 31 run keys are in PendingDeletion. One is scheduled for 2026-12-23 at 23:57:08 UTC, the remaining 30 for 2026-12-24 between 00:13:24 and 02:33:48 UTC. The evidence file lists timestamps for each attempt. The final managed cleanup appears twice because its first inventory reported residue. [KMS pricing](https://aws.amazon.com/kms/pricing/) excludes keys scheduled for deletion unless that deletion is cancelled.

Total reported workload counters across attempts were 28,291 SDK requests, 711,926,457 payload bytes and 22 reader launch attempts. This excludes the independent cleanup, host-side activity and Docker transfers. The $24.52 planning allowance included $4 for retries and teardown. The counters and short-lived hosts informed retry decisions. No billing statement was collected.

A separate tag audit found two active EC2 instant fleet requests after the last managed stack was gone. A filtered DescribeFleets returned no rows. DescribeTags followed by explicit fleet IDs found both. CloudTrail matched each run-owned fleet to one terminated trial host. AWS accepted both deletions. At 2026-12-17T03:41Z they still reported deleted_terminating. The corrected guard inventory reports these as residue. It has read-only fleet permissions. A fresh run-scoped EC2 check found no instances, volumes, network interfaces, public address allocations or VPCs.

On each of the first three managed attempts, ECS created the missing compute role. The operator verified no remaining providers across all 17 enabled regions, removed the role and confirmed its absence. On the fourth attempt, the same regional and cluster-specific checks found no providers. IAM still rejected deletion of AWSServiceRoleForECSCompute because of internal resources pending cleanup. The pre-existing AWSServiceRoleForECS was left alone. A one-time follow-up at 2026-12-17T09:00Z will recheck the trial-created role, account and all enabled regions before another deletion attempt.

The final AWS test suite passed 165 tests and 48 subtests. The full repository check passed on rerun. An earlier run failed in a web pane retry test and a separate run used a restrictive file mask. Running it with the experiment's 077 mask changed unrelated file-permission fixtures. The final PCR heading fix passed all 23 focused managed tests and a local reproduction using the signed policy generator. The temporary local runner and ECR image tags were removed. The revised inventory was exercised against the live fleet records from the workstation. Its updated Lambda template passed lint and offline tests and was not redeployed.

## Deviations

No change to frozen stories. Managed task loss, managed host loss, live debug-mode rejection and changed-policy rejection remain unverified. The self-managed path proved an ordinary confidential read and host recovery. Keep ECS out of the performance comparison until its confidential reader completes attestation. The GitHub and model-provider requirements are for a future hosted service. No production gateway, authentication or provider secret changed.

## Closure Checklist

- [x] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Use the checkout wrapper for repository validation so global CLI version drift does not invalidate the index.

## Status

Firecracker completed the synthetic comparison workload. ECS reached zero hosts and provisioned on demand but did not complete reader attestation. The two instant fleet deletions and release of the service-linked role still await AWS confirmation. No production rollout.
