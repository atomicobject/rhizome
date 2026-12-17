---
type: TechnicalSpec
id: SPEC-0150
aliases: [SPEC-0150]
summary: "Open hosted vaults on prebooted readers and keep published revisions current with GitHub."
spec-status: proposed
last-updated: 2026-12-17
---

# Rhizome Cloud warm readers and GitHub sync

## Summary

Extend the [AWS feasibility experiment](rhizome-cloud-aws-feasibility.md) with a runnable hosted read path under tools/cloudproto. Keep one reader per active vault, including when several people share it. Use the [vault runtime](../../reference/subsystems/vault-runtime.md) for indexing and preserve the [web invalidation contract](../../reference/subsystems/web.md) for readers. Keep GitHub and AWS adapters outside the core engine.

## Goals

Measure the wait from first authorized request to verified content and from GitHub push to a subscriber seeing the correct revision. Improve both while preserving vault isolation and a finite cost ceiling.

## Non-Goals

No production rollout, real customer content, edits to the team gateway, paid embeddings, model brokers, remote Git writes, private session sync, arbitrary repository code execution or migration of live VM memory. The target here is a tested, read-only integration. Provisioning a permanent service and enrolling real repositories are separate operational decisions.

## Requirements

The hosted runtime, Lambdas, host management and experiment harness must run without Python. Keep browser assets and browser automation separate. Preserve the earlier security and recovery behaviors in Go and prove local parity before removing the Python references.

Keep one real watched Git checkout per tracked vault. Preserve local edits, including staged, ignored and untracked content, across restart, refresh and retirement. Only advance clean fast-forwardable checkouts. Never overwrite edits, stash, clean or reset. Independently maintain a service-owned working directory containing only approved regular Markdown blobs from the pinned commit. Rhizome watches and incrementally indexes this projection with trusted settings. Keep all intermediate files, local changes and repository-controlled configuration private. Report conflicts and rewrites explicitly.

## User Stories

### US1 - Open an idle vault quickly

- id:: ^SPEC-0150-US1
- summary:: An authorized person can claim a prebooted reader without exposing the previous or next vault.
- status:: satisfied

#### Acceptance Criteria

- Boot a pool of empty confidential readers with no vault assignment, key, plaintext or account credentials. Bind one to a single authorized vault for its lifetime. Verify the measured code and irreversible vault binding before any key release. Reject competing assignments, replay, wrong vault, wrong recipient, stale generations and revoked access, even after a forged allow. Destroy used readers.
- Support bounded concurrent, authenticated reads over a persistent encrypted transport. Keep immutable encrypted objects in regional storage. A lost connection cannot duplicate a grant or deliver a stale answer. Retain the previous mailbox experiment as an explicit comparison path.

### US2 - Keep spare capacity and consolidate

- id:: ^SPEC-0150-US2
- summary:: The operator can preserve spare readers during normal demand and retire fragmented capacity.
- status:: satisfied

#### Acceptance Criteria

- Prefer the fullest suitable host. Default to one ready host and target two empty VMs. Begin scale-out when only one usable slot remains. Account for reservations, pending opens, pending hosts and unavailable capacity. Bound queues, hosts and timeouts. Coalesce concurrent opens. Support a zero-host floor with no demand.
- Drain after sustained surplus. Keep usable headroom, avoid oscillation, and relocate a remaining reader via fresh attestation and exclusive ownership transfer. Prove failed transfer preserves a healthy original and old handles fail after success. No double owner or host termination under an active lease.

### US3 - Follow a GitHub branch securely

- id:: ^SPEC-0150-US3
- summary:: A person with current GitHub access sees the published revision for the configured repository and branch.
- status:: satisfied

#### Acceptance Criteria

- Verify every delivery, bind exact installation, owner, repository and branch, acknowledge only after durable intake, and tolerate redelivery, bursts, missed events, force pushes and out-of-order completions. Check current upstream state at wake and periodically. Update active vaults promptly, prepare recently used snapshots without starting readers, and defer dormant builds until access.
- Require current read access through the linked person's GitHub App identity in addition to existing gates. Fail closed on unknown permissions, suspension, removal, branch deletion or transferred identity. Recheck before grants and results. For an active published revision, reuse a successful GitHub user check for at most one hour from the start of validation. Never extend this deadline on use. Invalidate on credential, binding or generation changes and immediately on receipt of a verified removal event. A missed notification permits up to one hour of stale access. Require fresh validation after expiry and deny on failure. Independent identity, local revocation and ownership checks still apply at both boundaries. Reader assignment, key release and publication require fresh GitHub checks. Disconnect affected subscriptions without affecting authorized peers. No GitHub credentials in webhook payload logs, readers or indexing jobs.

### US4 - Publish coherent changes to open views

- id:: ^SPEC-0150-US4
- summary:: A subscriber sees one coherent transition after a successful update and can recover after missing a notification.
- status:: satisfied

#### Acceptance Criteria

- Build from one pinned commit in isolation. Incrementally reconcile additions, moves, changes and deletions, preserving unchanged index work. Validate the complete source and index pair before publishing a sealed revision. Ignore obsolete builds. Keep the prior revision visibly stale on ordinary build failure only while access remains valid.
- Notify subscribed clients after publication. Demonstrate updated search, exact note bytes and deletion or relocation in an open view, with generation-aware refetch and reconnect. In-flight requests finish consistently or fail explicitly as stale. No cross-vault events.

### US5 - Browse without granting write or execution access

- id:: ^SPEC-0150-US5
- summary:: A hosted reader can search and open published notes without granting mutation or code execution to the browser or an assistant.
- status:: satisfied

#### Acceptance Criteria

- Derive the visible controls, available assistant tools and server dispatch from a server-owned allowlist. Permit only authenticated reads of published content and corresponding status and subscriptions. Hide edit, save, task, action and execution controls. Do not start local assistant harnesses or expose the publisher. Keep normal desktop behavior unchanged.
- Exercise denied direct requests and forged tool calls, including write flags, shell, code execution, delegated tasks and changes to model settings. Verify that denied requests cause no filesystem edits, jobs, model calls or privilege changes. Treat note content as untrusted data. Missing or stale permissions fail closed.

## Verification

Use a real temporary Git repository, the checkout's indexer, signed synthetic GitHub deliveries, a controlled GitHub API fixture, genuine guest and relay binaries, fault injection and a subscriber. Verify the local watcher separately. Distinguish simulated from live enforcement. Compare verified first opens, warm reads, queueing and push freshness with prior [timing evidence](../../efforts/2026-12-16-16-26-rhizome-cloud-aws-feasibility.md). Report misses and limits. Never infer a cloud latency result from local tests.
