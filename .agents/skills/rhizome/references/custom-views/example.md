# Example: a list that reads and writes

This standalone example uses the Action Items starter. It is a [Ledger](ledger.md) of one page of items, grouped by assignee, with the open item beside it, and its band counts say they cover the page. For collection-wide lanes and totals, use a native board.

`.rhizome/views/team/board.yaml`:

```yaml
apiVersion: rhizome.view.v1
id: team.board
name: Action Board
source:
  kind: custom
  entry: board.tsx
mount:
  kind: standalone
  group: Custom
params:
  - { name: item, kind: string }
configuration:
  showCompleted: true
```

`.rhizome/views/team/components/ItemLeaf.tsx`, shared by every view in the folder:

```tsx
import { Ask, Leaf, LeafAction, NoteLink, embedded } from "@rhizome/kit";
import { ArrowUpRight, Check, RotateCcw } from "lucide-react";

export type Item = {
  ref: {
    notePath: string;
    kind: "EMBEDDED";
    fragment: string | null;
    nodeId: string;
    structural: string | null;
  };
  title: string;
  done: boolean;
  assignee: { title: string } | null;
};

// The open action item: its facts, and every action once, with its key.
export function ItemLeaf({ item, busy, onToggle }: { item: Item; busy: boolean; onToggle: () => void }) {
  return (
    <Leaf
      kind="Action item"
      title={item.title}
      sentence
      facts={[
        { label: "Assignee", value: item.assignee?.title },
        { label: "Written in", value: <NoteLink path={item.ref.notePath} /> },
      ]}
      actions={<>
        <LeafAction icon={item.done ? <RotateCcw /> : <Check />} shortcut="D" disabled={busy} onClick={onToggle}
          title={embedded ? "Stages the change until you save" : "Writes the checkbox in its note"}>
          {item.done ? "Reopen" : "Mark done"}
        </LeafAction>
        <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={item.ref}>Open</LeafAction>
        <Ask text={`Help me with “${item.title}” in ${item.ref.notePath}.\n\n`} />
      </>}
    />
  );
}
```

`.rhizome/views/team/board.tsx`:

```tsx
import { useState } from "react";
import {
  Band, Empty, Ledger, Mark, Row, sectionStatus, typedRootCoverage,
  useGraphQL, useLedgerSelection, useSetField, useViewPreference, type ViewModuleProps,
} from "@rhizome/kit";
import { Checkbox } from "@rhizome/ui";

import { ItemLeaf, type Item } from "./components/ItemLeaf.tsx";

const PAGE = 25;
const QUERY = `query Board($offset: Int!, $filters: [FieldFilterInput!]) {
  actionItem(first: ${PAGE}, offset: $offset, filters: $filters) {
    ref { notePath kind fragment nodeId structural }
    title done assignee { title }
  }
}`;

const isBoolean = (value: unknown): value is boolean => typeof value === "boolean";

export default function Board({ configuration }: ViewModuleProps) {
  const completed = useViewPreference("showCompleted", {
    defaultValue: isBoolean(configuration?.showCompleted) ? configuration.showCompleted : true,
    validate: isBoolean,
  });
  // The preference exposes failures in its snapshot; prevent an unhandled rejection.
  const remember = (write: Promise<void>) => { void write.catch(() => {}); };

  const [offset, setOffset] = useState(0);
  const query = useGraphQL<{ actionItem: Item[] }>(
    QUERY,
    { offset, filters: completed.value ? [] : [{ field: "done", op: "eq", value: "false" }] },
    { enabled: !completed.loading },
  );
  const setField = useSetField(query.displaySession);
  const toggle = (item: Item) => setField.mutate({
    target: { ...item.ref, structuralFingerprint: item.ref.structural },
    field: "done",
    value: String(!item.done),
  });

  // Bands in the order the query found their first item, and the rows in the same order.
  const bands = [...Map.groupBy(query.data?.actionItem ?? [], (item) => item.assignee?.title ?? "Unassigned")];
  const items = bands.flatMap(([, rows]) => rows);
  const selection = useLedgerSelection({ ids: items.map((item) => item.ref.nodeId), param: "item" });
  const open = items.find((item) => item.ref.nodeId === selection.selected);

  const page = typedRootCoverage(query.data)?.actionItem;
  const next = page?.nextOffset;
  const failed = setField.error ?? completed.error;

  return (
    <Ledger
      label="Action items"
      what="action items"
      columns={[{ label: `Action items ${offset + 1} to ${offset + items.length}` }]}
      status={sectionStatus(query)}
      partial={
        failed ? `Not saved: ${failed.message}`
          : page && next == null && page.status !== "complete" && "Rhizome could not tell whether there are more. Narrow the query."
      }
      onRetry={completed.error ? () => remember(completed.retry()) : undefined}
      selection={selection}
      leaf={open && <ItemLeaf item={open} busy={setField.isPending} onToggle={() => toggle(open)} />}
      foot={<div className="flex w-full items-center gap-4">
        <label className="flex items-center gap-2">
          <Checkbox checked={completed.value} disabled={completed.loading} onCheckedChange={(checked) => {
            setOffset(0);
            remember(completed.set(checked === true));
          }} />
          Show completed
        </label>
        {completed.overridden && <button className="rz-text-button" onClick={() => remember(completed.reset())}>Use default</button>}
        <span className="flex-1" />
        {offset > 0 && <button className="rz-text-button" onClick={() => setOffset(0)}>First page</button>}
        {next != null && <button className="rz-text-button" onClick={() => setOffset(next)}>Next page</button>}
      </div>}
    >
      {bands.map(([assignee, rows]) => [
        <Band key={assignee} title={assignee} count={rows.length} note="on this page" />,
        rows.map((item) => (
          <Row key={item.ref.nodeId} id={item.ref.nodeId} node={item.ref} wrap title={item.title}
            mark={<Mark kind="commitment" fill={item.done ? "done" : "ring"} label={item.done ? "Done" : "To do"} />} />
        )),
      ])}
      {items.length === 0 && <Empty title="No action items on this page">
        {completed.value ? "A tagged checkbox with an assignee appears here." : "Everything here is done."}
      </Empty>}
    </Ledger>
  );
}
```

Changing the preference goes back to the first page. The server filters before paging. Test with more than 25 items, including an open item beyond the first page. Verify that hiding completed items finds it and that an empty page offers a way back when the last item disappears.

The completed-record filter is a personal display preference. Marking an item done uses `useSetField` with the displayed query session. The workspace stages edits. Standalone edits commit immediately. The configuration supplies the shared initial choice, and mounting the board never writes that default. Reset returns to the current configured choice. For two intentionally independent boards in one invocation, pass distinct stable authored `slot` values to the hook.

Check it with `rzm validate views`, then open `/views/team.board`. Change Show completed and reload; reset it and confirm the YAML default applies. Verify a failed preference write stays visible and Retry completes it. A generic type, group, or node mount should also be tested on two concrete subjects to confirm isolation.
