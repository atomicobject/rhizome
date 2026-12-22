---
type: ExperienceSpec
id: SPEC-0117
summary: "Home says what needs a look, what to go back to, and what changed in the whole vault. Briefing shows activity and Overview shows structure for the vault and its display groups."
spec-status: active
last-updated: 2026-12-21
last-verified: 2026-11-04 # Round 7
aliases:
  - SPEC-0117
---

# All notes and display group Overview

## Summary

All notes opens on **Home**, one list with the open note beside it. It says whether anything needs a look, then lists the notes to go back to and what changed by day. A first visit opens the vault's guide. A vault can have no starter, one or several. The same Home follows the available structure in each case.

**Briefing** shows what needs attention, what is in motion and what changed. **Overview** shows the members of a scope, how they connect and what the schema covers. It summarizes groups and types so readers can explore even when there are thousands of notes.

This spec revises [[group-views-and-view-platform|SPEC-0111]], whose Briefing loses its structure blocks, extends [[unified-view-contract|SPEC-0110]] with a mount for All notes, and supersedes [[notes-workspace-shell|SPEC-0090]] US7 for the All notes page. US9 extends the type and interface Briefing in [[type-collection-views|SPEC-0112]].

## Terms

- **Scope**: the rail node above a type that the Home tab shows. All notes is the root scope; each display group, including the rail's `Other` group of ungrouped types, is a group scope.
- **Members**: for a group scope, the group's members as [[group-views-and-view-platform|SPEC-0111]] defines them; an interface member stands for its implementing types. For All notes, the members are each named display group, each type no named group lists, and untyped notes as one member. Embedded types are never members, and an interface member counts only its note-type implementors: embedded records are fragments of notes already counted. Overview filters membership by schema role itself rather than relying on the display tree, which omits embedded roots but can still nest embedded types under parents or interfaces.
- **Link**: a pair of notes or records connected in either direction by a schema relation or a plain note link, counted once per pair.
- **Relation link**: a link through a relation field whose declared target is the member at the other end, meaning its type or an interface that type implements, as in [[group-views-and-view-platform|SPEC-0111]]. If any relation field connects a pair, the pair is a relation link and does not also count as plain. Every other link is a plain link, including links through a broad field such as a `related` field typed by `Note`. Counting plain links is specific to Overview; Trace and the other SPEC-0111 views keep counting relation links only.
- **Counting**: a link between two members counts once however many relation fields connect the pair; per-field counts are reported separately and may sum to more than the pair total. An interface member's statistics come from its own profile (its lifecycle and gap fields) over its implementors' records. A record that belongs to more than one named group, through an interface, counts in each group's own figures; at All notes a collapsed group's node and summed row count each record once, and links between two groups that share a record are not drawn as a self-loop.
- **Linked share**: the fraction of a member's records with at least one link to another member of the scope. At All notes, any other type and untyped notes count.

## Goals

- Every scope above a type opens a page that shows its shape, derived from schema metadata, type profiles, and links, without per-type code.
- Overview and Briefing do not repeat each other: shape on Overview, activity on Briefing.
- All notes accounts for untyped notes, which can be most of a vault (1,478 of 2,515 notes in the vault measured below).
- The map stays readable at vault scale because its nodes are groups and types, not notes.
- Switching to any scope paints its frame at once; slow parts load in place behind their own indicators and never freeze the workspace.
- A repository can eject Overview and change it with the same public kit and APIs Rhizome's own views use.

## Non-Goals

- Changing Trace or Sections, including how Trace counts links and decides when it is offered.
- Removing the note graph from Explorer, or the neighborhood graph from the note rail.
- Suggesting types for untyped notes, or classifying them automatically.
- Editing the schema from the map.
- Adding folders as a rail level.
- Speeding up the current All notes graph; this spec removes it from All notes instead.

## User Stories

### US1 - See how a group's member types connect

- id:: ^SPEC-0117-US1
- summary:: See a group's member types as a map whose edges count the record links between them, so the group's real structure is visible at a glance.
- status:: satisfied

#### Acceptance Criteria

- The map draws one node per member, with area proportional to its record count. A member with no records is drawn hollow.
- An edge joins two members when at least one link connects their records. Its width follows the link count and its label shows the count. An edge is drawn as a relation edge when relation links are at least half its links, and as a plain edge otherwise.
- A relation field that a member declares toward another member but no record uses is drawn as a dashed hairline with no count.
- Types and untyped notes outside the group that link to its records appear as faded nodes on a ring at the map's edge, at most seven, each with its link count; the legend says how many more exist.
- Members with no links to other members sit in a labeled row along the bottom of the map, below the linked members. Each row is tall enough for its largest node and clears the legend. When no member links to another, there is no row: the members spread across the whole map.
- Hovering or focusing a node highlights its edges and shows its record count, its links to other members, and links among its own records. Hovering an edge shows its relation fields with counts and its plain-link count.
- Activating a member node opens that type. Activating an edge with relation links between two members opens the group's Trace; Trace keeps its own row choice, because it has no contract for opening on a chosen pair. Plain-only edges and edges to outside neighbors have no action.
- A Matrix toggle, always available, replaces the map with a table of the same counts: members as rows and columns, the diagonal showing links among a member's own records, and an Outside column summing links that leave the group. It is the accessible alternative to the map.
- The layout is deterministic: the same data draws the same positions on every load.

### US2 - Compare members in one table

- id:: ^SPEC-0117-US2
- summary:: Compare every member's size, progress, completeness, and connection in one dense table, which replaces Briefing's "In this group" block.
- status:: satisfied

#### Acceptance Criteria

- On a group, each member row shows record count, a lifecycle bar by stage with the active count named, gap fields with how many records leave each empty, linked share, links to other members, links outside the group, issue count, and last change. At All notes, the two link columns become one total link count.
- Gap counts use neutral styling unless a policy marks the field required, because an optional field left empty is not a problem.
- A member without a lifecycle field says so instead of drawing a bar. A member with no records reads as empty.
- Hovering a row shows the first sentence of the type's description. An interface member lists its implementing types with record counts as nested rows.
- Activating a row opens the member's type. The issue count opens Problems scoped to the member.

### US3 - See the whole vault's shape from All notes

- id:: ^SPEC-0117-US3
- summary:: Open Overview at All notes and see how groups, ungrouped types, and untyped notes connect, without a note-level graph.
- status:: satisfied

#### Acceptance Criteria

- The All notes map draws each named display group as one node, collapsed by default and marked as a group, plus one node per ungrouped type and one Untyped node. Links among a collapsed group's own records appear in its hover, not as edges.
- Activating a group node expands it in place into its member types, each using its shared type hue; the legend offers to collapse it again. Expansion is remembered and shared with the member table.
- The member table lists each named group as a row with summed counts, expanding into its types, then ungrouped types under a "No group" heading, then Untyped.
- The page header states total notes, typed share, note type count, ambiguous notes, and issue count, each once on the page. The ambiguous and issue counts open Problems.

### US4 - Understand the untyped part of the vault

- id:: ^SPEC-0117-US4
- summary:: See where untyped notes live and which types they already link to, so the user can decide what to type next.
- status:: satisfied

#### Acceptance Criteria

- At All notes, an "Untyped notes by folder" block lists top-level folders by untyped count, each with its untyped notes, their share of the folder, and the two types its untyped notes link to most.
- Activating a folder opens a project search tab filtered to that folder, through the existing search folder filter.
- A coverage line beneath names types with no records, types with records but no links, and embedded types with their record counts, which the map does not draw.
- This block appears only at All notes.

### US5 - Start the day from the All notes Briefing

- id:: ^SPEC-0117-US5
- summary:: Open the All notes Briefing to see what needs attention, what is in motion, and what changed across the whole vault.
- status:: satisfied

#### Acceptance Criteria

- All notes offers Briefing and Overview. US8 supersedes the original default of Briefing.
- The All notes Briefing opens with one sentence, then lists findings (US9, including issues on untyped and ambiguous notes), Active (records in an active lifecycle stage across all types, newest change first) and what changed across all notes, untyped notes included. Four or more notes saved in the same minute are one row that opens on all of them. The selected row explains itself on the leaf beside the list (amended 2026-12-21, [[workbench-redesign#^SPEC-0126-US18|SPEC-0126-US18]]).
- With nothing to flag, the page leads with what changed and what is active. With no notes it says so and claims nothing.
- "Most linked" and the note graph no longer appear on All notes. Explorer remains the graph's home.

### US6 - Keep the group Briefing to activity

- id:: ^SPEC-0117-US6
- summary:: See only activity on a group's Briefing, with its structure on Overview.
- status:: satisfied

#### Acceptance Criteria

- The group Briefing opens with one sentence, then lists findings (US9), Active, what changed by day and the optional checks, with the same rows as the All notes and type Briefings. It closes with the group's guide. Each record appears once among the findings, and what changed leaves out records an open list above already shows (amended 2026-12-21). "In this group", Connections, "Outside the group" and Views stay on Overview.
- The group Overview's side column shows "Declared, unused" (each member's relation fields toward other members that no record uses), "Outside the group" (the notes outside the group linking to the most of its records, without the group's guide note), and "Guide and views" (the shared guide note and the group's authored views).
- Four or more records saved in the same minute are one row, such as "12 notes saved together". Its leaf lists each one (amended 2026-12-21).
- Outside notes expand to all loaded rows without a nested scroll area. "Show N more" counts only rows it can reveal. Incomplete reads show a visible explanation and a Search all notes action.
- Composite map ring segments are at least 4px wide in both appearances. Legend labels use only the member name and a colon.
- The group default stays as [[group-views-and-view-platform|SPEC-0111]] sets it: Briefing for groups with two or more member roots, Sections for one.

### US7 - Every scope opens fast and fits its data

- id:: ^SPEC-0117-US7
- summary:: Switch to any scope and see its frame at once, with each block filling in as its data arrives, on any vault and in any data state.
- status:: satisfied

#### Acceptance Criteria

- Activating a scope paints the header, view switcher, and every block's heading at once, without waiting for any block's data.
- Each block loads from its own request and shows a localized loading indicator in space reserved for it, so blocks fill in independently without shifting the page. A page-level loading state appears only while the scope's own facts are still loading.
- A block whose request fails says what failed and offers retry, without affecting the other blocks.
- The group Briefing is one list built from one read, because its sentence and its order depend on all of it (amended 2026-12-21). It shows one loading state, and a failed read says so and offers retry.
- One implementation serves All notes and every group, including `Other`: a workspace definition and a group definition share one entry module, as the type and interface Briefings already do, because a view definition carries a single mount.
- A group whose members have no links draws the nodes and says that no member records link to each other; the Matrix stays available, since self-links and outside neighbors may remain. A one-member group shows the map with its outside neighbors and a one-row table.
- While the index is rebuilding, the page says so instead of drawing empty counts.

### US8 - Find a starting point in any vault

- id:: ^SPEC-0117-US8
- summary:: Explore the vault, find a note, resume reading and see recent changes from one shared Home.
- status:: ready

#### Acceptance Criteria

- All notes offers Home first, followed by Briefing and Overview. An explicit link, a saved choice or a vault-authored default takes precedence over the Home fallback.
- Home identifies the vault and offers search. Readers can explore folders without a schema and open a display group through its usual entry point, even when there is only one group.
- Personal pins and previously opened notes belong to the current vault. A note that only changed never appears as previously opened.
- Readers can inspect a bounded selection of recent changes and open an individual note. The page distinguishes a new or empty vault from a failed read.
- A starter needs no Home integration. A vault without a starter, a knowledge base and an engineering project all use the same view.

### US9 - Follow a finding from Briefing

- id:: ^SPEC-0117-US9
- summary:: Identify the affected notes or records and open the set behind a finding from All notes, a group or a type.
- status:: ready

#### Acceptance Criteria

- All notes names the finding and distinguishes the number of issues from the number of affected files. Opening a specific case selects its check, code and variant in Problems on the first read.
- A group lists each affected record once with its reasons. Checks regroups the findings by check. Optional checks stay separate from the finding count.
- The selected record's leaf says what is wrong, why it matters and what fixes it, each kind of finding once with every place it was found.
- A type separates blanks on records with a declared done or dropped stage from blanks on unfinished work. An inferred stage never hides a blank.
- An action that names a set opens that set even when the page previews fewer rows. Briefing distinguishes stale or unavailable validation results from a clean run.

### US10 - See the state of the vault at a glance

- id:: ^SPEC-0117-US10
- summary:: Open Home and learn in one sentence whether anything needs a look, then read a note without leaving the list.
- status:: ready

#### Acceptance Criteria

- One sentence gives the last vault check: what it found, how many notes it covered, and when. A check that is running, out of date, unfinished, failed, unreadable or never run says so. Only a complete, current check says that nothing needs fixing. A second line says how many notes changed since the reader caught up, or today.
- When the check found problems, Home lists the most widespread kinds first, at most five, and leads to the rest in Problems. When it found none, the list has no such section.
- Continue lists the guide, then pinned notes, then the notes opened last, each once. It shows six rows and expands to all of them. At most three pins show before the opened notes when space is short.
- Changed lists the newest notes by day, with each day's date once. Four or more notes whose files were saved within a minute share a row worded as saved together, because file times do not say who or what changed them. The reader's catch-up marker sits in the list where it was set.
- A vault whose files all carry one date, as after a clone, is listed by folder instead. When it has more notes than Home reads, Home lists its folders.
- The open row's note reads beside the list with its summary, key fields and text. On a page too narrow for both, it opens over the list. Home opens on the note the reader opened last, else the guide, else the first row.
- Readers can pin any listed note, choose or turn off the guide, search by name, and reach every note by type, area or folder. The page title explains what its counts cover.
- A read that fails says so in its own block with a retry, and the other blocks stay.

## Requirements

- MUST open Home on a fixed number of bounded reads: the newest 100 notes, the last eight opened notes, the top folder, and the text and fields of the open note and the guide. Folder counts, area records and problem kinds are read only when Home shows them. No read may grow with the number of rows on the page.
- MUST ship Overview as a bundled kit view in `web/bundled-views/group/` and follow its module rules: public kit and APIs only, derivations in plain TypeScript, and ejection with the other group views.
- MUST derive every block from schema metadata, type profiles, and links. It MUST NOT branch on type, field, or group names.
- MUST give every block its own loader and failure state. Overview's counts come from a public aggregate endpoint, proposed as `GET /api/v1/ontology/shape`, which accepts a `parts` selector (`members`, `links`, `folders`) so each block requests only its part; Overview loads no records and no note graph for its counts. The endpoint returns per member type: record count, lifecycle value counts, gap-field empty counts, issue count, last change, and enough to compute linked share for any scope (such as record counts by the set of types each record links to). It also returns type-pair link counts split by relation field and plain links, with untyped notes as one node, and the untyped folder rollup. It MUST respond within 200 ms on a 2,500-note vault and within one second on a 20,000-note vault with a warm index.
- MAY read capped note summaries where counts are not enough: "Outside the group" reads at most 200 neighboring notes per member through the public records query (as the current block does) and says when its list is partial; "Guide and views" reads the guide note's title and summary and the view catalog.
- MUST load the All notes Briefing without reading every note or record. Needs attention reads the validation groups API. Recent changes reads a capped, newest-first page of notes, untyped included; add a limit to the public note list if it lacks one. In motion reads only records whose lifecycle value is in an active stage, capped per type.
- MUST paint a scope's frame within 100 ms of activation, and MUST NOT run a main-thread task longer than 50 ms while switching scopes or filling blocks, measured at the 95th percentile of ten switches. The reference workload is the integration fixture vault scaled to 2,500 notes, 15 types, and about 7 links per note, in headless Chromium on an Apple M-series laptop, with a warm index, warm HTTP cache, and the view frame already loaded once; first paint is the frame's header becoming visible, and long tasks come from the Long Tasks API. The budget covers the host, the rail, and the view frame together. Work that cannot meet it runs in a worker or in bounded chunks.
- MUST add a `workspace` mount kind to [[unified-view-contract|SPEC-0110]], with `{ kind: "workspace" }` as its concrete context, so Overview and Briefing can register a workspace definition beside their `group: "*"` definitions. The change reaches the view configuration's mount kinds, catalog targets, view-context validation, view-preference canonicalization and its store, the OpenAPI contract, and the kit's types.
- MUST stop offering the built-in group navigation list as a choice once the bundled Overview is available. It remains only as the fallback [[unified-view-contract|SPEC-0110]] requires when no bundled view can load, under a label that does not collide with Overview.
- MUST remember the map/matrix toggle per scope and the expanded groups at All notes through the kit's view preferences ([[view-preferences|SPEC-0114]]).
- MUST add a kit host action, `openSearch({ folder })`, that opens a project search tab with the existing folder filter, for US4's folder action. The rail's note-list filter stays private to the rail.
- MUST give map nodes keyboard focus in descending record-count order, activation with Enter or Space, and accessible names, and keep the Matrix a complete text alternative.
- MUST use the kit's theme tokens and stay dense: hairline dividers, Inter numbers with tabular figures, no cards inside cards. Descriptive section help belongs in the heading's title and accessible description; only computed judgements such as "Review suggested" keep an info icon. Briefing and Overview share their centred column with the header and presentation tabs (about 1320px and 1520px respectively). Overview places Members across the full width below the compact map (260px tall, growing by at most 120px when a crowded map needs room for labels), uses solid relation links and dashed plain links, and legends only the link kinds drawn. Unused declared relations retain their separate dashed hairline treatment. The page MUST fit without horizontal scrolling at 1280px with the rail open, and the member table SHOULD begin above the fold at 1440 by 1000.
- SHOULD reuse the Briefing building blocks, including the existing "Outside the group" list and the views-and-guide block, instead of duplicating them.
- SHOULD keep Overview's modules under about 500 lines each, like the other group views.

## Decisions

Confirmed by the product owner on 2026-10-06:

- **All notes gets a `workspace` mount kind.** All notes renders today as a context-free standalone page, which a view cannot target, and `standalone` already means rail-listed views. Treating All notes as a reserved group would leak a fake group into the display-groups API and the rail.
- **The record-level "Outside the group" list moves from Briefing to Overview.** Which notes touch a group is shape, not activity, and the move gives Briefing the same three blocks at every level.
- **Named groups always start collapsed on the All notes map,** rather than collapsing past a type-count threshold. This keeps the map readable at any vault size and avoids redrawing a group's internal structure, which the group's own Overview already shows.

## Open Questions

None.

## Evidence

A throwaway prototype drew these pages from a snapshot of a real personal vault (2,515 notes, 13 note types, 2 embedded types, one seven-type display group), and the current page was measured in a browser against the same vault.

- Opening All notes today blocks the main thread for about 1.5 seconds, followed by three more stalls of 0.3 to 0.75 seconds. Every API response arrives in under 250 ms cold, and the page fetches them before the click. The time goes to building a graphology graph of 2,900 nodes, a synchronous ForceAtlas2 layout (`web/src/components/useSigmaGraph.ts`), and a new Sigma WebGL renderer on every visit.
- Untyped notes carry 5,096 links, more than any type. The largest type links mostly through a broad `related` field. A map that counted only relation links would show untyped notes as an island.
- All 37 validation issues sit on ambiguous notes, which count as untyped. A records-only Briefing would miss all of them.
- In the seven-type group, every record links to another member, while one declared relation and every relation of a type with no records go unused. The unused relations are the group-specific news.
- The group model behind Briefing reads at most 500 records per type and no untyped notes, so it cannot produce All notes figures; hence the aggregate endpoint.

## Dependencies and Assumptions

- Record lifecycle stages, gap fields, and summary fields come from type profiles as [[type-collection-views|SPEC-0112]] defines them.
- Display group membership comes from `GET /api/v1/display-groups`, which synthesizes `Other` and omits embedded roots; Overview still filters members by role, since embedded types can appear nested.
- The group Briefing's loader, which waits for documentation, records, and the catalog before showing anything, does not meet US7 as is. Each Briefing block gets its own loader over the queries it needs, sharing cached responses where blocks overlap.

## Verification

- Unit tests for the derivations from shape-endpoint fixtures: map nodes and edges with relation, plain, and mixed pairs, unused declared relations, outside neighbors, collapsed and expanded groups, member rows, linked share, and the folder rollup. They need no browser.
- Endpoint tests for the shape aggregate against the integration fixture vault, including interface members, embedded types, and broad fields.
- Browser checks at 1280px and 1440px on the fixture vault for All notes Overview and Briefing, a multi-type group, a one-type group, and a group with no member links. With responses delayed, check that the frame paints first and each block shows its own indicator; with one response failing, check that only that block shows the error.
- A performance check on the reference workload that switches from a group to All notes ten times and asserts the 95th-percentile frame paint is under 100 ms and no long task, in the host, rail, or frame, exceeds 50 ms.
- A dogfood pass on a real vault with a large untyped share, checking the map, table, and folder block against counts from the API.

## Documentation Plan

- Mark [[notes-workspace-shell|SPEC-0090]] US7 superseded for the All notes page, pointing here.
- Update [[group-views-and-view-platform|SPEC-0111]]'s Briefing contents and add Overview to its view list.
- Add the `workspace` mount to [[unified-view-contract|SPEC-0110]] and the custom-views reference.
- Document the shape endpoint and the note-list limit in the public API contract.
- Update `web/bundled-views/group/README.md` with the Overview modules, their data, and the moved blocks.

## Change record

2026-12-21. US10 records Home as one list with the open note beside it. It replaces the cards, the map and the reading-list panel that US8 first shipped with. US5 and US8 stay as written, and Briefing keeps its own tab.

2026-12-21. US5, US6, US7 and US9 follow the Ledger design of SPEC-0126 US13 to US18: one sentence, one list and a leaf in place of columns of blocks. The evidence each finding rests on has not changed.

2026-12-13. US9 revises how US5 and US6 present findings. The group and type requirements in SPEC-0111 and SPEC-0112 define which checks contribute. US8 retains its original scope.

2026-12-12. US8 makes Home the fallback for All notes. The group defaults and explicit Briefing and Overview links still apply.

2026-11-04: Reconciled per-type map colours, compact maps above Members, visible-link legends, centred pages, and Inter counts. Ambiguous-note counting and the outside-list read cap remain backend follow-ups; their intended contracts are unchanged. Evidence: `1f1d0c9b..d91cd828` and `DESIGN.md` in [[docs/efforts/2026-11-04-15-30-workbench-design-hill-climb|Workbench design hill-climb]], opened retroactively at closure.
