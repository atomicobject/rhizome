# A module with actions and parameters

The compounding add-on's workspace is the reference for a view that does what the browser cannot. Its module ships a script, one [action](#actions) per operation of that script, and custom views that call the actions and take [parameters](#parameters). Install it with `rzm init --add-addon compounding` and read the files under `.rhizome/modules/compounding/`:

```text
.rhizome/modules/compounding/
  scripts/workspace.mjs           one entry: workspace.mjs <op>, JSON on stdin, JSON on stdout
  actions/recommendations.yaml    one declaration per op
  actions/dismiss.yaml
  ...
  views/workspace/workspace.yaml  the review: a list of recommendations and the open one
  views/workspace/workspace.tsx
  views/workspace/compounding-item.yaml  one recommendation as a page
  views/workspace/item.tsx
  views/workspace/parts.tsx       the open record, which both views share
```

## Actions

An action is `.rhizome/modules/<module>/actions/<name>.yaml`, with id `<module>/<name>`. A command reads its input object from stdin and prints one JSON value. Exit 2 refuses, with the last stderr line as the reason the view shows; any other failure is an error.

```yaml
# actions/dismiss.yaml
description: Dismiss a compounding proposal locally, with a reason
inputs:
  cluster: { kind: string, required: true }
  revision: { kind: string, required: true }
  reason: { kind: string, required: true }
run:
  command: [node, "{module}/scripts/workspace.mjs", "dismiss"]
timeout: 30s
```

Write the script so a refusal a person can act on, such as a lock another run holds, exits 2 with one plain sentence. Check each action from the terminal before writing UI: `rzm compounding recommendations`, or `rzm compounding item --ref proposal:<cluster>`.

## Parameters

A view declares the parameters it takes. A UI parameter, such as the record open beside a list, changes without remounting the view. An identity parameter, such as the item one page shows, is part of the invocation, so changing it remounts.

```yaml
# views/workspace/workspace.yaml
apiVersion: rhizome.view.v1
id: compounding-workspace
name: Compounding
source:
  kind: custom
  entry: workspace.tsx
mount:
  kind: standalone
  group: Knowledge
  order: 29
params:
  - name: item
    kind: string
```

A page that only another view opens, like `compounding-item`, sets `mount.hidden: true` so the sidebar does not list it, and declares its `item` with `identity: true`.

## The view

Read with `useActionQuery`, which refreshes while the page is visible, and change with `useActionCommand`, which refreshes every action query once it succeeds. Both reject with the action's `reason` when it refuses, so show that reason on the open record. This is a short version of the shipped view:

```tsx
import { Empty, Leaf, LeafAction, Ledger, Mark, Row, openView, sectionStatus, useActionCommand, useActionQuery, useLedgerSelection } from "@rhizome/kit";
import { X } from "lucide-react";

type Item = { ref: string; summary: string; response: string | null; revision: string };

export default function Review() {
  const query = useActionQuery<{ items: Item[] }>("compounding/recommendations");
  const dismiss = useActionCommand("compounding/dismiss");
  const items = query.data?.items ?? [];
  const selection = useLedgerSelection({ ids: items.map((item) => item.ref), param: "item" });
  const open = items.find((item) => item.ref === selection.selected);
  const cluster = open?.ref.match(/^proposal:(.*)/)?.[1];

  return (
    <Ledger
      label="Recommendations"
      what="recommendations"
      columns={[{ label: "Recommendation" }, { label: "Response", width: "118px" }]}
      status={sectionStatus(query)}
      selection={selection}
      leaf={open && (
        <Leaf
          kind={cluster ? "Proposal" : "Agent finding"}
          title={open.summary}
          sentence
          partial={dismiss.error && `Not rejected: ${dismiss.error.message}`}
          facts={[{ label: "Response", value: open.response }]}
          actions={<>
            {cluster && <LeafAction icon={<X />} shortcut="N" disabled={dismiss.isPending}
              onClick={() => dismiss.mutate({ cluster, revision: open.revision, reason: "not relevant" })}>Reject</LeafAction>}
            <LeafAction shortcut="Enter" onClick={() => openView("compounding-item", { kind: "standalone" }, { item: open.ref })}>Open</LeafAction>
          </>}
        />
      )}
    >
      {items.map((item) => (
        <Row key={item.ref} id={item.ref} wrap title={item.summary} mark={<Mark kind="decision" fill="solid" label="To decide" />}>
          {item.response}
        </Row>
      ))}
      {items.length === 0 && <Empty title="Nothing to decide">Mining adds a proposal here for each lesson it can confirm.</Empty>}
    </Ledger>
  );
}
```

`openView(id, context, params)` opens another view with its parameters. The example's **Open** does that.

## Check it

1. `rzm validate actions` reports declarations the runner would reject: a bad input kind, a missing script, a timeout over five minutes, or a name shared with a recipe.
2. `rzm validate views` checks the definitions, their parameters, and the TSX.
3. Run each action from the terminal, then open the view and exercise every control, including a refusal: compounding's changes refuse while a mine run holds its lock.

Actions and repository views run only in a trusted repository; an untrusted one refuses every action with a reason naming `rzm trust`, and serves a 403 page naming `rzm trust` in place of the view.
