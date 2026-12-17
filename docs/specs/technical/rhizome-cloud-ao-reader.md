---
type: TechnicalSpec
id: SPEC-0151
aliases: [SPEC-0151]
summary: "AO members can read selected GitHub vaults and authorize bounded hosted chat."
spec-status: proposed
last-updated: 2026-12-17
---

# Rhizome Cloud AO reader

## Summary

Promote the [warm reader prototype](rhizome-cloud-warm-readers-and-github-sync.md) to a separate service entry point. A hidden URL confers no access. The server verifies an AO Google Workspace identity and a linked GitHub identity. All reads follow the same repository and revision rules. The desktop app remains independent.

## Goals

Let AO members choose which eligible GitHub branches appear in their own library, open a shared read-only revision quickly, and choose whether a particular vault can send one selected note to a model. Preserve desktop behavior and make the hosted trust boundary explicit.

## Non-Goals

No deployment, live credentials, real repository enrollment, client release, model traffic, embeddings, repository writes, general agent shell or change to the team API. Hardware and account-side enforcement remain post-merge checks.

## User Stories

### US1 - Open my repositories

- id:: ^SPEC-0151-US1
- summary:: An AO member can link GitHub, add an authorized repository and branch, and switch between saved vaults.
- status:: satisfied

#### Acceptance Criteria

- Sign-in verifies issuer, audience, expiration, nonce, verified email and AO hosted domain. Cross-session callbacks, replay, unauthorized repositories and unlinked users fail closed. Store provider credentials encrypted outside browser and guest state.
- The vault catalog is private per subject. The picker omits unavailable repositories. Opening, changing and removing a list entry cannot grant access or affect a peer. The shared browser UI supports search, reading and keyboard switching without exposing local tools.

### US2 - Read through an assigned confidential guest

- id:: ^SPEC-0151-US2
- summary:: A user reads a published revision through a single assigned Nitro guest and loses access on invalidation.
- status:: satisfied

#### Acceptance Criteria

- Use a measured confidential Nitro Sandbox, private transport, attestation and KMS. Production startup rejects simulated credentials and recipients. Preserve the real checkout and restrict indexing to the trusted projection. Test integration with disposable local providers.
- Verify authorization before acquisition and delivery. A revoked session cannot start sending a queued reply. Invalidate on signed GitHub events, refresh when the cached proof expires within one hour, and require fresh proof for model use. Retire stale leases.

### US3 - Ask about this vault

- id:: ^SPEC-0151-US3
- summary:: A reader can opt in to sending selected context from one vault to Sol Medium.
- status:: satisfied

#### Acceptance Criteria

- The server constructs the bounded context from authorized reads. A separate private Go Lambda validates a short-lived issuer grant and a guest signature bound to the request, subject, session, vault, revision and current lease. No provider credential enters the launcher, browser or guest.
- Bind the fixed model, reasoning effort and token ceiling. Disable response storage and external tools. Consume each grant once and reserve bounded per-user and global spend before provider I/O. Deny stale permissions, forged, expired and over-budget requests without contacting a provider. Render responses as inert text.
- Test with fake accounts, synthetic notes and an isolated fake provider. Keep chat disabled on absent configuration. No deployment occurs with merge.

## Requirements

- Run [the hosted service](../../../tools/cloudproto/aws/cloudserver/README.md) separately from desktop. Keep the UI on the same HTTPS origin. Require a verified Google Workspace account in atomicobject.com, an unexpired linked GitHub identity and an enrolled repository binding.
- Each binding fixes the installation, owner, repository, branch and key. Revalidate on signed access events, credential replacement, expiry and reader handoff. A cached success may last at most one hour. No access check can be extended by an upstream outage.
- Keep secrets out of requests to readers and browser responses. Preserve failed and unpublished work during refresh. The trusted controller terminates encryption and sees selected plaintext.
- When enabled, the [model broker](../../../tools/cloudproto/aws/modelbroker/README.md) checks both signatures, obtains a fresh one-time approval, consumes it with replay and spend checks, and rejects delayed approval before sending context. Only the broker may read the OpenAI credential. No embedding or team API credentials are required.
