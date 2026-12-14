---
type: EffortNote
id: "EFF-2026-12-13-18-38"
aliases: ["EFF-2026-12-13-18-38"]
name: "Curate KB sources and refresh summaries during ingest"
created-at: "2026-12-13T23:38:00Z"
status: complete
summary: "Ingest includes scoped curation and immediate summary refresh. Weekly maintenance reassesses evidence across ingestions."
governing-specs: ["[[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]]"]
closed-at: "2026-12-13T23:51:29Z"
pull-requests: ["#256"]
---

# Curate KB sources and refresh summaries during ingest

## Scope

Update the native KB starter, including the inbox request and both weekly prompts. Preserve the existing schema, task schedule, audience filters and human ownership of structural decisions. Exclude the legacy starter and changes to live vaults.

## Spec Set (Frozen)

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views|SPEC-0145]] (last updated 2026-12-13)

## Stories In Scope (Frozen)

- [[docs/specs/technical/kb-abstraction-layer-and-vault-views#^SPEC-0145-US5|SPEC-0145-US5]] covers ingest and weekly maintenance.

## Spec Coverage Checklist

- [x] The main skill and shortcuts share the same references in both installed skill trees.
- [x] Both single-agent and delegated ingestion lead into scoped curation and summary verification.
- [x] Targeted packets and verified findings reach a Neighborhood, a child Area and its parent.
- [x] Scheduled tasks retain their checks and write scopes and compare evidence across sources.

## Plan

1. Route substantial sources to read-only specialists and reconcile their proposals with one writer. Retain the sequential path for small inputs. Narrow curation to new evidence and related records.
2. Track old and new assertion membership and graph hints. Refresh accepted Neighborhoods, then affected Areas from leaves to roots. Reserve weekly scoring for broader improvements.
3. Add four shortcuts and a read-only next-step reference. Verify installation, removal, quote integrity and summary citations in disposable KBs. Run the repository gates and independent review.

## Plan Approval

On 2026-12-13 the user approved this plan with "That all sounds good. Let's do it." They clarified that ingest must refresh summaries and weekly tasks should look across multiple ingestions. They authorized full send with Astra workers and Neon review. No current user was configured.

## Original Intended Delivery

A single ingest request leaves the affected knowledge current, with unresolved decisions visible.

## Actual Delivered

The KB skill directs the coordinator to curate verified claims and refresh affected summaries before reporting success. The same workflow serves the inbox and the ingest shortcut. The other shortcuts cover curation, next steps and briefs. Weekly prompts reassess patterns and propose improvements to a person.

## Execution Notes

- 2026-12-13T23:38:03Z Verified a transcript citation through a Neighborhood, an Area and its parent in a disposable KB. The parent packet contained the new child summary.
- 2026-12-13T23:40:13Z A separate short transcript run through the installed skill produced three assertions, six verified quotes and six supported findings across two Areas. The proposed reminder feature remained undecided.
- 2026-12-13T23:44:45Z Two read-only Astra workers covered lines 1–105 and 106–208 of a second interview. The coordinator preserved a disputed-invoice exception, recorded the promised report with its owner and due date, and kept reminders undecided. Nine quote hashes and four findings verified.
- 2026-12-13T23:46:00Z Reduced the startup block, routed shortcuts through the shared skill and corrected targeted packet modes. Both packet types now include the source ID for eligible claims. The domain workflow also needs summary and reference-kind metadata on the KB guide to pass ontology validation.
- 2026-12-13T23:49:24Z With the weekly check below threshold, a subsequent transcript closed the promised report with a dated resolution and updated Billing immediately. All 12 quotes and four findings verified. Ontology validation passed in the domain fixture.

## Verification

The build, make check, repository validation and frozen scope validation passed. The missing shortcut failed the install test before integration. Both installed skill trees passed validation. The graph, Area and Neighborhood suites passed 125 tests. The installed KB guide passed domain ontology validation. Fresh fixtures using the standalone add-on reported an existing unknown ReferenceDoc type on the core identity guide. The issue was independent of the ingested records.

## Review Ledger

| Round | Reviewer | Verdict | Open findings | Head |
| --- | --- | --- | --- | --- |
| 1 | Neon | Changes requested | S1 startup budget, S2 withheld text, S3 source attribution | f448e86e5 plus working changes |
| 2 | Neon | Approved | S1–S3 resolved | f448e86e5 plus revised working changes |
| 1 | Greptile | 4/5 | G1 targeted Area packets missed the four-patch rewrite threshold | e0c9c5916 |
| 3 | Neon | Approved | G1 resolved with regression coverage at three and four patches | e0c9c5916 plus the threshold fix |

## Owed Checks

None.

## Deviations

The effort creation action timed out during repository indexing. Used the same template and filename-based ID allocation. The long transcript exercised parallel extraction. The weekly checks and prompts were tested without waiting for a scheduled run.

## Closure Checklist

- [x] Required local quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Compounding Follow-ups

None.

## Status

Implementation and Neon review complete. CI and Greptile gate the merge.
