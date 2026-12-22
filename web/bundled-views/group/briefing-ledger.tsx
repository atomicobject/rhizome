// The Briefings' one page: the answer, then bands of rows, and the open row on
// a leaf (DESIGN.md, the Ledger). Every Briefing describes its page as bands
// of lines, so the four of them select, wrap, and read alike.
//
// - BriefingLedger: the page from its bands.
// - BriefingState: a model that is loading, failed, or missing.
// - RecordLeaf: any note or embedded record, with what the Briefing says about it first.
// - ListLeaf, Items: several records behind one row.
// - DayStrip: records on the day they last changed.
import {
  Ask,
  Band,
  Leaf,
  LeafAction,
  LeafItem,
  Ledger,
  Mark,
  MoreToggle,
  NodeLink,
  NoteLink,
  RelativeTime,
  Row,
  RowAction,
  Section,
  StatusMark,
  getNodePreview,
  openNode,
  useGraphQL,
  useLedgerSelection,
  useTypeDocs,
  useViewParams,
  type LedgerColumn,
  type SectionStatus,
  type TypeFieldDoc,
} from "@rhizome/kit";
import { useQuery } from "@tanstack/react-query";
import { ArrowUpRight } from "lucide-react";
import {
  Fragment,
  Suspense,
  lazy,
  useMemo,
  useState,
  type CSSProperties,
  type ReactNode,
} from "react";

import { RECORD_CAP, isString, type RecordRef } from "./api.ts";
import "./briefing.css";
import { dayTitle, shortDay, type DayStripData } from "./changes.ts";
import { GroupPage } from "./components.tsx";
import { listWords } from "./findings.ts";
import type { GroupModelState } from "./load.ts";
import { fieldLabel, memberLabel } from "./model.ts";
import { plainWords, noteOpening } from "./note-text.ts";

/** One row, and the leaf it opens. */
export type Line = {
  /** Unique on the page; the `record` param keeps the open one on the URL. */
  id: string;
  title: ReactNode;
  /** The record the row opens; none for a row about several. */
  node?: RecordRef;
  mark?: ReactNode;
  detail?: ReactNode;
  /** The type column; only pages with more than one type have it. */
  kind?: ReactNode;
  /** The last column. */
  when?: ReactNode;
  leaf: () => ReactNode;
  /** The key of the record the row is about, so a later band can leave it out. */
  record?: string;
};

/** A heading and its rows. A band without rows is left out, unless it opens and closes. */
export type LineBand = {
  key: string;
  title: ReactNode;
  count?: number;
  note?: ReactNode;
  /** Whether a band that opens and closes shows its rows. */
  open?: boolean;
  onToggle?: () => void;
  lines: readonly Line[];
  /** Its rows are still on their way, so the heading says so in their place. */
  reading?: boolean;
};

/** The first and last columns' labels, on every page but one that lists no records. */
const RECORDS = ["Record", "Changed"] as const;

const TYPE_COLUMN: LedgerColumn = { label: "Type", width: "minmax(0, 0.28fr)", narrow: "hide" };

/** The bands' lines a reader can move through: a closed band's are left out. */
export const openLines = (bands: readonly LineBand[]) =>
  bands.flatMap((band) => (band.open === false ? [] : band.lines));

function LineRow({ line, typed }: { line: Line; typed: boolean }) {
  const { id, node, mark, title, detail, kind = null, when = null } = line;

  const row = {
    id,
    node,
    mark,
    title,
    detail: isString(detail) ? plainWords(detail) : detail,
    actions: node && (
      <RowAction icon={<ArrowUpRight />} label="Open" onClick={() => openNode(node)} />
    ),
  };

  // A row's children are its cells in order, so a page without types passes one.
  return typed ? (
    <Row {...row}>
      {kind}
      {when}
    </Row>
  ) : (
    <Row {...row}>{when}</Row>
  );
}

export function BriefingLedger({
  label,
  bands: given,
  typed = false,
  columns: [first, last] = RECORDS,
  answer,
  status,
  partial,
  onRetry,
  busy,
}: {
  label: string;
  bands: readonly LineBand[];
  /** Name each row's type in a column of its own. */
  typed?: boolean;
  /** What the first and last columns are called. */
  columns?: readonly [first: string, last: string];
  /** The answer above the list; `select` opens a line. */
  answer?: (select: (id: string) => void) => ReactNode;
  status?: SectionStatus;
  partial?: ReactNode;
  onRetry?: () => void;
  busy?: boolean;
}) {
  const columns = useMemo(
    (): LedgerColumn[] => [
      { label: first },
      ...(typed ? [TYPE_COLUMN] : []),
      { label: last, width: "76px", align: "end" },
    ],
    [first, last, typed],
  );

  // A link, Back, or Forward may name a row in a closed band, which opens until the reader closes it.
  const { record } = useViewParams();

  const [named, setNamed] = useState<{ record: unknown; bands: string[] }>({
    record: null,
    bands: [],
  });

  const holding = given.find((band) => band.lines.some((line) => line.id === record));

  if (record !== named.record && (!record || holding))
    setNamed({
      record,
      bands: holding ? [...new Set([...named.bands, holding.key])] : named.bands,
    });

  const bands = useMemo(
    () =>
      given.map((band) => {
        const { key, open, onToggle } = band;

        if (!named.bands.includes(key) || !onToggle) return band;

        return {
          ...band,
          open: true,
          onToggle: () => {
            setNamed((now) => ({ ...now, bands: now.bands.filter((other) => other !== key) }));

            if (open !== false) onToggle();
          },
        };
      }),
    [given, named.bands],
  );

  // Moving the selection leaves the bands as they are, so their rows are kept.
  const rows = useMemo(
    () =>
      bands
        .filter((band) => band.lines.length > 0 || band.reading)
        .map((band) => (
          <Fragment key={band.key}>
            <Band
              title={band.title}
              count={band.count?.toLocaleString("en-US")}
              note={band.reading ? "Reading…" : band.note}
              open={band.open}
              onToggle={band.onToggle}
            />
            {band.open !== false &&
              band.lines.map((line) => <LineRow key={line.id} line={line} typed={typed} />)}
          </Fragment>
        )),
    [bands, typed],
  );

  const lines = status && status.status !== "ready" ? [] : openLines(bands);

  // The row the address names may still be on its way; another must not open in its place.
  const awaited =
    !!record && bands.some((band) => band.reading) && !lines.some((line) => line.id === record);

  const selection = useLedgerSelection({
    ids: awaited ? [] : lines.map((line) => line.id),
    param: "record",
  });

  const open = lines.find((line) => line.id === selection.selected);

  return (
    <main className="gv-ledger-page" aria-busy={busy || undefined}>
      <Ledger
        label={label}
        what="this briefing"
        columns={columns}
        selection={selection}
        answer={answer?.(selection.select)}
        status={status}
        partial={partial}
        onRetry={onRetry}
        leaf={open && <Fragment key={open.id}>{open.leaf()}</Fragment>}
      >
        {rows}
      </Ledger>
    </main>
  );
}

/** What a loaded model is missing: a failed refresh, or records past the read's limit. */
export function modelNotice({
  model,
  refreshError,
}: Extract<GroupModelState, { status: "ready" }>): string | undefined {
  const more = model.members.filter((member) => member.truncated);

  const notices = [
    ...(refreshError
      ? [`Could not refresh: ${refreshError.message}. Showing what loaded last.`]
      : []),
    ...(more.length
      ? [
          `Showing the ${RECORD_CAP} most recently changed records of each type; ${listWords(more.map((member) => memberLabel(model, member, { plural: true })))} have more.`,
        ]
      : []),
  ];

  return notices.length ? notices.join(" ") : undefined;
}

/** The page of a model that is not ready: loading rows, a failure with Retry, or its state line. */
export function BriefingState({
  state,
  subject,
  typed,
}: {
  state: Exclude<GroupModelState, { status: "ready" }>;
  subject: "group" | "collection";
  typed?: boolean;
}) {
  if (state.status === "missing")
    return (
      <GroupPage state={state} subject={subject}>
        {() => null}
      </GroupPage>
    );

  return <BriefingLedger label="Briefing" bands={[]} typed={typed} status={state} />;
}

/* ---- Leaves ---- */

/** A note or an embedded record, as a row knows it. */
export type Subject = {
  ref: RecordRef;
  title: string;
  /** Its type's name; null for an untyped note. */
  type: string | null;
  typeLabel: string;
  updatedAt: number | null;
  color: string | undefined;
};

/** The form of a ref the preview API reads: a note's path, or an embedded record's locator. */
const previewKey = (ref: RecordRef) =>
  ref.kind === "NOTE"
    ? ref.notePath
    : (ref.nodeId ?? (ref.fragment ? `${ref.notePath}#${ref.fragment}` : ref.notePath));

const NO_TYPES: readonly string[] = [];

const URL_VALUE = /^https?:\/\/\S+$/;

/** "#284" for a pull request or an issue; other addresses without their protocol. */
const shortUrl = (url: string) => {
  const number = /\/(?:pull|issues|merge_requests)\/(\d+)\/?$/.exec(url)?.[1];

  return number ? `#${number}` : url.replace(/^https?:\/\/(?:www\.)?/, "").replace(/\/$/, "");
};

const DATE_VALUE = /^(\d{4})-(\d{2})-(\d{2})(?:T|$)/;

/** One authored value: an address as a link, a date in words, a boolean as yes or no. */
function Value({ text }: { text: string }) {
  if (URL_VALUE.test(text))
    return (
      <a href={text} target="_blank" rel="noopener noreferrer" className="rz-note-link">
        {shortUrl(text)}
      </a>
    );

  const date = DATE_VALUE.exec(text);

  if (date)
    return new Date(Number(date[1]), Number(date[2]) - 1, Number(date[3])).toLocaleDateString(
      undefined,
      { month: "short", day: "numeric", year: "numeric" },
    );

  return text === "true" ? "Yes" : text === "false" ? "No" : plainWords(text);
}

type PreviewField = Awaited<ReturnType<typeof getNodePreview>>["fields"][number];

function FieldValues({ field, doc }: { field: PreviewField; doc: TypeFieldDoc | undefined }) {
  const more = field.truncated ? ` and ${field.truncated} more` : "";

  if (field.values.some((value) => value.target))
    return (
      <ul>
        {field.values.map((value) => (
          <LeafItem key={value.target ?? value.text}>
            {value.target ? <NoteLink path={value.target}>{value.text}</NoteLink> : value.text}
          </LeafItem>
        ))}
        {more && <li className="gv-quiet">{more.trim()}</li>}
      </ul>
    );

  const values = doc?.enum?.values ?? [];
  const staged = values.some((value) => value.stage);

  return (
    <>
      {field.values.map((value, index) => (
        <Fragment key={value.text}>
          {index > 0 && ", "}
          {staged ? (
            <StatusMark value={value.text} values={values} />
          ) : (
            <Value text={values.find((entry) => entry.name === value.text)?.label ?? value.text} />
          )}
        </Fragment>
      ))}
      {more}
    </>
  );
}

// The renderer loads with the first record that has text to show.
const MarkdownDocument = lazy(async () => ({
  default: (await import("@rhizome/kit/markdown")).MarkdownDocument,
}));

const LINKED_FROM = 24;

type Context = {
  note?: { format: string; content: string } | null;
  node: {
    neighborhood: {
      truncated: boolean;
      nodes: readonly { path?: string; title: string; resolvedType: string | null }[];
    };
  } | null;
};

const LINKING = `node(ref: $ref) {
    neighborhood(direction: INBOUND, first: ${LINKED_FROM}) {
      truncated
      nodes { ... on Node { path title resolvedType } }
    }
  }`;

/** What links to a whole note, and its text. */
const NOTE_CONTEXT = `query NoteContext($ref: String!) {
  ${LINKING}
  note(path: $ref) { format content }
}`;

/** What links to a record inside a note; its fields already hold its text. */
const RECORD_CONTEXT = `query RecordContext($ref: String!) {
  ${LINKING}
}`;

/** "plans/rollout.md#risks" as "rollout". */
const fileOf = (path: string) => path.replace(/#.*$/, "").split("/").at(-1)?.replace(/\.md$/, "");

/** The notes that link to the record, and how its own note begins. */
function RecordContext({
  node,
  context: { note, node: target },
  labelOf,
}: {
  node: RecordRef;
  context: Context;
  labelOf: TypeLabel;
}) {
  const opening = note?.format === "markdown" ? noteOpening(note.content) : null;

  const nodes = target?.neighborhood.nodes ?? [];

  const linking = nodes.flatMap(({ path, title, resolvedType }, index) =>
    path
      ? [
          {
            key: `${path}:${index}`,
            title,
            path,
            // Notes with one title between them are told apart by their files.
            detail:
              nodes.filter((other) => other.title === title).length > 1 ? fileOf(path) : undefined,
            // Internal fallback types name untyped notes.
            note: labelOf(resolvedType?.startsWith("_") ? null : resolvedType),
          },
        ]
      : [],
  );

  return (
    <>
      {linking.length > 0 && (
        <Section
          title="Linked from"
          count={`${linking.length}${target?.neighborhood.truncated ? "+" : ""}`}
        >
          <Items limit={5} items={linking} />
        </Section>
      )}
      {opening?.text && (
        <section className="rz-section" aria-label="How it begins">
          <Suspense fallback={null}>
            <MarkdownDocument source={opening.text} className="gv-leaf-text" />
          </Suspense>
          {opening.more && (
            <p className="gv-leaf-note">
              <NodeLink node={node}>Read the rest</NodeLink>
            </p>
          )}
        </section>
      )}
    </>
  );
}

/** A note type's label, or "Untyped note" for null. */
export type TypeLabel = (type: string | null) => string;

/** Reads a type's label. One the schema never labelled carries its own name, "ActionItem". */
export function labelFrom(
  labels: ReadonlyMap<string, { label: string }> | null | undefined,
  type: string | null,
) {
  if (!type) return "Untyped note";
  const label = labels?.get(type)?.label ?? type;

  return label === type && /[a-z][A-Z]/.test(type) ? fieldLabel(type) : label;
}

/**
 * A record on the leaf: what it is, what the Briefing says about it, then its
 * summary, the fields it fills, what links to it, and how it begins. Only the
 * open record is read, so a long list costs nothing until a row is chosen.
 */
export function RecordLeaf({
  subject,
  summary,
  finding,
  actions,
  ask,
  labelOf,
}: {
  subject: Subject;
  labelOf: TypeLabel;
  /** The summary, when the page has already read it. */
  summary?: string | null;
  /** What is wrong, why it matters, and what settles it. It comes first. */
  finding?: ReactNode;
  /** `LeafAction`s after Open. */
  actions?: ReactNode;
  /** The chat request; naming the record is enough by default. */
  ask?: string;
}) {
  const { ref, title, type, typeLabel, updatedAt, color } = subject;
  const key = previewKey(ref);

  const preview = useQuery({
    queryKey: ["group-views", "preview", key],
    queryFn: ({ signal }) => getNodePreview(key, undefined, { signal }),
  });

  const context = useGraphQL<Context>(ref.kind === "NOTE" ? NOTE_CONTEXT : RECORD_CONTEXT, {
    ref: key,
  });

  const missing = [
    ...(preview.isError ? ["its summary and fields"] : []),
    ...(context.isError ? ["what links to it or how it begins"] : []),
  ];

  const types = useMemo(() => (type ? [type] : NO_TYPES), [type]);
  const fields = useTypeDocs(types).docs[type ?? ""]?.fields ?? [];
  const lead = plainWords(preview.data?.summary ?? summary ?? "");

  return (
    <Leaf
      kind={
        <>
          <Mark kind="type" fill={type ? "solid" : "ring"} color={color} label={typeLabel} />{" "}
          {typeLabel} {preview.data?.identifier && <code>{preview.data.identifier}</code>}
        </>
      }
      aside={
        updatedAt !== null && (
          <>
            Changed <RelativeTime value={updatedAt} />
          </>
        )
      }
      title={<NodeLink node={ref}>{title}</NodeLink>}
      partial={missing.length > 0 && `Could not read ${missing.join(" or ")}.`}
      onRetry={() => {
        if (preview.isError) void preview.refetch();

        if (context.isError) void context.refetch();
      }}
      lead={
        finding ? (
          <>
            {finding}
            {lead && <p className="gv-leaf-summary">{lead}</p>}
          </>
        ) : (
          lead
        )
      }
      facts={[
        ...(preview.data?.fields ?? []).map((field) => ({
          label: field.label,
          count: field.kind === "link" ? field.values.length + (field.truncated ?? 0) : undefined,
          value: field.values.length > 0 && (
            <FieldValues field={field} doc={fields.find((entry) => entry.name === field.name)} />
          ),
        })),
        { label: "File", value: <span className="gv-leaf-path">{ref.notePath}</span> },
      ]}
      actions={
        <>
          <LeafAction icon={<ArrowUpRight />} shortcut="Enter" node={ref}>
            Open
          </LeafAction>
          {actions}
          <Ask text={ask ?? `Help me with "${title}" (${ref.notePath}).`} />
        </>
      }
    >
      {context.data && <RecordContext node={ref} context={context.data} labelOf={labelOf} />}
    </Leaf>
  );
}

export type Item = {
  key: string;
  title: string;
  /** A record to open, or a note's path. */
  node?: RecordRef;
  path?: string;
  /** Opens something that is neither, such as a set in Problems. */
  onOpen?: () => void;
  mark?: ReactNode;
  detail?: ReactNode;
  note?: ReactNode;
};

/** Records in a leaf, the first `limit` of them until the reader asks for the rest. */
export function Items({ items, limit = 24 }: { items: readonly Item[]; limit?: number }) {
  const [open, setOpen] = useState(false);
  const shown = open ? items : items.slice(0, limit);

  return (
    <>
      <ul>
        {shown.map(({ key, title, node, path, onOpen, mark, detail, note }) => (
          <LeafItem key={key} mark={mark} detail={detail} note={note}>
            {node ? (
              <NodeLink node={node}>{title}</NodeLink>
            ) : path ? (
              <NoteLink path={path}>{title}</NoteLink>
            ) : onOpen ? (
              <button type="button" className="rz-text-button" onClick={onOpen}>
                {title}
              </button>
            ) : (
              title
            )}
          </LeafItem>
        ))}
      </ul>
      {items.length > limit && (
        <p>
          <MoreToggle hidden={items.length - limit} open={open} onToggle={() => setOpen(!open)} />
        </p>
      )}
    </>
  );
}

/** Paths for a chat request: enough to work from, and how many more there are. */
export function pathLines(paths: readonly string[]) {
  const shown = [...new Set(paths)];
  const rest = shown.length - 20;

  return [...shown.slice(0, 20), ...(rest > 0 ? [`and ${rest} more`] : [])]
    .map((path) => `- ${path}`)
    .join("\n");
}

/** The leaf of a row about several records: what they share, why it matters, and each of them. */
export function ListLeaf({
  kind,
  aside,
  title,
  lead,
  items,
  actions,
  ask,
  children,
}: {
  kind: ReactNode;
  aside?: ReactNode;
  title: string;
  lead?: ReactNode;
  items: readonly Item[];
  actions?: ReactNode;
  ask?: string;
  children?: ReactNode;
}) {
  return (
    <Leaf
      kind={kind}
      aside={aside}
      title={title}
      sentence
      lead={lead}
      actions={
        <>
          {actions}
          {ask && <Ask text={ask} />}
        </>
      }
    >
      {children}
      {items.length > 0 && (
        <section className="rz-section gv-leaf-list" aria-label={title}>
          <Items items={items} />
        </section>
      )}
    </Leaf>
  );
}

/* ---- The strip of days ---- */

/** The strip's height, and the least and most a record takes of it, in pixels. */
const STRIP_HEIGHT = 96;

const UNIT = { least: 3, most: 5 };

/** Mondays and today, without a Monday that would run into today's label. */
const axisLabels = (days: DayStripData["days"]) =>
  days.flatMap(({ day }, index) =>
    index === days.length - 1
      ? [{ day, column: index + 1, text: "Today", last: true }]
      : new Date(`${day}T12:00:00`).getDay() === 1 && index > 1 && index < days.length - 5
        ? [{ day, column: index + 1, text: shortDay(day), last: false }]
        : [],
  );

/** Kinds the legend names; the rest share a quiet colour. */
const LEGEND = 5;

/**
 * Records stacked on the day they last changed, by kind. A record leaves its
 * old day when it changes again, so this is not a history of activity, and the
 * caption says what it counts.
 */
export function DayStrip({
  strip,
  noun,
  kind,
}: {
  strip: DayStripData;
  /** What the marks are: "records", "effort notes". */
  noun: string;
  kind: (name: string) => { label: string; color: string };
}) {
  const { days, kinds, total, busiest } = strip;
  const unit = Math.min(UNIT.most, STRIP_HEIGHT / busiest.count);
  // A record is its own mark while there is room for one, else a share of the bar.
  const units = unit >= UNIT.least;
  const now = Date.now();
  const colors = new Map<string, string>();
  const used = new Map<string, number>();

  for (const [index, name] of kinds.entries()) {
    const { color } = kind(name);
    const same = used.get(color) ?? 0;

    used.set(color, same + 1);

    // Types can share a colour, so each one after the first is a paler step of it.
    colors.set(
      name,
      index >= LEGEND
        ? "var(--text-faint)"
        : same > 0
          ? `color-mix(in srgb, ${color} ${100 - 38 * Math.min(same, 2)}%, var(--sheet))`
          : color,
    );
  }

  const colorOf = (name: string) => colors.get(name);

  const size: CSSProperties & Record<`--${string}`, string> = {
    height: Math.max(24, Math.ceil(busiest.count * unit) + 4),
    "--unit": `${unit}px`,
  };

  return (
    <figure className="gv-strip">
      <div
        className="gv-strip-days"
        role="img"
        aria-label={`${total} ${noun} by the day they last changed; the most, ${busiest.count}, on ${dayTitle(busiest.day, now)}`}
        style={size}
      >
        {days.map((day) => (
          <span
            key={day.day}
            data-weekend={day.weekend || undefined}
            title={day.count > 0 ? `${dayTitle(day.day, now)}: ${day.count}` : undefined}
          >
            {day.kinds.map((entry) => (
              <i
                key={entry.kind}
                data-units={units || undefined}
                style={{ height: entry.count * unit, color: colorOf(entry.kind) }}
              />
            ))}
          </span>
        ))}
      </div>
      <div className="gv-strip-axis" aria-hidden="true">
        {axisLabels(days).map((label) => (
          <span
            key={label.day}
            data-last={label.last || undefined}
            style={{ gridColumn: label.last ? "1 / -1" : `${label.column} / span 7` }}
          >
            {label.text}
          </span>
        ))}
      </div>
      <figcaption>
        <span>
          {total} {noun} by the day they last changed
        </span>
        {kinds.length > 1 &&
          kinds.slice(0, LEGEND).map((name) => (
            <span key={name} className="gv-strip-key">
              <i style={{ background: colorOf(name) }} />
              {kind(name).label}
            </span>
          ))}
        {kinds.length > LEGEND && (
          <span className="gv-strip-key">
            <i style={{ background: "var(--text-faint)" }} />
            Other types
          </span>
        )}
      </figcaption>
    </figure>
  );
}
