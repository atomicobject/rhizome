---
type: ReferenceDoc
summary: "How to build an experience in a team module: experience.yml, a group home, a record page on RecordPage, a sidebar panel, how Rhizome chooses the panel, and ejecting a bundled starter to extend its experience."
reference-kind: guide
last-verified: 2026-11-09
status: active
---

# Build an experience

An experience is a folder of custom views that Rhizome runs as one site: a group home, record pages, lists, and a panel at the bottom of the Notes sidebar ([[experiences|SPEC-0136]]). This guide builds a small one in a team module. The same files work in the flat `.rhizome/views` folder, in a bundled starter's module, and in an ejected copy of one; nothing in Rhizome treats them differently.

The agent-facing guide is the `rhizome` skill's `references/custom-views.md` and `references/custom-views/experiences.md`; this page is the same material for people, with a complete example.

## What you get

- **One frame per window.** Every page of the experience renders in one long-lived frame. Opening a record in a new tab, another record, and a list reuses it, so the kit and your modules load once.
- **A page per tab.** Each tab keeps its own page, scroll position, and component state. Up to eight recently shown pages stay mounted but hidden, so returning to one is instant and rereads nothing unless the index or the edit session changed.
- **A sidebar panel.** The experience's panel shows at the bottom of the Notes sidebar for every subject the experience presents, and stays the same component as the subject changes.
- **Shared reads.** Public GraphQL and view reads are cached per index generation on the server, so the panel and a page running the same query execute it once.

## The example

A team module `team-docs` ships a `Policy` type in a "Handbook" display group, and an experience with a group home, a policy page, and a panel listing every policy:

```text
.rhizome/modules/team-docs/
├── ontology/
│   └── handbook.graphql
└── views/
    └── handbook/
        ├── experience.yml
        ├── home.yaml
        ├── home.tsx
        ├── policy.yaml
        ├── policy.tsx
        ├── panel.yaml
        └── panel.tsx
```

`ontology/handbook.graphql`:

```graphql
type Policy @node(paths: ["handbook/policies/*.md"]) @display(group: "Handbook") {
  summary: String
}
```

`views/handbook/experience.yml`:

```yaml
title: Handbook
group: Handbook
panel: handbook.panel
```

`title` is required. `group` makes the experience present the Handbook group, its type collections, and their records. `types` (not used here) lists further types or interfaces it presents. `panel` names the panel view. `tailwind` is left at its default, `true`, which loads the runtime Tailwind compiler; see [Tailwind](#tailwind).

### The group home

`home.yaml`:

```yaml
apiVersion: rhizome.view.v1
id: handbook.home
name: Handbook
source: { kind: custom, entry: home.tsx }
mount: { kind: group, group: Handbook, default: true }
params:
  - { name: record, kind: string }
```

`home.tsx`:

```tsx
import { Ask, Empty, Leaf, LeafAction, Ledger, RelativeTime, Row, sectionStatus, useGraphQL, useLedgerSelection, useMarkReady } from "@rhizome/kit";
import { useEffect } from "react";

type Policy = { ref: { notePath: string; kind: string }; title: string; summary?: string | null; updatedAt: string };

export const POLICIES = `{ policy(first: 500) { ref { notePath kind fragment nodeId } title summary updatedAt } }`;

export default function Home() {
  const query = useGraphQL<{ policy: Policy[] }>(POLICIES);
  const policies = query.data?.policy ?? [];
  const selection = useLedgerSelection({ ids: policies.map((policy) => policy.ref.notePath), param: "record" });
  const open = policies.find((policy) => policy.ref.notePath === selection.selected);
  const markReady = useMarkReady();

  useEffect(() => {
    if (query.data) markReady();
  }, [query.data, markReady]);

  return (
    <Ledger
      label="Policies"
      what="policies"
      markWidth={0}
      columns={[{ label: "Policy" }, { label: "Changed", width: "78px", align: "end" }]}
      status={sectionStatus(query)}
      selection={selection}
      leaf={open && (
        <Leaf kind="Policy" title={open.title} lead={open.summary} actions={<>
          <LeafAction shortcut="Enter" node={open.ref}>Open</LeafAction>
          <Ask text={`Explain ${open.ref.notePath}`} />
        </>} />
      )}
    >
      {policies.map((policy) => (
        <Row key={policy.ref.notePath} id={policy.ref.notePath} node={policy.ref} title={policy.title}>
          <RelativeTime value={policy.updatedAt} />
        </Row>
      ))}
      {query.data && policies.length === 0 && <Empty title="No policies yet">Add a note of type Policy and it appears here.</Empty>}
    </Ledger>
  );
}
```

`Ledger` and `Leaf` are the list and the open record that Rhizome's own pages use. They bring selection, the keyboard, long lists, loading and failure states, and the phone layout, and `param` keeps the open policy on the URL. The installed `rhizome` skill documents every part in `references/custom-views/ledger.md`.

The component is the module's default export: the experience frame renders default exports. An HTML entry, or a module without one, still works but keeps a frame of its own, and validation warns about it.

### Let Chat inspect a displayed record

People can quote text or pick a readable block in a custom view. If a row represents a record, put its reference and the values that produced the display on the row. For the policy list above, spread `citeTarget` from the kit on the `Row`.

```tsx
{...citeTarget({
  label: policy.title,
  inspection: {
    primary: policy.ref,
    values: { title: policy.title, summary: policy.summary },
    lookups: [{
      tool: "ontology_query",
      arguments: {
        query: "query PolicySource($ref: String!) { node(ref: $ref) { title ... on Policy { summary } } }",
        variables: { ref: policy.ref.notePath },
      },
    }],
  },
})}
```

In static HTML, write the same object with `v: 1` as the `data-rhizome-cite` attribute.

The user can inspect the saved values in Chat. Their agent can call `inspect_element` with the attachment ID and use the lookup to read the current policy. A computed count can also include the contributing record references, their roles and whether the list is complete. For example, [the Knowledge overview](../../../pkg/app/cli/init/templates/starters/ao-kb/module/views/knowledge/overview.tsx) records which assertions contributed to each topic’s member count. Use the full record locator when the source is an embedded item.

### A record page

`policy.yaml`:

```yaml
apiVersion: rhizome.view.v1
id: handbook.policy
name: Policy
source: { kind: custom, entry: policy.tsx }
mount: { kind: node, type: Policy, default: true }
```

`policy.tsx` builds on `RecordPage`, the kit's record-page shell. It shows the title as soon as the record's own read answers, and gives every record page the same loading, partial, and error states:

```tsx
import { RecordPage, sectionStatus, useGraphQL, useMarkReady, useViewContext } from "@rhizome/kit";
import { useEffect } from "react";

type Policy = { title: string; summary?: string | null; content?: string | null };

export default function PolicyPage() {
  const context = useViewContext();
  const path = context.kind === "node" ? context.ref.notePath : "";
  const own = useGraphQL<{ node: Policy | null }>(
    `query Policy($ref: String!) { node(ref: $ref) { title ... on Policy { summary content } } }`,
    { ref: path },
  );
  const markReady = useMarkReady();
  const policy = own.data?.node;

  useEffect(() => {
    if (own.data) markReady();
  }, [own.data, markReady]);

  return (
    <main className="px-5 py-3">
      <RecordPage
        kind={<span>Policy</span>}
        title={policy?.title ?? path.split("/").pop()}
        status={sectionStatus(own)}
        what="this policy"
      >
        {() => <article className="whitespace-pre-wrap">{policy?.content}</article>}
      </RecordPage>
    </main>
  );
}
```

Two rules matter because pages share a frame:

- Read the subject, params, and configuration through hooks (`useViewContext`, `useViewParams`, `useViewLocation`, `useViewConfiguration`). A hidden page re-renders with its own subject, while the imperative accessors (`getViewInvocation`, `getViewParams`) and exports (`openNode`, `setViewParams`, `markReady`) act for the page on screen. Async callbacks use `usePageNavigation()` and `useMarkReady()`, which stay bound to their page.
- Module-level variables and injected styles persist across every page in the frame. Keep per-page state in React, and state that must survive a dropped page in `useViewPreference` (or `sessionStorage` for state scoped to the window). Stop your own timers while `useViewActive()` is false.

### The panel

`panel.yaml`:

```yaml
apiVersion: rhizome.view.v1
id: handbook.panel
name: Handbook
source: { kind: custom, entry: panel.tsx }
mount: { kind: panel }
```

`panel.tsx` lists the policies, without the one open in the active tab. It reads the same query as the group home, so the server executes it once per index generation for both:

```tsx
import { Panel, PanelRow, PanelSection, useGraphQL, useViewContext } from "@rhizome/kit";
import { POLICIES } from "./home.tsx";

export default function HandbookPanel() {
  const context = useViewContext();
  const current = context.kind === "node" ? context.ref.notePath : null;
  const query = useGraphQL<{ policy: { ref: { notePath: string; kind: string }; title: string }[] }>(POLICIES);

  const others = (query.data?.policy ?? []).filter((policy) => policy.ref.notePath !== current);

  return (
    <Panel label="Handbook">
      {others.length > 0 && (
        <PanelSection title={current ? "Other policies" : "Policies"} count={others.length}>
          {others.map((policy) => (
            <PanelRow key={policy.ref.notePath} node={policy.ref}>{policy.title}</PanelRow>
          ))}
        </PanelSection>
      )}
    </Panel>
  );
}
```

The panel keeps one page whose subject changes in place, so its component and state survive navigation; `useViewContext()` gives the active subject. Its `useViewPreference` settings belong to the experience, not the subject. `Panel` and its parts take the panel's colours in light and dark. Anything else in a panel uses `--panel-text`, `--panel-muted`, and `--panel-faint`.

Check the folder with `rzm validate views`, which reports every `experience.yml` problem with its file and field.

## How Rhizome chooses the panel

The server gives every view target one panel, most specific first ([[experiences|SPEC-0136]] R6):

1. a standalone view's own experience;
2. an experience with a panel whose views mount on the subject's concrete type, or that lists it in `types`;
3. one that presents an interface of that type;
4. one that presents the subject through a group: its `group`, or a group one of its views mounts on, covering the group page, the group's type collections, and their records;
5. no custom panel (`folder`), for any other subject backed by a note;
6. none, for search, Problems, Explorer, and subjects without a note.

Within a level, the flat `.rhizome/views` folder comes first, then modules by name, then bundled views, and then folder path decides; validation warns when two experiences with panels tie. An embedded or section node whose type is in no group and that no experience presents at levels 1 to 3 takes its owning note's panel. The panel depends only on the subject, never on which view the switcher shows. The sidebar shows one bottom panel: a subject with an experience panel shows that panel, and every other subject shows the built-in Files panel, the vault's file tree.

Display groups are shared: no module owns a group name, so an experience that presents a group also shows its panel for other modules' types in that group. A module that wants its own panel for its types declares an experience that lists them in `types`, which outranks the group.

Folder shows the active note's folder, its ancestors, and its siblings. It starts minimised in each vault until someone opens it.

## Tailwind

Every experience frame loads the kit's precompiled stylesheet: the theme, the kit's components, and every utility the kit and Rhizome's bundled starters use (`web/kitStylesheet.ts` builds it). With `tailwind: true`, the default, the frame also loads the runtime compiler, so any utility works. Setting `tailwind: false` skips the compiler and starts frames faster, but only when every utility the views use is in the precompiled sheet or in a stylesheet beside the views; any other utility silently does not apply. Bundled starters set `false` because the sheet is built from their views.

## Eject a starter and extend it

A bundled starter's experience, such as the AO KB Knowledge site, lives in its module, which `rzm init` keeps current. To change it:

1. Eject the starter: `rzm init --eject <starter>`. Init records it under `management.ejected` in `.rhizome/workflows.yml`, and later runs neither refresh nor remove the module's files ([[init-starter-workflow]]).
2. Set `tailwind: true` in the ejected `experience.yml` before adding a utility the precompiled stylesheet lacks; bundled starters ship `tailwind: false`.
3. Add a page to the experience's folder. It joins the experience and shares its frame. Give it a mount, or `mount: { kind: standalone, hidden: true }` when only the panel or other pages link to it.
4. Change the panel view in place, or point `panel` at a new panel view in the folder.

The experience, its panel, its scripts, and its bindings keep working from your copy exactly as from the bundled module. `rzm init --restore <starter>` resumes updates.
