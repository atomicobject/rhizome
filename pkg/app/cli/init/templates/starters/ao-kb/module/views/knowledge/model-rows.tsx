// Model records as a list: a band per kind, each record in its own words with the claims it cites,
// and the open one beside them. System's perspectives, the model record lists and Delivery's
// follow-ups all read here.
import { Fragment, useState } from "react";
import type { ReactNode } from "react";
import {
  Band,
  Flag,
  Ledger,
  Row,
  Segmented,
  useLedgerSelection,
  usePageNavigation,
  useViewParams,
} from "@rhizome/kit";
import type { SectionStatus, ViewNodeRef } from "@rhizome/kit";
import { refKey } from "./lib/knowledge.ts";
import type { Ref } from "./lib/knowledge.ts";
import { capital, plural, sentence } from "./lib/labels.ts";
import { inWords, isId, kindLabel, today, unsupported } from "./lib/lenses.ts";
import type { ModelRow } from "./lib/lenses.ts";
import { isOpenFollowUpStatus } from "./lib/model.ts";
import { shortDate } from "./lib/replacements.ts";
import { ModelLeaf } from "./model-leaf.tsx";
import { ModelMark } from "./model-record.tsx";
import { Find, Pick, Tools } from "./sheet.tsx";

export const rowKey = (r: ModelRow) => refKey(r.ref);
/** What a row is called: its own words, or its identifier in words. */
export const rowTitle = (r: ModelRow) => r.headline ?? inWords(r.title);
const factOf = (r: ModelRow, label: string) => r.facts.find((f) => f.label === label)?.value;

/** Several kinds of record, or one: bands start open until this many rows show. */
const OPEN_ROWS = 60;
export type RowBand = {
  id: string;
  title: string;
  rows: ModelRow[];
  under?: string;
  note?: ReactNode;
};

/** Bands that start open until the page has enough rows, and for the record a link names. */
function useBands(bands: RowBand[]) {
  const named = useViewParams().record;
  const [set, setSet] = useState<Record<string, boolean>>({});
  let rows = 0;
  return bands
    .filter((b) => b.rows.length)
    .map((b, i) => {
      const fits = i === 0 || rows + b.rows.length <= OPEN_ROWS;
      const open = set[b.id] ?? (fits || b.rows.some((r) => rowKey(r) === named));
      if (open) rows += b.rows.length;
      return { ...b, open, toggle: () => setSet((all) => ({ ...all, [b.id]: !open })) };
    });
}

/** What says more of a record than its name: what it is for, then its short facts. */
function about(r: ModelRow) {
  const facts = r.facts
    .filter((f) => f.label !== "stage" && f.value.toLowerCase() !== kindLabel(r.kind).toLowerCase())
    .map((f) =>
      f.label === "by"
        ? `by ${f.value}`
        : isId(f.value) && !f.value.includes("/")
          ? inWords(f.value)
          : f.value,
    );
  return capital([...facts, r.summary].filter(Boolean).join(", "));
}

export const matches = (r: ModelRow, find: string) =>
  `${r.headline ?? ""} ${r.title} ${r.id ?? ""} ${r.summary ?? ""}`
    .toLowerCase()
    .includes(find.trim().toLowerCase());

export function ModelLedger({
  label,
  bands,
  status,
  partial,
  onRetry,
  answer,
  foot,
  chart,
  last,
  children,
}: {
  label: string;
  bands: RowBand[];
  status: SectionStatus;
  partial?: ReactNode;
  onRetry?: () => void;
  answer?: ReactNode;
  foot?: ReactNode;
  /** Draws the rows above them. It keeps the page's whole width until a record is chosen. */
  chart?: (chosen: string | undefined, choose: (ref: Ref) => void) => ReactNode;
  /** A number this list ranks by, in the last column in place of the claims each record cites. */
  last?: { label: string; of: (r: ModelRow) => number | undefined };
  /** What the list says when it has no rows. */
  children?: ReactNode;
}) {
  const shown = useBands(bands);
  const rows = shown.flatMap((b) => (b.open ? b.rows : []));
  const selection = useLedgerSelection({
    ids: status.status === "ready" ? rows.map(rowKey) : [],
    param: "record",
  });
  const named = typeof useViewParams().record === "string";
  const selected = chart && !named ? undefined : selection.selected;
  const open = rows.find((r) => rowKey(r) === selected);
  const every = shown.flatMap((b) => b.rows);
  // A column that would be blank all the way down is left out.
  const stands = every.some((r) => r.horizon || r.status);
  const cites = !last && every.some((r) => r.claims !== null);
  return (
    <Ledger
      label={label}
      what="the model records"
      status={status}
      partial={partial}
      onRetry={onRetry}
      selection={{ ...selection, selected }}
      columns={[
        { label: "Record" },
        ...(stands ? [{ label: "How it stands", width: "112px", narrow: "hide" as const }] : []),
        ...(cites ? [{ label: "Claims", width: "56px", align: "end" as const }] : []),
        ...(last ? [{ label: last.label, width: "72px", align: "end" as const }] : []),
      ]}
      answer={
        <>
          {answer}
          {chart?.(selected, (ref) => selection.select(refKey(ref), { push: true }))}
        </>
      }
      foot={foot}
      leaf={open && <ModelLeaf key={rowKey(open)} node={open.ref} title={rowTitle(open)} />}
    >
      {shown.map((b, i) => (
        <Fragment key={b.id}>
          {b.under && b.under !== shown[i - 1]?.under && (
            <Band
              title={b.under}
              count={shown
                .filter((o) => o.under === b.under)
                .reduce((n, o) => n + o.rows.length, 0)}
            />
          )}
          {(shown.length > 1 || b.under) && (
            <Band
              title={b.title}
              count={b.rows.length}
              note={b.note}
              depth={b.under ? 1 : 0}
              open={b.open}
              onToggle={b.toggle}
            />
          )}
          {b.open &&
            b.rows.map((r) => (
              <Row
                key={rowKey(r)}
                id={rowKey(r)}
                node={r.ref as ViewNodeRef}
                mark={<ModelMark kind={r.kind} status={r.status} />}
                title={rowTitle(r)}
                detail={about(r) || undefined}
              >
                {[
                  ...(stands
                    ? [[r.status, r.horizon].filter(Boolean).map(sentence).join(", ") || null]
                    : []),
                  ...(cites ? [r.claims || (unsupported(r) ? "None" : null)] : []),
                  ...(last ? [last.of(r) ?? null] : []),
                ]}
              </Row>
            ))}
        </Fragment>
      ))}
      {!shown.length && children}
    </Ledger>
  );
}

// ---- Follow-ups

export const isOpen = (r: ModelRow) => isOpenFollowUpStatus(r.status);
export const isOverdue = (r: ModelRow) => r.facts.some((f) => f.tone === "risk");
const GROUPS = [
  { value: "owner", label: "Owner" },
  { value: "when", label: "When" },
  { value: "status", label: "Status" },
];
const NOT_SET: Record<string, string> = {
  owner: "Nobody is named",
  when: "No time is set",
  status: "No status is set",
};
const byDue = (a: ModelRow, b: ModelRow) =>
  (factOf(a, "due") ?? "9999").localeCompare(factOf(b, "due") ?? "9999") ||
  rowTitle(a).localeCompare(rowTitle(b));

/** Follow-ups as a working list: what is overdue, what is due today, then the rest in groups, with
 * the finished ones folded away. The group, the owner and the open one are on the link. */
export function FollowUps({
  rows,
  status,
  partial,
  answer,
  picks,
  foot,
  children,
}: {
  rows: ModelRow[];
  status: SectionStatus;
  partial?: ReactNode;
  answer?: ReactNode;
  /** The page's own filters, beside the owner's. */
  picks?: ReactNode;
  foot?: ReactNode;
  children?: ReactNode;
}) {
  const params = useViewParams(),
    { setViewParams } = usePageNavigation();
  const group = GROUPS.some((g) => g.value === params.group) ? String(params.group) : "owner";
  const [closedOpen, setClosedOpen] = useState<boolean>();
  const ownerOf = (r: ModelRow) => factOf(r, "owner") ?? NOT_SET.owner;
  const last = (label: string) => (a: string, b: string) =>
    Number(a === NOT_SET[label]) - Number(b === NOT_SET[label]) || a.localeCompare(b);
  const owners = [...new Set(rows.map(ownerOf))].sort(last("owner"));
  // An owner left on the link from another product owes nothing here, so it filters nothing.
  const owner = owners.find((o) => o === params.owner) ?? "";
  const mine = (owner ? rows.filter((r) => ownerOf(r) === owner) : rows).slice().sort(byDue);
  const open = mine.filter(isOpen),
    closed = mine.filter((r) => !isOpen(r));
  const overdue = open.filter(isOverdue);
  const now = today();
  const due = open.filter((r) => !isOverdue(r) && factOf(r, "due") === now);
  const lead = new Set([...overdue, ...due]);
  const keyOf = (r: ModelRow) => {
    if (group === "owner") return ownerOf(r);
    const value =
      group === "status"
        ? [r.status, factOf(r, "triage")].filter(Boolean).join(", ")
        : factOf(r, group);
    return value ? sentence(value) : NOT_SET[group];
  };
  const rest = open.filter((r) => !lead.has(r));
  const bands = [
    { id: "overdue", title: "Overdue", rows: overdue },
    { id: "today", title: "Due today", rows: due },
    ...[...new Set(rest.map(keyOf))]
      .sort(last(group))
      .map((title) => ({ id: `of:${title}`, title, rows: rest.filter((r) => keyOf(r) === title) })),
  ].filter((b) => b.rows.length);
  const showClosed =
    closedOpen ?? (!open.length || closed.some((r) => rowKey(r) === params.record));
  const listed = [...bands.flatMap((b) => b.rows), ...(showClosed ? closed : [])];
  const selection = useLedgerSelection({
    ids: status.status === "ready" ? listed.map(rowKey) : [],
    param: "record",
  });
  const chosen = listed.find((r) => rowKey(r) === selection.selected);
  const row = (r: ModelRow) => {
    const date = factOf(r, "due");
    return (
      <Row
        key={rowKey(r)}
        id={rowKey(r)}
        node={r.ref as ViewNodeRef}
        mark={<ModelMark kind="follow-up" status={r.status} />}
        title={rowTitle(r)}
        wrap
        detail={
          [
            factOf(r, "triage") && sentence(factOf(r, "triage")),
            r.quote?.by && `said by ${r.quote.by}`,
            r.quote?.on && shortDate(r.quote.on),
          ]
            .filter(Boolean)
            .join(", ")
            .replace(/^./, (c) => c.toUpperCase()) || r.summary
        }
      >
        {ownerOf(r)}
        {isOverdue(r) ? (
          <Flag tone="risk" label="Past its date">
            {shortDate(date)}
          </Flag>
        ) : date === now ? (
          "Today"
        ) : (
          (shortDate(date) ?? (factOf(r, "when") && sentence(factOf(r, "when"))) ?? null)
        )}
      </Row>
    );
  };
  return (
    <Ledger
      label="Follow-ups"
      what="follow-ups"
      status={status}
      partial={partial}
      selection={selection}
      columns={[
        { label: "Follow-up" },
        { label: "Owner", width: "136px" },
        { label: "Due", width: "92px", align: "end" },
      ]}
      answer={
        <>
          {answer}
          {rows.length > 0 && (
            <Tools>
              <Segmented
                label="Group by"
                showLabel
                value={group}
                onChange={(v: string) => setViewParams({ group: v === "owner" ? null : v })}
                options={GROUPS}
              />
              {(owners.length > 1 || owner) && (
                <Pick
                  label="Owner"
                  all="Everyone"
                  clear="the owner filter"
                  value={owner}
                  options={owners.map((o) => ({
                    value: o,
                    label: o,
                    count: rows.filter((r) => isOpen(r) && ownerOf(r) === o).length || undefined,
                  }))}
                  onChange={(v) => setViewParams({ owner: v })}
                />
              )}
              {picks}
            </Tools>
          )}
        </>
      }
      foot={foot}
      leaf={chosen && <ModelLeaf key={rowKey(chosen)} node={chosen.ref} title={rowTitle(chosen)} />}
    >
      {bands.map((b) => (
        <Fragment key={b.id}>
          <Band title={b.title} count={b.rows.length} />
          {b.rows.map(row)}
        </Fragment>
      ))}
      {closed.length > 0 && (
        <Fragment key="closed">
          <Band
            title="Done and dropped"
            count={closed.length}
            open={showClosed}
            onToggle={() => setClosedOpen(!showClosed)}
          />
          {showClosed && closed.map(row)}
        </Fragment>
      )}
      {!rows.length && children}
    </Ledger>
  );
}
/** How many follow-ups are open and late, in a sentence. */
export function followUpStanding(rows: ModelRow[]) {
  const open = rows.filter(isOpen),
    late = open.filter(isOverdue).length,
    nobody = open.filter((r) => !factOf(r, "owner") || /^unassigned$/i.test(factOf(r, "owner")!)),
    undated = open.filter((r) => !factOf(r, "due"));
  return {
    open,
    late,
    verdict: !open.length
      ? "Nothing is owed."
      : late
        ? `${late} of ${plural(open.length, "open follow-up")} ${late === 1 ? "is" : "are"} overdue.`
        : `${plural(open.length, "follow-up")} ${open.length === 1 ? "is" : "are"} open, none of them overdue.`,
    rest: [
      nobody.length && `${nobody.length} ${nobody.length === 1 ? "has" : "have"} no owner`,
      undated.length && `${undated.length} ${undated.length === 1 ? "has" : "have"} no due date`,
    ].filter(Boolean) as string[],
  };
}

/** Records due now, near or later. */
export function HorizonPick({ horizon, horizons }: { horizon: string; horizons: string[] }) {
  const { setViewParams } = usePageNavigation();
  return (
    <Pick
      label="Horizon"
      all="Any horizon"
      clear="the horizon filter"
      value={horizon}
      shown={sentence(horizon)}
      options={horizons.map((h) => ({ value: h, label: sentence(h) }))}
      onChange={(v) => setViewParams({ horizon: v, record: null })}
    />
  );
}

/** The search every list of model records has, its page's own filters, and what they leave. */
export function ModelTools({
  rows,
  find,
  picks,
  count,
}: {
  rows: number;
  find: string;
  picks?: ReactNode;
  count?: ReactNode;
}) {
  const { setViewParams } = usePageNavigation();
  return (
    <Tools>
      <Find
        value={find}
        placeholder={`Find one of ${plural(rows, "record")}`}
        onChange={(v) => setViewParams({ find: v || null })}
      />
      {picks}
      {count}
    </Tools>
  );
}
