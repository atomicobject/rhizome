// Action items by assignee, yours first. Marking one done writes its checkbox.
import {
  Answer,
  Ask,
  Band,
  Empty,
  Flag,
  Leaf,
  LeafAction,
  Ledger,
  Mark,
  NodeLink,
  NoteLink,
  Row,
  RowAction,
  embedded,
  sectionStatus,
  typedRootCoverage,
  useGraphQL,
  useLedgerSelection,
  useSetField,
  useViewHeader,
} from "@rhizome/kit";
import { Input } from "@rhizome/ui";
import { ArrowUpRight, Check, RotateCcw } from "lucide-react";
import { useState } from "react";

type Ref = { notePath: string; kind: string; fragment: string | null; nodeId: string; structural: string | null };
type Item = {
  ref: Ref;
  title: string;
  done: boolean;
  due: string | null;
  assignee: { ref: Ref; title: string } | null;
};
type Data = { actionItem: Item[]; ontology: { currentUser: { found: boolean; path: string | null } } };

const QUERY = `query ActionBoard {
  actionItem(first: 500, sort: [{ field: "due", direction: asc }]) {
    ref { notePath kind fragment nodeId structural } title done due
    assignee { ref { notePath kind fragment nodeId structural } title }
  }
  ontology { currentUser { found path } }
}`;

const COLUMNS = [{ label: "Action item" }, { label: "Due", width: "78px", align: "end" }] as const;

const today = new Date().toLocaleDateString("en-CA");
const day = (due: string) =>
  new Date(`${due}T12:00`).toLocaleDateString("en", {
    month: "short",
    day: "numeric",
    year: due.slice(0, 4) === today.slice(0, 4) ? undefined : "numeric",
  });
const Due = ({ item }: { item: Item }) =>
  item.due && !item.done && item.due < today ? (
    <Flag tone="risk" label="past its date">
      {day(item.due)}
    </Flag>
  ) : (
    item.due && day(item.due)
  );

export default function ActionBoard() {
  const query = useGraphQL<Data>(QUERY);
  const setDone = useSetField(query.displaySession);
  const { shown } = useViewHeader(null);
  const [find, setFind] = useState("");
  const [closed, setClosed] = useState(new Set(["Done"]));

  const all = query.data?.actionItem ?? [];
  const items = all.filter((item) => item.title.toLowerCase().includes(find.trim().toLowerCase()));
  const user = query.data?.ontology.currentUser;
  const mine = (item: Item) => Boolean(user?.found) && item.assignee?.ref.notePath === user?.path;

  // One band for each person, yours first and nobody's last, then what is done.
  const groups = Object.entries(
    Object.groupBy(items, (item) => (item.done ? "Done" : (item.assignee?.title ?? "Unassigned"))),
  ).map(([title, rows = []]) => ({ title, rows }));
  const place = ({ title, rows }: (typeof groups)[number]) =>
    title === "Done" ? 3 : title === "Unassigned" ? 2 : mine(rows[0]) ? 0 : 1;
  groups.sort((a, b) => place(a) - place(b) || a.title.localeCompare(b.title));

  const visible = groups.flatMap(({ title, rows }) => (closed.has(title) ? [] : rows));
  const selection = useLedgerSelection({ ids: visible.map((item) => item.ref.nodeId), param: "item" });
  const open = visible.find((item) => item.ref.nodeId === selection.selected);
  const late = all.filter((item) => !item.done && item.due && item.due < today).length;

  const toggle = (item: Item) =>
    setDone.mutate({
      target: { ...item.ref, structuralFingerprint: item.ref.structural },
      field: "done",
      value: String(!item.done),
    });
  const flip = (item: Item) => ({
    icon: item.done ? <RotateCcw /> : <Check />,
    label: item.done ? "Reopen" : "Mark done",
  });
  const toggleBand = (title: string) =>
    setClosed((set) => new Set(set.has(title) ? [...set].filter((x) => x !== title) : [...set, title]));

  return (
    <main>
      {!shown && <h1 className="sr-only">Action Board</h1>}
      <Ledger
        label="Action items"
        what="action items"
        columns={COLUMNS}
        status={sectionStatus(query)}
        partial={
          setDone.error
            ? `Not saved: ${setDone.error.message}`
            : typedRootCoverage(query.data)?.actionItem?.nextOffset != null && "These are the first 500 action items."
        }
        selection={selection}
        answer={
          all.length > 0 && (
            <Answer
              verdict={late ? `${late} action item${late === 1 ? " is" : "s are"} late.` : "Nothing is late."}
              action={
                <Input
                  type="search"
                  className="w-44"
                  aria-label="Filter action items"
                  placeholder="Filter"
                  value={find}
                  onChange={(event) => setFind(event.target.value)}
                />
              }
            >
              {all.filter((item) => !item.done).length} open in all.
            </Answer>
          )
        }
        leaf={
          open && (
            <Leaf
              kind="Action item"
              title={open.title}
              sentence
              facts={[
                {
                  label: "Assignee",
                  value: open.assignee && <NodeLink node={open.assignee.ref}>{open.assignee.title}</NodeLink>,
                },
                { label: open.done ? "Was due" : "Due", value: <Due item={open} /> },
                { label: "Written in", value: <NoteLink path={open.ref.notePath} /> },
              ]}
              actions={
                <>
                  <LeafAction
                    icon={flip(open).icon}
                    shortcut="D"
                    disabled={setDone.isPending}
                    title={embedded ? "Stages the change until you save" : "Writes the checkbox in its note"}
                    onClick={() => toggle(open)}
                  >
                    {flip(open).label}
                  </LeafAction>
                  <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={open.ref}>
                    Open
                  </LeafAction>
                  <Ask text={`Help me with the action item “${open.title}” in ${open.ref.notePath}.\n\n`} />
                </>
              }
            />
          )
        }
      >
        {groups.map(({ title, rows }) => [
          <Band
            key={title}
            title={title}
            count={rows.length}
            open={!closed.has(title)}
            onToggle={() => toggleBand(title)}
          />,
          !closed.has(title) &&
            rows.map((item) => (
              <Row
                key={item.ref.nodeId}
                id={item.ref.nodeId}
                node={item.ref}
                wrap
                title={item.title}
                mark={
                  <Mark
                    kind="commitment"
                    fill={item.done ? "done" : mine(item) ? "solid" : "ring"}
                    label={item.done ? "Done" : mine(item) ? "Open, yours" : "Open"}
                  />
                }
                actions={<RowAction {...flip(item)} disabled={setDone.isPending} onClick={() => toggle(item)} />}
              >
                <Due item={item} />
              </Row>
            )),
        ])}
        {items.length === 0 && (
          <Empty title={find ? `Nothing matches “${find}”` : "No action items"}>
            {find
              ? "The filter reads titles only."
              : "A checkbox with the #action-item tag and an assignee, in any note, appears here."}
          </Empty>
        )}
      </Ledger>
    </main>
  );
}
