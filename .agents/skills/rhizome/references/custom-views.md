# Custom views

A custom view is a definition and an HTML or script entry in `.rhizome/views/<folder>/`, or in a module's `.rhizome/modules/<module>/views/<folder>/` when it belongs to a capability that ships its ontology, recipes, tasks, and scripts together. Module view files are served under `/views/_module/<module>/_files/`; view ids stay unique across the repository. `rzm` serves it with the kit and per-file TSX transform; no install, bundler, or second server is needed. Overview, Table, Cards, Kanban, and custom entries share registration, context, configuration, lifecycle, navigation, and workspace edit services. The host handles React versus frame rendering. Rhizome's own All notes and group Overview and Briefing pages, its Trace and Sections group pages, and its type Briefing are custom views built on the same public kit and APIs; see [Start from a bundled view](#start-from-a-bundled-view).

The code runs with the user's full Rhizome authority, like a build script in the repository. Write it accordingly.

## Loop

1. **Find the target and data.** Read `views.md` for `rzm agent view list`, actual targets, existing choices/defaults, and mount rules. The GraphQL schema differs per vault: discover the relevant type and query arguments rather than guessing them. A display group organizes navigation; its dashboard must query its chosen types explicitly.
2. **Prove the query** before writing UI: `rzm agent ontology-query --query '{ notes(find: "design", first: 3) { nodes { title path } } }'`. Errors name the exact field or enum value.
3. **Write** the definition and entry (see [Files](#files)). For a page that lists records, start from the worked example in `custom-views/ledger.md`. Read `custom-views/kit-api.md` for context, native collection execution, schema and membership hooks, components, navigation, freshness, and editing. For a group dashboard linking to node presentations, read `custom-views/mounted-example.md`.
4. **Check** with `rzm validate views`. It reports definition problems and every transform error in the folder as `file:line:column: message`, plus relative imports that resolve to no file, bare imports outside the import map, and GraphQL documents that fail against the vault's schema. Only a document written inline as the first argument of `graphql` or `useGraphQL`, without `${}` interpolation, is checked; a query held in a constant is not.
5. **Run it.** `rzm serve --port 8787` if no server is up. A standalone view opens at `http://127.0.0.1:8787/views/<id>`; for a mounted page's direct launch, use `customViewHref(id, context)` with its concrete subject. Node and generic group mounts need that context. Saving a file in the definition's folder reloads a script-entry view; an HTML entry needs a manual reload. Data refreshes without a reload when the vault, schema, or validation changes. Load failures show diagnostics; `/views/_files/<folder>/<file>.tsx` returns the transformed module or HTTP 422 with the error.
6. **Verify the mounted UI** when a browser is available: click the type/group or open the node, clear any remembered override by selecting the view the switcher marks as the default, switch presentations, and exercise contextual links, `SendToChatButton` handoffs, and staged writes. Also verify its direct contextual URL. For experiences, follow the [cross-page checks](custom-views/experiences.md#verify-across-pages). For remembered controls, reload, open another concrete subject using the same definition, reset to the authored default, and exercise a failed write and retry. Report any unavailable browser check.

## Files

`board.yaml`:

```yaml
apiVersion: rhizome.view.v1
id: team.board            # unique; becomes /views/team.board
name: Board
source:
  kind: custom
  entry: board.tsx        # relative, inside this folder; .tsx .jsx .ts .js or .html
mount:
  kind: standalone        # or type, interface, group, node
  group: Custom           # rail group heading in the Notes workspace
  folder: Experimental    # optional collapsible subfolder inside the rail group
  order: 10
```

`defaults`, `variants`, and `filterPresets` are native execution fields and are rejected on custom views. Supply page settings through top-level `configuration`. Several definitions can share a folder and components. Mount one on a named group with `kind: group, group: Delivery`; use `group: "*"` for a reusable group page. `kind: workspace` mounts a page on All notes, beside its Briefing and Overview; it takes no subject fields. Type and node mounts name a concrete `type`; interface mounts name an `interface`. A page about one type or interface belongs on that type or interface mount, where it joins the collection's view list; reserve `standalone` for tools spanning several types or a sidebar entry the user explicitly asks for. `mount.default: true` selects the configured default, with exact group defaults preceding generic ones.

`board.tsx` default-exports a component receiving `{ view: { id, name }, context, configuration }`. The context is standalone, workspace, type, interface, group, or node; node context includes the canonical ref. It renders in kit providers and an error boundary. Use `useViewContext()` in React or `getViewContext()` in HTML/self-mounted code. Reuse canonical refs unchanged and use `openNode(ref, { view })` to select a node presentation. Never hardcode one node into a parameterized page.

## Look like Rhizome

Rhizome's pages are dense, flat, and quiet, and a view built from the kit's defaults matches them. Drift starts when a view hand-rolls what the kit already provides.

- List records with [the Ledger](custom-views/ledger.md): a list on a faint sheet with the open record on a white leaf beside it. It brings selection, the keyboard, long lists, loading and failure states, and the phone layout. Never stack a card per record.
- Build the leaf's body, and pages of prose or figures, from the kit's [page primitives](custom-views/kit-api.md#page-primitives): `Section` for each block (heading, mono count, caption, controls, and its loading, failure, and one-line empty states), `Facts` and `Fact` for the figures under a title, `Count` for numbers, `Dash` for empty values, `Segmented` for a mode switch, `MoreToggle` for "+N more", and `BarList` for a handful of named amounts.
- On a type, interface, group, or All notes mount the host already shows the title, so start with the list, or with one sentence that answers the page's question. A record's page takes its title from `RecordPage`.
- Inter everywhere inside the page, except a note's own name as a record title or a band, which `Leaf`, `RecordPage`, and `<Band record>` set in Merriweather. Do not use `font-serif` yourself. Text sizes are `text-xs` (12px), `text-sm` (13px), `text-base` (14px), `text-lg` (16px), and `text-xl` (18px); go no smaller.
- Flat: separate blocks with space and hairlines (`border-b`), not cards on a gray page. The only tint is the Ledger's sheet, and prose always sits on white. A `Card` holds one item in a set of comparable items, never page scaffolding, and never nests.
- Red means commit or risk. `<Button>` is neutral; give the one save, run, or commit action `variant="primary"`. Show problems with `text-risk` or `<Count tone="risk">` beside a word saying what is counted. Never flag an absent optional field as risk on a record kind that does not use it. Status is `StatusMark` (shape and label), never color alone.
- Show human titles and resolved names throughout the view. Keep slugs and file names as identifiers. Fix ID-like titles at the schema or binding source so host tabs, breadcrumbs, and Recent match. Hide columns that hold the same value on every row (with a note), show sparse fields as inline tags, and mark inferred values or recorded-at dates explicitly.
- Link notes with `NoteLink` and nodes with `NodeLink`; both use the teal link style. A row's title is ink, because the whole row opens.
- Charts and bars use `--series-1` through `--series-8` (`Diagram` and `BarList` already do). Reserve teal (`series: "link"`) for linked or connected amounts, and never use red for a category.
- While loading, show the shape of what is coming: `Section` does, and a `Skeleton` sized like its content does elsewhere. An empty section is one line, and a disclosure or panel whose count is zero is not rendered at all.
- The light and dark themes come from the kit and follow the operating system. Use the theme classes (`bg-background`, `bg-sunk`, `text-foreground`, `text-muted-foreground`, `text-faint`, `text-link`, `text-risk`, `border`) or tokens, never hex colors or a per-view theme.

## Remember personal choices

Use `useViewPreference` for meaningful display choices such as filters, selected row type, and stable expansion controls, so the host's "Reset to shared" can clear them. Supply defaults from the definition's `configuration`, validate values, and write only in response to interaction. The kit scopes preferences to the current view and concrete type, interface, group, node, or standalone context, with an optional stable authored widget `slot` nested within the host instance. A widget slot supplements the inherited host identity; it never replaces it. Reusing one generic view does not merge its subjects' settings. Do not construct browser-storage keys or persist drag state, menus, focus, scroll, temporary search, or camera motion.

Personal overrides live in ignored repository-local SQLite, survive reloads and server restarts, and remain separate from shared YAML and staged Markdown edits. Reset removes overrides so current authored defaults apply. Show loading, pending writes, errors, and retry; a failed write is not saved. Read [Personal view preferences](custom-views/kit-api.md#personal-view-preferences) for the React and subscribed HTML APIs and `custom-views/example.md` for an interaction using them.

## Link to a view's state

When a tab, item, or page of a view is worth linking to or going back over, declare it under `params` in the definition and read it with `useViewParams()`. A UI param (`tab`) changes in place; an `identity: true` param (`item`) is part of the invocation and remounts the view. `setViewParams(patch)` adds a history entry, and Back and Forward follow the same split. Links carry params as plain query keys, such as `/notes?view=<id>&tab=health`; build them with `workspaceViewHref(id, context, params)` or `openView(id, context, params)`. Use params for navigation, `useViewPreference` for a remembered display choice, and React state for the rest. Read [View params](custom-views/kit-api.md#view-params).

## Run module actions

A view in a module can run the module's declared actions: `useActionQuery("<module>/<name>", input)` for a result that stays current, and `useActionCommand("<module>/<name>")` for a change the user asks for, which refreshes every action read once it succeeds. A refused or failed action rejects with `ActionError`; show its `reason` beside the control. Read [Module actions](custom-views/kit-api.md#module-actions).

## Hand work to an agent

Use `Ask` in the foot of a record's leaf, and `SendToChatButton` elsewhere. One request for each record or page is enough; a button on every row is noise. Include the canonical record locator, active scope, and requested outcome in the prompt. Use `mode="draft"` when the user needs to finish the request. When another tool owns the file format, route edits through its supported writer using a module action or an agent handoff.

## Diagrams

A view can draw a live Mermaid diagram with `Diagram` from `@rhizome/kit`. Build its source during render from query data; the kit refetches when the vault changes, so the diagram stays current with no extra code. `mermaid.text`, `mermaid.csv`, and `mermaid.id` escape note titles and make node ids. Read [Diagrams](custom-views/kit-api.md#diagrams) for the API and examples.

Add a diagram when its shape answers a question the rows cannot:

- proportion or concentration across categories: a sankey or a horizontal bar chart;
- change over time: bars or a line per week;
- structure or coverage among linked records: a flowchart, with muted nodes for what nothing connects to;
- dates against each other: a Gantt chart.

Leave it out when:

- it restates a list or count already on the page, such as a timeline of the meetings listed below it;
- the data is too sparse to show a shape, such as mostly zeros or fewer than about five points;
- its series are hard to distinguish. Name xychart series so Pele shows a legend.
- the user acts on the records. Ranking, editing, and triage stay as rows; a chart is for reading.
- its categories have long labels in a narrow panel. A horizontal bar chart drops labels that wrap past their row, so use `BarList` instead; its labels can also open notes.

Place each chart beside the question it answers, in the lens, tab, or panel about that question, rather than above the page's working surface. Size it from the data through Mermaid frontmatter `config`, such as sankey height from node count or bar chart height from bar count. Keep one color per category across the page. Pele colors series and sankey nodes with the kit's `--series-1` through `--series-8` in order of appearance, and an xychart fills the view's width. Sankey nodes and links carry their labels in `data-id`, so CSS scoped to the view can match colors used elsewhere on the page. Show an empty state instead of an empty chart, and say in a caption what was left out, such as undated records. Only flowcharts, Gantt charts, class diagrams, state diagrams, and agentflow diagrams can open notes from their nodes; elsewhere, the rows near the chart carry navigation.

For relationship maps, see “Build maps from existing links” in `custom-views/experience-design.md`.

## Rules the transform imposes

- Relative imports need the file extension: `import { Card } from "./components/Card.tsx"`.
- Relative URLs in `fetch` resolve against the page (`/views/<id>`), not the view's folder. Load a sibling file with `fetch(new URL("./data.json", import.meta.url))`. YAML files are never served, so keep data in JSON.
- Bare imports resolve only through the import map: `react`, `react/jsx-runtime`, `react-dom`, `react-dom/client`, `@tanstack/react-query`, `lucide-react`, `@rhizome/ui`, `@rhizome/kit`. Anything else must be a full URL (for example `https://esm.sh/d3`), which needs network access and must not bundle its own React.
- A side-effect import of a sibling stylesheet applies it: `import "./board.css";`. The view renders after the stylesheet loads.
- Each file is transformed once per content and revalidated by ETag, so a saved file is served fresh with no cache busting.
- TypeScript types are stripped, not checked. Keep types for readability; do not rely on them to catch mistakes.
- Style with Tailwind v4 utilities and the theme tokens; see [Look like Rhizome](#look-like-rhizome). The root font size is 14px, so spacing utilities are compact, while text sizes are pinned to Rhizome's 12, 13, 14, 16, and 18px scale.

## Load data in few, parallel reads

Decide what the user needs to see and do first. Reuse the host's subject and returned metadata. For a configured collection, prefer `useViewRows` with its filters, sort and page. Apply collection-wide filters and ordering before paging. Label page counts separately from totals. Fetch citations, workspaces and other expensive details for visible or expanded rows. If a global sort needs those details, establish the full order before displaying the page.

- Read a tree of cheap fields in one nested query. Follow typed child fields, such as `userStories { stories { acceptanceCriteria { criteria { title } } } }`, instead of reading one level, collecting its refs, and calling `readNodes` for the next. Each level read that way waits for the one before it.
- Start independent reads together with `Promise.all`, and await only what a read depends on.
- Read the first page on entry. Follow coverage when the user asks for more. Fetch every page only for a whole-population result, with bounded concurrency.
- **Keep whole-vault startup queries index-only so they remain eligible for the server read cache.** Whole-vault startup queries (group dashboards, All notes pages, sidebar panels, and collection lists) must select only index-backed fields (`ref`, `path`, `title`, `updatedAt`, `issueCount`, indexed typed fields, ambient `@neighbors` or note-target `@reverse`, and index-backed sections) so the server serves them from SQLite with zero disk opens and can cache them by index generation. Never select disk-projected fields (`content`, `workspace`, `locator`, `neighborhood`, `localGraph`, or non-indexed sections) in whole-vault startup queries—push those to per-record detail views or lazy follow-ups for the active record. Index-backed selections are necessary but not sufficient for caching: `semantic:`/`text:` selectors, `search`/`code` roots, caller/clock fields, and edit sessions also bypass the read cache.
- For sparse details, query indexed presence first (for example, `connectionsSection { notePath }` on KB assertions). Keep that inventory request separate from body reads. Batch only the qualifying refs with `readNodes`, skip empty batches and check errors, unresolved refs and completeness. Preserve serialized refs, authored IDs and frontmatter when a resolved link alone would change the answer. Test empty sections and multiple batches against the original results.
- Select only the fields the page renders; even on detail views, `workspace` and `locator` project the source file per record and cost several times `ref`, `title`, or a typed field.
- `graphql` rejects the whole response when one nested field fails. When one bad record must not hide the rest, retry that page without the nested part.
- Measure before and after. Call `markReady()` when the required reads finish so diagnostics time data-ready, and compare cold and repeat time to visible rows, requests, response bytes and cache behavior. Verify the first correct row and its evidence. Try a match beyond page one, a failed expansion, an edit and a reconnect. Confirm the refreshed page drops stale details.

Read `custom-views/example.md` for a standalone list with a shared component, a personal preference, paging, and a staged write. The mounted example covers a specific group dashboard, parameterized node page, and HTML accessor.

## An experience: pages that run as one site

When several views make up one site, such as a group home, record pages, lists, and a sidebar panel, put an `experience.yml` in their folder. Rhizome then renders them in one long-lived frame per window that keeps each tab's page, and shows the experience's panel at the bottom of the Notes sidebar. Pages in an experience default-export their component, read their subject through hooks (`useViewContext`, `useViewParams`, `useViewLocation`) because hidden pages re-render with their own, and stop their own timers when `useViewActive()` is false. Read `custom-views/experiences.md` for frame, cache, CSS, panel, verification, and ejecting rules, and `custom-views/experience-design.md` for multi-area sidebar architecture, visual craft, dense diagrams, and pairing with a companion skill.

## A module view that runs actions

A view that needs something only a script can do, such as building a prompt from private local state or dismissing a proposal, calls its module's actions. Read `custom-views/module-example.md` for a worked example of a module with actions, a custom view using `useActionQuery`, `useActionCommand`, and `params`, and validating them.

## An HTML entry or a standalone tool

Set `entry: index.html` to own the whole document. Put `<script src="/kit/v1/boot.js"></script>` in `<head>` before any module script. It loads the kit's precompiled stylesheet and Tailwind's runtime compiler; the view shell serves the same kit from a build-stamped path, which an authored page cannot know, so the unstamped path revalidates on each load instead. Launch contextual pages through `/views/<id>` or `customViewHref(id, context)` so registration/configuration/context reach the entry. Direct file URLs are also available for context-free tools. YAML files, dot-prefixed files and folders, and `node_modules` are never served. A built folder works the same way: point `entry` at its built HTML.

## Start from a bundled view

The group views Overview (`group.overview`), Briefing (`group.briefing`), Trace (`group.trace`), and Sections (`group.sections`), the All notes Briefing and Overview (`workspace.briefing` and `workspace.overview`, mounted on `kind: workspace`), and the type Briefing (`type.briefing` and `interface.briefing`, mounted on `type: "*"` and `interface: "*"`) ship inside `rzm` in one folder, since they share modules. To change one, copy that folder into the repository:

```bash
rzm view eject group.briefing
```

Eject writes the folder's views and shared modules to `.rhizome/views/group/`, refuses to overwrite any existing file, and makes the copies the views those ids resolve to. Default selection, Trace applicability, and the type Briefing's place in the switcher follow the ids, so the copies keep the bundled behavior. Develop the copy like any repository view; a hosted frame reloads when a file in its folder changes. Rhizome upgrades do not change an ejected copy, and deleting the folder restores the bundled views. A copy ejected by an earlier release, before the type Briefing joined the folder, makes a new eject refuse: its modules must match each other, so move the earlier `.rhizome/views/group/` out of `.rhizome/views`, eject again, and reapply your changes to the new copy. To add a variant beside the bundled views instead, give the copied definitions new ids and set `mount.default` if one should open by default.

`RHIZOME_BUNDLED_VIEWS_DIR` serves `web/bundled-views` from disk only while developing Rhizome itself. The kit test harness those views use is internal to Rhizome for now.
