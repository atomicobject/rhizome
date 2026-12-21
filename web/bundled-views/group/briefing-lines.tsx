// The bands the group, type, and interface Briefings share, from one model:
//
// - findingBand: records with validation issues or a value the schema flags,
//   each once with every finding on it, or by check for a maintainer.
// - activeBand: records in an active lifecycle stage, newest change first.
// - checkBand: the optional checks, one row each.
// - changeBands: what changed, by day, with records saved together as one row;
//   dayBands and savedLine do the same for the All notes Briefing's notes.
// - QuietAnswer: what a page says when nothing is flagged, and when it cannot tell.
import {
  Answer,
  Flag,
  LeafAction,
  LeafItem,
  Mark,
  RelativeTime,
  StatusMark,
  openIssues,
  useTypeColors,
  useValidationSummaries,
  type EnumValueDoc,
} from "@rhizome/kit";
import { useQuery } from "@tanstack/react-query";
import {
  Clock3,
  Ellipsis,
  Layers,
  Link2,
  ListChecks,
  PenLine,
  TriangleAlert,
  Unlink,
  type LucideIcon,
} from "lucide-react";
import type { ReactNode } from "react";

import { STALE_DAYS, inMotion, type AttentionSignal } from "./activity.ts";
import { isJsonObject, isString, type JsonValue } from "./api.ts";
import {
  ListLeaf,
  RecordLeaf,
  openLines,
  pathLines,
  type Item,
  type Line,
  type LineBand,
  type Subject,
} from "./briefing-ledger.tsx";
import { lower, memberOf, plural, typeLabelOf } from "./briefing-parts.tsx";
import {
  changeDays,
  dayTitle,
  shortDay,
  sparse,
  splitDays,
  type Change,
  type ChangeDay,
} from "./changes.ts";
import {
  listWords,
  recordContext,
  type Flag as RecordFlag,
  type RecordFindings,
} from "./findings.ts";
import { findingText, issueKind, type Finding } from "./issue-text.ts";
import { getJSON } from "./load.ts";
import {
  fieldLabel,
  lifecycleValue,
  memberLabel,
  type GroupModel,
  type GroupRecord,
} from "./model.ts";
import type { useRememberedOpen } from "./remembered.ts";
import { checkedPhrase, useCheckedTime } from "./validation-freshness.tsx";

const NO_SCOPES: Parameters<typeof useValidationSummaries>[0] = [];

/** Rows a band lists before one row stands for the rest. */
const ROWS = 8;

/** Rows of changes listed by day before the rest wait under "Earlier". */
const CHANGE_ROWS = 24;

/** Findings listed for one record before Problems takes over. */
const PER_RECORD = 6;

const DAY = 86_400_000;

type Colors = ReturnType<typeof useTypeColors>;

/** What the bands of one page are built from. */
export type Page = {
  model: GroupModel;
  colors: Colors;
  now: number;
  remembered: ReturnType<typeof useRememberedOpen>;
  /** Opens several records elsewhere, such as the type's Table; a `LeafAction`. */
  openAll?: (records: readonly GroupRecord[]) => ReactNode;
};

export const capital = (text: string) => text.charAt(0).toUpperCase() + text.slice(1);

const valueLabel = (value: EnumValueDoc) => value.label ?? fieldLabel(value.name);

/** A 16px outline icon for the mark column. */
export const glyph = (Icon: LucideIcon, className?: string) => (
  <Icon size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden="true" className={className} />
);

/** "AGENTS, Architecture and 7 more". */
const titlesOf = (records: readonly { title: string }[]) =>
  records.length > 3
    ? `${records[0].title}, ${records[1].title} and ${records.length - 2} more`
    : listWords(records.map((record) => record.title));

const nounOf = (records: readonly GroupRecord[]) =>
  records.every((record) => record.ref.kind === "NOTE")
    ? plural(records.length, "note", "notes")
    : plural(records.length, "record", "records");

/* ---- One record ---- */

/** A record wears its member's colour, the one the sidebar and the strip use. */
const typeDot = ({ model, colors }: Page, record: GroupRecord) => (
  <Mark kind="type" fill="solid" color={colors(record.member)} label={typeLabelOf(model, record)} />
);

/** The record's lifecycle mark, else its type's dot. */
function statusMark(page: Page, record: GroupRecord) {
  const member = memberOf(page.model, record.member);
  const value = member ? lifecycleValue(member, record) : null;

  return member?.lifecycle && value !== null ? (
    <StatusMark value={value} values={member.lifecycle.values} hideLabel />
  ) : (
    typeDot(page, record)
  );
}

export const ageOf = (record: Pick<GroupRecord, "updatedAt">) =>
  record.updatedAt === null ? null : <RelativeTime value={record.updatedAt} />;

/** Records as a leaf lists them: a mark, the title, and the age or `note`. */
const recordItems = (
  page: Page,
  records: readonly GroupRecord[],
  note: (record: GroupRecord) => ReactNode = ageOf,
): Item[] =>
  records.map((record) => ({
    key: record.key,
    title: record.title,
    node: record.ref,
    mark: statusMark(page, record),
    note: note(record),
  }));

/** The open record, named and coloured as the model does. */
export function MemberLeaf({
  page: { model, colors },
  record,
  ...leaf
}: {
  page: Page;
  record: GroupRecord;
  finding?: ReactNode;
  actions?: ReactNode;
  ask?: string;
}) {
  const subject: Subject = {
    ref: record.ref,
    title: record.title,
    type: record.type,
    typeLabel: typeLabelOf(model, record),
    updatedAt: record.updatedAt,
    color: colors(record.member),
  };

  return (
    <RecordLeaf
      subject={subject}
      summary={record.summary}
      labelOf={(type) =>
        type ? (model.typeLabels.get(type)?.label ?? fieldLabel(type)) : "Untyped note"
      }
      {...leaf}
    />
  );
}

export const recordLine = (page: Page, record: GroupRecord, line: Partial<Line> = {}): Line => ({
  id: record.key,
  record: record.key,
  node: record.ref,
  title: record.title,
  mark: statusMark(page, record),
  kind: typeLabelOf(page.model, record),
  leaf: () => <MemberLeaf page={page} record={record} />,
  ...line,
});

/**
 * The first rows, and one row for the rest. The rest stay one press away on
 * its leaf, so a long band never pushes the next one out of reach.
 */
export function capped(
  page: Page,
  records: readonly GroupRecord[],
  line: (record: GroupRecord) => Line,
  rest: { key: string; title: (count: number) => string; lead?: ReactNode },
): Line[] {
  // Two rows left over take no more room than a row that stands for them.
  if (records.length <= ROWS + 1) return records.map(line);
  const others = records.slice(ROWS);
  const title = rest.title(others.length);

  return [
    ...records.slice(0, ROWS).map(line),
    {
      id: `more:${rest.key}`,
      title,
      mark: glyph(Ellipsis),
      leaf: () => (
        <ListLeaf
          kind={memberNames(page.model)}
          title={title}
          lead={rest.lead}
          items={recordItems(page, others)}
          actions={page.openAll?.(others)}
          ask={`Help me with these ${others.length} records:\n${pathLines(others.map((record) => record.path))}`}
        />
      ),
    },
  ];
}

/** What a leaf about several records calls the page's subject. */
const memberNames = (model: GroupModel) =>
  model.members.length === 1 ? model.members[0].pluralLabel : model.name;

/* ---- Findings ---- */

function parseFindings(json: JsonValue): (Finding & { nodes: readonly string[] })[] {
  const list = isJsonObject(json) && Array.isArray(json.diagnostics) ? json.diagnostics : [];

  return list.filter(isJsonObject).map((item, index) => ({
    key: isString(item.issueKey) ? item.issueKey : String(index),
    check: isString(item.check) ? item.check : "",
    code: isString(item.code) ? item.code : null,
    message: isString(item.message) ? item.message : "",
    field: isString(item.field) ? item.field : null,
    nodes: Array.isArray(item.affectedNodeIds) ? item.affectedNodeIds.filter(isString) : [],
  }));
}

/**
 * The validation scope of a record's issues, the one its `issueCount` counts:
 * its note, or for an embedded record its node.
 */
const issueScope = (record: GroupRecord) =>
  record.ref.kind !== "NOTE" && record.ref.nodeId
    ? { kind: "node", key: record.ref.nodeId }
    : { kind: "note", key: record.ref.notePath };

/**
 * A record's own validation findings, read in its own scope. A note's read
 * leaves out the findings its embedded records list under their own rows.
 */
function useRecordFindings({ record, issues, nested }: RecordFindings) {
  const { generation } = useValidationSummaries(NO_SCOPES);
  const scope = issueScope(record);
  const elsewhere = record.issueCount - issues;

  return useQuery({
    queryKey: ["group-views", "record-findings", generation, scope, elsewhere, nested],
    queryFn: async ({ signal }) => {
      const skip = new Set(nested);
      const own: Finding[] = [];

      const params = new URLSearchParams({
        generation: String(generation),
        scopeKind: scope.kind,
        scopeKey: scope.key,
        limit: String(Math.min(200, elsewhere + PER_RECORD)),
      });

      while (own.length < PER_RECORD) {
        const page = await getJSON(`/api/v1/validation/diagnostics?${params}`, signal);

        for (const finding of parseFindings(page))
          if (!finding.nodes.some((id) => skip.has(id))) own.push(finding);

        if (!isJsonObject(page) || !isString(page.nextCursor) || !page.nextCursor) break;
        params.set("cursor", page.nextCursor);
      }

      return own.slice(0, PER_RECORD);
    },
    enabled: !!generation && issues > 0,
  });
}

/** One finding on the leaf: what is wrong, then why it matters and what settles it. */
export function FindingItem({ title, children }: { title: string; children?: ReactNode }) {
  return (
    <LeafItem mark={glyph(TriangleAlert, "gv-warn")} detail={children}>
      <b>{title}</b>
    </LeafItem>
  );
}

const flagTitle = (flag: RecordFlag) =>
  `${flag.lifecycle ? "Stage" : fieldLabel(flag.field)} is ${lower(valueLabel(flag.value))}`;

/** A flagged record: every finding on it, then the record. */
function FindingLeaf({ page, row }: { page: Page; row: RecordFindings }) {
  const { record, issues, flags } = row;
  const read = useRecordFindings(row);
  const typeLabel = typeLabelOf(page.model, record);

  const found = (read.data ?? []).map((finding) => ({
    finding,
    text: findingText(finding, typeLabel),
  }));

  const hidden = issues - found.length;
  // Problems opens at a note at the narrowest, so it can show more than this record's own.
  const whole = issueScope(record).kind === "node" || record.issueCount > issues;

  const named = [
    ...found.map(({ text }) => text.title),
    ...(hidden > 0 ? [`${hidden} ${found.length ? "more " : ""}validation issues`] : []),
    ...flags.map(flagTitle),
  ];

  return (
    <MemberLeaf
      page={page}
      record={record}
      finding={
        <ul className="gv-leaf-findings">
          {found.map(({ finding, text }) => (
            <FindingItem key={finding.key} title={text.title}>
              {text.detail} {issueKind(finding.check, finding.code).hint(1)}
            </FindingItem>
          ))}
          {hidden > 0 && (
            <FindingItem
              title={
                found.length
                  ? `${hidden} more`
                  : `${issues} validation ${plural(issues, "issue", "issues")}`
              }
            >
              {read.isError
                ? "Could not read the details. Problems lists them."
                : read.isPending
                  ? "Reading the details…"
                  : "Problems lists the rest."}
            </FindingItem>
          )}
          {flags.map((flag) => (
            <FlagFinding key={`${flag.field}:${flag.value.name}`} flag={flag} />
          ))}
        </ul>
      }
      actions={
        issues > 0 && (
          <LeafAction
            icon={glyph(ListChecks)}
            shortcut="P"
            onClick={() => openIssues({ kind: "note", key: record.ref.notePath })}
          >
            {whole ? "Problems in this note" : "Problems"}
          </LeafAction>
        )
      }
      ask={`Help me settle what the Briefing flags on "${record.title}" (${record.path}):\n${named.map((name) => `- ${name}`).join("\n")}`}
    />
  );
}

/** "2 validation issues, stage is blocked". */
const findingWords = ({ issues, flags }: RecordFindings) =>
  capital(
    [
      ...(issues > 0 ? [`${issues} validation ${plural(issues, "issue", "issues")}`] : []),
      ...flags.map((flag) => lower(flagTitle(flag))),
    ].join(", "),
  );

/** Records with findings, each once, most findings first. */
export const findingBand = (page: Page, rows: readonly RecordFindings[]): LineBand => {
  const byKey = new Map(rows.map((row) => [row.record.key, row]));

  return {
    key: "findings",
    title: "Needs a look",
    count: rows.length,
    lines: capped(
      page,
      rows.map((row) => row.record),
      (record) => {
        // SAFETY: the records come from `rows`, which `byKey` holds by key.
        const row = byKey.get(record.key) as RecordFindings;

        return recordLine(page, record, {
          id: `finding:${record.key}`,
          mark: glyph(TriangleAlert, "gv-warn"),
          detail: findingWords(row),
          when: ageOf(record),
          leaf: () => <FindingLeaf page={page} row={row} />,
        });
      },
      { key: "findings", title: (count) => `${count} more records with findings` },
    ),
  };
};

/** What the schema says about a flagged value, and what clears it. */
const FlagFinding = ({ flag }: { flag: RecordFlag }) => (
  <FindingItem title={flagTitle(flag)}>
    {flag.value.summary && `${flag.value.summary.replace(/\.?$/, ".")} `}
    The schema marks this value as a {flag.tone}
    {flag.lifecycle && flag.value.stage === "active" ? ", and still counts the work as active" : ""}
    . The record leaves this list when the value changes.
  </FindingItem>
);

/** One type's records holding a value the schema flags: "High priority". */
export function flaggedBand(
  page: Page,
  signal: Extract<AttentionSignal, { kind: "tone" }>,
): LineBand {
  const { field, value, tone, records } = signal;
  const lifecycle = page.model.members[0].lifecycle?.field === field;
  const label = valueLabel(value);
  const title = lifecycle ? label : `${label} ${lower(fieldLabel(field))}`;

  return {
    key: `flag:${field}:${value.name}`,
    title,
    count: records.length,
    lines: capped(
      page,
      records,
      (record) => {
        const member = memberOf(page.model, record.member);

        return recordLine(page, record, {
          id: `flag:${field}:${value.name}:${record.key}`,
          detail: (member && recordContext(member, record)) ?? undefined,
          when: ageOf(record),
          leaf: () => (
            <MemberLeaf
              page={page}
              record={record}
              finding={
                <ul className="gv-leaf-findings">
                  <FlagFinding flag={{ field, value, tone, lifecycle }} />
                </ul>
              }
            />
          ),
        });
      },
      { key: `flag:${field}:${value.name}`, title: (count) => `${count} more: ${lower(title)}` },
    ),
  };
}

/** The same findings by what found them, for someone settling one kind at a time. */
export const findingCheckBand = (page: Page, signals: readonly AttentionSignal[]): LineBand => ({
  key: "findings",
  title: "Needs a look, by check",
  count: signals.length,
  lines: signals.flatMap((signal): Line[] => {
    if (signal.kind !== "issues" && signal.kind !== "tone") return [];
    const { records } = signal;
    const count = records.length;
    const noun = plural(count, "record", "records");

    const title =
      signal.kind === "issues"
        ? `${count} ${noun} ${plural(count, "has", "have")} validation issues`
        : `${fieldLabel(signal.field)} is ${lower(valueLabel(signal.value))} on ${count} ${noun}`;

    return [
      {
        id:
          signal.kind === "issues" ? "check:issues" : `check:${signal.field}:${signal.value.name}`,
        title,
        detail: titlesOf(records),
        mark: glyph(TriangleAlert, "gv-warn"),
        leaf: () => (
          <ListLeaf
            kind={memberNames(page.model)}
            title={title}
            lead={
              signal.kind === "issues"
                ? "A note or a record breaks a rule of the vault's schema, or a link in it leads nowhere. Problems says which, and what fixes it."
                : `The schema marks this value as a ${signal.tone}. A record leaves this list when its value changes.`
            }
            items={recordItems(
              page,
              records,
              signal.kind === "issues"
                ? (record) => `${record.issueCount} ${plural(record.issueCount, "issue", "issues")}`
                : ageOf,
            )}
            actions={
              signal.kind === "issues" ? (
                <LeafAction icon={glyph(ListChecks)} shortcut="P" onClick={() => openIssues()}>
                  Problems
                </LeafAction>
              ) : (
                page.openAll?.(records)
              )
            }
            ask={`${title}. Help me settle them:\n${pathLines(records.map((record) => record.path))}`}
          />
        ),
      },
    ];
  }),
});

/* ---- Active ---- */

type Aged = Pick<GroupRecord, "updatedAt">;

const isStale = ({ updatedAt }: Aged, now: number) =>
  updatedAt !== null && now - updatedAt > STALE_DAYS * DAY;

const STALE = `unchanged for over ${STALE_DAYS} days`;

/**
 * How active records show that they have gone quiet: each in gold, or once on
 * the band when most of them have, since colour marks the exception.
 */
export function quietAges(records: readonly Aged[], now: number) {
  const quiet = records.filter((record) => isStale(record, now)).length;
  const most = quiet > 2 && quiet * 2 > records.length;

  return {
    note: most ? `${quiet} ${STALE}` : undefined,
    when: (record: Aged) =>
      isStale(record, now) && !most ? (
        <Flag tone="warning" label={STALE}>
          {ageOf(record)}
        </Flag>
      ) : (
        ageOf(record)
      ),
    /** Why a quiet record is worth a look, for its leaf. */
    finding: (record: Aged) =>
      isStale(record, now) ? (
        <ul className="gv-leaf-findings">
          <FindingItem title={`Active, but ${STALE}`}>
            {record.updatedAt !== null &&
              `Its file last changed on ${new Date(record.updatedAt).toLocaleDateString(undefined, { month: "long", day: "numeric", year: "numeric" })}. `}
            Move it on, or change its stage if the work has stopped.
          </FindingItem>
        </ul>
      ) : undefined,
  };
}

/** Records in an active stage, newest change first, each with its next step or summary. */
export function activeBand(page: Page): LineBand {
  const entries = inMotion(page.model)
    .groups.flatMap((group) => group.entries)
    .sort((a, b) => (b.record.updatedAt ?? 0) - (a.record.updatedAt ?? 0));

  const notes = new Map(entries.map(({ record, note }) => [record.key, note]));
  const records = entries.map(({ record }) => record);
  const ages = quietAges(records, page.now);

  return {
    key: "active",
    title: "Active",
    count: entries.length,
    note: ages.note,
    lines: capped(
      page,
      records,
      (record) => {
        const note = notes.get(record.key);

        return recordLine(page, record, {
          id: `active:${record.key}`,
          detail: note ? noteWords(note) : undefined,
          when: ages.when(record),
          leaf: () => <MemberLeaf page={page} record={record} finding={ages.finding(record)} />,
        });
      },
      { key: "active", title: (count) => `${count} more active records` },
    ),
  };
}

/** "Next step: Ship the filter bar", or an unlabeled summary. */
export const noteWords = ({ label, text }: { label: string | null; text: string }) =>
  label ? `${label}: ${text}` : text;

/* ---- Optional checks ---- */

const CHECK_ICONS = {
  issues: TriangleAlert,
  tone: TriangleAlert,
  gap: PenLine,
  reverse: Link2,
  stale: Clock3,
  unlinked: Unlink,
} satisfies Record<AttentionSignal["kind"], LucideIcon>;

const signalMember = (model: GroupModel, signal: AttentionSignal) =>
  "member" in signal
    ? memberOf(model, signal.member)
    : signal.kind === "unlinked" && signal.byMember.length === 1
      ? memberOf(model, signal.byMember[0].member)
      : undefined;

const signalId = (signal: AttentionSignal) =>
  ["check", signal.kind, "member" in signal && signal.member, "field" in signal && signal.field]
    .filter(Boolean)
    .join(":");

/** What an optional check found, and why it may matter. */
function signalText(model: GroupModel, signal: AttentionSignal) {
  const count = signal.records.length;
  const member = signalMember(model, signal);

  const many = member
    ? lower(memberLabel(model, member, { count }))
    : plural(count, "record", "records");

  const has = plural(count, "has", "have");

  switch (signal.kind) {
    case "gap":
      return {
        title: `${count} ${many} ${has} no ${lower(fieldLabel(signal.field))}`,
        why: signal.policyReason
          ? `“${signal.policyReason.replace(/^[“"]|[”"]$/g, "")}”`
          : `${signal.total - count} of ${signal.total} fill it in. The schema treats it as a key field, but does not require it.`,
      };
    case "reverse": {
      const linking = model.typeLabels.get(signal.targetType);

      return {
        title: `${count} ${many} ${has} no linked ${lower(linking?.label ?? fieldLabel(signal.field))}`,
        why: `The other ${signal.total - count} each have at least one.`,
      };
    }

    case "stale":
      return {
        title: `${count} active ${many} ${has} not changed for over ${STALE_DAYS} days`,
        why: "Move each one on, or change its stage if the work has stopped.",
      };
    case "unlinked":
      return {
        title: `${count} ${many} ${plural(count, "links", "link")} to nothing else in ${model.name}`,
        why: `The other ${model.records.size - count} link to at least one record here. Add a link, or leave a record that stands on its own.`,
      };
    default:
      return { title: "", why: "" };
  }
}

/** The optional checks worth a row: one quiet active record already shows its age in gold. */
export const optionalSignals = (signals: readonly AttentionSignal[]) =>
  signals.filter(
    (signal) =>
      signal.kind !== "issues" &&
      signal.kind !== "tone" &&
      !(signal.kind === "stale" && signal.records.length === 1),
  );

export const checkBand = (page: Page, signals: readonly AttentionSignal[]): LineBand => ({
  key: "checks",
  title: "When you have time",
  note: "optional",
  lines: signals.map((signal): Line => {
    const { title, why } = signalText(page.model, signal);

    return {
      id: signalId(signal),
      title,
      detail: titlesOf(signal.records),
      mark: glyph(CHECK_ICONS[signal.kind]),
      leaf: () => (
        <ListLeaf
          kind={memberNames(page.model)}
          title={title}
          lead={why}
          items={recordItems(page, signal.records)}
          actions={page.openAll?.(signal.records)}
          ask={`${title}. Help me work through them:\n${pathLines(signal.records.map((record) => record.path))}`}
        />
      ),
    };
  }),
});

/* ---- Changes ---- */

/** The types in a set of records, most records first. */
function typeNames(model: GroupModel, records: readonly GroupRecord[]) {
  const counts = new Map<string, number>();

  for (const record of records) {
    const label = typeLabelOf(model, record);

    counts.set(label, (counts.get(label) ?? 0) + 1);
  }

  return [...counts].sort((a, b) => b[1] - a[1]).map(([label]) => label);
}

/** Items whose files were saved in the same minute, as one row. */
export function savedLine({
  time,
  items,
  noun,
  ...line
}: {
  time: number;
  items: readonly Item[];
  /** "42 notes", or "At least 60 notes" when the read stopped inside the save. */
  noun: string;
  kinds: readonly string[];
  subject: string;
  paths: readonly string[];
  when: ReactNode;
  actions?: ReactNode;
}): Line {
  const title = `${noun} saved together`;

  return {
    id: `saved:${time}`,
    title,
    detail: titlesOf(items),
    mark: glyph(Layers),
    kind: line.kinds.length > 1 ? `${line.kinds.length} types` : line.kinds[0],
    when: line.when,
    leaf: () => (
      <ListLeaf
        kind={line.subject}
        aside={<RelativeTime value={time} />}
        title={title}
        lead="Their files were saved within the same minute, as one edit, a sync, or a checkout does."
        items={items}
        actions={line.actions}
        ask={`Summarize what changed in these notes, saved together on ${new Date(time).toLocaleString()}:\n${pathLines(line.paths)}`}
      />
    ),
  };
}

function changeLine(page: Page, { time, items }: Change<GroupRecord>, when: ReactNode): Line {
  const { model } = page;

  const grouped = model.members.length > 1;
  const mixed = grouped || model.members[0]?.kind === "interface";

  // Among a group's types a row wears its type, as the strip's legend does.
  if (items.length === 1)
    return recordLine(page, items[0], grouped ? { when, mark: typeDot(page, items[0]) } : { when });

  return savedLine({
    time,
    noun: `${items.length} ${nounOf(items)}`,
    items: recordItems(page, items, (item) => (mixed ? typeLabelOf(model, item) : null)),
    kinds: typeNames(model, items),
    subject: memberNames(model),
    paths: items.map((item) => item.path),
    when,
    actions: page.openAll?.(items),
  });
}

/**
 * What changed, newest first: a band for each day, or one band when most days
 * hold a row or two. The rest wait under "Earlier", closed until the reader
 * opens it. Under a day's own band only today's rows show an age.
 */
export function dayBands<Item>(
  items: readonly Item[],
  timeOf: (item: Item) => number | null,
  { now, remembered }: Pick<Page, "now" | "remembered">,
  line: (change: Change<Item>, when: ReactNode) => Line,
): LineBand[] {
  const { recent, earlier } = splitDays(changeDays(items, timeOf), CHANGE_ROWS);
  const open = remembered.isOpen("changes:earlier", false);
  const undated = items.filter((item) => timeOf(item) === null);
  const showUndated = remembered.isOpen("changes:undated", recent.length === 0);
  const count = (days: readonly ChangeDay<Item>[]) => days.reduce((sum, day) => sum + day.count, 0);
  const aged = (change: Change<Item>) => line(change, <RelativeTime value={change.time} />);

  return [
    ...(sparse(recent)
      ? [
          {
            key: "changed",
            title: "Recently changed",
            count: count(recent),
            lines: recent.flatMap((day) => day.changes.map(aged)),
          },
        ]
      : recent.map((day) => {
          const title = dayTitle(day.day, now);

          return {
            key: day.day,
            title,
            count: day.count,
            lines: day.changes.map((change) =>
              title === "Today" ? aged(change) : line(change, null),
            ),
          };
        })),
    ...(earlier.length
      ? [
          {
            key: "earlier",
            title: "Earlier",
            count: count(earlier),
            open,
            onToggle: () => remembered.setOpen("changes:earlier", !open),
            lines: earlier.flatMap((day) =>
              // The date hangs beside the first row of its day.
              day.changes.map((change, index) =>
                line(change, index === 0 ? shortDay(day.day) : null),
              ),
            ),
          },
        ]
      : []),
    {
      key: "undated",
      title: "No change time recorded",
      count: undated.length,
      open: showUndated,
      onToggle: () => remembered.setOpen("changes:undated", !showUndated),
      lines: undated.map((item) => line({ time: 0, items: [item] }, null)),
    },
  ];
}

/** Changes to the records no band above already lists, so each one appears once. */
export function changeBands(
  page: Page,
  records: readonly GroupRecord[],
  above: readonly LineBand[],
): LineBand[] {
  const listed = new Set(openLines(above).map((line) => line.record));

  return dayBands(
    records.filter((record) => !listed.has(record.key)),
    (record) => record.updatedAt,
    page,
    (change, when) => changeLine(page, change, when),
  );
}

/* ---- The answer when nothing is flagged ---- */

/** Whether the published validation run can vouch for these records. */
function useValidationRun() {
  const { health, isLoading, error, refreshGeneration } = useValidationSummaries(NO_SCOPES);
  const checked = useCheckedTime();

  return {
    state: isLoading
      ? ("reading" as const)
      : error
        ? ("unread" as const)
        : health === "current_clean" || health === "current_issues"
          ? ("current" as const)
          : ("stale" as const),
    checked: checked ? checkedPhrase(checked) : null,
    retry: () => void refreshGeneration(),
  };
}

/**
 * The answer for records with nothing flagged. Only a current validation run
 * may call them clean; an old, unfinished, or unread one says so instead.
 */
export function QuietAnswer({
  subject,
  unread = false,
  children,
  after,
}: {
  /** What was checked: "270 records". */
  subject: string;
  /** Part of what the verdict rests on has not been read yet. */
  unread?: boolean;
  /** What else the records say, after the verdict. */
  children?: ReactNode;
  after?: ReactNode;
}) {
  const { state, checked, retry } = useValidationRun();

  switch (state === "current" && unread ? "reading" : state) {
    case "current":
      return (
        <Answer
          verdict="Nothing needs attention."
          mark={<Mark fill="done" color="var(--success)" label="Checked" />}
          after={after}
        >
          {capital(subject)} checked{checked && ` ${checked}`}. {children}
        </Answer>
      );
    case "stale":
      return (
        <Answer
          verdict="Validation is out of date."
          mark={<Mark fill="dashed" color="var(--warning)" label="Out of date" />}
          after={after}
        >
          None of these {subject} holds a value the schema flags, but the last run is old or
          unfinished, so it may have missed issues. {children}
        </Answer>
      );
    case "unread":
      return (
        <Answer
          verdict="Could not read the last validation run."
          mark={<Mark fill="dashed" color="var(--warning)" label="Not read" />}
          after={after}
        >
          These {subject} may have issues this page does not show.{" "}
          <button type="button" className="rz-text-button" onClick={retry}>
            Retry
          </button>
        </Answer>
      );
    case "reading":
      return (
        <Answer
          verdict={`${capital(subject)}.`}
          mark={<Mark fill="dashed" label="Checking" />}
          after={after}
        >
          Reading the last validation run…
        </Answer>
      );
  }
}

/** The quiet line under an answer that points at the first optional check. */
export function WorthALook({
  model,
  signals,
  select,
}: {
  model: GroupModel;
  signals: readonly AttentionSignal[];
  select: (id: string) => void;
}) {
  const [first, ...others] = signals;

  if (!first) return null;

  return (
    <p className="gv-answer-note">
      Worth a look when you have time:{" "}
      <button type="button" className="rz-text-button" onClick={() => select(signalId(first))}>
        {signalText(model, first).title}
      </button>
      {others.length > 0 && `, and ${others.length} more below`}.
    </p>
  );
}
