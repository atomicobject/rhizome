---
type: EffortNote
id: "EFF-2026-12-13-11-17"
aliases: ["EFF-2026-12-13-11-17"]
name: "Follow findings, decisions and story evidence across views"
created-at: "2026-12-13T16:17:22Z"
status: complete
summary: "Open the records behind a Briefing, trace a KB decision and compare a story with its effort report."
governing-specs: ["[[docs/specs/experience/scope-overview|SPEC-0117]]","[[docs/specs/technical/group-views-and-view-platform|SPEC-0111]]","[[docs/specs/technical/type-collection-views|SPEC-0112]]","[[docs/specs/technical/custom-view-apps|SPEC-0105]]","[[docs/specs/experience/validation-experience|SPEC-0100]]","[[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]]","[[docs/specs/experience/agentic-engineering-delivery|SPEC-0143]]"]
closed-at: "2026-12-13T16:18:58Z"
---

# Follow findings, decisions and story evidence across views

## Scope

This retrospective companion to [[docs/efforts/2026-12-12-09-31-shared-vault-home|EFF-2026-12-12-09-31]] covers the work beyond All notes Home. It began on December 12 with the Briefing link into Problems, before it had its own effort. The scope includes the shared host, metadata diagnostic and two starter workflows. It excludes the legacy `ao-kb` starter, the proposed Atlas and Boards views and automatic settlement.

## Spec Set (Frozen)

- [[docs/specs/experience/scope-overview|SPEC-0117]] (last updated 2026-12-13)
- [[docs/specs/technical/group-views-and-view-platform|SPEC-0111]] (last updated 2026-12-13)
- [[docs/specs/technical/type-collection-views|SPEC-0112]] (last updated 2026-12-13)
- [[docs/specs/technical/custom-view-apps|SPEC-0105]] (last updated 2026-12-13)
- [[docs/specs/experience/validation-experience|SPEC-0100]] (last updated 2026-12-13)
- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry|SPEC-0144]] (last updated 2026-12-13)
- [[docs/specs/experience/agentic-engineering-delivery|SPEC-0143]] (last updated 2026-12-13)

## Stories In Scope (Frozen)

- [[docs/specs/experience/scope-overview#^SPEC-0117-US9|SPEC-0117-US9]]: Identify the affected notes or records and open the set behind a finding from All notes, a group or a type.
- [[docs/specs/technical/custom-view-apps#^SPEC-0105-US6|SPEC-0105-US6]]: Use the host header, inspect a temporary selection in Table and return to the same place in a framed view.
- [[docs/specs/experience/validation-experience#^SPEC-0100-US7|SPEC-0100-US7]]: See why a note lost its indexed properties and where to correct the source.
- [[docs/specs/technical/ao-kb-native-modeling-and-inquiry#^SPEC-0144-US6|SPEC-0144-US6]]: Find a decision from Home or the topic directory, compare it with the position it replaced and trace the cited passages.
- [[docs/specs/experience/agentic-engineering-delivery#^SPEC-0143-US12|SPEC-0143-US12]]: Carry the selected Drift set into Settle, compare sources by story ID and read the effort evidence beside the criteria.

## Spec Coverage Checklist

- [x] Follow findings into Problems and Table from the three Briefings, including the group and type requirements in SPEC-0111 and SPEC-0112.
- [x] Keep header actions, temporary filters and navigation state with the view that owns them.
- [x] Surface unreadable metadata even when the note loses its type.
- [x] Follow a KB decision to its prior position and sources.
- [x] Review the selected stories against effort reports without writing from a view.

## Plan

Reconstructed at closure from Drew's approved designs and the implementation. Keep navigation and pane preferences in the host. Derive findings in the bundled views and report metadata failures at indexing time. Keep decision and story review in their respective starters. Compare the result with the designs, exercise the links and selections in tests, and try the installed build on separate vaults.

## Original Intended Delivery

A reader should be able to tell what a finding, decision or story count means and open the evidence behind it.

## Actual Delivered

- **SPEC-0117-US9, SPEC-0111 and SPEC-0112.** All notes names and counts findings. Problems opens on the chosen check, code and variant. Group Briefing lists each affected record once and offers Checks. Type Briefing separates blanks on explicitly finished or dropped records and opens the selected records in Table.
- **SPEC-0105-US6.** Framed views can supply a subtitle, actions and a tab-row switch. A framed record opens with Info closed by default and remembers the reader's choice separately. Table accepts a temporary list of paths. Back and Forward restore scroll within a frame.
- **SPEC-0100-US7.** Ontology validation reports `note_metadata_invalid` on the note with the field and line when available. Materialization version 32 refreshes existing indexes. The issue remains visible when the note has no type.
- **SPEC-0144-US6.** The standalone KB pairs Home's decision check with project risks. Readers can inspect topics in the directory and use Answer, Compare and Trace to follow a replacement chain, compare recorded positions and inspect cited passages.
- **SPEC-0135 R5 amendment.** Home's topic search and the topic directory read decision chains by scope instead of the whole KB. `fca51e11c` records both scope reads under R5 of [[docs/specs/experience/ao-kb-knowledge-site|SPEC-0135]].
- **SPEC-0143-US12.** Delivery Home pairs owed checks with Story review. Drift carries its exact selection into Settle. Compare sources matches story IDs in both directions. Criteria separates evidence from unread reports. A preview leaves the files alone.

## Execution Notes

- 2026-12-13T16:17:45Z. Opened this effort retroactively. The first host hand-off landed on the branch in `007aa1c1e` on December 12. The starter and Briefing implementations followed on December 13. The original effort froze only SPEC-0117-US8.
- 2026-12-13T16:17:45Z. Compared the stories with the branch through `19746eda8`. The integration team reports web unit and end-to-end suites, Go tests and an installed Rhizome Dev trial against separate vaults. This evidence covers that build. Later integration fixes need their own checks.
- 2026-12-13T16:17:45Z. Verified test coverage in the three Briefing suites, `CustomViewFrame.test.tsx`, `shellPanes.test.ts`, `metadata_issue_test.go`, `views-decision-directory.test.mjs` and the Delivery browser suite. They cover exact sets, pane preferences, malformed YAML, replacement chains, refused previews and unread reports.
- 2026-12-13T16:18:39Z. `./scripts/rzm agent validate frozen-scope-drift --max-issues 1000` found no drift while both efforts were open. `./scripts/rzm validate` found no broken links or identifier problems. Its one finding also appeared before this closure pass. The completed December 4 effort EFF-2026-12-04-21-50 has an unreadable summary on line 7. Historical repair is outside this pass.
- 2026-12-13T16:18:39Z. `go test -tags repo_content -count=1 ./tests/` failed only in `TestRepositoryGeneratedAgentGuidanceIsCurrent`. At `19746eda8` the Claude kit API reference trails the template and the Agents copy differs from its recorded fingerprint. The integration lead needs to refresh generated guidance and rerun the suite. `go test -tags 'fts5 repo_content' -count=1 -skip '^TestRepositoryGeneratedAgentGuidanceIsCurrent$' ./tests/` passed.

## Review Ledger

- Astra independently reviewed the Opus implementation against the approved designs. Side-by-side comparisons stayed local.
- Astra re-reviewed the fixes. The branch includes corrections for omitted records in Briefing, comparisons that lost filters or treated distinct passages as identical, and story reviews that lost their selection or misrepresented unread reports.

## Deviations

Drew approved the design direction. The added workflows went beyond the Home plan. This record describes the implemented slice at closure. No separate advance approval of this retrospective plan is recorded. The reported Astra rounds do not establish a Sol or Greptile verdict for the combined branch.

## Closure Checklist

- [ ] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

Carried forward on 2026-12-13: The integration lead requested closure before merge while fixes continue. Under the release policy, the lead must verify the combined branch and resolve the recorded gate failures before merge.

## Owed Checks

- [ ] **Click-through**: In Rhizome Dev, open a Briefing case in Problems, inspect a type selection in Table and go Back. Confirm that the rows match the count and the view returns to the right place. #action-item
  assignee:: [[Drew Colthorp]]
- [ ] **Click-through**: In a trial KB, use Home and the topic directory to find a decision. Follow Answer, Compare and Trace to the cited passages and check the header layout. #action-item
  assignee:: [[Drew Colthorp]]
- [ ] **Click-through**: In Delivery, follow a Drift cell into Settle, compare sources and inspect Criteria. Leave a story unchanged and check the preview without applying it. #action-item
  assignee:: [[Drew Colthorp]]

## Follow-ups

- Revisit where the KB Assertions title row sits in the host header.
- Verify isolation in a multi-product KB with overlapping topic and decision names. The trial did not establish it.
- Scroll restoration is per frame. Check navigation across pages sharing a frame before promising separate positions for each page.

## Compounding Follow-ups

Keep fixtures where a preview omits rows, a filter excludes a comparison partner or a report fails to load. In each case, test the records the action opens as well as the count it displays.

## Status

Implemented on the branch. The integration lead owns combined verification before merge. Drew's walkthroughs remain open.
