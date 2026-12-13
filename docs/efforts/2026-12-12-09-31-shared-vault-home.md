---
type: EffortNote
id: "EFF-2026-12-12-09-31"
aliases: ["EFF-2026-12-12-09-31"]
name: "A shared Home for All notes"
created-at: "2026-12-12T14:31:51Z"
status: complete
summary: "Give readers one starting point to explore a vault, continue reading and inspect recent changes in Rhizome Dev."
governing-specs: ["[[docs/specs/experience/scope-overview|SPEC-0117]]"]
closed-at: "2026-12-13T16:18:39Z"
---

# A shared Home for All notes

## Scope

All notes gives new readers a starting point in any vault. Returning readers can pick up where they left off. Keep each existing group and starter in charge of its own landing page.

## Spec Set (Frozen)

- [[docs/specs/experience/scope-overview|SPEC-0117]] (last updated 2026-12-12)

## Stories In Scope (Frozen)

- [[docs/specs/experience/scope-overview#^SPEC-0117-US8|SPEC-0117-US8]]: Explore the vault, find a note, resume reading and see recent changes from one shared Home.

## Spec Coverage Checklist

- [x] Home is the workspace fallback. Direct links, saved choices and authored defaults still take precedence.
- [x] A reader can open groups, folders and notes using the same navigation as the rail.
- [x] Readers can pick an introduction, pin notes, resume previously opened notes and inspect recent changes.
- [x] Check empty, root-only, folder-based and starter vaults.

## Plan

Keep Home native so a group opens with its own defaults. Use the existing workspace choice catalog, root tree, folder totals, type summaries and a bounded page of recent changes. Filter finder history to actual opens. Store personal pins in per-vault view preferences. Verify on desktop-sized WebKit pages and install Rhizome Dev for a local trial.

## Plan Approval

Drew asked to build the shared Home and force-install Rhizome Dev for testing across vaults.

## Original Intended Delivery

One All notes Home with search, orientation and a way back to recent work. Keep Briefing and Overview available.

## Actual Delivered

**SPEC-0117-US8.** All notes falls back to Home after explicit links, saved choices and authored defaults. Readers can start from the guide, search or inspect an area or folder in the vault map. The list offers another way to browse. Groups open their own landing pages. A root folder includes notes outside subfolders. Plain Markdown vaults use a read-only reader without a schema.

Continue reading includes actual opens. The editable reading list keeps pins per vault. Recently changed groups updates for catch-up. Only the reader moves the personal marker, and a failed refresh never marks unseen changes read.

## Execution Notes

- 2026-12-12T14:15:22Z. Confirmed all three selected checkouts pointed to the development binary from the main checkout.
- 2026-12-12T14:23:37Z. WebKit checks on local copies exposed an empty root search and a missing reader for plain notes. Verified root browsing, note reading and personal pins after fixing both.
- 2026-12-12T14:31:08Z. Confirmed a delayed summary on reload and a delayed history write on return both work.
- 2026-12-12T14:37:25Z. Installed Rhizome Dev and confirmed the selected checkouts used it. Verified Home in WebKit against each running vault and updated the local launcher to the published release.
- 2026-12-12T14:45:30Z. Drew requested separate trial copies for workspace, group and type Briefing, Knowledge Base and Agentic Engineering. The trial views live in those copies. The host now accepts a check, code and variant from a view so Problems opens on the exact group.
- 2026-12-12T14:50:47Z. Verified the frame boundary, route round-trip and first diagnostic read. Checked that a note opened during the initial history request appears immediately.
- 2026-12-13T16:17:45Z. Checked the branch through `19746eda8` against US8. `WorkspaceHome.test.tsx` covers the map inspector, root and empty vaults, delayed history, personal pins and the read marker during a failed refresh. The integration team reports web unit and browser tests and verified the installed Rhizome Dev build on separate trial vaults. Drew's own walkthrough remains open.
- 2026-12-13T16:17:45Z. Recorded the additional workflows in [[docs/efforts/2026-12-13-11-17-view-review-workflows|EFF-2026-12-13-11-17]]. Those changes began with the Briefing hand-off in `007aa1c1e`.
- 2026-12-13T16:18:39Z. `./scripts/rzm agent validate frozen-scope-drift --max-issues 1000` found no drift while both efforts were open. See the companion effort for the content and validation results on this branch.

## Review Ledger

- sol-loop. The first review identified the two timing issues. The pane now waits for schema discovery and Home refreshes when an open is recorded.
- The second review verified the schema fix and found a pending first history read could still win. The regression test failed before the fix. Cancel the stale read before invalidating history.
- Astra independently reviewed the Opus implementation against the approved designs and rechecked fixes. The changes in `730ffd261` protect the catch-up marker, resolve question links and keep pins and the inspector accessible. Side-by-side comparisons remain local.

## Deviations

The trial includes a read-only Markdown fallback because a new vault may have no schema. The normal structured reader still handles typed vaults.

2026-12-13 (frozen-scope-drift acknowledged for SPEC-0117). The new US9 covers Briefing and revises the presentation in US5 and US6. The frozen Home story US8 and its criteria are unchanged.

## Closure Checklist

- [ ] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

Carried forward on 2026-12-13: The integration lead requested closure before merge while fixes continue. Under the release policy, the lead must verify the combined branch and resolve the recorded gate failures before merge.

## Owed Checks

- [ ] **Click-through**: In Rhizome Dev, open All notes in a plain vault and a starter vault. Inspect the map, pin and reopen a note, then move the Recently changed marker and return to confirm what remains unread. #action-item
  assignee:: [[Drew Colthorp]]

## Follow-ups

- Define a vault display name for the Home title. Home currently uses the name the host supplies.
- Support opening a note at a heading in the reader for vaults without a schema. Today the reader opens the note.

## Compounding Follow-ups

Keep the regression case for a vault with no schema. A typed fixture containing untyped notes still has a working GraphQL schema and misses this case.

## Status

Home is implemented on the branch. Drew's click-through remains an owed check. The integration lead owns verification of the combined branch before merge.
