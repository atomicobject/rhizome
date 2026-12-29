---
type: EffortNote
id: "EFF-2026-12-27-17-38"
aliases: ["EFF-2026-12-27-17-38"]
name: "Protect a running desktop installation on open"
created-at: "2026-12-27T22:38:38Z"
status: complete
summary: "Keep an ordinary desktop open from stopping another installation’s runtime when their builds differ."
governing-specs: ["[[docs/specs/technical/vault-runtime-coordination|SPEC-0104]]","[[docs/specs/technical/rhizome-desktop|SPEC-0113]]"]
closed-at: "2026-12-28T00:02:46Z"
pull-requests: ["#429"]
---

# Protect a running desktop installation on open

## Scope

Protect a desktop companion from automatic replacement by a different installation. Only the build mismatch criterion of US5 changes. The CLI, explicit Restart, pin selection and attached ownership keep their existing rules.

## Spec Set (Frozen)

- [[docs/specs/technical/vault-runtime-coordination|SPEC-0104]] (last updated 2026-12-05)
- [[docs/specs/technical/rhizome-desktop|SPEC-0113]] (last updated 2026-12-13)

## Stories In Scope (Frozen)

- [[docs/specs/technical/vault-runtime-coordination#^SPEC-0104-US5|SPEC-0104-US5]]: A user or agent can see which runtime serves a vault, what it is doing, stop it, and trust that headless runtimes go away on their own.

## Spec Coverage Checklist

- Exercise two desktop installations against one temporary vault. Check both the protected run and the requested takeover.

## Plan

The first mismatched build can reach shutdown before Ensure checks the executable. Check the owner on the same verified manifest used for shutdown. Desktop knows which installations can cooperate. Keep that decision out of CLI callers.

Use the real desktop bridge with two synthetic installations, then run focused runtime and desktop tests. Check that the original run survives and that Restart still replaces it. Update the runtime contract and desktop guidance.

## Plan Approval

Drew authorized this work on December 27, 2026. “Have those go threads you have or will spin off do a full send”

## Original Intended Delivery

Opening the worktree leaves a competing installation running and tells the user how to switch safely.

## Actual Delivered

An ordinary Open now checks the installation that owns the verified runtime before it requests shutdown. A conflict leaves the running app connected. To switch, the user can finish work, choose **Restart Rhizome** in the second app's repository menu, then choose **Try again**. A matching build still attaches.

The check uses the selected companion's installation root, or the invoking bridge's root for a standalone global selection. A portable update can change the executable path within one root. A standalone CLI owner has no desktop identity to compare.

## Execution Notes

- 2026-12-27T22:38:38Z On `7545a31db`, the second bridge opened with restart disabled. The PID changed, the run ID changed and the first UI event stream closed. The idle hold does not veto a shutdown request.

- 2026-12-27T23:21:00Z The new integration test failed against the original binary. The first fix protected bundled selections but a global override still disconnected the UI stream.
- 2026-12-27T23:46:00Z With a fresh binary, both cases preserved the original run. Restart switched builds and a subsequent Open reused the new run. All nine desktop cases passed with `go test -mod=vendor -count=1 -parallel=1 -tags 'fts5 integration' -run '^TestDesktop' -v ./tests/integration/runtime` and the prebuilt binary. The focused runtime tests passed. A pin assertion also ran on a later worktree selection. Moved the assertion to the pin call.

- 2026-12-28T00:02:46Z Focused desktop tests passed after scoping the assertion. The runtime and desktop checks used `go test -mod=vendor -p=1 -count=1 -parallel=1 -tags fts5 -run '^Test(Ensure|CanceledReplacement|Open|Bundled|ExactBundled|ExternalAttaches|RuntimeFailure|.*(Companion|Competing|OtherApp|DesktopBuild))' ./pkg/app/runtime ./pkg/app/desktop`. The rerun selected the desktop cases only. The two specs and effort passed ontology and frozen scope validation in a temporary fixture.
- 2026-12-29T03:02:39Z Rebased onto `main` (`3236ebe42`), resolved the test-helper conflict in `pkg/app/desktop/bundled_pin_test.go`, and re-verified `pkg/app/desktop`, `pkg/app/runtime`, and `TestDesktop` integration tests in an isolated environment.

## Review Ledger

| Round | Reviewer | Result | Changes |
| --- | --- | --- | --- |
| 1 | Opus 5.6 High | Changes requested | S1 added the final retry step. S2 protected global overrides. S3 retained the requested pin behavior. S4 restored the desktop stop constraint. |
| 2 | Opus 5.6 High | Approved | No open findings on the revised patch against `7545a31db`. |
| greptile 1 | Greptile | 4/5 (1 P1) | Added conflict and recovery steps (**Restart Rhizome**, then **Try again**) to `desktop/README.md`. |
| greptile 2 | Greptile | 5/5 | Verified on `c77074e` with no unresolved comments after clarifying two runtime API comments. |

## Deviations

Local verification used synthetic fixtures, temporary homes and the bridge only. Full repository checks and a packaged desktop run were outside the isolated test scope.

The work began as a local investigation. The reproduction exposed an exception to the build replacement contract, so the change has an effort.

## Closure Checklist

- [x] Focused checks pass within the isolated test scope.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

Keep both ordinary Open and requested Restart in the same test. Changing an executable in Settings forces a restart through the existing presence loop and remains outside this change.

## Status

Complete on the branch. The pull request tracks CI and Greptile.
