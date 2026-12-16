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

The plan council reviewed the trust split, measured configuration, resource limits, and recovery. Round 1 required changes to all four. Round 2 approved implementation. Live trials still require account verification, implementation review, a cleanup rehearsal, and runtime-specific platform checks. A managed task stop proves reader recovery only. Record US2 as partial for ECS unless an actual managed host loss is observed.

The first implementation review required fixes to cleanup, managed host visibility, credential lifetime, the Python 3.9 bridge, request budgets and recovery evidence. Rechecks identified interrupted-create and delayed-deletion cases. The expiry role can inspect only the three named functions and cannot delete its own guard stack or deregister arbitrary ECS task definitions.

## Original Intended Delivery

Rerunnable, isolated AWS reader trials with scaling and verified teardown.

## Actual Delivered

The [experiment and operator runbook](../../tools/cloudproto/aws/README.md) include the synthetic publisher, signed reader protocol, Go guest and recipient, Cognito and Verified Permissions stack, isolated Lambda, per-vault KMS policy, S3 mailbox, both runtime adapters and recovery tooling. Authorization, lifecycle and timing are exercised offline. No AWS resources created. No live latency, density, policy enforcement or cost result yet.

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

## Deviations

No change to frozen stories. Managed task loss and physical host loss are separate results. The signed cleanup rehearsal seeds interrupted state and exercises the independent function. It does not demonstrate a real killed driver until run in AWS. The operator removes remaining guard resources and active task definitions. A delayed task definition is reported as residue even after compute and networking are removed. Live debug-mode rejection, altered policy rejection, actual cloud cost and timing remain unverified.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

Use the checkout wrapper for repository validation so global CLI version drift does not invalidate the index.

## Status

Offline verification passed. Live testing requires an authenticated, independently verified Rhizome account. The named CLI profile is absent and the default session expired. No AWS resources were provisioned.
