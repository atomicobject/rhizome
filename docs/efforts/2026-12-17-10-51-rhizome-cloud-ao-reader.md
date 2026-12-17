---
type: EffortNote
id: "EFF-2026-12-17-10-51"
aliases: ["EFF-2026-12-17-10-51"]
name: "Rhizome Cloud AO reader and hosted chat"
created-at: "2026-12-17T15:51:20Z"
status: active
summary: "Let AO members open authorized GitHub vaults and opt in to bounded model calls from an attested reader."
governing-specs: ["[[docs/specs/technical/rhizome-cloud-ao-reader|SPEC-0151]]"]
---

# Rhizome Cloud AO reader and hosted chat

## Scope

Deliver the AO service as a separate build target in this repository. Use only disposable accounts, repositories, fake providers, Docker and local checks. Merge through review. Do not deploy or enroll any account.

## Spec Set (Frozen)

- [[docs/specs/technical/rhizome-cloud-ao-reader|SPEC-0151]] (last updated 2026-12-17)

## Stories In Scope (Frozen)

- [[docs/specs/technical/rhizome-cloud-ao-reader#^SPEC-0151-US1|SPEC-0151-US1]]: An AO member can link GitHub, add an authorized repository and branch, and switch between saved vaults.
- [[docs/specs/technical/rhizome-cloud-ao-reader#^SPEC-0151-US2|SPEC-0151-US2]]: A user reads a published revision through a single assigned Nitro guest and loses access on invalidation.
- [[docs/specs/technical/rhizome-cloud-ao-reader#^SPEC-0151-US3|SPEC-0151-US3]]: A reader can opt in to sending selected context from one vault to Sol Medium.

## Spec Coverage Checklist

- US1. Verify login, callbacks, cross-subject isolation, linked account checks, add/remove and switching in the shared browser UI.
- US2. Verify schema v84, session cancellation, confidential guest handoff, authorization on replies and private adapter composition.
- US3. Verify consent, fresh authorization, issuer and VM proofs, request limits, replay, per-user and global budgets, and inert replies with a fake upstream.

## Plan

### Contracts fixed by this plan

Use Google Workspace for AO membership. Link GitHub by numeric user identity. Limit repositories to those prepared for Nitro and approved for the app that the user can read. The user's saved list grants no permission. Keep publisher, web tier and issuer trusted. The web tier sees note content. A real deployment requires protected storage for checkout and controller secrets. Only the broker gets an OpenAI credential. Use the existing [model authorization design](2026-12-17-06-39-rhizome-cloud-warm-readers-and-github-sync.md#future-hosted-assistant-requirements), with AO membership, catalog consent and fresh GitHub permission replacing the synthetic Cognito policy.

### Delivery

1. Merge current main. Fix the v84 proof and revoke pending HTTP/SSE responses. Run changed packages with the race detector. Keep the toolbar edit separate.
2. Add narrow Go packages for AO and GitHub auth, encrypted catalog, guest turn proof, confidential host connection and private provider broker. Test each in isolation, including negative cases. Keep SDKs out of the desktop and reader.
3. Compose those dependencies in a distinct executable. Use server-resolved vault IDs, private checkout and verified guest assignment. Serve shared read-only React UI. Authorize selected note context against the same live lease before model egress.
4. Exercise offline integration, dependency gates, desktop and browser compatibility. Record deployment prerequisites. Review and merge after checks without touching live resources.

## Plan Approval

2026-12-17, revision 1. Drew approved the AO-wide scope and said “Approve this plan and merge after checks” and “Don't deploy yet, we'll do that after the merge”. The checkout has no configured current user.

## Original Intended Delivery

A Go hosted reader and bounded model client ready for post-merge configuration and live validation. No change to the team gateway or deployment automation.

## Actual Delivered

The schema and session fixes are in 0cb647750. Integration evidence follows the implementation.

## Execution Notes

- 2026-12-17T15:51:20Z. Synced upstream v84. Reproduced and fixed in-flight logout disclosure. A stale v83 test CLI caused snapshot rejection until it was rebuilt. Fresh v84 readindex, snapshot, projectionwatch and hostweb race tests passed.

## Deviations

None recorded.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

Treat desktop and hosted builds as separate consumers when changing schema proofs.

## Status

Implementation in progress. Live identity, DNS/TLS, provider and Nitro validation belong to deployment after merge.
