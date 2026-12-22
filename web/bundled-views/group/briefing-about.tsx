// The rows a Briefing ends with: how a type's records connect, how they spread
// over its fields, what each one records, and the guide. Each row states its
// figure, and its leaf shows the records or values behind it. A row with
// nothing recorded behind it is left out.
import { plainWords } from "./note-text.ts";
import {
  BarList,
  Leaf,
  LeafAction,
  LeafItem,
  Mark,
  Section,
  StatusMark,
  NoteLink,
  openCollection,
  openNote,
  openSearch,
  openView,
  typeLabel,
  type TypeDoc,
  type ViewContext,
} from "@rhizome/kit";
import {
  ArrowUpRight,
  BookOpen,
  CalendarDays,
  ChartNoAxesColumn,
  CircleDashed,
  LayoutList,
  Link2,
  List,
  PenLine,
  UserRound,
  type LucideIcon,
} from "lucide-react";

import { boundary, inMotion } from "./activity.ts";
import { REVERSE_SAMPLE } from "./api.ts";
import { ListLeaf, type Line } from "./briefing-ledger.tsx";
import { capital, type Page } from "./briefing-lines.tsx";
import { lower, memberOf, outsideLabel, plural, readableTitle } from "./briefing-parts.tsx";
import {
  dateMonths,
  distributions,
  fieldConnections,
  type DateMonths,
  type Distribution,
  type FieldConnection,
} from "./collection.ts";
import { listWords } from "./findings.ts";
import { fieldLabel, firstSentence, memberLabel, type GroupModel, type Member } from "./model.ts";

const glyph = (Icon: LucideIcon) => (
  <Icon size={16} strokeWidth={1.5} absoluteStrokeWidth aria-hidden="true" />
);

/** "58 technical specs, 17 experience specs and 27 more", from counts in order. */
function countWords(entries: readonly { count: number; label: string }[], shown = 3) {
  const rest = entries.slice(shown).reduce((sum, entry) => sum + entry.count, 0);

  return listWords([
    ...entries.slice(0, shown).map((entry) => `${entry.count} ${entry.label}`),
    ...(rest > 0 ? [`${rest} more`] : []),
  ]);
}

/* ---- Guide ---- */

export function guideLines({ model }: Page): Line[] {
  const { guide } = model;

  if (!guide) return [];

  return [
    {
      id: "about:guide",
      title: guide.title,
      detail: guide.summary ?? "The guide to these records",
      mark: glyph(BookOpen),
      leaf: () => (
        <Leaf
          kind="Guide"
          title={<NoteLink path={guide.path}>{guide.title}</NoteLink>}
          lead={guide.summary ?? "How these records are written and used."}
          facts={[{ label: "File", value: <span className="gv-leaf-path">{guide.path}</span> }]}
          actions={
            <LeafAction
              icon={glyph(ArrowUpRight)}
              shortcut="Enter"
              onClick={() => openNote(guide.path)}
            >
              Open
            </LeafAction>
          }
        />
      ),
    },
  ];
}

/** Authored views of the type, which the switcher also offers. */
export const viewLines = ({ model }: Page, context: ViewContext): Line[] =>
  model.views.map((view) => ({
    id: `about:view:${view.id}`,
    title: view.name,
    detail: view.description ?? "A view of these records",
    mark: glyph(LayoutList),
    leaf: () => (
      <Leaf
        kind="View"
        title={view.name}
        sentence
        lead={view.description ?? "An authored view of these records."}
        actions={
          <LeafAction
            icon={glyph(ArrowUpRight)}
            shortcut="Enter"
            onClick={() => openView(view.id, context)}
          >
            Open
          </LeafAction>
        }
      />
    ),
  }));

/* ---- Types ---- */

/** The types of a group nobody has written in yet, each with what it is for. */
export const memberLines = ({ model, colors }: Page, open: (type: string) => void): Line[] =>
  model.members.map((member) => ({
    id: `type:${member.name}`,
    title: memberLabel(model, member, { plural: true }),
    detail: firstSentence(member.description) || undefined,
    mark: <Mark kind="type" fill="solid" color={colors(member.name)} label="" />,
    leaf: () => (
      <Leaf
        kind="Type"
        title={memberLabel(model, member, { plural: true })}
        sentence
        lead={member.description || undefined}
        actions={
          <LeafAction icon={glyph(ArrowUpRight)} shortcut="Enter" onClick={() => open(member.name)}>
            Open {lower(memberLabel(model, member, { plural: true }))}
          </LeafAction>
        }
      />
    ),
  }));

/** Why some types have no Active list: their lifecycle marks no value as work in progress. */
export function stageHintLines({ model }: Page): Line[] {
  const { withoutActiveStage, withoutLifecycle } = inMotion(model);

  if (!withoutActiveStage.length) return [];

  const names = (members: readonly string[]) =>
    members
      .flatMap((name) => memberOf(model, name) ?? [])
      .map((member) => memberLabel(model, member, { plural: true }));

  const enums = new Set(
    withoutActiveStage.flatMap((name) => {
      const member = memberOf(model, name);
      const field = member?.fields.find((entry) => entry.name === member.lifecycle?.field);

      return field?.typeName ?? member?.lifecycle?.field ?? [];
    }),
  );

  const title = `${listWords(names(withoutActiveStage))} have no Active list`;

  return [
    {
      id: "about:stages",
      title,
      detail: `The schema marks no value of ${listWords([...enums])} as work in progress`,
      mark: glyph(CircleDashed),
      leaf: () => (
        <Leaf
          kind={model.name}
          title={title}
          sentence
          lead={
            <>
              <p>
                To list them under Active, mark a value of{" "}
                {[...enums].map((name, index) => (
                  <span key={name}>
                    {index > 0 && " or "}
                    <code>{name}</code>
                  </span>
                ))}{" "}
                with <code>@view(stage: active)</code> in the schema.
              </p>
              {withoutLifecycle.length > 0 && (
                <p>
                  {listWords(names(withoutLifecycle))}{" "}
                  {plural(withoutLifecycle.length, "has", "have")} no lifecycle, so nothing there
                  can be active.
                </p>
              )}
            </>
          }
        />
      ),
    },
  ];
}

/* ---- Connections ---- */

/** "all 7 materials", "9 of 10 stories", or "the only effort workspace". */
function shareWords(filled: number, total: number, { label, pluralLabel }: Member) {
  if (total === 1) return `the only ${lower(label)}`;

  return `${filled === total ? "all" : `${filled} of`} ${total} ${lower(pluralLabel)}`;
}

/** A field's target type by its plural label, or the type name humanized. */
const targetLabel = (model: GroupModel, type: string) =>
  model.typeLabels.get(type)?.pluralLabel ?? fieldLabel(type);

function connectionLine({ model, colors }: Page, connection: FieldConnection): Line {
  const { field, direction, filled, total, targets, sampled, people, targetType } = connection;
  const forward = direction === "forward";
  const name = forward ? fieldLabel(field) : targetLabel(model, targetType);
  const many = lower(model.members[0].pluralLabel);
  const most = targets.at(0);

  return {
    id: `connects:${field}`,
    title: name,
    detail: forward
      ? `On ${shareWords(filled, total, model.members[0])}${most && most.count > 1 ? `, most often ${most.note.title}` : ""}`
      : `Linked to ${shareWords(filled, total, model.members[0])}`,
    mark: people ? (
      glyph(UserRound)
    ) : (
      <Mark
        kind="type"
        fill="solid"
        color={colors(targetType)}
        label={targetLabel(model, targetType)}
      />
    ),
    leaf: () => (
      <ListLeaf
        kind={`${model.members[0].pluralLabel} ${forward ? "link to" : "are linked from"} ${lower(targetLabel(model, targetType))}`}
        title={
          forward
            ? `${filled} of ${total} ${many} ${plural(filled, "names", "name")} ${lower(fieldLabel(field))}`
            : `${filled} of ${total} ${many} ${plural(filled, "has", "have")} ${lower(targetLabel(model, targetType))}`
        }
        lead={
          sampled
            ? `Most linked first, counted from the first ${REVERSE_SAMPLE} links of each record.`
            : "Most linked first."
        }
        items={targets.map(({ note, count }) => ({
          key: note.path,
          title: note.title,
          path: note.path,
          note: count,
        }))}
      />
    ),
  };
}

/** Links the schema allows and no record has: one row, not a row of zeros each. */
function unusedLine({ model }: Page, unused: readonly FieldConnection[]): Line[] {
  if (!unused.length) return [];

  const names = unused.map(({ field, direction, targetType }) =>
    direction === "forward" ? fieldLabel(field) : targetLabel(model, targetType),
  );

  const title = `${names.length} ${plural(names.length, "link", "links")} the schema allows, not used yet`;

  return [
    {
      id: "connects:unused",
      title,
      detail: listWords(names),
      mark: <Mark kind="type" fill="dashed" label="Not used" />,
      leaf: () => (
        <ListLeaf
          kind={model.members[0].pluralLabel}
          title={title}
          lead={`No ${lower(model.members[0].label)} has one of these yet.`}
          items={unused.map(({ field, direction, targetType }, index) => ({
            key: field,
            title: names[index],
            note:
              direction === "forward"
                ? `to ${lower(targetLabel(model, targetType))}`
                : "from the other side",
          }))}
        />
      ),
    },
  ];
}

/** Notes of other types that link to the records, as one row. */
function outsideLine({ model, colors }: Page): Line[] {
  const { notes, byType, incomplete } = boundary(model, { links: false });

  if (!notes.length) return [];
  const many = lower(model.members[0].pluralLabel);

  const title = `${incomplete ? "At least " : ""}${notes.length} other ${plural(notes.length, "note links", "notes link")} to these ${many}`;

  return [
    {
      id: "connects:outside",
      title,
      detail: capital(
        countWords(
          byType.map(({ type, count }) => ({ count, label: outsideLabel(model, type, count) })),
        ),
      ),
      mark: glyph(Link2),
      leaf: () => (
        <ListLeaf
          kind="Linked from other types"
          title={title}
          lead={
            <>
              Most connected first.
              {incomplete && (
                <>
                  {" "}
                  Some records have more links than were read, so there may be more.{" "}
                  <button
                    type="button"
                    className="rz-text-button"
                    onClick={() => openSearch({ folder: "" })}
                  >
                    Search all notes
                  </button>
                </>
              )}
            </>
          }
          items={notes.map((note) => ({
            key: note.path,
            // A timestamped file name reads by its slug.
            title: readableTitle(note.title) ?? note.title,
            path: note.path,
            mark: (
              <Mark
                kind="type"
                fill={note.type ? "solid" : "ring"}
                color={note.type ? colors(note.type) : undefined}
                label={capital(outsideLabel(model, note.type, 1))}
              />
            ),
            note: `${note.touches.length} ${plural(note.touches.length, "link", "links")}`,
          }))}
        />
      ),
    },
  ];
}

export function connectionLines(page: Page): Line[] {
  const connections = fieldConnections(page.model.members[0]);

  return [
    ...connections.filter(({ filled }) => filled > 0).map((entry) => connectionLine(page, entry)),
    ...outsideLine(page),
    ...unusedLine(
      page,
      connections.filter(({ filled }) => filled === 0),
    ),
  ];
}

/* ---- Spread ---- */

const valueLabel = (value: { name: string; label?: string }) =>
  value.label ?? fieldLabel(value.name);

/** "3 active, 112 complete and 1 archived": a field's values, in the schema's order. */
export const spreadWords = ({ values, empty, other }: Distribution, shown = 5) =>
  countWords(
    [
      ...values.map(({ value, count }) => ({ count, label: lower(valueLabel(value)) })),
      ...(other ? [{ count: other, label: "other" }] : []),
      ...(empty ? [{ count: empty, label: "blank" }] : []),
    ],
    shown,
  );

/** The lifecycle's spread, for the answer. */
export const stageSpread = (member: Member) =>
  distributions(member).find(({ role }) => role === "lifecycle");

function spreadLine(page: Page, spread: Distribution, context: ViewContext): Line {
  const { model } = page;
  const { field, role, values, options, empty, other, total } = spread;
  const stage = role === "lifecycle";
  const many = lower(model.members[0].pluralLabel);
  const { boardChoice } = model;

  const bars = [
    ...values.map(({ value, count }) => ({
      key: value.name,
      label:
        role === "category" ? (
          valueLabel(value)
        ) : (
          <StatusMark value={value.name} values={options} />
        ),
      value: count,
    })),
    ...(other ? [{ key: "\u0000other", label: "Not in the schema", value: other }] : []),
    ...(empty ? [{ key: "\u0000empty", label: "Blank", value: empty }] : []),
  ];

  return {
    id: `about:${field}`,
    title: stage ? "Stages" : fieldLabel(field),
    detail: capital(spreadWords(spread)),
    mark: glyph(ChartNoAxesColumn),
    leaf: () => (
      <Leaf
        kind={model.members[0].pluralLabel}
        title={`${stage ? "Stage" : fieldLabel(field)} of ${total} ${many}`}
        sentence
        actions={
          stage &&
          boardChoice && (
            <LeafAction
              icon={glyph(ArrowUpRight)}
              shortcut="Enter"
              onClick={() => openView(boardChoice, context)}
            >
              Open Board
            </LeafAction>
          )
        }
        lead={<BarList label={`${fieldLabel(field)} of ${total} ${many}`} items={bars} />}
      />
    ),
  };
}

const monthLabel = (month: string, options: Intl.DateTimeFormatOptions) =>
  new Date(Number(month.slice(0, 4)), Number(month.slice(5, 7)) - 1, 1).toLocaleDateString(
    undefined,
    options,
  );

const LONG_MONTH = { month: "short", year: "numeric" } as const;

/** Months a chart labels bar by bar; longer spans label only the ends. */
const LABELLED_MONTHS = 12;

/** Records per month of the primary date, as bars from the first month to the last. */
function MonthChart({ chart }: { chart: DateMonths }) {
  const { months } = chart;
  const busiest = Math.max(...months.map((entry) => entry.count));
  const label = fieldLabel(chart.field);
  const first = monthLabel(months[0].month, LONG_MONTH);
  const last = monthLabel(months[months.length - 1].month, LONG_MONTH);
  const perBar = months.length <= LABELLED_MONTHS;

  return (
    <div
      className="gv-months"
      role="img"
      aria-label={`${label} per month, ${first} to ${last}: the most, ${busiest}, in ${busiestMonth(chart)}`}
    >
      {months.map((entry, index) => (
        <span key={entry.month} title={`${monthLabel(entry.month, LONG_MONTH)}: ${entry.count}`}>
          {/* An empty month draws no bar and no count. */}
          <span className="gv-month-bar">
            {perBar && entry.count > 0 && <b>{entry.count}</b>}
            {entry.count > 0 && <i style={{ height: `${(entry.count / busiest) * 100}%` }} />}
          </span>
          <span className="gv-month-name">
            {perBar
              ? monthLabel(entry.month, { month: "short" })
              : index === 0
                ? first
                : index === months.length - 1
                  ? last
                  : ""}
          </span>
        </span>
      ))}
    </div>
  );
}

const busiestMonth = ({ months }: DateMonths) =>
  monthLabel(
    months.reduce((best, entry) => (entry.count > best.count ? entry : best)).month,
    LONG_MONTH,
  );

function monthLine({ model }: Page, chart: DateMonths): Line {
  const name = chart.field === "createdAt" ? "Created" : fieldLabel(chart.field);
  const most = Math.max(...chart.months.map((entry) => entry.count));

  return {
    id: `about:${chart.field}:months`,
    title: `${name} by month`,
    detail: `Most in ${busiestMonth(chart)}, ${most} of them`,
    mark: glyph(CalendarDays),
    leaf: () => (
      <Leaf
        kind={model.members[0].pluralLabel}
        title={`${name} by month`}
        sentence
        lead={
          <>
            <MonthChart chart={chart} />
            {(chart.earlier > 0 || chart.undated > 0) && (
              <p className="gv-quiet">
                {listWords([
                  ...(chart.earlier > 0 ? [`${chart.earlier} earlier`] : []),
                  ...(chart.undated > 0 ? [`${chart.undated} with no date`] : []),
                ])}
              </p>
            )}
          </>
        }
      />
    ),
  };
}

/** Records of an interface by the type that implements it, most first. */
function implementorLine({ model, colors }: Page): Line[] {
  const [member] = model.members;

  if (member.kind !== "interface") return [];
  const counts = new Map<string, number>();

  for (const record of member.records) counts.set(record.type, (counts.get(record.type) ?? 0) + 1);

  const entries = [...counts]
    .sort((a, b) => b[1] - a[1])
    .map(([type, count]) => {
      const labels = model.typeLabels.get(type);

      return { type, count, label: labels ? typeLabel(labels, { count }) : fieldLabel(type) };
    });

  if (!entries.length) return [];

  return [
    {
      id: "about:types",
      title: "Types",
      detail: capital(
        countWords(entries.map((entry) => ({ ...entry, label: lower(entry.label) }))),
      ),
      mark: glyph(List),
      leaf: () => (
        <Leaf
          kind={member.pluralLabel}
          title={`${entries.length} ${plural(entries.length, "type", "types")} of ${lower(member.label)}`}
          sentence
        >
          <ul>
            {entries.map(({ type, count, label }) => (
              <LeafItem
                key={type}
                mark={<Mark kind="type" fill="solid" color={colors(type)} label="" />}
                note={count}
              >
                <button
                  type="button"
                  className="rz-text-button"
                  onClick={() => openCollection(type)}
                >
                  {label}
                </button>
              </LeafItem>
            ))}
          </ul>
        </Leaf>
      ),
    },
  ];
}

/** Records a type needs before how they spread says more than the list does. */
const SPREAD_RECORDS = 3;

export function spreadLines(page: Page, context: ViewContext): Line[] {
  const [member] = page.model.members;

  if (member.records.length < SPREAD_RECORDS) return [];
  const months = dateMonths(member, page.now);

  return [
    ...implementorLine(page),
    ...distributions(member)
      .filter(({ values }) => values.length > 0)
      .map((spread) => spreadLine(page, spread, context)),
    ...(months ? [monthLine(page, months)] : []),
  ];
}

/* ---- Fields ---- */

const FIELD_ICONS = {
  scalar: PenLine,
  section: PenLine,
  enum: List,
  link: Link2,
  reverse: Link2,
  neighbor: Link2,
} satisfies Record<TypeDoc["fields"][number]["kind"], LucideIcon>;

/** What a record of the type holds: each authored field, and what it is for. */
export const fieldLines = ({ model }: Page, doc: TypeDoc | undefined): Line[] =>
  (doc?.fields ?? [])
    .filter((field) => field.kind !== "reverse" && field.kind !== "neighbor")
    .map((field) => {
      const values = field.enum?.values ?? [];
      const targets = field.kind === "link" && field.typeName;
      const conditions = field.requiredWhen ?? [];

      return {
        id: `field:${field.name}`,
        title: fieldLabel(field.name),
        // A row shows plain text, so code marks would show as themselves.
        detail: field.summary && plainWords(field.summary),
        mark: glyph(FIELD_ICONS[field.kind]),
        when: field.required ? "Required" : null,
        leaf: () => (
          <Leaf
            kind={`Field of ${lower(model.members[0].pluralLabel)}`}
            title={fieldLabel(field.name)}
            sentence
            lead={field.summary && plainWords(field.summary)}
            facts={[
              { label: "Name", value: <code>{field.name}</code> },
              {
                label: "Required",
                value: field.required
                  ? "Always"
                  : conditions.length > 0
                    ? `When ${listWords(conditions.map((when) => `${lower(fieldLabel(when.field))} is ${lower(fieldLabel(when.equals))}`))}`
                    : "No",
              },
              {
                label: "Links to",
                value: targets && targetLabel(model, targets),
              },
              { label: "Why", value: field.policy?.reason },
            ]}
          >
            {values.length > 0 && (
              <Section title="Values" count={values.length}>
                <ul>
                  {values.map((value) => (
                    <LeafItem key={value.name} detail={value.summary && plainWords(value.summary)}>
                      {value.stage ? (
                        <StatusMark value={value.name} values={values} />
                      ) : (
                        valueLabel(value)
                      )}
                    </LeafItem>
                  ))}
                </ul>
              </Section>
            )}
          </Leaf>
        ),
      };
    });
