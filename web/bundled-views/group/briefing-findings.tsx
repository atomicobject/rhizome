// The guide-style blocks of the group and type Briefings (the approved comps):
//
// - FindingsByRecord: each record with findings once, every finding on it
//   explained in a sentence with one action. Validation findings come from
//   `GET /api/v1/validation/diagnostics` scoped to each listed record, so a
//   slow or failed read only affects that record.
// - ActiveWork: records in an active lifecycle stage, flagged stages in gold.
// - CheckRows: the optional checks, one row each.
// - RecentRows: the newest changes, bursts folded, and a way to every record.
import {
  RelativeTime,
  openCollection,
  openIssues,
  openNode,
  useTypeDocs,
  useValidationSummaries,
  type EnumValueDoc,
} from "@rhizome/kit";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowRight,
  ArrowUpRight,
  CalendarDays,
  ChevronDown,
  ChevronRight,
  CirclePause,
  CirclePlay,
  Clock3,
  FileText,
  Flag,
  Folder,
  Link2,
  PenLine,
  TriangleAlert,
  Unlink,
  UserRound,
  type LucideIcon,
} from "lucide-react";
import { useMemo, type ReactNode } from "react";

import {
  STALE_DAYS,
  inMotion,
  recentChanges,
  type AttentionSignal,
  type ChangeMoment,
} from "./activity.ts";
import { isJsonObject, isString, type JsonValue } from "./api.ts";
import { StageHints, burstCounts, typeLabelOf } from "./briefing-activity.tsx";
import { Act, Glyph, GuideRow, GuideRows } from "./briefing-guide.tsx";
import { Block, MoreToggle, lower, memberOf, plural } from "./briefing-parts.tsx";
import { openPair, openRecord } from "./components.tsx";
import {
  listWords,
  recordContext,
  type Flag as RecordFlag,
  type RecordFindings,
} from "./findings.ts";
import { findingText, type Finding } from "./issue-text.ts";
import { getJSON } from "./load.ts";
import {
  fieldLabel,
  lifecycleValue,
  memberLabel,
  type GroupModel,
  type GroupRecord,
  type Member,
} from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";

const NO_SCOPES: Parameters<typeof useValidationSummaries>[0] = [];

/** Findings listed per record before "Inspect all" takes over. */
const PER_RECORD = 4;

/** Records listed before "+N more". */
const RECORDS = 5;

const valueLabel = (value: EnumValueDoc) => value.label ?? fieldLabel(value.name);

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

/** "Bug · Platform": the record's type and what it links to first. */
export function recordDetail(model: GroupModel, record: GroupRecord, extra?: ReactNode) {
  const member = memberOf(model, record.member);
  const context = member ? recordContext(member, record) : null;

  return (
    <>
      {typeLabelOf(model, record)}
      {extra}
      {context && <span className="gv-sep-dot"> · {context}</span>}
    </>
  );
}

/**
 * The validation scope of a record's issues, the one its `issueCount` counts:
 * its note, or for an embedded record its node.
 */
export function recordIssueScope(record: GroupRecord) {
  return record.ref.kind !== "NOTE" && record.ref.nodeId
    ? { kind: "node", key: record.ref.nodeId }
    : { kind: "note", key: record.ref.notePath };
}

/**
 * A record's own validation findings, read in its own scope. A note's read
 * leaves out the findings its embedded records list under their own rows.
 * Problems opens at a note at the narrowest, so an embedded record's action,
 * and a note's that holds more than its own, says it opens the note.
 */
function RecordIssues({
  record,
  count,
  nested,
  typeLabel,
}: {
  record: GroupRecord;
  /** The record's own findings. */
  count: number;
  /** Node IDs of embedded records whose findings are listed apart. */
  nested: readonly string[];
  typeLabel: string;
}) {
  const { generation } = useValidationSummaries(NO_SCOPES);
  const scope = recordIssueScope(record);
  const inspect = () => openIssues({ kind: "note", key: record.ref.notePath });
  const elsewhere = record.issueCount - count;

  const read = useQuery({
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

        for (const finding of parseFindings(page)) {
          if (!finding.nodes.some((id) => skip.has(id))) own.push(finding);
        }

        if (!isJsonObject(page) || !isString(page.nextCursor) || !page.nextCursor) break;
        params.set("cursor", page.nextCursor);
      }

      return own;
    },
    enabled: !!generation,
  });

  const icon = <Glyph icon={TriangleAlert} />;

  const label =
    scope.kind === "node"
      ? "Inspect in note"
      : elsewhere > 0
        ? `Inspect all ${record.issueCount} in note`
        : count === 1
          ? "Inspect issue"
          : `Inspect all ${count}`;

  const action = <Act onClick={inspect}>{label}</Act>;

  if (!read.data?.length)
    return (
      <GuideRow
        icon={icon}
        tone="warning"
        title={`${count} validation ${plural(count, "issue", "issues")}`}
        detail={read.isError ? "Could not read the details." : read.isPending ? "Reading…" : ""}
        edge={action}
      />
    );

  const shown = read.data.slice(0, PER_RECORD);
  const hidden = count - shown.length;

  // Problems cannot open one issue, so the record's set has one action: on
  // its only finding, else on the last row.
  return (
    <>
      {shown.map((finding, index) => {
        const text = findingText(finding, typeLabel);

        return (
          <GuideRow
            key={finding.key}
            icon={icon}
            tone="warning"
            title={text.title}
            detail={text.detail}
            edge={hidden <= 0 && index === shown.length - 1 ? action : undefined}
          />
        );
      })}
      {hidden > 0 && <GuideRow icon={icon} tone="warning" title={`${hidden} more`} edge={action} />}
    </>
  );
}

/** A flagged value: the stage or field, what the schema says about it, and a way to it. */
function FlagRow({ flag, record }: { flag: RecordFlag; record: GroupRecord }) {
  const label = lower(valueLabel(flag.value));
  const field = fieldLabel(flag.field);
  const active = flag.value.stage === "active";

  return (
    <GuideRow
      icon={<Glyph icon={flag.lifecycle ? CirclePause : Flag} />}
      tone="warning"
      title={`${flag.lifecycle ? "Stage" : field} is ${label}`}
      detail={
        flag.lifecycle && active
          ? `The lifecycle counts ${label} work as active.`
          : `The schema marks this value as a ${flag.tone}.`
      }
      edge={
        <Act onClick={() => openRecord(record)}>View {flag.lifecycle ? "stage" : lower(field)}</Act>
      }
    />
  );
}

export function FindingsByRecord({
  model,
  rows,
}: {
  model: GroupModel;
  rows: readonly RecordFindings[];
}) {
  const expanded = useRememberedOpen("briefing.expanded");
  const open = expanded.isOpen("findings:records", false);

  return (
    <>
      {(open ? rows : rows.slice(0, RECORDS)).map(({ record, issues, flags, nested }) => {
        const typeLabel = typeLabelOf(model, record);

        return (
          <div key={record.key} className="gv-finding">
            <div className="gv-finding-head">
              <h3>
                <button type="button" onClick={() => openRecord(record)}>
                  {record.title}
                </button>
              </h3>
              <Act icon={ArrowUpRight} onClick={() => openRecord(record)}>
                Open {lower(typeLabel)}
              </Act>
            </div>
            <p className="gv-row-detail">{recordDetail(model, record)}</p>
            <GuideRows>
              {issues > 0 && (
                <RecordIssues
                  record={record}
                  count={issues}
                  nested={nested}
                  typeLabel={typeLabel}
                />
              )}
              {flags.map((flag) => (
                <FlagRow key={`${flag.field}:${flag.value.name}`} flag={flag} record={record} />
              ))}
            </GuideRows>
          </div>
        );
      })}
      {rows.length > RECORDS && (
        <MoreToggle
          hidden={rows.length - RECORDS}
          open={open}
          onToggle={() => expanded.setOpen("findings:records", !open)}
        />
      )}
    </>
  );
}

const ATTENTION = new Set(["warning", "risk", "danger"]);

/** Records in an active stage, newest first; a flagged stage reads in gold. */
export function ActiveWork({
  model,
  title = "Active work",
}: {
  model: GroupModel;
  title?: string;
}) {
  const expanded = useRememberedOpen("briefing.expanded");
  const open = expanded.isOpen("active-work", false);

  const motion = useMemo(() => inMotion(model), [model]);

  const entries = useMemo(
    () =>
      motion.groups
        .flatMap((group) => group.entries)
        .sort((a, b) => (b.record.updatedAt ?? 0) - (a.record.updatedAt ?? 0)),
    [motion],
  );

  // SPEC-0111: types whose lifecycle has no active stage are named with a hint.
  const hints = (
    <StageHints
      model={model}
      withoutActiveStage={motion.withoutActiveStage}
      withoutLifecycle={motion.withoutLifecycle}
    />
  );

  if (!entries.length)
    return motion.withoutActiveStage.length ? (
      <Block title={title} controls={hints}>
        <p className="gv-quiet">Nothing in an active stage.</p>
      </Block>
    ) : null;

  const stageOf = (record: GroupRecord) => {
    const member = memberOf(model, record.member);
    const value = member ? lifecycleValue(member, record) : null;

    return member?.lifecycle?.values.find((entry) => entry.name === value) ?? null;
  };

  const flagged = entries
    .map(({ record }) => stageOf(record))
    .find((stage) => ATTENTION.has(stage?.tone ?? ""));

  const members = new Set(entries.map(({ record }) => record.member));
  const only = members.size === 1 ? memberOf(model, entries[0].record.member) : undefined;

  return (
    <Block
      title={title}
      count={entries.length}
      info={{
        text: "Records whose lifecycle value is in the active stage, newest change first.",
        display: "title",
      }}
      controls={
        <>
          {hints}
          {entries.length === 2 ? (
            <Act onClick={() => openPair([entries[0].record, entries[1].record])}>Open both</Act>
          ) : only ? (
            <Act onClick={() => openCollection(only.name)}>
              Open {lower(memberLabel(model, only, { plural: true }))}
            </Act>
          ) : undefined}
        </>
      }
    >
      <GuideRows>
        {(open ? entries : entries.slice(0, RECORDS)).map(({ record }) => {
          const stage = stageOf(record);
          const warn = ATTENTION.has(stage?.tone ?? "");

          return (
            <GuideRow
              key={record.key}
              className="gv-row-link"
              icon={<Glyph icon={warn ? CirclePause : CirclePlay} />}
              tone={warn ? "warning" : undefined}
              title={
                <button type="button" onClick={() => openRecord(record)}>
                  {record.title}
                </button>
              }
              detail={
                <>
                  {typeLabelOf(model, record)}
                  {stage && (
                    <>
                      <span className="gv-sep-dot"> · </span>
                      <span className={warn ? "gv-warn" : undefined}>{valueLabel(stage)}</span>
                    </>
                  )}
                </>
              }
              edge={
                <button
                  type="button"
                  className="gv-chev"
                  aria-label={`Open ${record.title}`}
                  onClick={() => openRecord(record)}
                >
                  <Glyph icon={ChevronRight} />
                </button>
              }
            />
          );
        })}
      </GuideRows>
      {entries.length > RECORDS && (
        <MoreToggle
          hidden={entries.length - RECORDS}
          open={open}
          onToggle={() => expanded.setOpen("active-work", !open)}
        />
      )}
      {flagged && (
        <p className="gv-guide-note">
          Active describes the stage. A {lower(valueLabel(flagged))} item may be waiting on someone
          else.
        </p>
      )}
    </Block>
  );
}

/**
 * The action for a check's one or two records. Past two, the row lists every
 * record behind a "Show N" disclosure instead, since no view opens a set.
 */
export type CheckAction = (
  records: readonly GroupRecord[],
  member: Member | undefined,
) => { label: string; run: () => void } | null;

/** "Billing and Search", "A, B and 3 more": plain text, since the row's action reaches each. */
function namesOf(records: readonly GroupRecord[]) {
  const titles = records.map((record) => record.title);

  return titles.length > 2
    ? `${titles[0]}, ${titles[1]} and ${titles.length - 2} more`
    : listWords(titles);
}

const lastChange = (records: readonly GroupRecord[]) => {
  const newest = Math.max(0, ...records.map((record) => record.updatedAt ?? 0));

  return newest
    ? new Date(newest).toLocaleDateString(undefined, { month: "short", day: "numeric" })
    : null;
};

function gapIcon(member: Member | undefined, field: string): LucideIcon {
  if (member?.profile?.peopleFields.includes(field)) return UserRound;

  return member?.links.some((link) => link.field === field) ? Folder : PenLine;
}

/** A calendar for a dated linking type, from its documented shape or primary date; a link otherwise. */
export function ReverseGlyph({ type }: { type: string }) {
  const types = useMemo(() => [type], [type]);
  const profile = useTypeDocs(types).docs[type]?.profile;
  const dated = profile?.shape === "dated" || !!profile?.primaryDateField;

  return <Glyph icon={dated ? CalendarDays : Link2} />;
}

function signalKey(signal: AttentionSignal) {
  return signal.kind === "unlinked"
    ? "unlinked"
    : `${signal.kind}:${"member" in signal ? signal.member : ""}:${"field" in signal ? signal.field : ""}`;
}

/** The optional checks, each a row with what it found and a way to every record behind it. */
export function CheckRows({
  model,
  signals,
  action,
}: {
  model: GroupModel;
  signals: readonly AttentionSignal[];
  action: CheckAction;
}) {
  const expanded = useRememberedOpen("briefing.expanded");

  return (
    <GuideRows>
      {signals.map((signal) => {
        const records = signal.records;
        const key = signalKey(signal);

        const member =
          "member" in signal
            ? memberOf(model, signal.member)
            : signal.kind === "unlinked" && signal.byMember.length === 1
              ? memberOf(model, signal.byMember[0].member)
              : undefined;

        const many = member
          ? lower(memberLabel(model, member, { count: records.length }))
          : plural(records.length, "record", "records");

        const has = plural(records.length, "has", "have");
        const act = records.length <= 2 ? action(records, member) : null;
        const foldKey = `check:${key}`;
        const open = expanded.isOpen(foldKey, false);

        // Every record stays reachable: through the action, else a list.
        const edge = act ? (
          <Act onClick={act.run}>{act.label}</Act>
        ) : (
          <Act icon={ChevronDown} expanded={open} onClick={() => expanded.setOpen(foldKey, !open)}>
            {open ? "Hide" : records.length === 2 ? "Show both" : `Show ${records.length}`}
          </Act>
        );

        const list = !act && open && (
          <ul className="gv-row-list gv-row-list-stack">
            {records.map((record) => (
              <li key={record.key}>
                <button type="button" onClick={() => openRecord(record)}>
                  {record.title}
                </button>
              </li>
            ))}
          </ul>
        );

        const names = namesOf(records);

        const row = (icon: ReactNode, title: string, detail: ReactNode) => (
          <GuideRow key={key} icon={icon} title={title} detail={detail} edge={edge}>
            {list}
          </GuideRow>
        );

        switch (signal.kind) {
          case "gap":
            return row(
              <Glyph icon={gapIcon(member, signal.field)} />,
              `${records.length} ${many} ${has} no ${lower(fieldLabel(signal.field))}`,
              signal.policyReason ? (
                <>
                  {names}
                  <span className="gv-row-why">“{signal.policyReason}”</span>
                </>
              ) : (
                names
              ),
            );
          case "reverse": {
            const linking = model.typeLabels.get(signal.targetType);

            return row(
              <ReverseGlyph type={signal.targetType} />,
              `${records.length} ${many} ${has} no linked ${lower(linking?.label ?? fieldLabel(signal.field))}`,
              names,
            );
          }

          case "stale": {
            const last = lastChange(records);

            return row(
              <Glyph icon={Clock3} />,
              `${records.length} active ${plural(records.length, "item", "items")} last changed over ${STALE_DAYS} days ago`,
              last ? `Last change on ${last}` : names,
            );
          }

          case "unlinked":
            return row(
              <Glyph icon={Unlink} />,
              `${records.length} ${many} link to nothing else in ${model.name}`,
              names,
            );
          default:
            return null;
        }
      })}
    </GuideRows>
  );
}

/** The newest changes: a burst is one folded row; "See all" opens every record. */
export function RecentRows({
  model,
  limit = 4,
  onSeeAll,
}: {
  model: GroupModel;
  limit?: number;
  onSeeAll?: () => void;
}) {
  const expanded = useRememberedOpen("briefing.expanded");

  const lines = useMemo(
    () =>
      recentChanges(model, limit)
        .flatMap((day) => day.moments)
        .flatMap((moment): ChangeMoment[] =>
          moment.burst
            ? [moment]
            : moment.records.map((record) => ({ ...moment, records: [record], burst: false })),
        )
        .slice(0, limit),
    [model, limit],
  );

  // The model reads at most RECENT_RECORDS per type; the members' counts are
  // whole. A member sharing implementors with an earlier one counts them
  // again, so it adds only the records it read, and with no whole read of
  // them the total is unknown.
  const total = model.members.every((member) => !member.overlaps || !member.truncated)
    ? model.members.reduce(
        (sum, member) =>
          sum +
          (member.overlaps ? member.records.length : Math.max(member.count, member.records.length)),
        0,
      )
    : null;

  if (!lines.length) return <p className="gv-quiet">No change times recorded.</p>;

  return (
    <>
      <GuideRows>
        {lines.map((moment) => {
          if (!moment.burst) {
            const [record] = moment.records;

            return (
              <GuideRow
                key={record.key}
                icon={<Glyph icon={FileText} />}
                title={
                  <button type="button" onClick={() => openRecord(record)}>
                    {record.title}
                  </button>
                }
                detail={typeLabelOf(model, record)}
                edge={<RelativeTime value={moment.time} />}
              />
            );
          }

          const key = `recent-burst:${moment.time}`;
          const open = expanded.isOpen(key, false);
          const counts = burstCounts(model, moment).split(", ");

          return (
            <GuideRow
              key={key}
              icon={
                <button
                  type="button"
                  className="gv-row-fold"
                  aria-expanded={open}
                  aria-label={`${open ? "Hide" : "Show"} the ${moment.records.length} notes`}
                  onClick={() => expanded.setOpen(key, !open)}
                >
                  <Glyph icon={ChevronRight} />
                </button>
              }
              title={`${moment.records.length} notes changed together`}
              detail={listWords(counts)}
              edge={<RelativeTime value={moment.time} />}
            >
              {open && (
                <ul className="gv-row-list gv-row-list-stack">
                  {moment.records.map((record) => (
                    <li key={record.key}>
                      <button type="button" onClick={() => openNode(record.ref)}>
                        {record.title}
                      </button>
                    </li>
                  ))}
                </ul>
              )}
            </GuideRow>
          );
        })}
      </GuideRows>
      {onSeeAll && (
        <div className="gv-guide-more">
          <Act icon={ArrowRight} onClick={onSeeAll}>
            {total === null
              ? "See all records"
              : `See all ${total} ${plural(total, "record", "records")}`}
          </Act>
        </div>
      )}
    </>
  );
}
