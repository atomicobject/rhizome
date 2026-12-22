# Scope, group, and type views

All notes opens on the native Home (`builtin:home`) unless a saved or authored choice takes precedence. It also offers the bundled Briefing and Overview. Groups add Trace and Sections where applicable. Type and interface collections list Briefing first.

These bundled views use the public kit, APIs and file rules available to custom views in `.rhizome/views/`.

| View                                                                                                                | Definition                | Entry                    |
| ------------------------------------------------------------------------------------------------------------------- | ------------------------- | ------------------------ |
| Overview (`group: "*"`): every type the group holds, with a map of how they link over the open one                  | `overview.yaml`           | `overview.tsx`           |
| All notes Overview (`workspace`): the same page for the whole vault, untyped notes included                         | `workspace-overview.yaml` | `overview.tsx`           |
| All notes Briefing (`workspace`): validation findings named and counted, work in motion, and recent notes           | `workspace-briefing.yaml` | `workspace-briefing.tsx` |
| Briefing: the group's findings by record (or by check), active work, optional checks, and recent changes            | `briefing.yaml`           | `briefing.tsx`           |
| Trace: records of one member type as rows, what they link with as columns, and the open record beside them          | `trace.yaml`              | `trace.tsx`              |
| Sections: every member type's records in one table, and the open record beside them                                 | `sections.yaml`           | `sections.tsx`           |
| Type Briefing (`type: "*"`): findings, unfinished work split by stage, stages, flagged values, and how records link | `type-briefing.yaml`      | `type-briefing.tsx`      |
| Interface Briefing (`interface: "*"`): the same page for an interface's implementing records                        | `interface-briefing.yaml` | `type-briefing.tsx`      |

## Customizing them

`rzm view eject group.sections` copies this folder into `.rhizome/views/group/`. Ejecting one view copies all of them, since they share the modules below, and the copies then replace the bundled views with the same ids. Rhizome never overwrites an existing file. Edit the copies and save: the workspace reloads a view when its folder changes. `rzm validate views` checks imports and literal GraphQL documents.

Rules the views follow, and a copy must keep:

- Import only `@rhizome/kit`, `@rhizome/ui`, `react`, `react-dom`, `@tanstack/react-query`, and `lucide-react`, plus sibling files.
- Write relative imports with their extension (`./model.ts`); the browser resolves them as written.
- Read data only through public APIs. Styling comes from the kit's theme tokens, the precompiled `kit.css` stylesheet, and `group.css`, which `components.tsx` loads with a side-effect import. `experience.yml` runs these views in one shared experience frame with `tailwind: false`; ejecting skips `experience.yml` when an enclosing `.rhizome/views/experience.yml` already exists, and you can remove `tailwind: false` in an ejected copy if you add Tailwind utility classes outside `kit.css`.

## Remembering display choices

Use the public kit's `useViewPreference(key, { defaultValue, validate, slot? })` for Trace's row type (`trace.spine`), bands (`trace.bands`, with `missing:<Type>` for the records no row reaches) and nested rows (`trace.rows`), Sections' open bands (`sections.open`) and full lists (`sections.expanded`), stable Briefing expansion controls, and the Overview's map or matrix choice (`overview.mode`) and open bands (`overview.expanded`). The open row is not a preference: each of these views declares an `open` parameter, so it lives in the page's address. The hook infers the view and concrete group, type, or interface; reusable wildcard mounts do not share settings between subjects. Read shared defaults from validated YAML `configuration` and persist only explicit interaction. A stable authored slot separates intentionally independent widgets; mount IDs, labels, and tab IDs are not preference identity.

Expansion keys must name the field or band and stable group or record identity. Data reloads, staged saves, filtering, and loading more records must not reset unchanged expansion choices. Keep temporary query text, focus, drag state, and scroll out of the store. `loading`, `pending`, and `error` distinguish hydration, optimistic writes, and failures; mutations return promises, and a failed write must show a retry path. `reset()` removes a key's override so current authored defaults apply.

The ignored `.rhizome/user-state.sqlite` store survives index rebuilds and server restarts. It is personal to this checkout. Shared structure stays in `.rhizome/views/` and changes only through deliberate edits or explicit shared configuration save. Ejected copies use the same public preferences API; avoid custom localStorage keys. The canonical custom-views kit reference documents the React and subscribed HTML contracts and examples.

## Module layout

Data flows in one direction: the loader reads the APIs, the model turns the responses into typed members and records, and the derivations compute what each view shows. Everything but the loader and the components is plain TypeScript with no React, so it can be tested without rendering.

| File               | Owns                                                                                                                                          |
| ------------------ | --------------------------------------------------------------------------------------------------------------------------------------------- |
| `api.ts`           | The GraphQL records query and parsers for every API response.                                                                                 |
| `model.ts`         | `GroupModel`: members, merged fields, lifecycles, gap and key text fields, links, records, guide, and label helpers.                          |
| `graph.ts`         | The member link graph, Trace's spine, columns, and cells, record trees, the connections matrix, and Sections' order and columns.              |
| `matrix.ts`        | Trace's matrix: row cells, column coverage, lifecycle bands, and nested rows with subtree rollups.                                            |
| `traceRows.tsx`    | Trace's cells and what starts a row: its status or the control over its nested rows.                                                          |
| `group-ledger.tsx` | What Trace and Sections share: the open record's panel, row marks, nested titles, problem counts, and how a loading or failed group reads.    |
| `activity.ts`      | The Briefings' needs attention (including reverse-field gaps), in motion, recent changes, and outside-the-records lists.                      |
| `collection.ts`    | The type Briefing's field spreads, primary-date months, and fill counts with most common targets per relation and reverse field.              |
| `load.ts`          | `useGroupModel()` and `useCollectionModel()`, the hooks every view starts from.                                                               |
| `components.tsx`   | Shared React pieces: state handling, the facts strip, record marks, and navigation helpers.                                                   |
| `group.css`        | Briefing styling. Overview has `overview-style.css`; Trace and Sections have `trace-sections.css`. Both add only what the kit's Ledger lacks. |

Every Briefing is a reading column and a side column (`briefing-guide.tsx` and `briefing-guide.css`: the lead, rows, actions, and the Records/Checks switch). The lead says what was found in a sentence, and each row says why it is listed and offers one action. `findings.ts` (pure) gathers each record's findings once, writes the leads, and splits a blank field's records by lifecycle stage when the schema declares done or dropped stages. `briefing-findings.tsx` renders findings by record (reading each record's diagnostics), active work, optional checks, and recent changes. `issue-text.ts` names and explains each validation code. The group and type Briefings also use `briefing-attention.tsx` for the Checks view, `briefing-activity.tsx` for activity and outside notes, and `briefing-parts.tsx` for shared controls. `briefing.tsx` lays out the group Briefing. `type-briefing.tsx` lays out the type Briefing and lists the types that implement an interface.

## Scope pages: Overview and the All notes Briefing

The scope pages are SPEC-0117's. A scope is the rail node above a type: All notes (`{ kind: "workspace" }`) or a display group, including the API's `Other` group of ungrouped types. Their counts come from the aggregate endpoint rather than records, so they stay fast on large vaults, and every block loads on its own, and a failed read shows what failed and a retry without touching the rest. While the index rebuilds, the page says so instead of drawing empty counts.

| File                     | Owns                                                                                                                                             |
| ------------------------ | ------------------------------------------------------------------------------------------------------------------------------------------------ |
| `aggregate.ts`           | Requests for and parsers of `GET /api/v1/ontology/shape?parts=…` and `GET /api/v1/ontology/types`.                                               |
| `scope.ts`               | Scope membership (bands and types by role), the map's nodes, links by relation majority, outside types, and declared relations.                  |
| `members.ts`             | What a type's row and panel say: status counts, left-empty fields, linked share, folder rows, and embedded types.                                |
| `map-layout.ts`          | The map's deterministic positions: a seeded force layout turned to the clearest angle, with room kept for every node and its name.               |
| `scope-load.ts`          | One query per aggregate part, type summaries, the scope model, member documentation, and each block's loading, failure, and retry.               |
| `overview.tsx`           | The Overview entry for groups and All notes: selection, bands, the map or Matrix, and remembered choices.                                        |
| `overview-answer.tsx`    | The opening sentence: how much the scope holds and how many problems it has.                                                                     |
| `overview-rows.tsx`      | The table's headings and rows.                                                                                                                   |
| `overview-leaf.tsx`      | The panel for an open type, outside type, folder, or embedded type.                                                                              |
| `overview-map.tsx`       | The SVG map: focusable nodes, hover and focus highlight with tooltips, and Trace from a relation edge. `overview-map-parts.tsx` holds its marks. |
| `overview-matrix.tsx`    | The Matrix, the map's text alternative.                                                                                                          |
| `overview-parts.tsx`     | Type dots and link bars.                                                                                                                         |
| `workspace-activity.ts`  | The All notes Briefing's parsers and its active-stage records query.                                                                             |
| `issue-sections.ts`      | The All notes Briefing's findings by check and code: the variants worth naming, the folded tail, the lead, and recent notes grouped by type.     |
| `workspace-briefing.tsx` | The All notes Briefing.                                                                                                                          |

The Overview reads:

- `GET /api/v1/ontology/shape?parts=members`, `…=links`, and `…=folders`, each part by the blocks that need it, never records or the note graph for its counts.
- Display groups, type documentation (for lifecycle stages, required gap fields, and declared relations), and `GET /api/v1/ontology/types` for labels, roles, and descriptions.
- For the open row only: a type's documentation, guide note and newest records. An outside type's panel reads the neighbors of each member's 20 newest records, 10 each, so at most 200 notes per member, and says its list is partial when a record or member has more.
- At All notes, the published global issue count for the opening sentence.

The All notes Briefing reads the published validation generation and `POST /api/v1/validation/groups` for issues by variant (each group opens Problems on its exact check, code, and variant), the aggregate's members part with type documentation and one GraphQL query for each type's newest records in an active lifecycle value (at most five per type, one more read to tell there are more), and `GET /api/v1/ontology/types/__all__?limit=12` for the newest notes, untyped included.

Each member's lifecycle field, gap fields, and key text fields come from the `profile` in its type documentation; an interface member reads the interface's own documentation. Lifecycle values are read by their `stage`: `active` values are in motion and can go stale, `done` and `dropped` values are terminal, and a lifecycle with no `active` stage gets a hint to declare one. Tone only colors marks and flags `warning`, `risk`, and `danger` values. The views never guess a lifecycle from a field's name or tones.

A group's members are its member roots as the Notes rail lists them, plus any type nested under a root that the root does not already stand for. An interface member stands for its implementing types. Links count only when their declared target is a member, so a field typed by a broad interface such as `Note` connects nothing.

The type Briefing models its collection as a group of one member: the type's or interface's node in the display-groups tree, without the types the rail nests under it. Its query also reads the profile's reverse fields, and its neighbors are only the notes that link in. Every block is computed from the loaded records in one pass per field, so a type of several hundred records stays fast; signals open the collection's Table, where the header facets filter them.

`useGroupModel()` reads:

- `GET /api/v1/display-groups` (via `useDisplayGroups`) for membership.
- Type documentation (via `useTypeDocs`) for every member and every concrete member type.
- One GraphQL query for at most 500 records of each type, most recently changed first, with their links, neighbors, `updatedAt`, and `issueCount`, plus the guide note. It reads with `partial: true`, so a record missing a required field stays on the page with its issue count instead of failing the load. A type with more records shows its 500 most recently changed and says so. A `read` (`GroupRead`) narrows the query: fewer records per member or type, no neighbors, links, or scalar fields, or only the guide note. The group Briefing's facts strip and each of its blocks read only what they show, each in its own request, so one block's failure or slow read leaves the others: the findings and optional checks read values and links without neighbors, active work values without links, and Recent changes the 100 newest records of each type.
- `GET /api/v1/views` for the authored views the switcher offers, generic views included, and for a collection, its Table choice.
- `GET /api/v1/ontology/types` for labels of types outside the group; interface labels come from the display groups.

The kit refreshes these on vault, schema, and validation events, so the views never poll.
