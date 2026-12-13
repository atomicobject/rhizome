// The type Briefing (SPEC-0112): for one type or interface collection, a short
// guide in the approved comps' form. The lead names what needs doing: findings
// on records first, else the first blank key field on unfinished records,
// split from finished or dropped ones only when the lifecycle declares those
// stages. Below it, the other optional checks and recent changes; beside it,
// validation state, records by stage, flagged values, connections, the notes
// of other types that link in, and the guide. It is the group Briefing's
// loader and blocks over a one-member model.
import {
  HighlightProvider,
  StatusMark,
  openIssues,
  openNote,
  openView,
  recordsParams,
  typeLabel,
  useValidationSummaries,
  useViewContext,
  useTypeColors,
  validationScopeKey,
  type ViewContext,
  type ViewModuleProps,
} from "@rhizome/kit";
import {
  ArrowRight,
  ArrowUpRight,
  BookOpen,
  ChevronRight,
  FileText,
  Flag,
  Folder,
  ListFilter,
  UserRound,
} from "lucide-react";
import { useMemo } from "react";

import { boundary, needsAttention, reverseGaps, type AttentionSignal } from "./activity.ts";
import { REVERSE_SAMPLE } from "./api.ts";
import { OutsideNotes, typeLabelOf } from "./briefing-activity.tsx";
import { isAttention } from "./briefing-attention.tsx";
import {
  ActiveWork,
  CheckRows,
  FindingsByRecord,
  RecentRows,
  ReverseGlyph,
} from "./briefing-findings.tsx";
import { Act, Glyph, Guide, GuideRow, GuideRows, Reading, StageBars } from "./briefing-guide.tsx";
import { Block, MoreToggle, lower, plural } from "./briefing-parts.tsx";
import {
  dateMonths,
  distributions,
  fieldConnections,
  type DateMonths,
  type Distribution,
  type FieldConnection,
} from "./collection.ts";
import { GroupFacts, GroupPage, openPair, openRecord } from "./components.tsx";
import {
  closedWords,
  findingsByRecord,
  findingsLead,
  gapLead,
  listWords,
  recordContext,
  splitByStage,
} from "./findings.ts";
import { linkGraph } from "./graph.ts";
import { useCollectionModel } from "./load.ts";
import {
  fieldLabel,
  lifecycleValue,
  memberLabel,
  type GroupModel,
  type GroupRecord,
  type Member,
} from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";
import { NoIssues, ValidationFreshness } from "./validation-freshness.tsx";

const valueLabel = (value: { name: string; label?: string }) =>
  value.label ?? fieldLabel(value.name);

type Scopes = Parameters<typeof useValidationSummaries>[0];

/** One enum field's spread: a bar of its values, in enum order, and their counts. */
function DistributionRow({ distribution }: { distribution: Distribution }) {
  const { field, role, values, options, empty, other } = distribution;
  const category = role === "category";

  return (
    <div className="gv-spread">
      <h3 className="gv-spread-head">
        {fieldLabel(field)} {role !== "lifecycle" && <span className="gv-sub">{role}</span>}
      </h3>
      <div className="gv-dist gv-dist-wide" aria-hidden="true">
        {values.map(({ value, count }) => (
          <i
            key={value.name}
            data-tone={category ? "category" : (value.tone ?? "neutral")}
            style={{ flexGrow: count }}
            title={`${valueLabel(value)}: ${count}`}
          />
        ))}
        {other > 0 && <i data-other="" style={{ flexGrow: other }} title={`Other: ${other}`} />}
        {empty > 0 && <i data-empty="" style={{ flexGrow: empty }} title={`Empty: ${empty}`} />}
      </div>
      <p className="gv-counts gv-spread-key">
        {values.map(({ value, count }) => (
          <span key={value.name}>
            {category ? valueLabel(value) : <StatusMark value={value.name} values={options} />}
            <span className="gv-num">{count}</span>
          </span>
        ))}
        {other > 0 && (
          <span className="gv-faint" title="Values the enum does not list">
            Other <span className="gv-num">{other}</span>
          </span>
        )}
        {empty > 0 && (
          <span className="gv-faint">
            Empty <span className="gv-num">{empty}</span>
          </span>
        )}
      </p>
    </div>
  );
}

const monthLabel = (month: string) =>
  new Date(Number(month.slice(0, 4)), Number(month.slice(5, 7)) - 1, 1).toLocaleDateString(
    undefined,
    { month: "short", year: "numeric" },
  );

const shortMonth = (month: string, withYear: boolean) =>
  new Date(Number(month.slice(0, 4)), Number(month.slice(5, 7)) - 1, 1).toLocaleDateString(
    undefined,
    withYear ? { month: "short", year: "2-digit" } : { month: "short" },
  );

/** Months a chart labels bar by bar; longer spans label only the ends. */
const LABELLED_MONTHS = 12;

/** Records per month of the primary date, as bars from the first month to the last. */
function MonthChart({ chart }: { chart: DateMonths }) {
  const { months, earlier, undated } = chart;
  const busiest = months.reduce((best, entry) => (entry.count > best.count ? entry : best));
  const label = fieldLabel(chart.field);
  const first = monthLabel(months[0].month);
  const last = monthLabel(months[months.length - 1].month);
  const perBar = months.length <= LABELLED_MONTHS;
  const year = months[0].month.slice(0, 4);
  const oneYear = months.every((entry) => entry.month.startsWith(year));

  return (
    <div className="gv-spread">
      <h3 className="gv-spread-head">
        {chart.field === "createdAt" ? "Created" : label} by month
        <span className="gv-sub">{perBar && oneYear ? `${year}` : ""}</span>
      </h3>
      <div
        className="gv-hist"
        role="img"
        aria-label={`${label} per month, ${first} to ${last}: busiest ${monthLabel(busiest.month)} with ${busiest.count}`}
      >
        {months.map((entry) => (
          <span key={entry.month} title={`${monthLabel(entry.month)}: ${entry.count}`}>
            {/* An empty month draws no bar and no count; a month with records
                always shows a visible bar under its count. */}
            {perBar && entry.count > 0 && <b>{entry.count}</b>}
            {entry.count > 0 && (
              <i style={{ height: `calc((100% - 16px) * ${entry.count / busiest.count})` }} />
            )}
          </span>
        ))}
      </div>
      {perBar ? (
        <p className="gv-hist-axis gv-hist-months" aria-hidden="true">
          {months.map((entry, index) => (
            <span key={entry.month}>
              {shortMonth(entry.month, !oneYear && (index === 0 || entry.month.endsWith("-01")))}
            </span>
          ))}
        </p>
      ) : (
        <p className="gv-hist-axis">
          <span>{first}</span>
          <span>{last}</span>
        </p>
      )}
      <p className="gv-cap gv-hist-peak">
        Busiest {monthLabel(busiest.month)} · <span className="gv-num">{busiest.count}</span>
      </p>
      {(earlier > 0 || undated > 0) && (
        <p className="gv-cap">
          {[earlier > 0 && `${earlier} earlier`, undated > 0 && `${undated} undated`]
            .filter(Boolean)
            .join(" · ")}
        </p>
      )}
    </div>
  );
}

/** Records of an interface member by implementing type, most first. */
function Implementors({ model, member }: { model: GroupModel; member: Member }) {
  if (member.kind !== "interface") return null;
  const counts = new Map<string, number>();

  for (const record of member.records) counts.set(record.type, (counts.get(record.type) ?? 0) + 1);

  const entries = [...counts].sort((a, b) => b[1] - a[1]);

  if (!entries.length) return null;

  return (
    <p className="gv-kinds">
      {entries.map(([type, count], index) => {
        const labels = model.typeLabels.get(type);

        return (
          <span key={type}>
            {index > 0 && <span aria-hidden="true"> · </span>}
            {labels ? typeLabel(labels, { prefix: model.labelPrefix }) : fieldLabel(type)}{" "}
            <span className="gv-num">{count}</span>
          </span>
        );
      })}
    </p>
  );
}

/**
 * Each enum field's spread and the primary date by month. `folded`, beside
 * Items by stage: the other fields only, behind Show, below the comp's blocks.
 */
function SpreadBlock({
  model,
  member,
  folded = false,
}: {
  model: GroupModel;
  member: Member;
  folded?: boolean;
}) {
  const expanded = useRememberedOpen("briefing.expanded");
  const every = useMemo(() => distributions(member), [member]);
  const spreads = folded ? every.filter((spread) => spread.role !== "lifecycle") : every;
  const months = useMemo(() => dateMonths(member, Date.now()), [member]);
  const records = member.records.length;
  const open = !folded || expanded.isOpen("composition", false);

  if (folded && !spreads.length && !months) return null;

  return (
    <Block
      title="Composition"
      info={{
        text: `How the ${records} ${plural(records, "record", "records")} spread across each enum field${months ? " and by month" : ""}.`,
        display: "title",
      }}
      controls={
        folded ? (
          <Act expanded={open} onClick={() => expanded.setOpen("composition", !open)}>
            {open ? "Hide" : "Show"}
          </Act>
        ) : undefined
      }
    >
      {open && (
        <>
          {!folded && member.kind === "interface" && (
            <div className="gv-spread">
              <h3 className="gv-spread-head">{member.label} types</h3>
              <Implementors model={model} member={member} />
            </div>
          )}
          {spreads.map((spread) => (
            <DistributionRow key={spread.field} distribution={spread} />
          ))}
          {months && <MonthChart chart={months} />}
          {!spreads.length && !months && (
            <p className="gv-quiet">No enum or date fields to chart.</p>
          )}
        </>
      )}
    </Block>
  );
}

/** A field's target type by its plural label, or the type name humanized. */
function targetLabel(model: GroupModel, type: string) {
  return model.typeLabels.get(type)?.pluralLabel ?? fieldLabel(type);
}

function ConnectionRow({ model, connection }: { model: GroupModel; connection: FieldConnection }) {
  const { field, direction, filled, total, top, targets, sampled } = connection;
  const share = total ? filled / total : 0;
  const color = useTypeColors()(connection.targetType);
  const expanded = useRememberedOpen("briefing.expanded");
  const open = expanded.isOpen(`connection:${field}`, false);
  const shown = open ? targets : top;

  return (
    <li className="gv-rel">
      <div className="gv-rel-top gv-composition-head">
        <b>{fieldLabel(field)}</b>
        <span className="gv-sub">
          {direction === "forward" ? "→" : "←"} {targetLabel(model, connection.targetType)}
        </span>
        <span className="gv-num">
          {filled} of {total} {lower(model.members[0].pluralLabel)} linked
        </span>
      </div>
      <div className="gv-connection-bar" aria-hidden="true">
        <i style={{ width: `${share * 100}%`, background: color }} />
      </div>
      {top.length > 0 ? (
        <>
          <p className="gv-cap gv-right">Linked {lower(model.members[0].pluralLabel)}</p>
          <ul className="gv-list gv-tops">
            {shown.map(({ note, count }) => (
              <li key={note.path}>
                <button
                  type="button"
                  className="gv-inline link-secondary"
                  title={note.title}
                  onClick={() => openNote(note.path)}
                >
                  {note.title}
                </button>
                <span className="gv-num">{count}</span>
              </li>
            ))}
          </ul>
          {(targets.length > top.length || sampled) && (
            <p className="gv-sub gv-tops-more">
              {targets.length > top.length && (
                <MoreToggle
                  hidden={targets.length - top.length}
                  open={open}
                  onToggle={() => expanded.setOpen(`connection:${field}`, !open)}
                />
              )}
              {targets.length > top.length && sampled && " · "}
              {sampled && `counted from the first ${REVERSE_SAMPLE} of each record`}
            </p>
          )}
        </>
      ) : (
        <p className="gv-rel-none">
          {direction === "forward"
            ? "No record fills it yet."
            : "The schema allows these links; no record has one yet."}
        </p>
      )}
    </li>
  );
}

function CompanionGuide({ model, context }: { model: GroupModel; context: ViewContext }) {
  const { guide, views } = model;

  return (
    <Block title="Guide">
      {guide ? (
        <>
          <p className="gv-res">
            <button
              type="button"
              className="gv-link link-title"
              onClick={() => openNote(guide.path)}
            >
              {guide.title}
            </button>
            <span className="gv-sub">companion doc</span>
          </p>
          {guide.summary && <p className="gv-typ-desc">{guide.summary}</p>}
        </>
      ) : (
        <p className="gv-quiet">No companion doc.</p>
      )}
      {views.map((view) => (
        <p key={view.id} className="gv-res">
          <button type="button" className="gv-link" onClick={() => openView(view.id, context)}>
            {view.name}
          </button>
          <span className="gv-sub">authored view</span>
        </p>
      ))}
    </Block>
  );
}

/** The gap the lead names: one with a policy, else the one with the most unfinished records. */
function leadGap(model: GroupModel, signals: readonly AttentionSignal[]) {
  const gaps = signals.flatMap((signal) => (signal.kind === "gap" ? [signal] : []));

  const scored = gaps.flatMap((signal) => {
    const member = model.memberIndex.get(signal.member);

    if (!member) return [];
    const split = splitByStage(member, signal.records);

    return [{ signal, member, split, open: split ? split.open.length : signal.records.length }];
  });

  return (
    scored
      .filter((entry) => entry.open > 0)
      .sort(
        (a, b) =>
          Number(!!b.signal.policyReason) - Number(!!a.signal.policyReason) || b.open - a.open,
      )[0] ?? null
  );
}

type Lead = NonNullable<ReturnType<typeof leadGap>>;

/** The lifecycle mark and label at a row's end. */
function StageMark({ member, record }: { member: Member; record: GroupRecord }) {
  const value = lifecycleValue(member, record);

  if (!member.lifecycle || value === null) return null;

  return <StatusMark value={value} values={member.lifecycle.values} className="gv-stage" />;
}

function BlankRow({
  model,
  member,
  record,
}: {
  model: GroupModel;
  member: Member;
  record: GroupRecord;
}) {
  return (
    <GuideRow
      icon={<Glyph icon={FileText} />}
      title={
        <button type="button" onClick={() => openRecord(record)}>
          {record.title}
        </button>
      }
      detail={recordContext(member, record) ?? typeLabelOf(model, record)}
      edge={<StageMark member={member} record={record} />}
    />
  );
}

/** The blank field's unfinished records, the finished ones folded, and the policy behind it. */
function UnfinishedWork({ model, lead, all }: { model: GroupModel; lead: Lead; all: boolean }) {
  const expanded = useRememberedOpen("briefing.expanded");
  const { signal, split, member } = lead;
  const closedKey = `unfinished:${signal.field}:closed`;
  const showClosed = expanded.isOpen(closedKey, false);
  const closed = split?.closed.flatMap((entry) => entry.records) ?? [];
  const field = lower(fieldLabel(signal.field));
  const listed = all || !split ? signal.records : split.open;

  return (
    <Block
      title={all || !split ? `Blank ${field}` : "Unfinished work"}
      count={all || !split ? signal.records.length : undefined}
      controls={
        split && closed.length > 0 ? (
          <Act
            icon={ListFilter}
            onClick={() => expanded.setOpen(`unfinished:${signal.field}:all`, !all)}
          >
            Change scope
          </Act>
        ) : undefined
      }
    >
      <GuideRows>
        {listed.map((record) => (
          <BlankRow key={record.key} model={model} member={member} record={record} />
        ))}
        {!all && split && closed.length > 0 && (
          <GuideRow
            icon={
              <button
                type="button"
                className="gv-row-fold"
                aria-expanded={showClosed}
                aria-label={`${showClosed ? "Hide" : "Show"} the ${closedWords(split)} records`}
                onClick={() => expanded.setOpen(closedKey, !showClosed)}
              >
                <Glyph icon={ChevronRight} />
              </button>
            }
            title={
              <>
                {closedWords(split).replace(/^./, (letter) => letter.toUpperCase())}{" "}
                <span className="gv-num gv-row-count">{closed.length}</span>
              </>
            }
            detail={listWords(closed.slice(0, 3).map((record) => record.title))}
            edge={
              <Act expanded={showClosed} onClick={() => expanded.setOpen(closedKey, !showClosed)}>
                {showClosed ? "Hide" : closed.length === 2 ? "Show both" : `Show ${closed.length}`}
              </Act>
            }
          >
            {showClosed && (
              <ul className="gv-row-list gv-row-list-stack">
                {closed.map((record) => (
                  <li key={record.key}>
                    <button type="button" onClick={() => openRecord(record)}>
                      {record.title}
                    </button>
                    <StageMark member={member} record={record} />
                  </li>
                ))}
              </ul>
            )}
          </GuideRow>
        )}
      </GuideRows>
      {signal.policyReason && (
        <p className="gv-policy">
          <Glyph icon={BookOpen} />
          <span>
            “{signal.policyReason.replace(/^[“"]|[”"]$/g, "")}”
            {model.guide && (
              <>
                <span className="gv-sep">·</span>
                <Act onClick={() => openNote(model.guide?.path ?? "")}>Read policy</Act>
              </>
            )}
          </span>
        </p>
      )}
    </Block>
  );
}

/** Records holding a value the schema flags, one list per value: "High priority". */
function FlaggedValues({
  member,
  signal,
}: {
  member: Member;
  signal: Extract<AttentionSignal, { kind: "tone" }>;
}) {
  const lifecycle = member.lifecycle?.field === signal.field;
  const label = signal.value.label ?? fieldLabel(signal.value.name);

  return (
    <Block
      title={lifecycle ? `${label} work` : `${label} ${lower(fieldLabel(signal.field))}`}
      count={signal.records.length}
      info={{ text: `The schema marks this value as a ${signal.tone}.`, display: "title" }}
    >
      <GuideRows>
        {signal.records.slice(0, 5).map((record) => {
          const stage = member.lifecycle?.values.find(
            (value) => value.name === lifecycleValue(member, record),
          );

          const context = recordContext(member, record);

          return (
            <GuideRow
              key={record.key}
              icon={<Glyph icon={Flag} />}
              title={
                <button type="button" onClick={() => openRecord(record)}>
                  {record.title}
                </button>
              }
              detail={[stage && !lifecycle ? (stage.label ?? stage.name) : null, context]
                .filter(Boolean)
                .join(" · ")}
              edge={
                <button
                  type="button"
                  className="gv-chev"
                  aria-label={`Open ${record.title}`}
                  onClick={() => openRecord(record)}
                >
                  <Glyph icon={ArrowUpRight} size={15} />
                </button>
              }
            />
          );
        })}
      </GuideRows>
      {signal.records.length > 5 && (
        <p className="gv-guide-note">and {signal.records.length - 5} more</p>
      )}
    </Block>
  );
}

/** Each people, relation, and reverse field as one line; "See all" shows their targets. */
function ConnectionSummary({ model, member }: { model: GroupModel; member: Member }) {
  const connections = useMemo(() => fieldConnections(member), [member]);
  const expanded = useRememberedOpen("briefing.expanded");
  const open = expanded.isOpen("connections:all", false);

  if (!connections.length) return null;

  return (
    <Block
      title="Connections"
      info={{
        text: "Each people, relation, and reverse field: how many records fill it, and its most common targets.",
        display: "title",
      }}
      controls={
        <Act expanded={open} onClick={() => expanded.setOpen("connections:all", !open)}>
          {open ? "Summary" : "See all"}
        </Act>
      }
    >
      {open ? (
        <ul className="gv-list">
          {connections.map((connection) => (
            <ConnectionRow key={connection.field} model={model} connection={connection} />
          ))}
        </ul>
      ) : (
        <GuideRows>
          {connections.map((connection) => (
            <GuideRow
              key={connection.field}
              className="gv-row-tight"
              icon={
                connection.people ? (
                  <Glyph icon={UserRound} />
                ) : connection.direction === "forward" ? (
                  <Glyph icon={Folder} />
                ) : (
                  <ReverseGlyph type={connection.targetType} />
                )
              }
              title={
                connection.people
                  ? `${fieldLabel(connection.field)} assigned`
                  : connection.direction === "forward"
                    ? `${fieldLabel(connection.field)} linked`
                    : `${model.typeLabels.get(connection.targetType)?.label ?? fieldLabel(connection.field)} linked`
              }
              edge={`${connection.filled} of ${connection.total}`}
            />
          ))}
        </GuideRows>
      )}
    </Block>
  );
}

/** Records by lifecycle value, colored by stage. */
function ItemsByStage({ model, member }: { model: GroupModel; member: Member }) {
  const context = useViewContext();

  const spread = useMemo(
    () => distributions(member).find((entry) => entry.role === "lifecycle"),
    [member],
  );

  if (!spread) return <SpreadBlock model={model} member={member} />;

  return (
    <Block
      title={`${lower(memberLabel(model, member, { plural: true })).replace(/^./, (letter) => letter.toUpperCase())} by stage`}
      controls={
        model.boardChoice ? (
          <Act onClick={() => openView(model.boardChoice ?? "", context)}>Open Board</Act>
        ) : undefined
      }
    >
      <StageBars
        bars={spread.values.map(({ value, count }) => ({
          key: value.name,
          label: value.label ?? fieldLabel(value.name),
          count,
          stage: value.stage === "active" ? "active" : value.stage === "done" ? "done" : "other",
        }))}
      />
      {spread.empty > 0 && (
        <p className="gv-guide-note">
          {spread.empty} with no {lower(fieldLabel(spread.field))}
        </p>
      )}
    </Block>
  );
}

function ValidationLine({ model, typeIssues }: { model: GroupModel; typeIssues: number | null }) {
  const failing = [...model.records.values()].filter((record) => record.issueCount > 0).length;

  // A truncated read cannot see older records, so only the type's own count may call it clean.
  if (failing > 0 || (model.truncated && typeIssues !== 0)) return null;

  return (
    <p className="gv-guide-status">
      <NoIssues />
      <ValidationFreshness />
    </p>
  );
}

function BriefingBody({ model, member }: { model: GroupModel; member: Member }) {
  const context = useViewContext();
  const expanded = useRememberedOpen("briefing.expanded");
  const graph = useMemo(() => linkGraph(model), [model]);

  const signals = useMemo(
    () => [...needsAttention(model, graph, Date.now()), ...reverseGaps(member)],
    [model, graph, member],
  );

  const linkedIn = useMemo(() => boundary(model, { links: false }), [model]);
  const { tableChoice } = model;
  const openTable = tableChoice ? () => openView(tableChoice, context) : null;
  const issueSignals = signals.filter((signal) => signal.kind === "issues");
  const toneSignals = signals.flatMap((signal) => (signal.kind === "tone" ? [signal] : []));
  const rows = useMemo(() => findingsByRecord(model, issueSignals), [model, issueSignals]);
  const lead = leadGap(model, signals);
  const all = lead ? expanded.isOpen(`unfinished:${lead.signal.field}:all`, false) : false;
  const others = signals.filter((signal) => !isAttention(signal) && signal !== lead?.signal);

  // Only a truncated read needs the type's whole count to know it is clean.
  const typeScope = useMemo<Scopes>(
    () => (member.truncated ? [{ kind: member.kind, key: member.name }] : []),
    [member],
  );

  const { health, summaries } = useValidationSummaries(typeScope);
  const current = health === "current_clean" || health === "current_issues";

  const typeIssues = typeScope[0]
    ? (summaries.get(validationScopeKey(typeScope[0]))?.issueCount ?? null)
    : null;

  // Items by stage stands in for Composition, which then folds below.
  const hasStages = useMemo(
    () => distributions(member).some((entry) => entry.role === "lifecycle"),
    [member],
  );

  const active = !!member.lifecycle?.values.some((value) => value.stage === "active");
  // The records the lead lists, which its Table link opens alone, unsaved.
  const leadRecords = lead ? (all || !lead.split ? lead.signal.records : lead.split.open) : [];

  // A note path names every record embedded in it, so embedded ones open the whole Table.
  const leadParams = leadRecords.every((record) => record.ref.kind === "NOTE")
    ? recordsParams(leadRecords.map((record) => record.ref.notePath))
    : undefined;

  const reading = (() => {
    if (rows.length) {
      const { title, lead: text } = findingsLead(model, rows);

      return <Reading title={title}>{text}</Reading>;
    }

    if (lead) {
      const text = gapLead(model, member, lead.signal, lead.split);

      return (
        <Reading
          title={text.title}
          actions={
            <>
              {tableChoice && leadParams ? (
                <Act icon={ArrowRight} onClick={() => openView(tableChoice, context, leadParams)}>
                  Open {leadRecords.length === 1 ? "this one" : `these ${leadRecords.length}`} in
                  Table
                </Act>
              ) : (
                openTable && (
                  <Act icon={ArrowRight} onClick={openTable}>
                    Open {lower(memberLabel(model, member, { plural: true }))} in Table
                  </Act>
                )
              )}
              {lead.split && lead.split.closed.length > 0 && (
                <Act
                  expanded={all}
                  onClick={() => expanded.setOpen(`unfinished:${lead.signal.field}:all`, !all)}
                >
                  {all
                    ? `Unfinished ${lower(fieldLabel(lead.signal.field))} only`
                    : `All ${lead.signal.records.length} blanks`}
                </Act>
              )}
            </>
          }
        >
          {text.lead || undefined}
        </Reading>
      );
    }

    // Only a current run may call the type clean, and blanks left on finished
    // records are listed below, so the lead never says every record is filled.
    // A truncated read says which records it checked, never every one.
    const one = lower(memberLabel(model, member, { count: 1 }));
    const many = lower(memberLabel(model, member, { plural: true }));
    const finishedBlanks = signals.some((signal) => signal.kind === "gap");
    const read = member.records.length;

    const fields = member.truncated
      ? `${finishedBlanks ? `Every unfinished one of the ${read} most recently changed ${many}` : `Each of the ${read} most recently changed ${many}`} fills its key fields; older ones were not read.`
      : finishedBlanks
        ? `Every unfinished ${one} fills its key fields; the blanks left on finished ones are listed below.`
        : `Every ${one} fills its key fields.`;

    if (member.truncated && typeIssues !== 0)
      return typeIssues === null ? (
        <Reading title="Checking validation">{fields}</Reading>
      ) : (
        <Reading
          title={`${typeIssues} validation ${plural(typeIssues, "issue", "issues")} on older ${many}`}
          actions={
            <Act
              icon={ArrowRight}
              onClick={() => openIssues({ kind: member.kind, key: member.name })}
            >
              Inspect {typeIssues === 1 ? "issue" : `all ${typeIssues}`}
            </Act>
          }
        >
          The {read} most recently changed {many} show none. {fields}
        </Reading>
      );

    return current ? (
      <Reading title="Nothing needs attention">No validation issues. {fields}</Reading>
    ) : (
      <Reading title="Validation out of date">
        No {many} show validation issues, but the last validation run is out of date or unfinished,
        so it may have missed some. {fields}
      </Reading>
    );
  })();

  return (
    <HighlightProvider>
      <GroupFacts model={model} collection warningsOnly />
      <Guide
        className="gv-guide-type"
        main={
          <>
            {reading}
            {rows.length > 0 && (
              <Block title="Findings by record">
                <FindingsByRecord model={model} rows={rows} />
              </Block>
            )}
            {lead && <UnfinishedWork model={model} lead={lead} all={all} />}
            {others.length > 0 && (
              <Block
                title="Other observations"
                info={{
                  text: "Optional fields, connections, and update age. These observations do not imply required work.",
                  display: "title",
                }}
              >
                <CheckRows
                  model={model}
                  signals={others}
                  action={(records) =>
                    records.length === 1
                      ? { label: "View item", run: () => openRecord(records[0]) }
                      : { label: "View both", run: () => openPair([records[0], records[1]]) }
                  }
                />
              </Block>
            )}
            <Block title="Recent changes">
              <RecentRows model={model} limit={5} />
            </Block>
            {/* A lifecycle without an active stage (a contract) has nothing active by design. */}
            {active && <ActiveWork model={model} />}
          </>
        }
        side={
          <>
            <ValidationLine model={model} typeIssues={typeIssues} />
            {member.kind === "interface" && (
              <Block title={`${member.label} types`}>
                <Implementors model={model} member={member} />
              </Block>
            )}
            <ItemsByStage model={model} member={member} />
            {toneSignals.map((signal) => (
              <FlaggedValues
                key={`${signal.field}:${signal.value.name}`}
                member={member}
                signal={signal}
              />
            ))}
            <ConnectionSummary model={model} member={member} />
            <OutsideNotes
              model={model}
              outside={linkedIn}
              title="Linked from outside"
              info={`Notes of other types that link to these ${lower(member.pluralLabel)}, most connected first.`}
              empty="No notes of other types link here."
            />
            <CompanionGuide model={model} context={context} />
            {hasStages && <SpreadBlock model={model} member={member} folded />}
          </>
        }
      />
    </HighlightProvider>
  );
}

export default function TypeBriefing(_props: ViewModuleProps) {
  const state = useCollectionModel();

  return (
    <GroupPage state={state} subject="collection">
      {(model) => model.members[0] && <BriefingBody model={model} member={model.members[0]} />}
    </GroupPage>
  );
}
