# Experiences

An experience is a folder of views that Rhizome runs as one site: a group home, record pages, lists, and an optional panel at the bottom of the Notes sidebar. Put an `experience.yml` in any views folder (`.rhizome/views/<folder>/`, or `.rhizome/modules/<module>/views/<folder>/`) and every view definition in that folder and below it joins the experience. The views stay ordinary view definitions; the experience changes how they are hosted.

Rhizome renders an experience's pages in one long-lived frame per window. Opening a record, another record, and a list, each in its own tab, reuses that frame: the kit and your modules load once, and each tab keeps its own page, scroll position, and component state. Returning to a recent tab shows its page as it was, without rereading data that has not changed.

## Files

```text
.rhizome/modules/team-docs/views/handbook/
├── experience.yml
├── home.yaml       # group page: mount { kind: group, group: Handbook }
├── home.tsx
├── policy.yaml     # record page: mount { kind: node, type: Policy }
├── policy.tsx
├── panel.yaml      # mount { kind: panel }
└── panel.tsx
```

`experience.yml`:

```yaml
title: Handbook          # required
group: Handbook          # a display group the experience presents
types: [Policy, Guide]   # types or interfaces it presents beyond its views' mounts
panel: handbook.panel    # the id of a panel view in this folder
tailwind: false          # true (the default) loads the runtime Tailwind compiler
```

`panel.yaml`:

```yaml
apiVersion: rhizome.view.v1
id: handbook.panel
name: Handbook
source: { kind: custom, entry: panel.tsx }
mount: { kind: panel }
```

`rzm validate views` reports each problem with its file and field. A missing `title` or an unreadable file makes the experience invalid, and its views then work as ordinary views. An unknown field, type, interface, or group is a warning that drops that name, and a panel problem drops only the panel, so one `experience.yml` works across vaults whose schemas differ. An `experience.yml` inside another experience's folder declares nothing.

## Pages

- **Default-export the component.** The experience frame renders a script entry's default export. An HTML entry, or a module without a default export, keeps a frame of its own per subject; validation warns about it.
- **Read through hooks.** A hidden page re-renders with its own subject, so components read the subject, params, and configuration with `useViewContext()`, `useViewParams()`, `useViewLocation()`, and `useViewConfiguration()`, never `getViewInvocation()`. The imperative exports (`openNode`, `setViewParams`, `getViewParams`, `getViewPreference`, `markReady`) act for the page on screen; from components and their async callbacks use `usePageNavigation()` (the `open*` functions and `setViewParams`) and `useMarkReady()`, which act for the page that called them.
- **Stop your own work while hidden.** `useViewActive()` is false while the page is hidden or the frame is suspended. Kit queries and action polling pause on their own; stop your own timers, intervals, and animations when it turns false.
- **Say when the page is ready.** Call `useMarkReady()`'s function (or `markReady()`) once the reads the page needs have resolved; Rhizome's performance diagnostics time data-ready from it.
- **One frame is shared.** Every page in the experience runs in one document and shares one TanStack `QueryClient`, so module-level state, cache entries, and injected styles persist across pages:
  - **Keep query keys unique per data shape.** Prefer `useGraphQL` and `useActionQuery`, which key by document/action and inputs automatically. For custom `useQuery` calls, key by the data shape and all inputs. Two pages that store different shapes under the same key can break navigation until reload.
  - **Scope CSS and import it per entry.** Prefix custom CSS classes with the experience or view id and never redefine generic classes from sibling stylesheets. Import every stylesheet a view needs in that view's own entry module so cold-opening it directly matches navigating to it after another page.
  - Keep per-page state in React; state that must survive the page being dropped and rebuilt goes in `useViewPreference`, or `sessionStorage` for state scoped to the window.
- **A new subject is a new page.** A location with a different view, subject, or identity param replaces the page: a new component, fresh state, and a reset error boundary. A UI param change updates the page in place.

## Record pages

Build record pages on `RecordPage` to share the header, loading, partial, and error states. Pass the subject’s display title when available. Read the record separately from whole-scope data so the body can open while larger reads run, keeping whole-vault startup queries index-only so they remain eligible for the server read cache and confining disk-projected fields (`content`, `workspace`, non-indexed sections) to the per-record `node(ref:)` query.

On a direct mount, pass `JSON.stringify(context.ref)` to `node(ref:)`. When following a query result, select `ref { ref }` for the next read. Navigation helpers take the full ref object.

```tsx
import { RecordPage, sectionStatus, useGraphQL, useViewContext } from "@rhizome/kit";

type Policy = { title: string; summary?: string | null; content?: string | null };

export default function PolicyPage() {
  const context = useViewContext();
  const ref = context.kind === "node" ? context.ref : null;
  // The record's own fields, read alone so the page shows them before any whole-scope read.
  const own = useGraphQL<{ node: Policy | null }>(
    `query Policy($ref: String!) { node(ref: $ref) { title ... on Policy { summary content } } }`,
    { ref: JSON.stringify(ref) },
    { enabled: ref !== null },
  );
  const policy = own.data?.node;

  return (
    <RecordPage
      kind={<span>Policy</span>}
      title={policy?.title ?? "Policy"}
      status={sectionStatus(own)}
      what="this policy"
    >
      {() => <article className="whitespace-pre-wrap">{policy?.content}</article>}
    </RecordPage>
  );
}
```

The header also takes `facts` (one `Facts` line), `actions` (controls at the right), and `aside` (a side column). The title is in Merriweather, for a record that is a note. Set `sentence` when titles are sentences, such as a requirement or a question, to set them in Inter. `partial` takes a notice for a body that shows less than the whole scope, from `typedRootCoverage(data)` or `truncation(data)`. `readNodes(refs, selection)` reads any number of refs in batches of 200 and returns `{ nodes, unresolved, errors, truncated, complete }`; use it whenever a record page reads a scope larger than one batch.

## The panel

The panel is a view with `mount: { kind: panel }`, named by the experience's `panel`. It is never a view choice and is not listed among the sidebar's views. The Notes sidebar shows it at its bottom for every subject the experience presents:

1. the experience's standalone views;
2. records whose type is a mount target of its views or is listed in `types`;
3. records of a type that implements an interface it presents;
4. its group (its `group`, or a group its views mount on): the group page, its type collections, and their records.

The most specific level wins, so an experience that lists a type in `types` takes those records from an experience that only presents their group. Within a level, the flat `.rhizome/views` folder wins over modules, modules win by name, and then folder path decides; validation warns when two experiences with panels tie. An embedded or section node whose type no experience presents at levels 1 to 3, and that is in no group, shows its owning note's panel. A note that no experience with a panel presents, search, Problems, and Explorer show no custom panel. The built-in Files panel, the vault's file tree, is docked below every panel at the bottom of the sidebar.

The panel runs in its own frame and keeps one page: a new subject updates that page in place, so the component stays mounted and its own state (find text, lists, scroll) survives navigation. Read the active subject with `useViewLocation()` or `useViewContext()`, and keep what the panel remembers in `useViewPreference`, which is scoped to the panel's experience rather than to the subject. The panel is a card on the sidebar: white in light, raised in dark. Colour it with `--panel-bg`, `--panel-text`, `--panel-muted`, `--panel-faint` (counts and trailing facts), `--panel-hover`, `--panel-active`, `--panel-rule`, `--panel-risk` (a failure or a passed date), and `--panel-warn` (stale), each falling back to the sidebar's colour for a version before the card: `color: var(--panel-text, var(--chrome-text))`. Never hard-code a light text colour. In a panel's frame the `--chrome-*` names take the card's values, so an older panel that reads only those stays legible. Draw lines and highlighted marks with `--chrome-link`, never text.

Call `useViewHeader` to use the panel's title row. Its `actions` are icon buttons there, and its `subtitle` is the one number the collapsed bar shows, such as `6 to decide`, or that the read failed. A panel that sets a header keeps running while collapsed, so its number stays true; one that sets none is suspended.

The sidebar sizes the panel to its page's height, up to 40% of the sidebar; a taller page scrolls inside the panel, and the sidebar's navigation keeps the rest. Let the page take its natural height: a root stretched to the frame (`height: 100%` or `100vh` on `html`, `body`, or the page's root) reports the frame's height instead, so the panel never shrinks to fit. Dragging the divider sets a height that is remembered and wins; a double-click on the divider returns to the fitted height.

An experience panel may declare view params to read matching values from the active workspace URL. Keep these params non-identity to preserve the panel's local state as the active subject changes.

Draw the panel with `Panel`, `PanelSection`, `PanelRow`, and `PanelFooter` from the kit, which carry its colors, row height, and foot line. See [the example](ledger.md#a-sidebar-panel).

Design the panel to stay compact and contextual:

- Keep its idle height small enough that the full sidebar area list and `Types` remain visible at 1280×800 in the fitted state. Verify both the fitted height and a user-resized height; never reimplement sizing inside the panel.
- Lead with the work in hand, then what the open record connects to, then at most one line of upkeep. Leave out what the sidebar's navigation or the open page already shows, and highlight no current row, so the sidebar has one highlight.
- Render contextual widgets (such as a record locator) only when the active subject has data for them, and omit empty sections and empty-state prose completely.
- Show Recent only after items have been visited, using readable titles with type labels (never slugs or file names), and fold secondary browse links into one closed disclosure.

## Change an experience as one unit

An experience's schema, views, panel, recipes, scripts, actions, companion skill, fixtures, and tests describe one domain model. Change them together:

- **Sweep every consumer in the same change.** When a type, field, record path, or read changes, search the module and the companion skill for each name it touches. Update every view, panel, recipe, script, skill example, fixture, and test that uses it, and delete what only the old shape needed.
- **One read per question.** Views and the companion skill call the same recipe or module script. Delete a second reader, such as a standalone script or a fallback file parser, rather than keeping it in parity.
- **Read the index, not the files.** Query indexed records through GraphQL or a recipe instead of parsing Markdown or YAML in a script. When records are missing, check index scope first (`rzm index --explain <path>`, `references/index-scope.md`). When the index cannot express what the experience needs, such as a relationship it cannot traverse, that is a Rhizome gap. Fix or report it there instead of building a parser or compiler beside it.
- **Retire before adding.** When a new page answers an old page's question, remove the old page in the same change. Each area tab answers a question no other tab answers.

## Keep upkeep invisible

People use an experience from the Rhizome app and their chat agent, often without a terminal. Nothing a person or agent must remember to run may stand between a file change and a correct page:

- `rzm init` and the app's setup install and update the experience, and the file watcher keeps its indexed records current. When a module needs setup or derived work before its pages are correct, declare it in the module's `lifecycle.yml` (`title`, module action names for `observe`, `setup`, `index`, and `verify`, and the `inputs` paths to watch) so the runtime runs it when those inputs change. Never make it a step a person or agent must remember to run.
- Derive what a page shows from the in-scope records the person may see, not from a mode or selection file someone must write.
- A companion skill guides domain work, not Rhizome upkeep. If the skill has to walk someone through commands to make the experience work, the experience is missing automation.

## Verify across pages

Single-page checks miss shared-frame bugs. Before finishing an experience, verify it in a browser through:

1. **One continuous visit:** navigate across Home, every area tab, type lists, and record pages (for example, record → area → record) in one session without reloading, confirming zero console errors and no stale or mismatched cached data.
2. **Cold-open a detail page:** open a record page directly in a fresh window to verify its own stylesheet imports, title, and readability without warm-frame state.
3. **Window sizes and themes:** check light and dark modes at 1280×800 (sidebar areas and `Types` reachable above the fitted panel) and narrow widths (760px and 640px) with no unintended horizontal scroll.
4. **End-to-end continuity:** verify that clicking a Home count or filtered cell opens the exact matching records with scope preserved, and exercise `SendToChatButton` to inspect what chat or the clipboard actually receives.

## Tailwind

Every frame loads the kit's precompiled stylesheet, which holds the theme, the kit's components, and every utility the kit and Rhizome's bundled starters use. Set `tailwind: false` when every utility your views use is in that stylesheet or in your own CSS, so the frame skips the runtime compiler and starts faster. Keep the default, `tailwind: true`, when your views use other utilities; with `false` they would not apply.

## Eject a starter and extend it

A bundled starter's experience lives in its module, which `rzm init` refreshes. To change it, eject the starter: `rzm init --eject <starter>` records it under `management.ejected` in `.rhizome/workflows.yml`, and later `rzm init` runs neither refresh nor remove the module's files. The experience, its panel, its scripts, and its bindings keep working from your copy exactly as they did from the bundled one.

Bundled starters set `tailwind: false`. Before adding a utility the precompiled stylesheet lacks, set `tailwind: true` in the ejected `experience.yml`. A page you add to the folder joins the experience and shares its frame; give it a mount, or a standalone mount with `hidden: true` when only the panel or other pages link to it.

Commit the installed module as a baseline before developing changes to port back to a starter. Add new views in separate files. If you need to remove a bundled view, eject first or hide the view with `mount.hidden: true`. Init can restore missing files in managed starters. Test the port in a second vault.
