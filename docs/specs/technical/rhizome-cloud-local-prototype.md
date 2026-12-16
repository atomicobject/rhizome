---
type: TechnicalSpec
id: SPEC-0148
aliases: [SPEC-0148]
summary: "Exercise encrypted vault publication, read-only retrieval and local latency with two synthetic vaults and AWS Emulator."
spec-status: proposed
last-updated: 2026-12-16
---

# Rhizome Cloud local prototype

## Summary

Can an authorized caller find a note and read the exact revision that produced the search hit after a fresh restore? A local experiment measures this path through AWS Emulator and the existing Rhizome SQLite engine. The developer owns the machine, including the local key source. All inputs are generated.

## Goals

Keep the [store](../../reference/subsystems/stores.md) and [source reads](../../reference/subsystems/vault-runtime.md) consistent across publication, eviction and restore. Keep provider SDKs and resource identifiers out of the engine and the snapshot format. Make failures and timing reproducible for a developer on a fresh checkout.

## Non-Goals

No deployment, real repositories, user sign-in, cloud credentials, collaborative editing, model calls, repository code execution, new shipped CLI or change to the [team gateway](team-api-gateway.md). No production format or migration promise. The emulator cannot establish IAM, KMS or Nitro isolation. A compromised local host can read this experiment's keys and plaintext.

## User Stories

### US1 - Publish and restore a complete revision

- id:: ^SPEC-0148-US1
- summary:: A developer publishes synthetic Markdown and its real SQLite index to the local emulator and restores them without the original workspace.
- status:: satisfied

#### Acceptance Criteria

- A documented command creates two independent fixtures with colliding paths and distinct content. It indexes them offline, seals each complete revision with its own authenticated encryption key and uploads only ciphertext to the emulator.
- A fresh reader fetches the selected revision from the emulator. It validates identity, integrity, sizes and compatibility before opening the index read-only. It neither migrates nor rebuilds on read.
- A second revision changes a hit and its note body together. An incomplete or corrupt replacement cannot displace a working revision. A fresh restore without a valid revision fails closed.

### US2 - Query only the authorized vault

- id:: ^SPEC-0148-US2
- summary:: A local client can search one vault and read the matching Markdown without gaining access to the other vault.
- status:: satisfied

#### Acceptance Criteria

- A bounded, authenticated loopback request returns lexical results with revision identity. A follow-up read returns matching source bytes or an explicit stale revision error. Reads cannot access arbitrary files.
- Tests reject missing, mismatched and revoked access, including warm requests. They cover cross-vault object substitution, wrong keys, stale revisions, tampering and concurrent requests during a revision change.
- The runner restricts AWS requests to its own emulator, isolates credentials and temporary files, and cleans up on success and handled failure. Logs and metrics omit credentials, queries, note bodies and keys.

### US3 - Measure the cost of serving a local revision

- id:: ^SPEC-0148-US3
- summary:: A developer can repeat a workload and distinguish restore cost from the latency of a resident vault.
- status:: satisfied

#### Acceptance Criteria

- A repeatable workload times a first correct response after eviction and repeated searches and note reads, at idle and under concurrent load. It records observed fetch counts, payload sizes, resource use, errors and sample counts.
- Warm queries make no object-store requests. The report identifies the machine, fixture, cache state and timed boundaries. It separates local observations from hypotheses about cloud behavior. A failed correctness check invalidates the run.

## Requirements

Keep the prototype outside shipped binaries. Only a trusted local publisher can choose the current revision. Authenticate vault and revision with the ciphertext and compare them with the trusted selection. Keep the selection and keys independent of the object store. Every request requires a verified identity and authorization for its vault and operation. A separate small Go process receives only opaque identity, resource, operation and correlation identifiers. It has no vault code, data, keys, reusable credential or power to grant access on its own. The prototype simulates managed identity and policy with fixed local fixtures. It must reject unauthorized requests even when that process always replies allow. Same-user processes on a developer machine cannot establish host isolation.

For a future AWS deployment, delegate sign-in to Amazon Cognito and resource decisions to [Amazon Verified Permissions](https://docs.aws.amazon.com/cognito/latest/developerguide/amazon-cognito-authorization-with-avp.html). Confine AWS integration to hosting code. Keep the Go authorization function in its own deployment and role. Keep credentials, content, executable access and key release separate. A grant requires independent enforcement in the trusted data path. Live identity, policy, network and hardware enforcement remain outside this experiment.

## Documentation plan

Document prerequisites, one-command reproduction, cleanup, threat assumptions, performance methodology and limits alongside the prototype. Record results and deferred live checks in the effort.
