// The decision log: every decision a decisions.md records, by month or by who
// confirmed it, and the decision claims no entry links yet, each with the entry it would make.
import { Fragment, useMemo, useState } from "react";
import {
  Answer,
  Ask,
  Band,
  Empty,
  Leaf,
  Ledger,
  Mark,
  NoteLink,
  Row,
  Section,
  useLedgerSelection,
} from "@rhizome/kit";
import { REQUESTS, draftEntry, draftText } from "./lib/decision-requests.ts";
import type { Claim, LogEntry } from "./lib/decisions.ts";
import { listed, plural, sentence } from "./lib/labels.ts";
import type { OAssertion } from "./lib/site.ts";
import type { Data } from "./decisions.tsx";
import { ClaimItem, LOG, Linked, saidBy, uniq } from "./decisions-parts.tsx";
import type { Shared } from "./decisions-parts.tsx";
import { ClaimLeaf } from "./leaves.tsx";
import { MoreTasks, Tasks } from "./asks.tsx";
import { DateValue } from "./parts.tsx";
import { Tools, useFold } from "./sheet.tsx";

type Entry = {
  id: string;
  title: string;
  date: string;
  by: string;
  revisit: boolean;
  file: LogEntry & { path: string };
};

const MONTH = new Intl.DateTimeFormat("en-US", { month: "long", year: "numeric", timeZone: "UTC" });
const NO_DATE = "No date";
const NOBODY = "Nobody recorded";
const monthOf = (date: string) => {
  const at = Date.parse(date);
  return Number.isFinite(at) ? MONTH.format(at) : NO_DATE;
};
const Missing = ({ children = "Not recorded" }: { children?: string }) => (
  <span className="ak-none">{children}</span>
);

const keyOf = (e: LogEntry) => `${e.date} — ${e.title}`;

/** Every entry of these log files, the newest first. */
function logEntries(logs: Data["logs"]): Entry[] {
  const seen = new Map<string, number>();
  return logs
    .flatMap((file) =>
      file.entries.map((e): Entry => {
        const key = keyOf(e);
        const n = seen.get(key) ?? 0;
        seen.set(key, n + 1);
        return {
          // Two entries may share a date and a title; a link names the first.
          id: n ? `${key} (${n + 1})` : key,
          title: e.title,
          date: e.date,
          by: e.confirmedBy ?? "",
          revisit: !!e.revisitIf,
          file: { ...e, path: file.path },
        };
      }),
    )
    .sort((a, b) => b.date.localeCompare(a.date));
}

export function LogTab({
  k,
  decisions,
  logs,
  logged,
}: {
  k: Shared;
  decisions: Claim[];
  logs: Data["logs"];
  logged: Set<string>;
}) {
  const [group, setGroup] = useState<"date" | "by">("date");
  const entries = useMemo(() => logEntries(logs), [logs]);
  const unlogged = useMemo(
    () =>
      decisions
        .filter((c) => !logged.has(c.path))
        .sort((a, b) => (b.date ?? "").localeCompare(a.date ?? "")),
    [decisions, logged],
  );
  const bandOf = (e: Entry) => (group === "date" ? monthOf(e.date) : e.by || NOBODY);
  const bands = uniq(entries.map(bandOf));
  if (group === "by")
    bands.sort((a, b) => Number(a === NOBODY) - Number(b === NOBODY) || a.localeCompare(b));
  const waiting = useFold("item", (id) => unlogged.some((c) => c.path === id), !entries.length);
  const selection = useLedgerSelection({
    ids: [
      ...(waiting.open ? unlogged.map((c) => c.path) : []),
      ...bands.flatMap((b) => entries.filter((e) => bandOf(e) === b).map((e) => e.id)),
    ],
    param: "item",
  });
  const entry = entries.find((e) => e.id === selection.selected);
  const claim = unlogged.find((c) => c.path === selection.selected);
  const logPath = (c: Claim) => {
    const [product, ...others] = c.products.filter((name) => name !== "*");
    const chosen = k.product || (others.length === 0 ? product : undefined) || k.d.selectedProduct;
    if (chosen && chosen === k.d.selectedProduct) return `products/${chosen}/${LOG}`;
    return logs.find((file) => chosen && file.product === chosen)?.path ?? LOG;
  };
  const named = entries.some((e) => e.by);
  const row = (e: Entry) => (
    <Row
      key={e.id}
      id={e.id}
      mark={<Mark kind="decision" fill="done" label="Decided" />}
      title={e.title}
      wrap
    >
      {[
        ...(named ? [group === "date" && e.by] : []),
        e.date && <DateValue key="date" value={e.date} short />,
      ]}
    </Row>
  );
  const unconfirmed = entries.filter((e) => !e.by).length;
  const noRevisit = entries.filter((e) => !e.revisit).length;
  const gaps = listed(
    [
      unconfirmed &&
        `${unconfirmed} ${unconfirmed === 1 ? "names" : "name"} nobody who confirmed ${unconfirmed === 1 ? "it" : "them"}`,
      noRevisit && `${noRevisit} ${noRevisit === 1 ? "does" : "do"} not say when to revisit`,
    ].filter((g) => typeof g === "string"),
  );
  const waits = unlogged.length
    ? `${plural(unlogged.length, "decision claim")} ${unlogged.length === 1 ? "is" : "are"} not in it yet.`
    : decisions.length
      ? "Every decision claim is in it."
      : undefined;
  const sort = (field: "date" | "by") =>
    ({
      sort: group === field ? (field === "date" ? "descending" : "ascending") : undefined,
      onSort: () => setGroup(field),
    }) as const;
  return (
    <Ledger
      label="Decision log"
      what="the decision log"
      partial={k.partial}
      selection={selection}
      columns={[
        { label: "Decision" },
        ...(named
          ? [{ label: "Confirmed by", width: "150px", narrow: "hide" as const, ...sort("by") }]
          : []),
        { label: "Decided", width: "72px", align: "end", ...sort("date") },
      ]}
      answer={
        <>
          {(entries.length > 0 || unlogged.length > 0) && (
            <Answer
              mark={<Mark kind="decision" fill="done" label="Decided" />}
              verdict={
                entries.length
                  ? `${plural(entries.length, "decision")} ${entries.length === 1 ? "is" : "are"} in the log.`
                  : "No decision is in the log yet."
              }
              after={[waits, gaps && `${gaps}.`].filter(Boolean).join(" ")}
            />
          )}
          {k.products && <Tools>{k.products}</Tools>}
        </>
      }
      foot={
        logs.length > 0 && (
          <span>
            From{" "}
            {logs.map((file, i) => (
              <Fragment key={file.path}>
                {i > 0 && ", "}
                <NoteLink path={file.path}>{file.path}</NoteLink>
              </Fragment>
            ))}
          </span>
        )
      }
      leaf={
        entry ? (
          <EntryLeaf key={entry.id} k={k} e={entry} />
        ) : (
          claim && <DraftLeaf key={claim.path} k={k} claim={claim} logPath={logPath(claim)} />
        )
      }
    >
      {unlogged.length > 0 && (
        <Fragment key="unlogged">
          <Band
            title="Not in the log yet"
            count={unlogged.length}
            open={waiting.open}
            onToggle={waiting.toggle}
          />
          {waiting.open &&
            unlogged.map((c) => (
              <Row
                key={c.path}
                id={c.path}
                mark={<Mark kind="decision" fill="half" label="Not in the log yet" />}
                title={c.headline}
                wrap
                detail={[
                  c.superseded && "Superseded by a newer claim",
                  saidBy(c) && `Said by ${saidBy(c)}`,
                ]
                  .filter(Boolean)
                  .join(". ")}
              >
                {[
                  ...(named ? [null] : []),
                  c.date && <DateValue key="date" value={c.date} short />,
                ]}
              </Row>
            ))}
        </Fragment>
      )}
      {bands.map((band) => {
        const list = entries.filter((e) => bandOf(e) === band);
        return (
          <Fragment key={band}>
            <Band title={band} count={list.length} />
            {list.map(row)}
          </Fragment>
        );
      })}
      {!entries.length && !unlogged.length && (
        <Empty
          title={logs.length ? "Nothing is in the log yet" : "This KB has no decision log yet"}
        >
          A decision recorded in {LOG} shows here, the newest first.
        </Empty>
      )}
    </Ledger>
  );
}

/** A logged decision, as its file has it. */
function EntryLeaf({ k, e: { file } }: { k: Shared; e: Entry }) {
  const [why, ...facts] = entryFacts(k, file);
  return (
    <Leaf
      kind={
        <>
          <Mark kind="decision" fill="done" label="Decided" /> Log entry
        </>
      }
      aside={<DateValue value={file.date} />}
      title={file.title}
      sentence
      lead={file.why && why.value}
      facts={file.why ? facts : [why, ...facts]}
      actions={
        <Ask
          text={`Using the ao-kb-rhizome skill, help me with the decision log entry "${keyOf(file)}" in ${file.path}: `}
        />
      }
    />
  );
}

/** An entry's lines, each missing one said as missing. */
const entryFacts = (k: Shared, file: LogEntry & { path: string }) => [
  { label: "Why", value: file.why ? <Linked k={k} text={file.why} /> : <Missing /> },
  { label: "Rejected", value: file.rejected ? <Linked k={k} text={file.rejected} /> : <Missing /> },
  {
    label: "Revisit if",
    value: file.revisitIf ? <Linked k={k} text={file.revisitIf} /> : <Missing />,
  },
  { label: "Confirmed by", value: file.confirmedBy ?? <Missing>Not confirmed yet</Missing> },
  { label: "Kept in", value: <NoteLink path={file.path}>{file.path}</NoteLink> },
];

/** A decision claim no log entry links, with the entry it would make. Only what the claim says is
 * filled; the rest is named as missing for a person to supply. */
function DraftLeaf({ k, claim, logPath }: { k: Shared; claim: Claim; logPath: string }) {
  const own = k.site.byPath.get(claim.path) as OAssertion | undefined;
  const draft = draftEntry(claim);
  if (!own) return null;
  const tasks = [
    { label: "Draft entry", prompt: REQUESTS.logDraft(claim, logPath) },
    { label: "Append entry", prompt: REQUESTS.logAppend(claim, draftText(draft), logPath) },
  ];
  return (
    <ClaimLeaf
      claim={own}
      site={k.site}
      states={claim.superseded ? ["Superseded"] : []}
      ask={<Tasks tasks={tasks} />}
    >
      <Section
        title="The entry it would make"
        info="Filled from the claim alone. The agent appends it only once you name who confirmed it."
      >
        <dl className="ak-saved">
          {[
            ["Heading", draft.heading.replace(/^## /, "")],
            ["Why", <Linked key="why" k={k} text={draft.why} />],
            ["Rejected", draft.rejected ?? <Missing>The claim does not say</Missing>],
            ["Revisit if", draft.revisitIf ?? <Missing>The claim does not say</Missing>],
            ["Confirmed by", <Missing key="by">Needs a name</Missing>],
            ["Said by", draft.saidBy],
            ["Goes in", logPath],
          ].map(([label, value], i) => (
            <div key={i}>
              <dt>{label}</dt>
              <dd>{value}</dd>
            </div>
          ))}
        </dl>
      </Section>
      {claim.connections.length > 0 && (
        <Section title="Linked claims" count={claim.connections.length}>
          <ul>
            {claim.connections.map((c) => (
              <ClaimItem
                key={`${c.relation}:${c.slug}`}
                k={k}
                slug={c.slug}
                note={sentence(c.relation)}
              />
            ))}
          </ul>
        </Section>
      )}
      <MoreTasks tasks={tasks} />
    </ClaimLeaf>
  );
}
