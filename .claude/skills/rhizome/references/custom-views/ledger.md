# Lists and records: the Ledger

Every page that lists records uses the same parts from `@rhizome/kit`: a list on a faint sheet, and the open record on a white leaf beside it. Rhizome's own pages are built from them, so a view that uses them lines up with the rest of the workspace and gets selection, the keyboard, long lists, loading and failure states, and the phone layout without code of its own.

Put prose in the leaf. The list keeps a mark, a title, one supporting line, people, and a date.

## A list with its open record

This view lists the efforts of the Agentic Engineering starter. Discover the type and fields of your own vault first.

```tsx
import { Ask, Leaf, LeafAction, Ledger, Mark, Names, RelativeTime, Row, sectionStatus, useGraphQL, useLedgerSelection, type ViewNodeRef } from "@rhizome/kit";

const EFFORTS = `{ effortNote(first: 200, sort: [{ field: "createdAt", direction: desc }]) {
  ref { notePath kind fragment nodeId } name status summary createdAt governingSpecs { ... on Note { title } }
} }`;

type Effort = {
  ref: ViewNodeRef; name: string; status: string; summary: string | null; createdAt: string;
  governingSpecs: { title: string }[] | null; // a link field nobody filled is null
};

export default function Efforts() {
  const query = useGraphQL<{ effortNote: Effort[] }>(EFFORTS);
  const efforts = query.data?.effortNote ?? [];
  const selection = useLedgerSelection({ ids: efforts.map((effort) => effort.ref.notePath), param: "record" });
  const open = efforts.find((effort) => effort.ref.notePath === selection.selected);

  return (
    <Ledger
      label="Efforts"
      what="efforts"
      columns={[{ label: "Effort" }, { label: "Governing specs", width: "minmax(0, 0.4fr)", narrow: "hide" }, { label: "Created", width: "78px", align: "end" }]}
      status={sectionStatus(query)}
      selection={selection}
      leaf={open && (
        <Leaf kind="Effort" title={open.name} lead={open.summary} actions={<>
          <LeafAction shortcut="Enter" node={open.ref}>Open</LeafAction>
          <Ask text={`Help me with ${open.ref.notePath}`} />
        </>} />
      )}
    >
      {efforts.map((effort) => (
        <Row
          key={effort.ref.notePath} id={effort.ref.notePath} node={effort.ref} title={effort.name}
          mark={<Mark fill={effort.status === "complete" ? "done" : "ring"} label={effort.status} />}
        >
          <Names names={(effort.governingSpecs ?? []).map((spec) => spec.title)} />
          <RelativeTime value={effort.createdAt} />
        </Row>
      ))}
    </Ledger>
  );
}
```

`param: "record"` keeps the open record on the URL. Declare it in the definition, without `identity`:

```yaml
params:
  - { name: record, kind: string }
```

What the reader gets:

- **Selection.** The first record is open on load. A click selects a row, J, K, and the arrows move, Enter opens the full record, ⌘Enter opens it beside, and Escape returns to the list. A record that leaves the list gives way to the next one.
- **Width.** The columns grow to 1360px, then centre. The leaf's edge drags, and every list in the browser shares its width.
- **Narrow pages.** Below 900px of page width the leaf becomes a page over the list, with Back.
- **Long lists.** Pass every row you have loaded. Only the rows in reach are mounted. `onLoadMore` runs near the end of them; leave it out once there is no more to read.

## The parts

`Ledger` takes `label`, `columns`, and its bands and rows as children. The first column is the title and takes the width that is left. The mark has a column of its own before it, 16px wide unless `markWidth` says otherwise. Give every row a mark; if no row has one, set `markWidth={0}`. A column takes `label`, a CSS grid track as `width` (a share such as `minmax(0, 0.4fr)` for names, so titles keep the room, and pixels for a date), `align: "end"` for dates and numbers, `narrow: "hide"` for one the leaf also shows, and `sort` with `onSort`. Without `selection` and `leaf` a row opens its record on a click.

**`Row`** is one record. Its children are the cells after the title, one for each column; pass `{null}` for an empty one, and the title runs on over the empty cells next to it. `detail` adds a second line, `wrap` lets a sentence take two, and `actions` are icons under the pointer that repeat the leaf's actions. Spread `citeTarget({ … })` on a `Row` or a `Leaf` so people can attach the record to chat with its data.

```tsx
<Row id={item.id} node={item.ref} wrap title={item.title}
  mark={<Mark kind="commitment" fill="ring" label="To do" />}
  actions={<RowAction icon={<Check />} label="Mark done" onClick={() => finish(item)} />}>
  {item.project?.title}
  {item.late ? <Flag tone="risk" label="past its date">{item.due}</Flag> : item.due}
</Row>
```

**`Band`** heads a group of rows and stays in sight while they scroll. Set `record` when the heading is itself a note. With `onToggle` it opens and closes; leave out the rows of a closed band, and their ids.

```tsx
<Band title="Quiet for a month" count={quiet.length} note="oldest first" open={open} onToggle={() => setOpen(!open)} />
{open && quiet.map((item) => <ItemRow key={item.id} item={item} />)}
```

**`Mark`** says what a record is and whether it is yours. `kind` is `outcome` (a disc), `commitment` (a box), `decision` (a diamond), `project` (a square), or `type` (a dot in its type colour). `fill` is `solid` when it is ready for you, `half` when it is with you and someone else, `ring` when nothing is ready for you, `dashed` when it is held or quiet, and `done`. Use a fill for "yours" only where the data names an owner. For a schema status use `<StatusMark hideLabel>`, which draws in the same column.

```tsx
<Mark kind="decision" fill="half" label="Decision, waiting on Ada" />
```

**`Initials`** and **`DayTile`** go in the mark column too, with `markWidth={22}` and `markWidth={34}`.

```tsx
<Initials name={person.title} you={person.title === me} showName />
<DayTile date="2026-12-21" />
```

**`Flag`** colours one value that needs a look: `risk` for a passed date or a failure, `warning` for something quiet, stale, or unsaved. When most rows would carry one, colour none and put the count in the column head. **`Names`** shows the first name and how many more.

```tsx
<Ledger label="Checks" columns={[{ label: <><b>21</b> checks, <Flag tone="warning" label="quiet">12 over two weeks old</Flag></> }]} />
```

**`Leaf`** is the open record: `kind`, an `aside` at the end of that line, `title` (`sentence` when it is a question or an action rather than a note's name), `lead`, `facts`, then `Section`s. A fact with no value is left out, so list every field. `status` and `partial` cover the record's own read.

```tsx
<Leaf
  kind={<><Mark kind="type" color="var(--type-11)" label="Spec" /> Spec <code>{spec.id}</code></>}
  aside={<>Changed <RelativeTime value={spec.updatedAt} /></>}
  title={spec.title}
  lead={spec.summary}
  facts={[
    { label: "Status", value: <StatusMark value={spec.status} values={statuses} /> },
    { label: "Efforts", count: spec.efforts.length, value: spec.efforts.length > 0 && (
      <ul>{spec.efforts.map((effort) => <LeafItem key={effort.path} note={effort.status}><NodeLink node={effort.ref}>{effort.name}</NodeLink></LeafItem>)}</ul>
    ) },
  ]}
  actions={<><LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={spec.ref}>Open</LeafAction><Ask text={request} /></>}
>
  <Section title="Scope"><p>{spec.scope}</p></Section>
</Leaf>
```

**`LeafAction`** is an action with its label and a key. The key works anywhere in the list, so give `Enter` to the one that opens the record. **`Ask`** takes the record to Rhizome chat as a draft, or copies the request where there is no chat. Use one for each leaf, instead of a `SendToChatButton` on every row. For a request that is the record's main action, such as "Approve", give it a `label`, an `icon`, and `end={false}`. Set `shortcut={null}` on a page without a list, where no key works.

**`Answer`** goes above the column head when recorded data gives a verdict: the verdict, then the fact that qualifies it. Never a score, and never a row of figures. `after` adds a line under it, and `action` a button at its end, such as "Check again". The Ledger's `foot` is one line under the list, level with the leaf's actions.

```tsx
<Ledger answer={problems === 0 && <Answer verdict="Nothing needs attention." mark={<Mark fill="done" color="var(--success)" label="All clear" />}>{total} records checked.</Answer>} … />
```

**`Empty`** takes the place of the rows. Say what would appear, and add something recorded, such as what closed last.

```tsx
{rows.length === 0 && <Empty title="No open decisions">Decisions an effort leaves open appear here. The last one closed on {lastClosed}.</Empty>}
```

**`RecordLedger`** is a record's own page: a `Masthead` over a `Ledger` of the record's parts, with the open part in the leaf. It takes every `Ledger` prop and `masthead`. The masthead holds `kind`, `title`, the answer as its children, up to six short `facts`, and an optional `figure` across the page, such as a bar of stages. On a narrow page it scrolls away with the list.

```tsx
<RecordLedger
  masthead={
    <Masthead kind="Effort" title={effort.name} facts={[{ label: "Status", value: effort.status }]}>
      <p><b>Landed 3 days ago.</b> Two checks still wait.</p>
    </Masthead>
  }
  label="Parts of this effort" columns={[{ label: "Part" }]} selection={selection} leaf={leaf}
>{rows}</RecordLedger>
```

`status={sectionStatus(...)}` on the Ledger draws loading rows and a failed read with Retry. `partial` is a sentence for a read that came back incomplete, above the rows that did arrive; pass `onRetry` with it. Check `typedRootCoverage(data)` before you say there is nothing.

## A sidebar panel

**`Panel`**, **`PanelSection`**, **`PanelRow`**, and **`PanelFooter`** draw a panel view (`mount: { kind: panel }`) in the panel's own colors, light and dark. Lead with the work in hand, leave out a section with nothing in it and what the open page already shows, and end with one line of upkeep. No row is highlighted, since the sidebar already marks the open page. A row's `mark` is optional: pass `null` to keep its column where other rows have one, and `label` when the row's words alone do not name it.

```tsx
<Panel label="In hand">
  {active.length > 0 && <PanelSection title="Active efforts" count={active.length}>
    {active.map((effort) => <PanelRow key={effort.path} node={effort.ref}
      mark={<Mark fill="half" color="var(--info)" label="Active" />} note={age(effort)}>{effort.name}</PanelRow>)}
  </PanelSection>}
  <PanelFooter><NodeLink node={upkeep.ref}>12 stories to settle</NodeLink></PanelFooter>
</Panel>
```

A panel can also hold **`PanelFind`** (a search field that stays in sight; Enter calls `onSubmit`), **`PanelGroup`** (a list that starts closed, around a `ul` of rows or more groups), and **`PanelMessage`** (an empty state or a read under way, and with `tone="risk"` a read that failed, where `onRetry` adds Retry). Put controls and the collapsed number in the title row with `useViewHeader` ([Kit API](kit-api.md)).

## Check it

Open the view at a wide and a narrow window, in light and dark. Press J before you click anything, then Enter and Back. Try the longest title, an empty list, one record, a failed read, and the largest list your vault has.
