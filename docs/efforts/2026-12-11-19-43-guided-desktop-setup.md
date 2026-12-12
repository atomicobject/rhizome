---
type: EffortNote
id: "EFF-2026-12-11-19-43"
aliases: ["EFF-2026-12-11-19-43"]
name: "Guide Desktop setup and starter choices"
created-at: "2026-12-12T00:43:45Z"
status: complete
summary: "Compare search, Knowledge Base and Agentic Engineering before setup or from project Settings."
governing-specs: ["[[docs/specs/experience/desktop-repository-setup|SPEC-0118]]"]
closed-at: "2026-12-12T01:31:44Z"
pull-requests: ["#244"]
---

# Guide Desktop setup and starter choices

## Scope

Help someone who wants to understand their app choose how much process to adopt. Cover Desktop first launch, a temporary project preview, setup and both Settings tabs. Preserve the command line defaults and the existing trust and review boundaries.

## Spec Set (Frozen)

- [[docs/specs/experience/desktop-repository-setup|SPEC-0118]] (last updated 2026-12-11)

## Stories In Scope (Frozen)

- [[docs/specs/experience/desktop-repository-setup#^SPEC-0118-US1|SPEC-0118-US1]]: A person who opens an unconfigured folder in Rhizome Desktop reviews what Rhizome found, adjusts the preselected choices, and sets up the worktree with one button, then sees what was written.
- [[docs/specs/experience/desktop-repository-setup#^SPEC-0118-US3|SPEC-0118-US3]]: A person changes a set-up repository's workflow, add-ons, agents, or search provider from a Settings tab for that repository, reviews the files the change writes, and applies it in one step.

## Spec Coverage Checklist

- US1. Verify opening and previewing a project, optional guidance, the search-only file list, the combination of starters, agent choices, errors and setup in component and bridge tests and in a packaged app.
- US3. Verify the same guide edits a draft in project Settings, review and discard still work, and technical preferences and repair actions remain reachable.

## Plan

1. Replace the empty library notice with a folder action. Group technical App settings and reveal relevant errors.
2. Add a bounded read of trusted project files through the Desktop bridge. Keep an empty result recoverable. Avoid indexing or writing configuration for previews.
3. Give setup and project Settings one starter comparison. Stage choices through the existing executable reports. Add the missing distinction between shared guidance and no agent files to both reports.
4. Align the getting started guides and the setup contract. Run Go, Desktop, documentation and packaged app checks, then independent Neon review and the repository PR gates.

## Plan Approval

The user approved the revised onboarding concept and this delivery scope in chat on 2026-12-11 with “Ok   do it. Full stop. Neon for reviews”. Leave the PR open for the user to merge. Current user validation returned `missing_current_user`, so there is no person link.

## Original Intended Delivery

Let a newcomer inspect their project and start with search. Explain what maintaining a Knowledge Base and delivering a change with Agentic Engineering each require. Make those choices available later in Settings.

## Actual Delivered

Desktop now starts with one folder action. It offers local search without an account, semantic provider, agent instructions or workflow. A trusted preview shows actual notes and their links. The same guide in setup and This project compares a password reset rule as a search, a sourced claim and a change to plan and test. App settings group services and tools below everyday preferences.

## Execution Notes

- 2026-12-12T00:45:22Z | The setup report previously returned the same disabled list of named agents for both shared guidance and no agent files. A failing report test now passes for each choice on first run and after setup.
- 2026-12-12T01:01:13Z | Compared `rzm init --check --json`, `rzm init --json` and Git on four disposable fixtures. Corrected a nonexistent workflow file in search-only plans and missing ignore and generated-file records. Reviewed and created paths matched for all four choices. Disabling guidance stops updates to existing agent files and leaves them in place.
- 2026-12-12T01:01:14Z | `make check` passed. The integration suite for Desktop caught a delay that disabled successive scope edits. Fixed the timing and verified all 39 tests for setup and project Settings. The first `make desktop-check` could not find Rust. Restored the installed toolchain to PATH and used the loopback team service origin for the test build.

- 2026-12-12T01:10:30Z | Verified on an Apple silicon Mac mini. The production build opened an isolated fixture. The locked screen returned a blank capture, so a test-only native wrapper drove the built interface with the real bridge and bundled executable. Inspected rendered layouts at 1000×680 and 1280×800. The search preview linked a note to its code and test without creating project files. Search setup created three files and opened Notes.
- 2026-12-12T01:10:31Z | Chose both starters, included an ignored nested repository and kept test data indexed. All 364 paths and contents matched the equivalent terminal setup, including `.rhizome/ignore`. Opened the indexed workspace without another trust prompt. Skipped a file, then chose Index again and confirmed the resulting keep rule. Staged guidance in the same guide and discarded the proposed 68 writes.
- 2026-12-12T01:10:32Z | The local development override selected an earlier executable that omitted the shared guidance flag. Desktop now displays the uncertainty and preserves it on unrelated edits. Selecting the test build confirmed guidance was off. Moved example actions up for smaller windows and collapsed executable details when no action is needed.

- 2026-12-12T01:16:16Z | After rebasing onto 6bfae9350, the targeted init, Desktop and bridge Go tests passed. A Knowledge Base setup in the macOS test bundle created the 254 reviewed files, with no engineering workflow or agent instructions. Verified the resulting settings and both window sizes. The Mac was locked, so the visual checks used offline renders of the test WebView's DOM and built styles.
- 2026-12-12T01:31:28Z | After review fixes, `make check` passed with 2,616 web tests passing and four expected failures. `make desktop-check` passed with 266 frontend tests, 232 native passes and one ignored signed-update test. `make desktop-build` produced the macOS bundle. Used the bundled CLI to verify reports and writes for an existing project without preferences, a project using only Claude files and search with shared guidance.

## Review Ledger

- Gemini 4 Neon (Antigravity, xhigh) reviewed the branch at `c6ae7a8a5`. Reproduced four issues and one minor display problem with failing regression tests.
- `4aa6b8a33` reports disabled guidance accurately (S1), preserves named agents configured without shared files (S2), excludes ownership records from the schema summary (S3), keeps Settings sections open after Undo (S4) and immediately shows staged starters (S5). The regression tests passed. Neon rechecked all five and returned PASS with no new findings.
- Windows CI caught a directory timestamp change of less than a millisecond in the preview fixture. The test now compares the directory tree and each file's bytes, mode and modification time. It no longer relies on directory timestamps.
- `932e43d89` addressed the Windows test and Greptile's findings on partial reads, connection limits, setup recovery, ignore files and unavailable source lines. Neon passed the third round. Returning to preview now also clears the previous setup error, as Neon suggested.
- `make check`, `make desktop-check`, `make desktop-build` and validation passed after the preview fixes. Verified the bundled bridge with a named pipe, an external symlink, a nested ignore file, thirteen connections and a source line beyond the read limit. Hosted checks are tracked on the pull request.

## Deviations

None.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

First-run and configured reports need to match the files people actually review. The regression checks compare the planned and applied paths and inspect support files on disk.

## Status

Implementation, local verification and independent review complete. Leave the pull request open for the user to merge.
