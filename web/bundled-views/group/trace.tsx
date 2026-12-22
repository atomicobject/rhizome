// Trace (SPEC-0111): records of one member (the spine) as rows, with the
// records of every other member they connect to as columns, so a gap shows.
// Rows band by lifecycle and nest under parents; records no row reaches have
// their own bands at the end. The leaf holds the open row's links in full, and
// pointing at a record lights every row that holds it.
import {
  Answer,
  Band,
  Empty,
  HighlightProvider,
  Ledger,
  RelativeTime,
  Row,
  Segmented,
  openCollection,
  openNode,
  useLedgerSelection,
  useViewPreference,
  type LedgerColumn,
  type ViewModuleProps,
} from "@rhizome/kit";
import { useMemo, type ReactNode } from "react";

import { isString } from "./api.ts";
import { lower } from "./briefing-parts.tsx";
import "./components.tsx";
import { linkGraph, spineChoices, type LinkGraph } from "./graph.ts";
import {
  MissingGroup,
  NestedTitle,
  RecordLeaf,
  RowMark,
  fmt,
  ledgerState,
  list,
} from "./group-ledger.tsx";
import { useGroupModel } from "./load.ts";
import {
  traceMatrix,
  visibleRows,
  type MatrixBand,
  type MatrixColumn,
  type MatrixRow,
  type TraceMatrix,
} from "./matrix.ts";
import { fieldLabel, memberLabel, type GroupModel, type Member } from "./model.ts";
import { useRememberedOpen } from "./remembered.ts";
import { TraceCell, TraceMark } from "./traceRows.tsx";

import "./trace-sections.css";

/** A closed band with more rows than this starts folded while other bands are open. */
const FOLD_CLOSED = 3;

/** Columns beside the leaf. The leaf lists every link, whatever its column. */
const COLUMNS = 3;

const DEFAULT_SPINE: string | null = null;

const isSpine = (value: unknown): value is string | null => value === null || isString(value);

const SPINE = {
  defaultValue: DEFAULT_SPINE,
  validate: isSpine,
};

const either = new Intl.ListFormat("en", { type: "disjunction" });

const columnLabel = (model: GroupModel, column: MatrixColumn) =>
  column.kind === "member"
    ? memberLabel(model, column.member, { plural: true })
    : fieldLabel(column.link.field);

const openColumn = (column: MatrixColumn) =>
  openCollection(column.kind === "member" ? column.member.name : column.link.targetType);

const spineLabel = (model: GroupModel, matrix: TraceMatrix, count: number) =>
  lower(memberLabel(model, matrix.spine, { count }));

const holds = (row: MatrixRow, column: MatrixColumn) => (row.cells.get(column.id)?.length ?? 0) > 0;

/** "97 of 117 efforts have specs, and 1 has materials.", then what no row links with. */
function TraceAnswer({
  model,
  matrix,
  children,
}: {
  model: GroupModel;
  matrix: TraceMatrix;
  children: ReactNode;
}) {
  const shown = matrix.columns.filter((column) => !column.collapsed);
  const total = matrix.rowCount;
  const [first, ...rest] = shown;
  const end = rest.length > 0 ? "," : ".";
  const has = (count: number) => (count === 1 ? "has" : "have");
  const named = (column: MatrixColumn) => lower(columnLabel(model, column));

  const never = [
    ...matrix.columns.filter((column) => column.collapsed).map(named),
    ...matrix.unreached.map((member) => lower(memberLabel(model, member, { plural: true }))),
  ];

  const verdict = !first
    ? `${fmt(total)} ${spineLabel(model, matrix, total)}, linked with nothing in the group.`
    : first.covered === total && total > 1
      ? `All ${fmt(total)} ${spineLabel(model, matrix, total)} have ${named(first)}${end}`
      : `${fmt(first.covered)} of ${fmt(total)} ${spineLabel(model, matrix, total)} ${has(first.covered)} ${named(first)}${end}`;

  return (
    <Answer
      verdict={verdict}
      after={
        <>
          {never.length > 0 && (
            <p className="tr-quiet">
              No {spineLabel(model, matrix, 1)} links with {either.format(never)}.
            </p>
          )}
          {children}
        </>
      }
    >
      {rest.length > 0 &&
        `${rest.length === 1 ? "and " : ""}${list.format(
          rest.map((column) =>
            column.covered === 0
              ? `none has ${named(column)}`
              : `${fmt(column.covered)} ${has(column.covered)} ${named(column)}`,
          ),
        )}.`}
    </Answer>
  );
}

function RowsChoice({
  model,
  choices,
  spine,
  onChoose,
}: {
  model: GroupModel;
  choices: readonly string[];
  spine: string;
  onChoose: (spine: string) => void;
}) {
  if (choices.length < 2) return null;

  return (
    <div className="tr-rows">
      <Segmented
        label="Rows"
        showLabel
        value={spine}
        onChange={onChoose}
        options={choices.flatMap((name) => {
          const choice = model.memberIndex.get(name);

          if (!choice) return [];

          return [
            {
              value: name,
              label: memberLabel(model, choice, { plural: true }),
              count: choice.records.length,
              description: name === choices[0] ? "(default)" : undefined,
            },
          ];
        })}
      />
    </div>
  );
}

function bandTitle(matrix: TraceMatrix, band: MatrixBand) {
  const { lifecycle } = matrix.spine;

  if (!lifecycle || band.value === null)
    return `No ${lifecycle ? lower(fieldLabel(lifecycle.field)) : "status"}`;

  const value = lifecycle.values.find((entry) => entry.name === band.value);

  return value?.label ?? fieldLabel(band.value);
}

/** The key a band of unreached records is remembered under, beside the lifecycle values. */
const missingKey = (member: Member) => `missing:${member.name}`;

function useTrace(model: GroupModel, graph: LinkGraph, matrix: TraceMatrix) {
  const spine = matrix.spine.name;
  const bands = useRememberedOpen("trace.bands", spine);
  const tree = useRememberedOpen("trace.rows", spine);
  const someOpen = matrix.bands.some((band) => !band.closed);

  const collapsed = useMemo<ReadonlySet<string>>(
    () => new Set(Object.keys(tree.choices).filter((key) => !tree.choices[key])),
    [tree.choices],
  );

  const groups = matrix.bands.map((band) => {
    const key = band.value ?? "";

    const open =
      !matrix.banded || bands.isOpen(key, !(band.closed && someOpen && band.size > FOLD_CLOSED));

    return { band, key, open, rows: open ? visibleRows(band.roots, collapsed) : [] };
  });

  const missing = matrix.missing.map((entry) => ({
    ...entry,
    key: missingKey(entry.member),
    open: bands.isOpen(missingKey(entry.member), false),
  }));

  const ids = [
    ...groups.flatMap((group) => group.rows.map((row) => row.record.key)),
    ...missing.flatMap((entry) => (entry.open ? entry.records.map((record) => record.key) : [])),
  ];

  const selection = useLedgerSelection({ ids, param: "open" });

  const open = selection.selected === undefined ? undefined : model.records.get(selection.selected);

  return {
    bands,
    tree,
    collapsed,
    groups,
    missing,
    selection,
    leaf: open && <RecordLeaf model={model} graph={graph} record={open} />,
  };
}

function Matrix({
  model,
  graph,
  matrix,
  partial,
  children,
}: {
  model: GroupModel;
  graph: LinkGraph;
  matrix: TraceMatrix;
  partial: ReactNode;
  /** The choice of rows, under the answer. */
  children: ReactNode;
}) {
  const { bands, tree, collapsed, groups, missing, selection, leaf } = useTrace(
    model,
    graph,
    matrix,
  );

  const shown = useMemo(
    () => matrix.columns.filter((column) => !column.collapsed).slice(0, COLUMNS),
    [matrix],
  );

  const plural = memberLabel(model, matrix.spine, { plural: true });

  const columns = useMemo(
    (): LedgerColumn[] => [
      { label: plural, width: "minmax(0, 1.5fr)" },
      ...shown.map((column, index): LedgerColumn => ({
        label: (
          <button type="button" className="rz-sort" onClick={() => openColumn(column)}>
            {columnLabel(model, column)}
          </button>
        ),
        // A column few rows fill gives its room to the titles.
        width: column.covered < matrix.rowCount / 4 ? "minmax(0, 0.7fr)" : "minmax(0, 1fr)",
        narrow: index > 1 ? "hide" : undefined,
      })),
      { label: "Changed", width: "58px", align: "end" },
    ],
    [model, matrix, plural, shown],
  );

  const cells = (row: MatrixRow) =>
    shown.map((column) => <TraceCell key={column.id} row={row} column={column} />);

  const covered = (roots: readonly MatrixRow[]) => {
    const rows = visibleRows(roots, new Set());

    return shown.map(
      (column) => `${fmt(rows.filter((row) => holds(row, column)).length)} of ${fmt(rows.length)}`,
    );
  };

  return (
    <HighlightProvider>
      <Ledger
        label={`${plural} and what they link with`}
        columns={columns}
        selection={selection}
        leaf={leaf}
        what="the group"
        partial={partial}
        answer={
          <TraceAnswer model={model} matrix={matrix}>
            {children}
          </TraceAnswer>
        }
      >
        {groups.flatMap(({ band, key, open, rows }) => [
          matrix.banded && (
            <Band
              key={`band:${key}`}
              title={bandTitle(matrix, band)}
              count={fmt(band.size)}
              open={open}
              onToggle={() => bands.setOpen(key, !open)}
            >
              {covered(band.roots)}
              {null}
            </Band>
          ),
          ...rows.map((row) => {
            const { record, depth, parent } = row;
            const folded = collapsed.has(record.key);

            return (
              <Row
                key={record.key}
                id={record.key}
                className="tr-row"
                mark={
                  <TraceMark
                    row={row}
                    member={matrix.spine}
                    open={!folded}
                    onToggle={() => tree.setOpen(record.key, folded)}
                  />
                }
                title={
                  <NestedTitle record={record} depth={depth} parent={parent}>
                    {folded && row.descendants > 0 && (
                      <span className="tr-nested"> {fmt(row.descendants)} nested</span>
                    )}
                  </NestedTitle>
                }
                onOpen={(options) => openNode(record.ref, options)}
              >
                {cells(row)}
                {record.updatedAt !== null && <RelativeTime value={record.updatedAt} />}
              </Row>
            );
          }),
        ])}
        {missing.flatMap(({ member, records, key, open }) => [
          <Band
            key={`band:${key}`}
            title={`${memberLabel(model, member, { plural: true })} linked with no ${spineLabel(model, matrix, 1)}`}
            count={fmt(records.length)}
            open={open}
            onToggle={() => bands.setOpen(key, !open)}
          />,
          ...(open ? records : []).map((record) => (
            <Row
              key={record.key}
              id={record.key}
              mark={<RowMark member={member} record={record} />}
              title={record.title}
              onOpen={(options) => openNode(record.ref, options)}
            >
              {shown.map(() => null)}
              {record.updatedAt !== null && <RelativeTime value={record.updatedAt} />}
            </Row>
          )),
        ])}
      </Ledger>
    </HighlightProvider>
  );
}

function Trace({ model, partial }: { model: GroupModel; partial: ReactNode }) {
  const graph = useMemo(() => linkGraph(model), [model]);
  const choices = useMemo(() => spineChoices(model, graph), [model, graph]);
  const remembered = useViewPreference("trace.spine", SPINE);
  const chosen = remembered.value;
  const spine = chosen !== null && choices.includes(chosen) ? chosen : (choices[0] ?? null);

  const matrix = useMemo(
    () => (graph.linked && spine !== null ? traceMatrix(model, graph, spine) : null),
    [model, graph, spine],
  );

  if (spine === null || matrix === null)
    return (
      <Ledger label={`${model.name} links`} columns={[{ label: "" }]} partial={partial}>
        <Empty title="Nothing to trace yet">
          {graph.linked
            ? `The linked types in ${model.name} have no notes yet.`
            : `Trace needs types that link with each other, and ${model.name} has none.`}
        </Empty>
      </Ledger>
    );

  return (
    <Matrix key={spine} model={model} graph={graph} matrix={matrix} partial={partial}>
      <RowsChoice
        model={model}
        choices={choices}
        spine={spine}
        onChoose={(name) => void remembered.set(name === choices[0] ? null : name).catch(() => {})}
      />
    </Matrix>
  );
}

const WAITING: readonly LedgerColumn[] = [{ label: "" }];

export default function TraceView(_props: ViewModuleProps) {
  const state = useGroupModel();
  const { status, partial } = ledgerState(state);

  return (
    <main aria-busy={(state.status === "ready" && state.refreshing) || undefined}>
      {state.status === "ready" ? (
        <Trace model={state.model} partial={partial} />
      ) : (
        <Ledger label="Links" columns={WAITING} status={status} what="the group">
          <MissingGroup state={state} />
        </Ledger>
      )}
    </main>
  );
}
