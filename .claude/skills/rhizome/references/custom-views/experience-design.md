# Experience design

Use this guide when designing a multi-area experience spanning several note types, workflows, or perspectives. A simple single-type collection usually needs only its generated native views (see the Rhizome skill’s view configuration guide). For frame mechanics, hooks, panel sizing, and starter ejecting, read `experiences.md`.

## Sidebar and navigation architecture

Structure a multi-area experience so the sidebar stays calm and every record set has one clear home:

- **Own one display group, named after the experience.** Align every authored and generated type in the experience to the same `@display(group:)` so no stray group leaks into the rail. Leave a single viewless type in `Other` rather than giving it its own group.
- **Mount Home on the group.** Put `mount: { kind: group, group: <Group>, default: true }` on Home so clicking the group label opens Home alongside Rhizome's bundled group views.
- **Give each major workflow area one subview.** Set `mount: { kind: standalone, group: <Group> }` on each area view so the sidebar lists it under the group; add optional `folder: <Subfolder>` to group secondary or experimental subviews into a collapsed subfolder inside the group. Put each area's perspectives in that page's primary tab bar. Drop any inner heading that merely repeats the active tab's label.
- **Fold raw collections under Types.** The sidebar groups type lists under a collapsed `Types` folder when the group has both types and standalone area views. Give a type a custom list page (`mount: { kind: type, type: <Type>, default: true }`) when the generated table is not enough.
- **Hide utility pages.** Put secondary tools reached from record pages (such as a trace or comparison view) on `mount: { kind: standalone, hidden: true }` so they do not clutter the rail.
- **One home per record set.** Do not duplicate the same queue or perspective across two areas. Check every `openView` and `workspaceViewHref` call against the target view's real id and declared `params`.

## Operational Home and page hierarchy

- **Lead with "what now?"** Make Home one list of the decisions, blockers, and work that need someone, in bands named by why they are there, with the open record beside it (see [the Ledger](ledger.md)). Put the reason on each row: the date it passed, how long it has been quiet, who has it. Use one `Ask` in the leaf when an agent can help.
- **Put history lower.** Give retrospective summaries ("since last run", recent changes) the last, closed band of Home, and move inventory bar charts into their own area tabs. Do not open with a row of figures.
- **One shared record layout.** When a domain has many record kinds, build one shared `RecordPage` shell with kind-specific sections rather than maintaining dozens of separate templates. Pass `wrapTitle` when record titles are full sentences.

## Human text, unified counts, and global filters

- **Human names and text everywhere.** Resolve entity, person, and scope slugs to readable display names across list rows, dropdowns, chips, empty states, and Recent through one shared label helper. Never display raw file names, internal IDs, or hidden HTML comments. Style clickable list titles with `NoteLink` or `NodeLink` so navigation affordance is unmistakable.
- **Fix titles at the source.** Replacing ID-like titles inside custom rows still leaves slugs in host tabs, breadcrumbs, the Info rail, and Recent. Set a readable title source in the ontology or binding compiler so every host surface matches.
- **One counting truth across pages.** Use the same record selection for the count and its drill-down. Share the underlying recipe or helper. When an area intentionally excludes a subset, state the split explicitly (for example, `"338 in these perspectives · 99 in Delivery"`) and link each part to its filtered destination. Verify that clicking a count opens the exact same refs it counted.
- **Propagate global scope filters.** If the experience scopes work by product, project, team, or horizon, apply that filter across every area tab and pass it through declared URL `params` on every drill-down link (`useViewPreference` is scoped per invocation and does not carry across pages). Keep valid empty scopes selectable.

## Dense tables and epistemic honesty

- **De-clutter lists.** Build them with [the Ledger](ledger.md): a mark, a title, one supporting line, people, and a date, with prose and every other field in the leaf. Hide columns that hold the same value on every row and add a one-line note saying what was hidden. Render sparsely populated fields as inline tags on the rows that carry them instead of mostly empty columns. Lead queues with overdue or highest-priority items first, and deduplicate multi-owner rows (for example, under one owner with `"also: …"`).
- **No false alarms.** Never flag an absent optional field as a red warning on a record kind that does not use that field.
- **Be explicit about evidence and freshness.** Mark inferred owners or links as `inferred` with their basis, render `"Not stated"` when the source is silent, label file-recorded timestamps as recorded at that run rather than live, and check `typedRootCoverage(data)` before showing totals. Follow continuations or label the results as partial.
- **Stay vault-agnostic.** Drive lists, filters, and tabs from live schema metadata rather than hardcoding one vault's record kinds.

## Build maps from existing links

- **Reuse authored relationships first.** Before adding a new note type for an architecture or dependency map, check whether existing typed links already capture the graph (`@link` / `@neighbors`, or `workspace { fields { name links { value resolved ref { ref } } } }` when native edges cover only a subset, weighing per-record `workspace` projection cost). Promote any reusable cross-record query to a saved query recipe so views and agents share one contract.
- **Know Mermaid's limit.** Keep `Diagram` for clean short flows, lifecycles, and sankeys. When a multi-zone architecture map becomes hard to read at page width, draw a responsive HTML/SVG layout:
  - keep column count bounded so the map fits normal workspace width;
  - list edge payloads inside destination cards instead of colliding arrow labels;
  - add hover highlighting and a compact key;
  - show a fade and scroll cue only when the container actually overflows;
  - put a linked connections table underneath for exact scanning and keyboard access.

## Unindexed files, write boundaries, and agent handoff

- **Read unindexed files through the files API.** Use `/api/v1/files/view` to open a known path that the repository allows, even if the file is unindexed. The `/api/v1/files/tree` listing can omit unclassified files or stop at its entry limit. Treat an empty or truncated listing as inconclusive. When an external tool owns audience rules, use its authorized projection for records, counts, labels, and relationship links.
- **Respect external write authority.** If another tool or CLI owns a file format, do not write those files directly from a view. Call the tool's supported writer through a module action or hand off a concrete request via `SendToChatButton`.
- **Send concrete requests.** Every `SendToChatButton` names the canonical record locator, active scope, and action (keeping the raw prompt text behind the button). Use `mode="draft"` for open-ended commands the user must finish.
- **Pair with a companion skill.** When an experience supports recurring agent work, ship a companion router skill over the same saved recipes and scripts so human UI and agent workflows agree (load the `rhizome` skill's companion-skills route when authoring it).

## Triage defects by owning layer

When something breaks during verification, identify which layer owns it before writing a view workaround:

| Symptom | Check first | Owning layer |
| --- | --- | --- |
| Crash after navigating between pages, works after reload | Shared `useQuery` key with different shapes | View (shared frame) |
| Wrong font or wrapping depending on entry page | Missing CSS import or colliding global class | View (shared frame) |
| Record resolves in CLI `ontology-query`, returns null in app | Compare CLI and running app on the same `node(ref:)` | Runtime |
| Slugs or IDs in host tabs, breadcrumbs, or Recent | Title source in ontology/bindings vs host chrome | Ontology or host |
| `RecordPage` truncates a sentence title | Pass `wrapTitle` prop | View / kit |
| Selection or Back behaves differently between lists | A list drawn by hand instead of with `Ledger` and `useLedgerSelection` | View |
| Wrong date or missing attribution inside a record | Inspect the source note or YAML directly | Data / upstream writer |
| Unsupported mutation in an external tool | Check the tool's supported writer before adding edits | External writer |
