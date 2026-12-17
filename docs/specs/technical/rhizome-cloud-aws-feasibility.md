---
type: TechnicalSpec
id: SPEC-0149
aliases: [SPEC-0149]
summary: "Compare confidential readers and automatic host scaling on temporary AWS infrastructure."
spec-status: proposed
last-updated: 2026-12-16
---

# Rhizome Cloud AWS feasibility

## Summary

Can a small pool of hosts serve authorized vault reads while keeping plaintext and keys away from the host and authorization function? Compare ECS confidential tasks and direct Nitro Sandboxes under the same workload. Reuse the [local prototype](rhizome-cloud-local-prototype.md) and its immutable copies of Markdown and the [SQLite store](../../reference/subsystems/stores.md).

## Goals

Measure the delay a user experiences when opening a vault, the cost of keeping one host ready and the effect of scaling to zero. Make isolation a condition of any performance recommendation. Keep provider-specific launch, identity and key management outside the Rhizome engine.

## Non-Goals

No live vaults, editing, external model calls, repository execution, public endpoints for readers, production deployment, published artifacts outside the temporary test account or changes to the team gateway. A successful experiment cannot certify production security. The synthetic publisher, client, AWS identity and policy infrastructure, deployment operator, independent grant issuer and approved reader code remain trusted. Host denial of service and traffic analysis remain possible.

## User Stories

### US1 - Read only an authorized vault

- id:: ^SPEC-0149-US1
- summary:: Authorized users share a confidential reader while other vaults stay private.
- status:: ready

#### Acceptance Criteria

- Given two synthetic vaults with colliding note paths, two users share one reader for an allowed vault. The reader checks fresh authorization for each search and note read, including warm requests. Compare exact results and revision with the fixture.
- A compromised authorization function cannot obtain application code, vault contents or keys through its role. A forged allow, substituted vault or revision, replay or unauthorized second guest yields no unauthorized result. Verify revocation while the identity token remains unexpired.
- Verify attestation and vault-specific key release on each runtime. The parent gets no plaintext via storage, logs or transport. Reject missing or altered measurements. Report any unverified boundary explicitly.

### US2 - Scale with active vaults

- id:: ^SPEC-0149-US2
- summary:: The operator can retain one ready host or let the reader fleet reach zero.
- status:: ready

#### Acceptance Criteria

- An authorized request starts one reader per active vault. Concurrent requests coalesce. Denied requests do not allocate capacity. Demand exceeding one host starts additional small hosts automatically.
- Idle readers drain. Return to the configured host floor without keeping a vault unlocked. Demonstrate a successful request after zero EC2 hosts and after losing a host, with no stale routing or duplicate active owner.

### US3 - Compare and remove both deployments

- id:: ^SPEC-0149-US3
- summary:: The operator can compare both runtimes and verify cleanup of all experiment resources.
- status:: ready

#### Acceptance Criteria

- Measure correct first results from zero hosts, a ready host and a resident reader. Include failures, stage timings, sample sizes, density, cost assumptions and limitations. Keep estimates distinct from observed values.
- Bound provisioning by account, region, run identity, time and capacity. Rehearse automatic and manual cleanup. Inventory residual resources on success, cancellation and failure, including any delayed deletions.

## Requirements

The operator must verify the AWS account before a mutation. Only this experiment's resources may change. No plaintext fallback, debug guest, or emulated result can satisfy a live check. Use the same workload on each runtime. The controller may place readers but cannot authorize a read.

## Documentation plan

Document the cost and cleanup controls, trust model, reproduction commands, limitations and results alongside the experiment. Record live and simulated evidence separately.
