---
type: EffortNote
id: "EFF-2026-12-19-06-54"
aliases: ["EFF-2026-12-19-06-54"]
name: "Rhizome Cloud Workspace SAML"
created-at: "2026-12-19T11:54:01Z"
status: complete
summary: "Accept signed Google Workspace SAML responses and stage the manual deployment."
governing-specs: ["[[docs/specs/technical/rhizome-cloud-e2e-deployment|SPEC-0153]]"]
closed-at: "2026-12-19T12:37:07Z"
pull-requests: ["#269"]
---

# Rhizome Cloud Workspace SAML

## Scope

Google Workspace SAML for the split policy service. Preserve GitHub authorization, the existing CloudFront origin and legacy OIDC. Keep automated releases off.

## Spec Set (Frozen)

- [[docs/specs/technical/rhizome-cloud-e2e-deployment|SPEC-0153]] (last updated 2026-12-19)

## Stories In Scope (Frozen)

- [[docs/specs/technical/rhizome-cloud-e2e-deployment#^SPEC-0153-US4|SPEC-0153-US4]]: An assigned AO user starts sign-in from Rhizome Cloud and returns through the same CloudFront origin before linking GitHub.

## Spec Coverage Checklist

US4 requires signed browser flow tests, rejection tests, policy-only metadata delivery and a disabled-stack deployment check.

## Plan

1. Extend cloudauth and cloudpolicy with a signed, request-bound SAML flow. Exercise the real policy boundary with a test IdP, including replay and invalid-response cases.
2. Inject metadata only into policy, publish the ACS and entity ID, and document setup and rotation. Verify template limits, secret isolation and the existing OIDC path.
3. Review with Astra and Neon, resolve findings and run the repository gates. Merge after CI and Greptile approval.
4. Manually stage the merged images and CloudFormation change set in the existing account. Verify CloudFront and disabled authentication. Withhold serving until trusted metadata, GitHub App and runtime configuration are available. Draft the IT handoff.

### Plan Approval

On 2026-12-19 Drew approved revision 1 in chat with “Full send, including PR and merge, then deploy manually”. No repository current user was configured.

## Original Intended Delivery

Deploy SAML readiness behind the agreed AWS URL, with login closed pending Google setup.

## Actual Delivered

The split policy service accepts signed Google Workspace SAML responses. A one-time browser request binds the assertion to the initiating session. The issuer and signed, admin-managed `rhizomeSubject` UUID bind GitHub links across email changes. CloudFormation selects either SAML metadata or OIDC credentials and reports the ACS before serving. The runbook covers setup, assignment and rotation.

The live stack update and image staging follow merge. No real provider login was exercised during development.

## Execution Notes

2026-12-19T11:54:01Z. Verified the bootstrapped stack has no versions for the three service secrets. No credential values were read.

2026-12-19T12:28:00Z. Signed policy fixtures passed under the race detector, including replay, rename and reassignment checks. AWS validated the template. The deployment tests and legacy authentication tests passed. Astra verified the identity fix and the restriction on switching populated stacks.

2026-12-19T12:36:52Z. Neon approved 7172c61f4. The full repository check and all three ARM64 Docker builds passed.

## Deviations

Drew requested Astra and Neon only after the initial implementation task failed. Review found that email reassignment could transfer a stored GitHub link. Setup therefore requires one stable, administrator-managed attribute in addition to the email Name ID.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Owed Checks

- [ ] **Live run**: After Workspace assignment, trusted metadata installation and service enablement, verify app-initiated Google sign-in, denial for an unassigned account and separate GitHub authorization. #action-item assignee:: [[docs/people/Drew Colthorp]]

## Compounding Follow-ups

Track provider configuration in stack outputs and tests.

## Status

Implementation verified offline. The manual rollout follows merge. Live sign-in requires Workspace metadata and application configuration.
