---
type: EffortNote
id: "EFF-2026-12-21-17-07"
aliases: ["EFF-2026-12-21-17-07"]
name: "Ledger views redesign"
created-at: "2026-12-21T22:07:26Z"
status: complete
closed-at: "2026-12-22T06:16:41Z"
pull-requests: ["#304"]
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

- [x] US13 record beside its list: foundation F1, then every view lane. Evidence: captures at 1920, 1440, 1100, and 390 in both appearances, and the timing with several thousand rows.
- [x] US14 keyboard: F1 selection hook and list, then every view lane. Evidence: unit tests and E2E.
- [x] US15 same parts for custom views: F1 exports and reference docs, then the starter lanes. Evidence: starters import the kit parts; the reference examples compile.
- [x] US16 one header line: F2. Evidence: header E2E at four widths.
- [x] US17 sidebar panel: F3 and the starter lanes. Evidence: captures open and collapsed.
- [x] US18 answer first: F1 answer and empty parts, then the briefing and review lanes. Evidence: captures with work, with nothing to do, and with a failed read.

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

- Every page that lists records, built in or from a starter, shows the list on a faint sheet with the open record beside it. That covers All notes and group pages, type tables, cards, and boards, note pages, Problems, Changes, Search, Tasks, chats, Ontology, Explorer, GraphQL, Agentic Engineering, Compounding, Action Items, Uncovered Requirements, both knowledge base starters, and the cloud reader.
- One set of parts draws all of them: `web/src/components/ledger/` with one stylesheet, exported from `@rhizome/kit`, with an example of each part in the `rhizome` skill.
- Every page has one 50px header line, and the sidebar panel is a light card that holds work in hand.
- Briefing and review pages open on one sentence with the verdict. A page states a clean, complete, or negative result only from reads that succeeded and covered everything.
- J answers in about 71 ms with 5,000 rows mounted, and in about 22 ms with 1,000. Very long lists use more browser memory than before (212 to 304 MB against 131 to 188 MB).

## Execution Notes

- 2026-12-21T22:07:26Z: Effort opened. SPEC-0126 gained US13 to US18 and amendments to US3, US6, and US7. Foundation lanes F1, F2, and F3 started from `4807c6ab3`.
- 2026-12-21T23:00:38Z: F1 is ready to merge. The tokens, the Ledger parts in `web/src/components/ledger/`, the kit exports, the `DESIGN.md` rules, and the reference page `references/custom-views/ledger.md` of the `rhizome` skill are committed. With 5,000 rows mounted, J answers in about 71 ms, and in about 22 ms with 1,000. The web unit tests, all browser suites including Agentic Engineering, KB, and AO KB, and the desktop check pass on its branch.
- 2026-12-21T23:00:38Z: Two decisions made in F1. A finished status is a quiet check instead of a green dot, so the common state takes no colour. `RecordPage` always shows its whole title, in the note face, and takes `sentence` for a title that is not a name.

- 2026-12-22T01:30:00Z: F2 and F3 merged, then the view lanes: Home, briefings, Overview with Trace and Sections, Problems with Changes and Search, Agentic Engineering, the host screens (Tasks, chats, Ontology, Explorer, GraphQL), Compounding with the small starters, and note pages. The collection lane and the knowledge base lane are still running.
- Integration fixes: the header line measured itself during a 0.01 ms transition under reduced motion and hid the title, so transitions now end at once. Agentic Engineering used fixed type colours, so a spec's dot differed from its tab; it now asks the app for them. Two lanes each wrote a `HeaderTabs`, and one remains.
- 2026-12-22T02:15:00Z: Collections merged. Tables, cards, and boards share the Ledger, and a keypress in a long list takes about a third of the time it did. Integration fixes: a compact card had dropped the due date and the people its view names, and board columns ignored the enum's `@view(order:)`.
- Open from that lane: a very long list holds more browser memory than before (212 to 304 MB against 131 to 188 MB).
- 2026-12-22T04:30:00Z: The cloud reader and both knowledge base starters merged, so every lane is in. The cloud reader borrowed parts the redesign removed; its build and browser tests run in CI's Agentic Eng & Cloud job.
- 2026-12-22T06:16:41Z: Three review rounds finished. Most findings were one theme: a page that sounded certain after a background read failed. At `4e16d5ea4` lint, type checks, web unit tests, Go tests for the touched packages, starter tests, and all nine browser suites pass.

## Deviations

- Every built-in screen is in scope, not only those the first plan named, after Drew asked on 2026-12-21 to cover the specialized views for note types and the All notes screen.
- The groups on All notes Home and Overview start open. This replaces the 2026-10-06 choice to start them closed.
- Status mark colours stay on tokens, but which hue a type gets changed: types that hold notes take the distinct hues first.
- US13: a phone Board scrolls its columns sideways inside the page; the page itself does not. A wide Board opens no record until a card is chosen.
- US14: ⌘Enter opens a note beside the page. A row that leads to another view, such as a Compounding proposal, opens it in the same tab, because a view cannot yet open a view beside itself.
- The knowledge base starters lost their pager, hover highlighting, ⌘F into search, and the passage-hash caveat. Comparing two claims is one page.
- Review ran one GPT-6.2 Sol reviewer for each separate area, at most three rounds each, because the diff is too large for one. The fixes made after the third round were tested but not reviewed again by Sol.

## Closure Checklist

- [x] Required quality gates pass.
- [x] Alignment and actual outcomes are verified.
- [x] Specs and documentation are reconciled.
- [x] Follow-ups are triaged.

## Owed Checks

- [ ] **Click-through**: Walk Home, a group, a type's table and board, a note, Problems, Agentic Engineering, Compounding, and the sidebar panel in Rhizome Desktop, in light and dark. #action-item assignee:: [[docs/people/Drew Colthorp]]
- [ ] **Click-through**: Open Home, a type's table, and a note on a real phone. #action-item assignee:: [[docs/people/Drew Colthorp]]
- [ ] **Install**: Run `make desktop-install-dev` from the primary checkout after the merge and check that the installed app shows the new views. #action-item assignee:: [[docs/people/Drew Colthorp]]
- [ ] **Decision**: Decide whether the All notes Briefing tab merges into Home, with its active-work list moving there. Recommended: yes. It changes SPEC-0117. #action-item assignee:: [[docs/people/Drew Colthorp]]
- [ ] **Decision**: Decide whether people may tick items in a closed effort. SPEC-0051 forbids it. Recommended: allow it for owed checks. #action-item assignee:: [[docs/people/Drew Colthorp]]

## Compounding Follow-ups

Found on the way and left for later work:

- Closing a page while a checkbox saves can leave a `.backup` file beside the note, and validation then stops on it.
- Sorting by an enum follows value names, not the order `@view(order:)` gives.
- Editing one field of an HTML note rewrites its whole metadata block.
- "Done on" dates use UTC.
- A custom view cannot open another view beside itself.
- On phones the Explorer graph is cramped, and at 320px the cloud graph's find box overlaps its zoom buttons.

## Status

Complete. The owed checks above are Drew's.
