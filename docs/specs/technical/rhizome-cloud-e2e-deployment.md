---
type: TechnicalSpec
id: SPEC-0153
aliases: [SPEC-0153]
summary: "Wire PR #267 browser-to-VM E2E encryption and split AWS authorities into Rhizome Cloud behind CloudFront IaC maintained through the release process."
spec-status: active
last-updated: 2026-12-19
---

# Rhizome Cloud E2E control-plane split and AWS deployment

## Summary

Promote the [AO hosted reader](rhizome-cloud-ao-reader.md) from a single-process trusted-controller executable into the split-authority, browser-to-VM end-to-end encrypted architecture verified in `tools/cloudproto/architecture.html` and PR #267, packaged with repeatable AWS CloudFormation IaC and release-process deployment automation.

A single AWS-managed CloudFront origin (`https://<dist>.cloudfront.net`) serves the immutable browser E2E verifier UI from private S3 via Origin Access Control (OAC) and routes API/auth/webhook traffic through CloudFront VPC Origins to private VPC backends. Separate AWS workloads and IAM roles enforce least-privilege authority boundaries between Auth/Policy/DeliveryGate, the untrusted Router, the Publisher/Key Issuer, Nitro compute hosts, and the optional Model Broker Lambda.

## Goals

- Eliminate plaintext exposure of browser queries and note contents to the request router by wiring P-256 browser-to-VM E2E encryption (`web/cloud/e2e.mjs`, `internal/confidential/pooled_e2e*`, `internal/readerclient`) and atomic DeliveryGate key unwrapping (`internal/controlplane/delivery_gate.go`) into the live service.
- Isolate the browser's E2E verifier JavaScript in private S3 behind CloudFront OAC so a compromised router cannot alter client verification checks.
- Enforce PR #267's authority separation in real AWS IAM roles and distinct deployable workloads, verified offline against the deterministic IAM evaluator.
- Provide an AWS-default HTTPS origin (`https://<dist>.cloudfront.net`) requiring zero custom DNS, zero public backend IPs, and zero manual TLS certificate rotation.
- Ship repeatable CloudFormation IaC, manual child-org bootstrap tooling, and a trusted GitHub Actions deployment workflow integrated as an opt-in gate in the release process without deploying during PR merge or breaking unconfigured releases.

## Non-Goals

- No per-user email/subject allowlist (AO Google Workspace `atomicobject.com` domain verification and live GitHub repository authorization remain the access gates).
- No custom `atomicobject.com` DNS subdomain or Route 53 hosted zone.
- No live AWS deployment, secret population, OAuth enrollment, or release publication during implementation or PR merge.
- No vault write-back to GitHub or general agent shell execution inside hosted readers.

## User Stories

### US1 - Read vaults end-to-end encrypted through an untrusted router

- id:: ^SPEC-0153-US1
- summary:: An AO member browses, searches, and reads enrolled GitHub vaults in the browser with P-256 browser-to-VM E2E encryption, verified release manifests, and atomic revocation-checked key delivery.
- status:: satisfied

#### Acceptance Criteria

- The measured pooled Nitro EIF (`direct/eif`, `guestinit`, `cloudguest`) pins `policy_signer_hex`, `delivery_gate_pubkey_hex`, and `bundle_digest` in its PCR0-measured boot configuration, commits its ephemeral P-256 `e2e_public_key` under the attested lease, rejects unsigned or mismatched `E2EPermit`s, and enforces sealed response keys encrypted to `delivery_gate_pubkey`.
- The browser client (`web/cloud`) loads its static bundle and pinned verifier public key from the S3/CloudFront origin, verifies the signed release manifest and attested `e2e_public_key`, completes the P-256 ECDH handshake (`web/cloud/e2e.mjs`), encrypts `browse`, `search`, and `read` frames with fresh single-use permits, obtains the unwrapped response key from the atomic DeliveryGate, and decrypts responses strictly in browser memory.
- The untrusted Router (`cloudrouter`) verifies only outer `AccessPermit`s with `PolicyService`'s public key, enforces per-vault concurrency/rate/byte quotas (`internal/controlplane/router.go`), and relays opaque ciphertext over `nitrostream` without access to query plaintext, note plaintext, OAuth tokens, KMS vault keys, or signing keys.
- Revoking a user session or GitHub repository access atomically prevents the DeliveryGate from unwrapping any in-flight sealed response key for that user or stale assignment.

### US2 - Enforce separated AWS authorities behind an AWS-default CloudFront origin

- id:: ^SPEC-0153-US2
- summary:: Rhizome Cloud runs as separated least-privilege AWS workloads inside a private VPC behind a single AWS-default CloudFront HTTPS URL.
- status:: satisfied

#### Acceptance Criteria

- Distinct service binaries (`cloudpolicy`, `cloudrouter`, `cloudpublisher`) run under separate AWS IAM roles (`PolicyGateRole`, `RouterRole`, `PublisherIssuerRole`) alongside `NitroHostRole` and optional `ModelBrokerRole`, with explicit `Deny` boundaries verified against the rendered CloudFormation templates by the deterministic IAM evaluator.
- CloudFront terminates public TLS 1.3 on its AWS-default `*.cloudfront.net` domain with WAF rate-based protection and strict security headers, serving `web/cloud/dist` from a private OAC-protected S3 bucket and forwarding `/auth/*`, `/api/*`, and `/webhook` to private VPC internal load balancers via CloudFront VPC Origins with an origin-verification secret header (no public backend IPs).
- `cloudpolicy` persists encrypted GitHub user links and personal vault catalogs in KMS-encrypted DynamoDB (PITR enabled, `DeletionPolicy: Retain`); `cloudpublisher` maintains private Git checkouts, `projectionwatch`/`cloudseal`, and the `Direct` ledger on encrypted EBS, serves the Key Issuer KMS-recipient attestation RPC, and publishes attested assignments to DynamoDB; Nitro compute hosts bootstrap and supervise `nitrostream` with mTLS via `host_userdata_go.sh` and hold zero KMS/Secrets/DynamoDB permissions.
- Optional hosted chat remains disabled when `ModelBroker` is unconfigured and, when enabled, routes through `modelbroker/stack.yaml` with `Authority` challenge approval restricted solely to `PolicyGateRole`.

### US3 - Maintain deployment through repeatable IaC and opt-in release automation

- id:: ^SPEC-0153-US3
- summary:: An operator can bootstrap Rhizome Cloud manually in an AWS child org and subsequently maintain it automatically through the repository's release workflow.
- status:: satisfied

#### Acceptance Criteria

- CloudFormation templates, stack policy, and Python bootstrap/deploy scripts live under `services/rhizome-cloud/deploy/` (mirroring `services/team-api/deploy/`), supporting bootstrap-disabled initial creation, out-of-band secret/OAuth/GitHub App configuration using the generated `https://<dist>.cloudfront.net` URL, and safe change-set updates that reject unintended stateful replacements.
- `.github/workflows/rhizome-cloud-deploy.yml` supports trusted `main` `workflow_dispatch` deployments via GitHub OIDC (`DeployRole`) using immutable commit-SHA ARM64 container images, deterministic S3 UI asset bundles, deterministic EIF/PCR0 verification, unchanged-input skip checks, HTTPS smoke verification, and rollback by commit SHA.
- `.github/workflows/release.yml` includes an opt-in Rhizome Cloud deployment job that skips cleanly when `RHIZOME_CLOUD_STACK` or `RHIZOME_CLOUD_DEPLOY_ROLE_ARN` are unset so existing public releases remain unaffected until the child-org stack is bootstrapped and enabled.
- A maintainer runbook (`services/rhizome-cloud/RUNBOOK.md`) documents the exact manual child-org bootstrap, Google Workspace OAuth redirect URI, GitHub App setup, vault KMS enrollment, and release-automation cutover.

### US4 - Sign in through Google Workspace SAML

- id:: ^SPEC-0153-US4
- summary:: An assigned AO user starts sign-in from Rhizome Cloud and returns through the same CloudFront origin before linking GitHub.
- status:: satisfied

#### Acceptance Criteria

- The service provider uses the HTTPS origin as its entity ID and receives signed Google responses by POST at `/auth/saml/acs`. Only a fresh response bound to the initiating browser, request, issuer, audience and recipient can establish a session. Reject replay, expired assertions and identities outside the AO domain. Bind durable GitHub links to the issuer and a signed, non-reassigned UUIDv4 attribute (`rhizomeSubject`) so email reuse cannot transfer access.
- Configure the IdP through trusted metadata in PolicySecrets. SAML deployments fail closed without valid metadata and cannot fall back to Google OAuth. GitHub authorization remains independent.
- The stack exposes the SAML values for IT before serving. Operators can stage images while the service is disabled and verify that sign-in remains inaccessible. Existing OIDC deployments remain supported.

## Requirements

- MUST keep AWS SDK dependencies out of the root Go module (`tools/cloudproto/aws/check-deps.sh` continues to pass); place the deployable Go service module under `tools/cloudproto/aws/cloudsplit` (required by Go's `internal/` package visibility rule to reuse `tools/cloudproto/internal/*`) with its own `go.mod` and local `replace` directives, and place Dockerfiles, CloudFormation IaC, deploy tooling, and runbooks under `services/rhizome-cloud` mirroring `services/team-api`.
- MUST preserve existing `rzm` CLI, Rhizome Desktop, and `services/team-api` behavior unchanged.
- MUST verify all CloudFormation templates with secure defaults (S3 PublicAccessBlock + encryption + versioning + `aws:SecureTransport` deny, `DeletionPolicy: Retain` / `UpdateReplacePolicy: Retain` on stateful resources, no plaintext secrets in parameters, `com.aws.cloudformation.Context` metadata, and `AWSToolsMetrics` attribution marker).
- MUST reject unsigned, expired, replayed, or cross-origin requests at both `cloudpolicy` and `cloudrouter`, and MUST enforce `r.Host == origin.Host`, `X-Forwarded-Proto: https`, and the CloudFront origin-verification header on all private VPC origins.
- MUST never execute live AWS mutations, secret writes, or release deployments during offline tests or PR validation.

## Documentation Plan

- `services/rhizome-cloud/README.md` and `services/rhizome-cloud/RUNBOOK.md`: architecture, local multi-service test instructions, manual child-org bootstrap, OAuth/GitHub App setup with the CloudFront URL, and release cutover.
- `docs/RELEASING.md`: document the opt-in Rhizome Cloud deployment gate alongside the team API gateway gate.
- `tools/cloudproto/aws/cloudserver/README.md` and `tools/cloudproto/aws/nitropool/README.md`: cross-link the split-authority deployment and `nitrostream` bootstrap updates.
- `CHANGELOG.md`: add an `[Unreleased]` entry covering Rhizome Cloud E2E wiring and AWS IaC/release deployment support.
