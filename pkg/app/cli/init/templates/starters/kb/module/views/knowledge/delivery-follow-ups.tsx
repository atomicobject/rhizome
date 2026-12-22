// Delivery's Follow-ups tab: who owes what by when, by when it is owed or by owner, with closed
// ones folded away below. Overdue is computed from today's date; the view writes nothing.
import { Fragment } from "react";
import {
  Answer,
  Ask,
  Band,
  Empty,
  Leaf,
  Ledger,
  Mark,
  Row,
  Segmented,
  sectionStatus,
  useLedgerSelection,
  usePageNavigation,
  useViewParams,
  useViewPreference,
} from "@rhizome/kit";
import type { ViewNodeRef } from "@rhizome/kit";
import { ListChecks, MessageSquare } from "lucide-react";
import {
  BUCKETS,
  bucketOf,
  byOwed,
  isOpen,
  meetingName,
  orgShort,
  owedLabel,
  shortDay,
  sidesOf,
} from "./lib/follow-ups.ts";
import type { FollowUp, Owner } from "./lib/follow-ups.ts";
import { plural } from "./lib/labels.ts";
import { useNativeModelSnapshot } from "./lib/modeling.ts";
import { lookup } from "./lib/records.ts";
import type { K } from "./delivery-parts.tsx";
import { REQUESTS } from "./follow-ups.tsx";
import { Gathered, PickAction } from "./asks.tsx";
import { ModelLeaf } from "./model-leaf.tsx";
import { FollowUpMark, Owed, listed } from "./model-record.tsx";
import { Pick, Tools, useFold } from "./sheet.tsx";

type Group = "date" | "owner";
const isGroup = (v: unknown): v is Group => v === "date" || v === "owner";
/** The `owner` param names an actor, or a whole organization as `org:<id>`. */
const ORG = "org:";

export function FollowUpsTab({ k, list, today }: { k: K; list: FollowUp[]; today: string }) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation(),
    native = useNativeModelSnapshot();
  const group = useViewPreference<Group>("followUpsGroup", {
    defaultValue: "date",
    validate: isGroup,
  });
  const sides = sidesOf(list, today);
  const owns = (o: Owner, id: string) =>
    id.startsWith(ORG) ? o.orgId === id.slice(ORG.length) : o.id === id;
  const asked = typeof params.owner === "string" ? params.owner : "";
  // An owner left in the URL from another product owes nothing here, so it filters nothing.
  const who = asked && list.some((f) => f.owners.some((o) => owns(o, asked))) ? asked : "";
  const shown = list
    .filter((f) => !who || f.owners.some((o) => owns(o, who)))
    .sort(byOwed(today));
  const open = shown.filter(isOpen),
    closed = shown.filter((f) => !isOpen(f));
  const overdue = open.filter((f) => bucketOf(f, today) === "overdue").length;

  // Shared by two owners, a follow-up is listed under the first and names the other in its row.
  const owners = new Map<string, { owner: Owner; rows: FollowUp[] }>();
  for (const f of open) {
    const owner = f.owners.find((o) => !who || owns(o, who)) ?? NOBODY;
    const g = owners.get(owner.id) ?? { owner, rows: [] };
    g.rows.push(f);
    owners.set(owner.id, g);
  }
  const bands =
    group.value === "owner"
      ? [...owners.values()]
          .sort((a, b) => b.rows.length - a.rows.length || a.owner.name.localeCompare(b.owner.name))
          .map(({ owner, rows }) => ({
            id: owner.id,
            title: owner.name,
            note: owner.orgName && orgShort(owner.orgName),
            owner: owner === NOBODY ? undefined : owner,
            rows,
          }))
      : BUCKETS.map((b) => ({
          id: b.id as string,
          title: b.label,
          note: undefined,
          owner: undefined,
          rows: open.filter((f) => bucketOf(f, today) === b.id),
        })).filter((b) => b.rows.length);

  const fold = useFold("item", (id) => closed.some((f) => f.id === id), !open.length);
  const selection = useLedgerSelection({
    ids: [...bands.flatMap((b) => b.rows), ...(fold.open ? closed : [])].map((f) => f.id),
    param: "item",
  });
  const selected = shown.find((f) => f.id === selection.selected);

  const row = (f: FollowUp, band?: Owner) => {
    const others = band ? f.owners.filter((o) => o.id !== band.id) : [];
    const owed = owedLabel(f, today).text.replace(" · ", ", ");
    return (
      <Row
        key={f.id}
        id={f.id}
        node={f.ref?.kind ? (f.ref as ViewNodeRef) : undefined}
        mark={<FollowUpMark f={f} />}
        title={
          <>
            {f.headline} <Gathered id={f.id} />
          </>
        }
        wrap
        detail={[
          others.length > 0 && `With ${listed(others.map((o) => o.name))}`,
          f.meeting && `Promised at ${meetingName(f.meeting)}`,
          (f.meeting?.date ?? f.promisedOn) && shortDay(f.meeting?.date ?? f.promisedOn),
        ]
          .filter(Boolean)
          .join(", ")}
        actions={
          isOpen(f) && (
            <PickAction
              item={{
                id: f.id,
                title: f.headline,
                task: "Draft a reminder",
                prompt: REQUESTS.remind(f, today),
              }}
            />
          )
        }
      >
        {[
          ...(group.value === "owner" ? [] : [listed(f.owners.map((o) => o.name))]),
          // The band that says Overdue already says it.
          band ? <Owed key="owed" f={f} today={today} /> : owed,
        ]}
      </Row>
    );
  };
  const load = sides
    .filter((s) => s.open)
    .map((s) => `${orgShort(s.name)} owes ${s.open}`);
  return (
    <Ledger
      label="Follow-ups"
      what="follow-ups"
      status={k.status}
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "Follow-up" },
        ...(group.value === "owner"
          ? []
          : [{ label: "Owed by", width: "136px" }]),
        { label: "Owed", width: "170px" },
      ]}
      answer={
        <>
          {open.length > 0 && (
            <Answer
              mark={<Mark kind="commitment" fill="ring" label="Open" />}
              verdict={
                overdue
                  ? `${overdue} of ${plural(open.length, "open follow-up")} ${overdue === 1 ? "is" : "are"} overdue.`
                  : `${plural(open.length, "follow-up")} ${open.length === 1 ? "is" : "are"} open, none of them overdue.`
              }
              after={!who && load.length > 1 ? `${listed(load)}.` : undefined}
              action={
                <Ask
                  text={REQUESTS.sweep(open, today)}
                  label="Check what is done"
                  icon={<ListChecks />}
                  shortcut={null}
                  end={false}
                />
              }
            />
          )}
          {list.length > 0 && (
            <Tools>
              <Segmented
                label="Group by"
                showLabel
                value={group.value}
                onChange={(v) => void group.set(v as Group).catch(() => undefined)}
                options={[
                  { value: "date", label: "When owed" },
                  { value: "owner", label: "Owner" },
                ]}
              />
              <Pick
                label="Owed by"
                all="Everyone"
                clear="the owner filter"
                value={who}
                shown={sides
                  .flatMap((s) => [
                    { id: `${ORG}${s.id}`, name: orgShort(s.name) },
                    ...s.owners.map((o) => o.owner),
                  ])
                  .find((o) => o.id === who)?.name}
                options={sides.flatMap((s) => [
                  {
                    value: `${ORG}${s.id}`,
                    label: `All of ${orgShort(s.name)}`,
                    count: s.open || undefined,
                    group: s.name,
                  },
                  ...s.owners.map((o) => ({
                    value: o.owner.id,
                    label: o.owner.name,
                    count: o.open || undefined,
                    group: s.name,
                  })),
                ])}
                onChange={(v) => setViewParams({ owner: v })}
              />
              {k.products}
            </Tools>
          )}
        </>
      }
      leaf={
        selected &&
        (native.loading ? (
          <Leaf
            key={selected.id}
            kind="Follow-up"
            title={selected.headline}
            sentence
            status={sectionStatus(native.query)}
            what="this follow-up"
          />
        ) : (
          <ModelLeaf
            key={selected.id}
            snap={native}
            record={
              lookup(native, selected.id) ??
              ({ kbId: selected.id, headline: selected.headline, ref: selected.ref } as never)
            }
            pick={isOpen(selected)}
          />
        ))
      }
    >
      {bands.map((b) => (
        <Fragment key={b.id}>
          <Band title={b.title} count={b.rows.length} note={b.note}>
            {b.owner && b.rows.length > 1 && (
              <Ask
                text={REQUESTS.remindOwner(b.owner, b.rows, today)}
                label="One reminder"
                icon={<MessageSquare />}
                shortcut={null}
                end={false}
              />
            )}
          </Band>
          {b.rows.map((f) => row(f, b.owner))}
        </Fragment>
      ))}
      {closed.length > 0 && (
        <Fragment key="closed">
          <Band
            title="Done and dropped"
            count={closed.length}
            open={fold.open}
            onToggle={fold.toggle}
          />
          {fold.open && closed.map((f) => row(f))}
        </Fragment>
      )}
      {!shown.length && (
        <Empty title={k.product ? "Nothing is owed for this product" : "Nothing is owed"}>
          A promise someone made in a meeting shows here with who owes it and by when.
        </Empty>
      )}
    </Ledger>
  );
}
const NOBODY: Owner = { id: "", name: "Nobody is named", orgId: "", orgName: "", home: false };
