---
type: EffortNote
id: "EFF-2026-12-21-17-07"
aliases: ["EFF-2026-12-21-17-07"]
name: "Ledger views redesign"
created-at: "2026-12-21T22:07:26Z"
status: active
plan-approved-by: "[[Drew Colthorp]]"
summary: "Rebuild every built-in and starter view on one list and record system, one header line, and a sidebar panel that holds work."
governing-specs: ["[[docs/specs/experience/workbench-redesign|SPEC-0126]]"]
---

# Ledger views redesign

## Scope

Every page that lists or opens records gets one design, called the Ledger: a faint sheet for the list, a white leaf for the open record, one header line, and a small light panel under the navigation. It covers the collection table, board, and cards, the bundled views, All notes Home, the note pages, the other host screens, and the starters that ship views.

Out of scope: chat, the Desktop setup window, note typography, new data or new reads, and content in any vault.

## Spec Set (Frozen)

- [[docs/specs/experience/workbench-redesign|SPEC-0126]] (last updated 2026-12-21)

## Stories In Scope (Frozen)

- [[docs/specs/experience/workbench-redesign#^SPEC-0126-US13|SPEC-0126-US13]]: Scan a list on a faint sheet and read the selected record on the white leaf that opens out of its row.
- [[docs/specs/experience/workbench-redesign#^SPEC-0126-US14|SPEC-0126-US14]]: Move with J and K or the arrows, open with Enter, act with the keys shown at the foot of the record, and go back with Escape.
- [[docs/specs/experience/workbench-redesign#^SPEC-0126-US15|SPEC-0126-US15]]: Write a custom view with the list, band, row, leaf, mark, and panel parts that Rhizome's own pages use.
- [[docs/specs/experience/workbench-redesign#^SPEC-0126-US16|SPEC-0126-US16]]: See the title, tabs, and tools on one 50px line on every page, built in or custom.
- [[docs/specs/experience/workbench-redesign#^SPEC-0126-US17|SPEC-0126-US17]]: See what is in hand and what the open record connects to in a small light panel under the navigation.
- [[docs/specs/experience/workbench-redesign#^SPEC-0126-US18|SPEC-0126-US18]]: Open a briefing or review page and read one sentence with the verdict, then recorded content, even when nothing needs me.

## Spec Coverage Checklist

- [ ] US13 record beside its list: foundation F1, then every view lane. Evidence: captures at 1920, 1440, 1100, and 390 in both appearances, and the timing with several thousand rows.
- [ ] US14 keyboard: F1 selection hook and list, then every view lane. Evidence: unit tests and E2E.
- [ ] US15 same parts for custom views: F1 exports and reference docs, then the starter lanes. Evidence: starters import the kit parts; the reference examples compile.
- [ ] US16 one header line: F2. Evidence: header E2E at four widths.
- [ ] US17 sidebar panel: F3 and the starter lanes. Evidence: captures open and collapsed.
- [ ] US18 answer first: F1 answer and empty parts, then the briefing and review lanes. Evidence: captures with work, with nothing to do, and with a failed read.

## Plan

### Current gaps

Each view draws its own rows, headings, and record pane. Page descriptions, repeated actions, and three header rows push records down the page. The right pane that shows a record sits far from its row, and the table, board, bundled views, and starters disagree about marks and spacing.

### Approach

- Shared list, band, row, leaf, mark, answer, empty, and panel parts live in `web/src/components/ledger/`, with one stylesheet, `web/src/ledger.css`. The kit re-exports them, so a custom view and the host draw the same thing.
- New colour roles are tokens in `web/src/tokens.css`. No component names a colour.
- Each lane deletes the components and CSS it replaces, and keeps every capability reachable.
- Lanes work in separate worktrees with separate file ownership. A change in another lane's file is its own commit, prefixed `shared:`.

### Batches

| Batch | Lanes | Exit evidence |
| --- | --- | --- |
| 1. Foundation | F1 tokens, shared parts, kit, docs. F2 header and shell. F3 sidebar rail and panel. | Each lane's focused checks; captures beside the comps |
| 2. Views, in parallel | Collection table, board, and cards with the record leaf. Bundled briefings. Bundled overview, trace, and sections. Agentic Engineering starter. Notes, All notes Home, and the HTML note. Other host screens. Knowledge base, AO knowledge base, and compounding starters. | Each lane's focused checks, E2E for its screens, captures beside the comps |
| 3. Integration | Merge the lanes, remove what nothing uses, reconcile `DESIGN.md` | Full web, Go, content, and desktop checks |
| 4. Captures | Every page in light and dark at 1920, 1440, 1100, and 390 | Every capture opened and compared |
| 5. Review and delivery | Independent review, fixes, closure on the branch, one pull request | Drew merges it |

## Plan Approval

On 2026-12-21 Drew approved this direction and the three `DESIGN.md` changes (tinted sheet, title and tabs on one line, Merriweather for bands that are notes) in chat with "go", after seeing comps and the plan: shared pieces first, then parallel lanes, then one PR he merges.

## Original Intended Delivery

Drew asked for Rhizome's views to be great, not merely consistent, across the built-in views, the starters, and the sidebar panel. One pull request delivers all of it.

## Actual Delivered

Pending.

## Execution Notes

- 2026-12-21T22:07:26Z: Effort opened. SPEC-0126 gained US13 to US18 and amendments to US3, US6, and US7. Foundation lanes F1, F2, and F3 started from `4807c6ab3`.
- 2026-12-21T23:00:38Z: F1 is ready to merge. The tokens, the Ledger parts in `web/src/components/ledger/`, the kit exports, the `DESIGN.md` rules, and the reference page `references/custom-views/ledger.md` of the `rhizome` skill are committed. With 5,000 rows mounted, J answers in about 71 ms, and in about 22 ms with 1,000. The web unit tests, all browser suites including Agentic Engineering, KB, and AO KB, and the desktop check pass on its branch.
- 2026-12-21T23:00:38Z: Two decisions made in F1. A finished status is a quiet check instead of a green dot, so the common state takes no colour. `RecordPage` always shows its whole title, in the note face, and takes `sentence` for a title that is not a name.

- 2026-12-22T01:30:00Z: F2 and F3 merged, then the view lanes: Home, briefings, Overview with Trace and Sections, Problems with Changes and Search, Agentic Engineering, the host screens (Tasks, chats, Ontology, Explorer, GraphQL), Compounding with the small starters, and note pages. The collection lane and the knowledge base lane are still running.
- Integration fixes: the header line measured itself during a 0.01 ms transition under reduced motion and hid the title, so transitions now end at once. Agentic Engineering used fixed type colours, so a spec's dot differed from its tab; it now asks the app for them. Two lanes each wrote a `HeaderTabs`, and one remains.
- 2026-12-22T02:15:00Z: Collections merged. Tables, cards, and boards share the Ledger, and a keypress in a long list takes about a third of the time it did. Integration fixes: a compact card had dropped the due date and the people its view names, and board columns ignored the enum's `@view(order:)`.
- Open from that lane: a very long list holds more browser memory than before (212 to 304 MB against 131 to 188 MB).
- 2026-12-22T04:30:00Z: The cloud reader and both knowledge base starters merged, so every lane is in. The cloud reader borrowed parts the redesign removed; its build and browser tests run in CI's Agentic Eng & Cloud job.

## Deviations

- Every built-in screen is in scope, not only those the first plan named, after Drew asked on 2026-12-21 to cover the specialized views for note types and the All notes screen.
- The groups on All notes Home and Overview start open. This replaces the 2026-10-06 choice to start them closed.
- Status mark colours stay on tokens, but which hue a type gets changed: types that hold notes take the distinct hues first.

## Closure Checklist

- [ ] Required quality gates pass.
- [ ] Alignment and actual outcomes are verified.
- [ ] Specs and documentation are reconciled.
- [ ] Follow-ups are triaged.

## Compounding Follow-ups

None so far.

## Status

Active. Every lane is merged. Integration checks and review remain.
