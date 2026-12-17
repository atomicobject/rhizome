---
type: EffortNote
id: "EFF-2026-12-17-10-51"
aliases: ["EFF-2026-12-17-10-51"]
name: "Rhizome Cloud AO reader and hosted chat"
created-at: "2026-12-17T15:51:20Z"
status: complete
summary: "Let AO members open authorized GitHub vaults and opt in to bounded model calls from an attested reader."
governing-specs: ["[[docs/specs/technical/rhizome-cloud-ao-reader|SPEC-0151]]"]
closed-at: "2026-12-17T16:24:14Z"
pull-requests: ["#265"]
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

The [AO reader](../../tools/cloudproto/aws/cloudserver/README.md) is a separate HTTPS service and isolated React build. Google Workspace sign-in is followed by GitHub App authorization. The server stores encrypted account links and private memberships. It matches the exact owner, installation, repository and branch to the KMS enrollment before an add. Reading requires both catalog membership and a current GitHub proof. The browser cannot supply a model, credentials, note content or a signed grant.

The [prepared host pool](../../tools/cloudproto/aws/nitropool/README.md) connects the issuer to confidential Nitro Sandboxes via a mutually authenticated Firecracker bridge. One keypair per guest signs the digest of an individual model turn. The [private answer broker](../../tools/cloudproto/aws/modelbroker/README.md) verifies issuer and guest signatures, asks for current authorization through a short-lived DynamoDB challenge, and atomically consumes the approval and nonce with two spending limits. A successful reservation is charged even when the provider fails. Only the broker can read the OpenAI secret under the supplied role policy.

The desktop client retains its own entry point. The top bar no longer exposes Appearance or Keyboard Shortcuts. The web app keeps those controls under More and the desktop app exposes Keyboard Shortcuts through Help.

## Execution Notes

- 2026-12-17T15:51:20Z. Synced upstream v84. Reproduced and fixed in-flight logout disclosure. A stale v83 test CLI caused snapshot rejection until it was rebuilt. Fresh v84 readindex, snapshot, projectionwatch and hostweb race tests passed.

- The local Docker publication trial reached generation 4. Edits, renames and deletes arrived in 1.14 to 1.18 seconds on the trial subscriber. A peer's first search needed six synthetic GitHub requests. A warm read needed zero. Revocation cleared the reader, and the simulated outage denied access at the one-hour deadline.
- Desktop verification included a packaged build, native Help menu selection and a visible shortcut dialog. The existing browser suites passed 394 cases with 30 skips. A pane assertion failed in the first unit run, passed in isolation and passed on the full rerun. The first full gate found unformatted working copies outside the source tree. They were removed from the formatting scan.
- Offline tests verify request signatures, link and permission expiry, blocked delivery, per-user vault isolation and encrypted restart state. Separate Go modules keep AWS dependencies out of the root module. The hosted endpoints are deliberately read-only except for account and personal catalog operations.

### Verification evidence

- `make check-full` passed, including 311 web test files, the race-enabled Go suite (some cached packages) and integration tests. After the last controller, membership and Lambda changes, `make check-fast`, the focused fresh race tests, and the Docker tests below passed. The first fast recheck found a Docker-only cleanup function unused in the ordinary build. Moving cleanup into the test removed it.
- `tools/cloudproto/aws/run-local.sh test` and `go test -mod=vendor -race -tags "fts5 cloudproto_docker" -count=1 -timeout 12m -p 3 ./tools/cloudproto/...` passed. The latter used a freshly built v84 CLI. The final focused Docker rerun replaced a duplicate catalog fixture with the encrypted catalog. The server test runs synthetic sign-in, linked GitHub, real git, watched publication, actual encrypted guest reads and a synthetic model signature verifier. The browser suite uses an intercepted API.
- From web, `./node_modules/.bin/tsc --noEmit -p cloud`, `node cloud/build.mjs` and `node --test cloud/browser.test.mjs` passed six Chromium scenarios. `make web-e2e`, `make desktop-check` and `make desktop-build` covered the desktop and shared toolbar changes.
- `go vet -mod=readonly ./...` and `go test -mod=readonly -race -count=1 ./...` passed in cloudserver, nitropool and modelbroker. `tools/cloudproto/aws/modelbroker/test-local.sh` passed with DynamoDB Local. A test delayed a successful spend reservation past approval expiry. It reached the fake provider before the fix and stopped before egress afterward. `tools/cloudproto/aws/check-deps.sh` passed. The stripped controller build was about 18 MiB on macOS arm64.
- The integration run caught housekeeping retiring an opening reader while its permission check was incomplete. The visit and publication now commit under one controller lock. The cold-open regression passes on the first attempt. Logout with an outstanding request returns an empty 401. Duplicate browser-origin metadata is rejected.
- `./scripts/rzm validate` and `./scripts/rzm validate frozen-scope-drift` passed after adding the missing Goals and Requirements sections. The closure drift recipe and agentic engineering drift check found all three stories aligned.

## Deviations

The existing AWS comparison used Cognito policies for synthetic users. As approved for this alpha, the active issuer checks AO membership, linked GitHub authorization and private catalog consent. Chat is single-turn with a selected note and no provider tools. The alpha uses pre-provisioned EC2 capacity and keeps warm guests inside that inventory. It does not provision hosts. The React reader checks the generation every five seconds. The separate prototype continues exercising server-sent events. Live tests, credentials, service enrollment and deployment are excluded by Drew's merge-only instruction.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Treat desktop and hosted builds as separate consumers when changing schema proofs.

## Status

Implementation verified locally on the branch. Live identity, DNS/TLS, provider and Nitro validation belong to deployment after merge.
