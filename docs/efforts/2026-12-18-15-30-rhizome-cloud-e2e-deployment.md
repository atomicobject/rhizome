---
type: EffortNote
id: "EFF-2026-12-18-15-30"
aliases: ["EFF-2026-12-18-15-30"]
name: "Rhizome Cloud E2E control-plane split and AWS deployment"
created-at: "2026-12-18T20:30:00Z"
status: complete
plan-approved-by: "[[docs/people/Drew Colthorp]]"
summary: "Wire PR #267 browser-to-VM E2E encryption and split AWS authorities into Rhizome Cloud behind CloudFront IaC maintained through the release process."
governing-specs: ["[[docs/specs/technical/rhizome-cloud-e2e-deployment|SPEC-0153]]"]
closed-at: "2026-12-18T21:53:43Z"
---

# Rhizome Cloud E2E control-plane split and AWS deployment

## Scope

Wire PR #267's browser-to-VM E2E encryption, measured EIF policy/gate pinning, and split-authority control plane into deployable Rhizome Cloud services under `services/rhizome-cloud`, with CloudFront (`*.cloudfront.net`) + VPC Origin CloudFormation IaC, manual child-org bootstrap tooling, and opt-in release-workflow maintenance.

Exclusions: no per-user email allowlist (AO Google Workspace domain check + GitHub repo access remain the gates), no custom `atomicobject.com` DNS, and no live AWS deployment or release execution as part of this effort.

## Spec Set (Frozen)

- [[docs/specs/technical/rhizome-cloud-e2e-deployment|SPEC-0153]] (last updated 2026-12-18)

## Stories In Scope (Frozen)

- [[docs/specs/technical/rhizome-cloud-e2e-deployment#^SPEC-0153-US1|SPEC-0153-US1]]: An AO member browses, searches, and reads enrolled GitHub vaults in the browser with P-256 browser-to-VM E2E encryption, verified release manifests, and atomic revocation-checked key delivery.
- [[docs/specs/technical/rhizome-cloud-e2e-deployment#^SPEC-0153-US2|SPEC-0153-US2]]: Rhizome Cloud runs as separated least-privilege AWS workloads inside a private VPC behind a single AWS-default CloudFront HTTPS URL.
- [[docs/specs/technical/rhizome-cloud-e2e-deployment#^SPEC-0153-US3|SPEC-0153-US3]]: An operator can bootstrap Rhizome Cloud manually in an AWS child org and subsequently maintain it automatically through the repository's release workflow.

## Spec Coverage Checklist

- US1: Measured EIF pinning (`direct/eif`, `guestinit`, `cloudguest`), remote Key-Issuer envelope seam (`readerclient`, `nitropool`), `web/cloud` WebCrypto E2E client + manifest verification, `cloudrouter` opaque relay & quotas, atomic `DeliveryGate` key unwrap + revocation tests.
- US2: Separated executables (`cloudpolicy`, `cloudrouter`, `cloudpublisher`), CloudFront (`*.cloudfront.net`) + S3 OAC + CloudFront VPC Origins + WAF/security headers, DynamoDB state/assignments, EBS Git publisher, `nitrostream` host bootstrap, optional `modelbroker` integration, and deterministic IAM evaluator checks on rendered CloudFormation policies.
- US3: `services/rhizome-cloud/deploy/` CloudFormation templates + `stack-policy.json` + `bootstrap.py` + `deploy.py` + `deployment_inputs.py` + tests + `RUNBOOK.md`, `.github/workflows/rhizome-cloud-deploy.yml`, and opt-in `.github/workflows/release.yml` hook + `scripts/release` tests.

## Plan

### Contracts fixed by this plan

- **Service module placement**: Deployable AWS service code and IaC live in a nested Go module `services/rhizome-cloud/` (mirroring `services/team-api/`) with local `replace` directives to the root module and `tools/cloudproto/aws/*`, keeping AWS SDK dependencies out of root `go.mod`.
- **Edge and AWS-default HTTPS URL**: A single CloudFront distribution (`https://<dist>.cloudfront.net`) terminates TLS 1.3 with WAF rate-based protection and strict security headers. `/` and `/assets/*` come directly from a private OAC-protected S3 bucket (isolating the browser's E2E verifier JS from the Router). `/auth/*`, `/api/*`, and `/webhook` forward over CloudFront VPC Origins to private VPC internal load balancers with a shared origin-verification header and no public backend IPs.
- **Separated AWS workloads and IAM roles**:
  1. `cloudpolicy` (ECS Fargate ARM64, `PolicyGateRole`): Google Workspace OIDC (`atomicobject.com`), GitHub App OAuth links, encrypted DynamoDB state (`PolicyState`), live GitHub repo checks, Ed25519 `E2EPermit`/`AccessPermit` signing, atomic P-256 `DeliveryGate` response-key unwrapping, and optional `modelbroker` `Authority` challenge approval. Denied vault KMS decrypt, Nitro SSM, and OpenAI secrets.
  2. `cloudrouter` (ECS Fargate ARM64, `RouterRole`): verifies outer `AccessPermit` with `PolicyPubKey` only, enforces `controlplane.RouterLimits`, maintains warm Nitro pool connections via `nitrostream` mTLS, requests KMS-wrapped bootstrap envelopes from `cloudpublisher` over internal mTLS/VPC RPC, and relays opaque browser↔VM E2E ciphertext. Denied KMS decrypt/sign, Secrets Manager, and Auth/Policy/Authority DynamoDB tables.
  3. `cloudpublisher` (private ARM64 EC2 `t4g.small` + encrypted gp3 EBS, `PublisherIssuerRole`): private Git checkouts, `projectionwatch`/`cloudseal`, signed GitHub `/webhook` ingress, encrypted snapshot S3 upload, Nitro attestation verification + KMS `Decrypt(Recipient)` Key Issuer RPC, DynamoDB `Assignments` publication (pinning attested `e2e_public_key` + `bundle_digest` + signed release manifest), and optional model-turn issuer signing. Denied OpenAI secrets, OAuth secrets, and Policy/DeliveryGate signing keys.
  4. Nitro compute hosts (1–2 private Graviton `m6g.large`/`c6g.large` EC2 instances in `/28` `HostSubnet`, `NitroHostRole`): run `hostagent`, `nitrostream` (mTLS), and Firecracker confidential Nitro Sandboxes. Denied KMS, Secrets Manager, and DynamoDB.
  5. Optional Model Broker Lambda (`tools/cloudproto/aws/modelbroker/stack.yaml`, `ModelBrokerRole`): sole holder of the OpenAI secret and atomic DynamoDB `Ledger` budgets; disabled when unconfigured.
- **Release integration**: `.github/workflows/rhizome-cloud-deploy.yml` mirrors `team-api-deploy.yml` (trusted `main`, protected GitHub Environment, GitHub OIDC, immutable SHA-tagged artifacts, safe CloudFormation change sets, unchanged-input skip check, HTTPS smoke check). `.github/workflows/release.yml` calls it only when `RHIZOME_CLOUD_STACK` and `RHIZOME_CLOUD_DEPLOY_ROLE_ARN` are configured, leaving existing releases untouched during Drew's initial manual child-org bootstrap.

### Delivery batches

| Batch | Outcome | Scope and ownership | Dependencies | Work | Exit evidence | Escalation boundary |
| --- | --- | --- | --- | --- | --- | --- |
| **B1: EIF pinning, Key-Issuer seam, & `nitrostream` host bootstrap** | Pooled Nitro guests enforce PR #267 E2E permits & sealed delivery keys, Router can open guests via remote Key Issuer without holding KMS/Issuer keys, and Nitro hosts bootstrap `nitrostream` automatically. | `tools/cloudproto/aws/direct/eif`, `direct/guestinit`, `cmd/cloudguest`, `internal/readerclient`, `aws/nitropool`, `aws/direct/host_userdata_go.sh`. | Plan approval. | Pin `policy_signer_hex`, `delivery_gate_pubkey_hex`, `bundle_digest` in pooled EIF config and pass into `confidential.NewPooledGuest`. Add remote envelope/issuer RPC seam in `readerclient`/`nitropool` so Router never holds Issuer private key. Extend `host_userdata_go.sh` + `direct` bootstrap assets to fetch, SHA-256 verify, and systemd-supervise `nitrostream` with mTLS certs. | Deterministic EIF PCR0 tests, `cloudguest` + `readerclient` E2E handshake/sealed-reply `-race` tests, `bash -n` and `direct` bootstrap tests, `check-deps.sh`. | Changing PCR0 measurement formula or `Direct` safety caps. |
| **B2: Split control-plane services (`cloudpolicy`, `cloudrouter`, `cloudpublisher`)** | All three authorities run as independent Go HTTP services with strict origin/proxy checks, DynamoDB-backed encrypted state, internal RPCs, and end-to-end offline multi-service verification. | New `services/rhizome-cloud/` module (`cmd/cloudpolicy`, `cmd/cloudrouter`, `cmd/cloudpublisher`, `internal/*`), reusing `tools/cloudproto/internal/*` and `aws/*`. | B1. | Implement `cloudpolicy` (Google/GitHub OAuth, DynamoDB encrypted auth/catalog store, permit signer, atomic `DeliveryGate` `/deliver`, optional `modelbroker` challenge approver), `cloudrouter` (outer permit verifier, quota-enforced opaque E2E relay, `nitropool` client), and `cloudpublisher` (Git mirror/projection/seal, `/webhook`, Key Issuer KMS-recipient RPC, DynamoDB `Assignments` + signed release manifest). Add origin + `X-Forwarded-Proto: https` + CloudFront secret-header enforcement. | Unit + `-race` tests per service, plus multi-service offline integration test (all 3 services + local DynamoDB/S3 + real `cloudguest`) verifying browser↔VM E2E reads, zero plaintext in router captures, and atomic revocation blocking key unwrap. | Changing OAuth flows, GitHub App permission scope, or DynamoDB table key schemas after approval. |
| **B3: `web/cloud` E2E WebCrypto integration & immutable asset bundle** | Browser UI performs real P-256 E2E handshakes, manifest/digest verification, encrypted `browse`/`search`/`read`, and atomic DeliveryGate key unwrap cleanly on desktop and phone. | `web/cloud/` (`api.ts`, `Reader.tsx`, `Browse.tsx`, `main.tsx`, `build.mjs`, `browser.test.mjs`, `e2e.test.mjs`). | B2. | Wire `web/cloud/e2e.mjs` into `api.ts` and reader/browse flows (fetch signed manifest, verify against pinned verifier pubkey + `bundle_digest`, run ECDH handshake, fetch single-use permit per op, encrypt request, unwrap response key at DeliveryGate, decrypt locally). Emit deterministic asset bundle + `bundle_digest` from `build.mjs`. Keep chat opt-in via VM-signed turn when broker is enabled. | `tsc --noEmit -p cloud`, `node --test cloud/e2e.test.mjs`, Chromium Playwright `node --test cloud/browser.test.mjs` passing end-to-end against real WebCrypto E2E harness. | Breaking desktop web builds or `make web-e2e`. |
| **B4: AWS CloudFormation IaC, IAM boundary proofs, & manual child-org bootstrap** | Complete, validated CloudFormation IaC and bootstrap/deploy tooling ready for Drew's manual child-org bring-up on a `*.cloudfront.net` URL. | `services/rhizome-cloud/deploy/` (`network.yml`, `stack.yml`, `stack-policy.json`, `bootstrap.py`, `deploy.py`, `deployment_inputs.py`, `*_test.py`), `Dockerfile`s, `RUNBOOK.md`, `tools/cloudproto/aws/attestation/controlplane_iam*`. | B2, B3. | Author `network.yml` and `stack.yml` (CloudFront + WAF + SecurityHeadersPolicy + S3 OAC + VPC Origins + internal ALBs + ECS Fargate `cloudpolicy`/`cloudrouter` + private ARM64 EC2/EBS `cloudpublisher` + DynamoDB + KMS + Secrets Manager placeholders + GitHub OIDC `DeployRole` + optional nested `modelbroker`). Add IAM-evaluator tests directly parsing rendered CFN role policies to prove authority isolation. Write `bootstrap.py`, `deploy.py`, `deployment_inputs.py`, tests, and `RUNBOOK.md`. | `cfn-lint` clean, IAM policy evaluator tests passing on rendered templates, `python3 -m unittest` passing for all deploy scripts, `linux/arm64` Docker builds passing. | Any change touching live AWS accounts, shared AO roles, or `services/team-api`. |
| **B5: Release-process workflow, opt-in `release.yml` hook, & full verification** | Automated GitHub Actions deployment workflow and opt-in release gate ship cleanly with full repo gates, docs, and review stack complete. | `.github/workflows/rhizome-cloud-deploy.yml`, `.github/workflows/release.yml`, `scripts/release/`, `docs/RELEASING.md`, `CHANGELOG.md`, READMEs. | B4. | Add `.github/workflows/rhizome-cloud-deploy.yml` (mirroring `team-api-deploy.yml`) and opt-in release-workflow integration (`scripts/release/` + `release.yml` job that skips cleanly when Rhizome Cloud vars are unset). Update docs and `CHANGELOG.md`. Run full verification + review stack (Sol loop + Greptile). | `scripts/release` unit tests, `make check-full`, `tools/cloudproto/aws/check-deps.sh`, `./tools/cloudproto/formal/check`, `rzm validate`, Sol loop + Greptile 5/5. | Invoking a live deploy or release workflow. |

### Verification & review stack

- Per-batch focused `-race` Go tests, WebCrypto/Playwright browser tests, CloudFormation validation, and Python deploy unit tests.
- Integration verification: `make check-full`, `tools/cloudproto/aws/check-deps.sh`, `./tools/cloudproto/formal/check`, and `rzm validate` + `frozen-scope-drift`.
- Review stack before PR readiness: `sol-loop` + `greptile review --json` (5/5 with zero unresolved comments).
- Live AWS child-org bootstrap, OAuth/GitHub App enrollment, and first live Nitro/E2E smoke check remain post-merge owed checks for Drew (no live AWS mutation during this effort).

## Plan Approval

2026-12-18, revision 1. Drew Colthorp approved the plan and said "Yes. Full send. Use Astro for review instead of Soul." (Authorizes implementation, Astra review loop, Greptile 5/5, PR creation, and merge once CI and merge gate pass; no live AWS deployment or release invocation.)

## Original Intended Delivery

Split-authority, browser-to-VM end-to-end encrypted Rhizome Cloud services (`cloudpolicy`, `cloudrouter`, `cloudpublisher`) under `services/rhizome-cloud`, with measured EIF E2E key pinning, remote Key-Issuer envelope signing, `web/cloud` WebCrypto E2E client, validated CloudFormation IaC behind an AWS-default CloudFront (`*.cloudfront.net`) origin with S3 OAC + VPC Origins, manual child-org bootstrap tooling/runbook, and an opt-in release-workflow deployment integration.

## Actual Delivered

- **Batch 1 (EIF E2E pinning, Remote Key-Issuer seam, & `nitrostream` bootstrap)**: Pinned `policy_signer_hex`, `delivery_gate_pubkey_hex`, and `bundle_digest` in pooled EIF initramfs (`tools/cloudproto/aws/direct/eif`), `guestinit`, `cmd/cloudguest`, and `direct.PreparePoolE2E`. Added `readerclient.TranscriptSigner` / `NewWithRemoteIssuer` (failing closed on legacy plaintext `Request`) and `nitropool.NewRouterPool` so the Router never holds KMS or Issuer private keys. Extended `host_userdata_go.sh` and `direct` (`WithNitrostream`) to SHA-256-verify and systemd-supervise `nitrostream` on Nitro parent hosts.
- **Batch 2 (Split control-plane services)**: Implemented `tools/cloudproto/aws/cloudsplit` (`cmd/cloudpolicy`, `cmd/cloudrouter`, `cmd/cloudpublisher`, `internal/{wire,store,policy,router,publisher,rpc}`) enforcing separate authority keys, strict CloudFront `EdgeGuard` (`Host` + `CloudFront-Forwarded-Proto`/`X-Forwarded-Proto` + constant-time `X-Rhizome-Origin-Verify`), single-use `OuterPermit` + `controlplane.RouterLimits`, atomic `DeliveryGate` `/deliver` serialized with logout/revocation, DynamoDB strongly consistent assignments, and Key Issuer KMS-recipient RPC. Proven end-to-end with a 3-service `-race` integration test against a real `confidential.PooledGuest` and sealed SQLite snapshot.
- **Batch 3 (`web/cloud` WebCrypto E2E client & bundle manifest)**: Added `ActionBrowse` to `confidential/pooled_e2e_request.go`, built strongly typed `web/cloud/e2eClient.ts` + `e2e.d.mts`, wired `e2eBrowse`/`e2eSearch`/`e2eRead` into `Reader.tsx` and `main.tsx`, and updated `web/cloud/build.mjs` to inject `RHIZOME_VERIFIER_PUBKEY` and emit deterministic `bundle-manifest.json` (`bundle_digest`). Proven with `e2e.test.mjs`, Chromium `e2e-browser.test.mjs` (zero plaintext in router frames), and all 9 Chromium + WebKit tests in `browser.test.mjs`.
- **Batch 4 (CloudFormation IaC, IAM proofs, & manual bootstrap)**: Authored `services/rhizome-cloud/deploy/stack.yml` (private VPC, `/28` Nitro subnet, CloudFront `*.cloudfront.net` + WAF + SecurityHeadersPolicy + custom `VpcOriginRequestPolicy` + S3 OAC + VPC Origins to internal ALBs + ECS Fargate `cloudpolicy`/`cloudrouter` + private ARM64 EC2 `cloudpublisher` + KMS-encrypted PITR DynamoDB + explicit IAM `Deny` boundaries + GitHub OIDC `DeployRole`), `stack-policy.json`, `Dockerfile.{policy,router,publisher}`, `bootstrap.py`, `deploy.py`, `deployment_inputs.py`, `deploy_test.py`, `cfn_iam_test.go`, `README.md`, and `RUNBOOK.md`.
- **Batch 5 (Release workflow, opt-in `release.yml` hook, & docs)**: Added `.github/workflows/rhizome-cloud-deploy.yml`, `scripts/release/release_cloud.py` + `release_cloud_test.py`, opt-in post-publish `rhizome-cloud` job in `.github/workflows/release.yml` (cleanly skipped while `RHIZOME_CLOUD_STACK` or `RHIZOME_CLOUD_DEPLOY_ROLE_ARN` is unset), workflow contract tests in `release_workflow_test.py`, and updated `docs/RELEASING.md`, `tools/cloudproto/aws/cloudserver/README.md`, `tools/cloudproto/aws/nitropool/README.md`, and `CHANGELOG.md`.

## Execution Notes

- 2026-12-18T20:30:00Z. Authored SPEC-0153 and EFF-2026-12-18-15-30 with Drew's three architectural selections: split AWS authorities matching `architecture.html`, CloudFront (`*.cloudfront.net`) with S3 OAC + VPC Origins, and opt-in `release.yml` maintenance alongside manual child-org bootstrap. Awaiting plan approval before Batch 1.
- 2026-12-18T21:14:00Z. Drew approved the plan with `full send` using Astra for review instead of Sol. Starting Batch 1 (measured EIF E2E key pinning, remote Key-Issuer envelope seam, and `nitrostream` host bootstrap).
- 2026-12-18T21:22:00Z. Batch 1 complete: pinned `policy_signer_hex`, `delivery_gate_pubkey_hex`, and `bundle_digest` in `direct/eif`, `guestinit`, `cmd/cloudguest`, and `direct.PreparePoolE2E`; added `readerclient.TranscriptSigner` / `NewWithRemoteIssuer` (failing closed on legacy `Request` when no local Issuer key is held) and `nitropool.NewRouterPool`; extended `host_userdata_go.sh` + `direct` bootstrap for optional SHA-256-verified `nitrostream` systemd supervision. Fresh `-race -count=1` suites passed across `readerclient`, `cloudguest`, `direct`, `direct/eif`, `direct/hostagent`, `guestinit`, `nitropool`, `bash -n`, and `check-deps.sh`. Starting Batch 2 (`services/rhizome-cloud`).
- 2026-12-18T21:30:30Z. Batch 2 complete: implemented split-authority Go module `tools/cloudproto/aws/cloudsplit` (`cmd/cloudpolicy`, `cmd/cloudrouter`, `cmd/cloudpublisher`, `internal/{wire,store,policy,router,publisher,rpc}`) so `cloudpolicy`, `cloudrouter`, and `cloudpublisher` each hold strictly separate keys and AWS permissions behind CloudFront VPC Origin verification. `go vet`, all 3 binary builds, `check-deps.sh`, and the 3-service `-race -count=1` integration test (real `PooledGuest`, sealed SQLite snapshot, zero-plaintext router observation, permit replay rejection, and atomic DeliveryGate revocation on GitHub/logout) passed. Starting Batch 3 (`web/cloud` WebCrypto E2E client).
- 2026-12-18T21:34:30Z. Batch 3 complete: added `ActionBrowse` to `confidential/pooled_e2e_request.go`, created `web/cloud/e2eClient.ts` + `e2e.d.mts`, wired E2E mode into `web/cloud/api.ts`, `Reader.tsx`, `main.tsx`, and deterministic `bundle-manifest.json` generation into `web/cloud/build.mjs`. Verified `go test -race -count=1 ./tools/cloudproto/internal/confidential/...`, `tsc --noEmit -p cloud`, `node cloud/build.mjs`, `e2e.test.mjs` (6/6), `e2e-browser.test.mjs` (Chromium real WebCrypto E2E + DeliveryGate + zero-plaintext check), and `browser.test.mjs` (9/9 Chromium + WebKit). Starting Batch 4 (AWS CloudFormation IaC, IAM proofs, and manual bootstrap/deploy tooling).
- 2026-12-18T21:42:00Z. Batch 4 complete: authored `services/rhizome-cloud/deploy/stack.yml` (CloudFront `*.cloudfront.net` + WAF + OAC S3 + custom `VpcOriginRequestPolicy` forwarding `Host` & `CloudFront-Forwarded-Proto` + VPC Origins to private ALBs + ECS Fargate `cloudpolicy`/`cloudrouter` + private ARM64 EC2 `cloudpublisher` + DynamoDB/KMS/Retain + explicit IAM Deny boundaries + GitHub OIDC `DeployRole`), `stack-policy.json`, `Dockerfile.{policy,router,publisher}`, `deployment_inputs.py`, `deploy.py`, `bootstrap.py`, `deploy_test.py`, `cfn_iam_test.go`, `README.md`, and `RUNBOOK.md`. Fixed `EdgeGuard` to accept `CloudFront-Forwarded-Proto: https` behind internal HTTP ALBs. Verified `deploy_test.py` (7/7), `cloudsplit` `-race` tests including IAM/security invariants, `bootstrap.py --dry-run`, and `linux/arm64` cross-builds of all 3 binaries. Starting Batch 5 (GitHub Actions deployment workflow, opt-in `release.yml` hook, and docs).
- 2026-12-18T21:52:00Z. Batch 5 complete: added `.github/workflows/rhizome-cloud-deploy.yml`, `scripts/release/release_cloud.py`, `release_cloud_test.py`, opt-in post-publish `rhizome-cloud` job in `.github/workflows/release.yml`, workflow contract tests in `release_workflow_test.py`, and documentation updates (`docs/RELEASING.md`, `RUNBOOK.md`, `cloudserver/README.md`, `nitropool/README.md`, `CHANGELOG.md`). Split `policy/server.go` and `router/server.go` below the 500-line limit and eliminated unsafe TypeScript dictionary/assertion patterns so `file-size-check`, `lint`, `go-analysis`, `vet`, `credential-check`, `greptile-check`, `web-lint`, `web-typecheck`, `test-content`, `rzm validate`, `frozen-scope-drift`, and all 100 TLA+ formal runs (`./tools/cloudproto/formal/check`) pass. Closing effort on branch before Astra + Greptile review loop.

## Deviations

- **Go service module placement (`tools/cloudproto/aws/cloudsplit` + `services/rhizome-cloud`)**: Go enforces `internal/` package visibility to modules sharing the parent directory of `internal/`. Placing the Go service module at `tools/cloudproto/aws/cloudsplit` (with its own `go.mod` and local `replace`s) reuses `tools/cloudproto/internal/*` directly while keeping AWS SDKs out of root `go.mod` (`check-deps.sh` green); Dockerfiles, CloudFormation IaC, deploy scripts, and runbooks live under `services/rhizome-cloud/`. Reconciled in `SPEC-0153`.
- **Single bootstrap-safe CloudFormation stack (`stack.yml`)**: Consolidated the VPC/subnets and service/CloudFront resources into `services/rhizome-cloud/deploy/stack.yml` gated by `EnableService` (`false` during bootstrap, `true` during deploy) so a single `bootstrap.py` command creates the stable `https://<dist>.cloudfront.net` URL and exact OAuth/GitHub callback URIs before secrets or container images exist.
- **Astra review loop instead of Sol**: Per Drew's explicit instruction ("Use Astro for review instead of Soul"), ran the pre-PR review loop with Astra (Claude) followed by Greptile to 5/5.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Review Ledger

- `astra-loop` Round 1 (`codex` / `gpt-6.3-astra`, `reasoningEffort: high`, base `a9c7e5c3e`..`63eca794d`): `VERDICT: CHANGES` — 16 blockers (`S1`–`S16`) + 6 shoulds (`S17`–`S22`). All 22 fixed and regression-tested:
  - `S1` fixed: issuer-side `VerifyAndAttest` + `pendingHandshake` verification in `publisher/server.go` and `readerclient/handshake.go` (forged VM key rejected in `security_regression_test.go`).
  - `S2` fixed: `CookieFreeOriginRequestPolicy` (`CookieBehavior: none`) for `RouterOrigin`/`PublisherOrigin` + `credentials: "omit"` on `/e2e/*` in `e2eClient.ts` (asserted in `cfn_iam_test.go` & `e2e-browser.test.mjs`).
  - `S3` fixed: `cloudpolicy` records issued permits under `gateMu` and verifies & atomically consumes only genuinely minted viewer+request-bound permits in `delivery.go` (tested in `security_regression_test.go`).
  - `S4` fixed: serialized catalog removal, logout, fresh GitHub authorization, and strongly consistent assignment verification inside `gateMu` (tested in `security_regression_test.go`).
  - `S5` fixed: narrow `e2eGuestClient` interface in `router/server.go` accepting `*nitropool.guest` wrappers (tested with `wrappedProductionGuest` in `security_regression_test.go`).
  - `S6` fixed: `handleStatus` ensures live router claim on latest revision and always rereads issuer-owned DynamoDB assignment, ignoring router return values (tested in `security_regression_test.go`).
  - `S7` fixed: wired durable KMS-wrapped revision restore in `rpc.KMSEnvelopeAuthority` + Git mirror/`projectionwatch`/`cloudseal`/signed GitHub `/webhook` pipeline in `cmd/cloudpublisher` & `Dockerfile.publisher`.
  - `S8` fixed: provisioned `PublisherInstance` Docker/systemd bootstrap (`UserData`), `PublisherKeyIssuerRole` + `sts:AssumeRole` + ECR pull + SSM in-place rollout.
  - `S9` fixed: wired `PolicyStateStore` (`PolicyStateTable`) hydration/sync in `cmd/cloudpolicy` + writable `/tmp` Fargate empty-dir mount.
  - `S10` fixed: added `WithNitrostreamTLS` in `direct` + `host_userdata_go.sh` and mTLS/ledger materialization into writable `/tmp/cloudrouter` in `cmd/cloudrouter`.
  - `S11` fixed: added 9 `NitroHostReserve1..9` ENIs in `/28` `NitroHostSubnet` leaving exactly 2 free IPs matching `direct/preflight.go:81`.
  - `S12` fixed: compacted `stack.yml` to 51,037 bytes (`<= 51,200`) + added `--template-bucket` support and unit test enforcement in `bootstrap.py`/`deploy_test.py`.
  - `S13` fixed: added auto-generated `OriginVerifySecret` referenced directly via `!Join` dynamic reference in CloudFront origins and service task definitions.
  - `S14` fixed: split `RouterRole` SSM grants for `AWS-RunShellScript` document vs `RunId`+`RhizomeComponent=direct-host` instances.
  - `S15` fixed: added versioned `releases/<sha>/` S3 archival, `eif` tests in CI, and atomic `--restore-release-assets` UI rollback in `deploy.py`/`rhizome-cloud-deploy.yml`.
  - `S16` fixed: added `RHIZOME_REQUIRE_VERIFIER_PUBKEY=1` validation in `build.mjs` + static `/bundle-manifest.json` digest verification in `e2eClient.ts`.
  - `S17` fixed: change-set polling timeout raises `TimeoutError` and verifies final stack parameters before syncing assets (tested in `deploy_test.py`).
  - `S18` fixed: expanded `CLOUD_INPUT_PATHS` (`web/src`, `web/public`, `verifier_pubkey`) and verified live `release-meta.json` + HTTPS smoke check before declaring unchanged (tested in `deploy_test.py`).
  - `S19` fixed: pinned concrete `PublisherAmiId` in `bootstrap.py` and added `PublisherInstance` to `FORBIDDEN_REPLACE_RESOURCES` in `deploy.py` (tested in `deploy_test.py`).
  - `S20` fixed: wired `/api/vaults/{id}/chat`, gated `chatAvailable` on real handler, and added conditional `HasModelBroker` IAM grants on `PolicyGateRole`.
  - `S21` fixed: normalized E2E search handles via `stableHandle()` in `e2eClient.ts` (tested with `n_<32hex>_<32hex>` in `e2e-browser.test.mjs`).
  - `S22` fixed: exported `attestation.EvaluatePolicy` and rewrote `cfn_iam_test.go` to evaluate rendered role statements against concrete ARNs and tag conditions; fixed `PolicyGateRole` `ec2:RunInstances`/`ssm:SendCommand` Deny to `Resource: '*'`.

## Owed Checks

- [ ] **Live run**: Run `services/rhizome-cloud/deploy/bootstrap.py` in Drew's AWS child org (`EnableService=false`) to obtain the `https://<dist>.cloudfront.net` URL and register the internal Google Workspace OAuth client (with Josh/IT) and GitHub App callbacks, then populate Secrets Manager and run initial `deploy.py --enable-service`. #action-item assignee:: [[docs/people/Drew Colthorp]]
- [ ] **Click-through**: Sign in to the live `https://<dist>.cloudfront.net` Rhizome Cloud URL with AO Google + GitHub, browse/search/read an enrolled vault end-to-end encrypted, and verify revocation/logout behavior before opting into `release.yml` automation. #action-item assignee:: [[docs/people/Drew Colthorp]]

## Compounding Follow-ups

## Status

Closed on branch — ready for Astra review loop, Greptile 5/5, PR, and merge.
