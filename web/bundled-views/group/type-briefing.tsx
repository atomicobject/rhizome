// The type Briefing (SPEC-0112): for one type or interface collection, what
// needs attention, what is in motion, and what changed; how its records spread
// across each enum field and by month; how each relation and reverse field is
// filled; the notes of other types that link in; and its guide. It is the group
// Briefing's loader and blocks over a one-member model, in the same three
// columns.
import {
  DisclosureIcon,
  HighlightProvider,
  StatusMark,
  openNote,
  openView,
  typeLabel,
  useViewContext,
  useTypeColors,
  type ViewContext,
  type ViewModuleProps,
} from "@rhizome/kit";
import { useMemo } from "react";

import { boundary, inMotion, needsAttention, reverseGaps } from "./activity.ts";
import { REVERSE_SAMPLE } from "./api.ts";
import {
  useMotionMetadata,
  MotionList,
  OutsideNotes,
  RecentChanges,
} from "./briefing-activity.tsx";
import { NeedsAttention, type MemberAction } from "./briefing-attention.tsx";
import { MotionCount } from "./briefing-motion.tsx";
import { Block, MoreToggle, lower, plural } from "./briefing-parts.tsx";
import {
  dateMonths,
  distributions,
  fieldConnections,
  type DateMonths,
  type Distribution,
  type FieldConnection,
} from "./collection.ts";
import { GroupFacts, GroupPage, openRecord } from "./components.tsx";
import { linkGraph } from "./graph.ts";
import { useCollectionModel } from "./load.ts";
import { fieldLabel, type GroupModel, type Member } from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";

function InMotion({ model }: { model: GroupModel }) {
  const motion = useMemo(() => inMotion(model), [model]);
  const entries = motion.groups[0]?.entries ?? [];

  const metadata = useMotionMetadata(model, entries);

  return (
    <Block
      title="In motion"
      className="gv-motion"
      controls={<span className="gv-motion-age-label">Last changed</span>}
      count={
        <>
          <MotionCount count={entries.length} metadata={metadata} />
          {needsAttention(model, linkGraph(model), Date.now())
            .filter((signal) => signal.kind === "stale")
            .map((signal) => (
              <details className="gv-stale-review" key={signal.member}>
                <summary>
                  <DisclosureIcon open={false} />
                  {signal.records.length} unchanged
                </summary>
                <div>
                  Active records unchanged for 30+ days. Review whether they still reflect current
                  work.
                  <ul>
                    {signal.records.map((record) => (
                      <li key={record.key}>
                        <button className="gv-inline" onClick={() => openRecord(record)}>
                          {record.title}
                        </button>
                      </li>
                    ))}
                  </ul>
                </div>
              </details>
            ))}
        </>
      }
      info={{
        text: "Records whose lifecycle value is in the active stage, newest change first. Unchanged records have had no update for 30 days; review whether they still reflect current work.",
        display: "title",
      }}
    >
      {entries.length === 0 && <p className="gv-quiet">Nothing in an active stage.</p>}
      <MotionList model={model} entries={entries} />
    </Block>
  );
}

const valueLabel = (value: { name: string; label?: string }) =>
  value.label ?? fieldLabel(value.name);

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

function SpreadBlock({ model, member }: { model: GroupModel; member: Member }) {
  const spreads = useMemo(() => distributions(member), [member]);
  const months = useMemo(() => dateMonths(member, Date.now()), [member]);
  const records = member.records.length;

  return (
    <Block
      title="Composition"
      info={{
        text: `How the ${records} ${plural(records, "record", "records")} spread across each enum field${months ? " and by month" : ""}.`,
        display: "title",
      }}
    >
      {member.kind === "interface" && (
        <div className="gv-spread">
          <h3 className="gv-spread-head">{member.label} types</h3>
          <Implementors model={model} member={member} />
        </div>
      )}
      {spreads.map((spread) => (
        <DistributionRow key={spread.field} distribution={spread} />
      ))}
      {months && <MonthChart chart={months} />}
      {!spreads.length && !months && <p className="gv-quiet">No enum or date fields to chart.</p>}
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

function Connections({ model, member }: { model: GroupModel; member: Member }) {
  const connections = useMemo(() => fieldConnections(member), [member]);

  return (
    <Block
      title="Connections"
      info={{
        text: "Each people, relation, and reverse field: how many records fill it, and its most common targets.",
        display: "title",
      }}
    >
      {connections.length === 0 && <p className="gv-quiet">No relation or reverse fields.</p>}
      <ul className="gv-list">
        {connections.map((connection) => (
          <ConnectionRow key={connection.field} model={model} connection={connection} />
        ))}
      </ul>
    </Block>
  );
}

function Guide({ model, context }: { model: GroupModel; context: ViewContext }) {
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

function BriefingBody({ model, member }: { model: GroupModel; member: Member }) {
  const context = useViewContext();
  const graph = useMemo(() => linkGraph(model), [model]);

  const signals = useMemo(
    () => [...needsAttention(model, graph, Date.now()), ...reverseGaps(member)],
    [model, graph, member],
  );

  const linkedIn = useMemo(() => boundary(model, { links: false }), [model]);
  const { tableChoice } = model;

  // The collection is already open, so a signal's action opens its Table.
  const openTable: MemberAction | undefined = tableChoice
    ? { label: () => "Open table", run: () => openView(tableChoice, context) }
    : undefined;

  return (
    <HighlightProvider>
      <GroupFacts model={model} collection />
      <div className="gv-brief gv-brief-split">
        <div className="gv-brief-col">
          <NeedsAttention
            model={model}
            signals={signals.filter((signal) => signal.kind !== "stale")}
            info="Validation issues and declared warning values."
            memberAction={openTable}
          />
          {/* A lifecycle without an active stage (a contract) has nothing in motion by design. */}
          {member.lifecycle?.values.some((value) => value.stage === "active") && (
            <InMotion model={model} />
          )}
          <RecentChanges
            model={model}
            info="Newest first. Four or more records changed in the same minute collapse into one line."
          />
        </div>
        {/* Current work takes about 60%; the collection's shape and links stack beside it. */}
        <div className="gv-brief-col gv-brief-side">
          <SpreadBlock model={model} member={member} />
          <Connections model={model} member={member} />
          <OutsideNotes
            model={model}
            outside={linkedIn}
            title="Linked from outside"
            info={`Notes of other types that link to these ${lower(member.pluralLabel)}, most connected first.`}
            empty="No notes of other types link here."
          />
          <Guide model={model} context={context} />
        </div>
      </div>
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
