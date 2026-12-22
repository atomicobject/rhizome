import {
  type KeyboardEvent,
  type MouseEvent as ReactMouseEvent,
  type ReactNode,
  useEffect,
  useMemo,
  useState,
} from "react";

import type { TypeProfile, ViewFieldCapability, ViewTableColumn, ViewTableRow } from "../api/types";
import { changedFields, changedFieldsByKey } from "../staging/stagedState";
import { doubleClicked, eventTarget, reorderHandlers } from "./collectionHandlers";
import type { CollectionProps } from "./collectionProps";
import type { CollectionEntry } from "./collectionRows";
import { configuredTableRowKey } from "./ConfiguredTableCell";
import { fieldValue, stagedTargetForRow } from "./ConfiguredTableCellHelpers";
import { ConfiguredViewBulkBar } from "./ConfiguredViewBulkBar";
import {
  alignsEnd,
  allocateColumns,
  columnKind,
  contentWidth,
  holdsProse,
  type PolicyColumn,
  TITLE_MIN,
} from "./ConfiguredViewColumnPolicy";
import { ConfiguredViewLeaf } from "./ConfiguredViewLeaf";
import {
  capabilityFor,
  columnLabel,
  groupValueLabel,
  isIssueColumn,
  saysStatus,
} from "./ConfiguredViewModel";
import { ConfiguredColumnHead } from "./ConfiguredViewTableHeader";
import {
  cellWords,
  type ConfiguredTableGroup,
  columnClassName,
  effectiveSort,
  groupTone,
  isDeadlineField,
  isOverdue,
  primaryColumn,
  sheetOf,
  UNGROUPED,
} from "./ConfiguredViewTableModel";
import {
  CheckedRows,
  ConfiguredViewTableRow,
  rowTitle,
  type TableColumnCell,
  type TableRowProps,
} from "./ConfiguredViewTableRows";
import { focusRowInView, moveCellFocus } from "./focusManagement";
import { Band, Ledger, type LedgerColumn } from "./ledger";
import { useTypeColor } from "./CollectionMark";
import { StatusIcon, statusWordTone } from "./StatusMark";
import { type TypeLabelFn, useTypeLabel } from "./typeLabels";
import { useCollectionGroups } from "./useCollectionGroups";
import type { CollectionSelection } from "./useCollectionSelection";
import { useRowSelection } from "./useRowSelection";
import type { ViewReorder } from "./useViewReorder";
import { viewFieldControl } from "./viewFieldControls";

type Props = CollectionProps & {
  /** Shift-activation adds the column as another sort key. */
  onSort: (column: ViewTableColumn, additive?: boolean) => void;
  density?: "two-line" | "one-line";
  columnWidths?: Record<string, number>;
  onColumnWidthsChange?: (widths: Record<string, number>) => void;
};

/** Rows whose values set the columns. The first ones are what the reader sees. */
const SAMPLED_ROWS = 100;

/** More characters than one line holds beside an open record. */
const SENTENCE = 60;

/**
 * A collection as a table: groups as bands, one record on each row, and the
 * selected record open beside them.
 */
export function ConfiguredViewTable(props: Props) {
  const { execution, rows, capabilities, state, viewID, profile, onSort, onOpenRow } = props;
  const { editSession, onStageOps, issueCounts, columnWidths } = props;
  const typeLabel = useTypeLabel();
  const typeColor = useTypeColor();
  const sort = effectiveSort(state, execution.state);
  const titleField = columnsTitle(props.columns, capabilities);

  const list = useCollectionGroups(props, {
    titleFor: (row) => rowTitle(row, titleField, ""),
    axis: "vertical",
    preference: "native.tableGroups",
  });

  const { root, width: available, groups, reorder, isOpen, toggle, rowsOf, entries, ids } = list;
  const { selection } = list;

  const tableColumns = useMemo(
    () => withoutGroupedColumns(props.columns, groups, capabilities),
    [props.columns, capabilities, groups],
  );

  const titleIndex = primaryColumn(tableColumns, capabilities);
  const titleColumn = tableColumns.at(titleIndex);
  const source = execution.view.source;
  const typeName = source.type || source.interface;

  // The built-in title has no name of its own, so its head says what the rows are.
  const titleLabel =
    !titleColumn || /^title$/i.test(columnLabel(titleColumn, capabilities))
      ? typeName
        ? typeLabel(typeName)
        : "Title"
      : columnLabel(titleColumn, capabilities);

  const policy = useMemo(
    () =>
      tableColumns.map((column, index): PolicyColumn => {
        const kind = columnKind(columnClassName(column, capabilities), index === titleIndex);

        if (kind === "title") return { field: column.field, kind, width: 0 };

        const lengths = rows.slice(0, SAMPLED_ROWS).flatMap((row) => {
          const length =
            kind === "age" ? 3 : shownLength(wordsIn(row, column.field, capabilities, typeLabel));

          return length > 0 ? [length] : [];
        });

        const chosen = columnWidths?.[column.field];

        return {
          field: column.field,
          kind,
          width: chosen ?? contentWidth(kind, columnLabel(column, capabilities), lengths),
          prose: chosen === undefined && holdsProse(kind, lengths),
        };
      }),
    [capabilities, columnWidths, rows, tableColumns, titleIndex, typeLabel],
  );

  const shownFields = useMemo(() => {
    const { shown } = allocateColumns(policy, available);

    // A list draws its title first, wherever the view puts it.
    return shown.filter((field) => field !== titleColumn?.field);
  }, [available, policy, titleColumn]);

  const cells = useMemo(
    () =>
      [titleColumn?.field, ...shownFields].flatMap((field): TableColumnCell[] => {
        const column = tableColumns.find((candidate) => candidate.field === field);

        if (!column) return [];
        const sampled = rows.slice(0, SAMPLED_ROWS);
        const filled = sampled.filter((row) => fieldValue(row, column.field) !== "").length;

        return [
          {
            column,
            label: column === titleColumn ? titleLabel : columnLabel(column, capabilities),
            capability: capabilityFor(capabilities, column.field),
            className: columnClassName(column, capabilities),
            sparse: filled * 2 < sampled.length,
          },
        ];
      }),
    [capabilities, rows, shownFields, tableColumns, titleColumn, titleLabel],
  );

  // A record inside a note is named by a sentence. So are some notes, such as
  // requirements, and a list that has many of those gives every title two lines.
  const wrapTitles = useMemo(() => {
    const sampled = rows.slice(0, SAMPLED_ROWS);
    const field = titleColumn?.field ?? "title";
    const long = sampled.filter((row) => rowTitle(row, field, "").length > SENTENCE);

    return sampled.some((row) => row.ref.kind === "EMBEDDED") || long.length * 4 > sampled.length;
  }, [rows, titleColumn]);

  const [editing, setEditing] = useState<string | null>(null);

  const checks = useRowSelection(ids);
  const { clear: clearChecks } = checks;

  useEffect(() => {
    clearChecks();
    setEditing(null);
  }, [clearChecks, viewID]);

  const checkedRows = useMemo(() => {
    // A record grouped by a list field repeats; an edit counts it once.
    const seen = new Set<string>();

    return ids.flatMap((id) => {
      const row = checks.checked.has(id) ? entries.get(id)?.row : undefined;
      const key = row && configuredTableRowKey(row);

      if (!row || !key || seen.has(key)) return [];
      seen.add(key);

      return [row];
    });
  }, [checks.checked, entries, ids]);

  // Staged fields for every row, once per session revision instead of per cell.
  const changedByRow = useMemo(
    () =>
      changedFieldsByKey(
        editSession,
        rows.map((row) => [configuredTableRowKey(row), stagedTargetForRow(row)] as const),
      ),
    [editSession, rows],
  );

  const deadlines = useMemo(() => {
    const fields = capabilities.filter((field) =>
      isDeadlineField(field.canonicalField ?? field.key),
    );

    const passed = (row: ViewTableRow) =>
      fields.some((field) => isOverdue(row, fieldValue(row, field.key), capabilities));

    const dated = rows.filter((row) => fields.some((field) => fieldValue(row, field.key) !== ""));

    return { passed, late: dated.filter(passed).length, dated: dated.length };
  }, [capabilities, rows]);

  // Red picks out the few. When most dates have passed, the head says how many.
  const mostlyLate = deadlines.late * 2 > deadlines.dated;

  const byNote = groups[0]?.field === "notePath";
  const statusNote = mostlyBlankNote(execution, capabilities);

  const sortKey = JSON.stringify(sort);
  const { onOpenIssues, vaultKey } = props;

  const summaryField =
    props.density === "two-line" &&
    !cells.some((cell) => cell.column.field === profile?.summaryField)
      ? profile?.summaryField
      : undefined;

  const rowProps = useMemo<TableRowProps>(
    () => ({
      titleColumn: cells.at(0),
      columnCells: cells.slice(1),
      capabilities,
      profile,
      viewID,
      editSession,
      vaultKey,
      onStageOps,
      onOpenRow,
      issueCounts,
      onOpenIssues,
      reorderEnabled: reorder.enabled,
      reorderBlockedReason: reorder.blockedReason,
      summaryField,
      wrapTitles,
      idField: cells.find((cell) => cell.capability?.semanticRole === "identifier")?.column.field,
      flagOverdue: !mostlyLate,
      sortFields: new Set(effectiveSort(state, execution.state).map((item) => item.field)),
      typeColor,
    }),
    // oxlint-disable-next-line react/exhaustive-deps -- sortKey stands for the sort, whose array is new on every render.
    [
      capabilities,
      cells,
      editSession,
      issueCounts,
      mostlyLate,
      onOpenIssues,
      onOpenRow,
      onStageOps,
      profile,
      reorder.blockedReason,
      reorder.enabled,
      sortKey,
      summaryField,
      typeColor,
      vaultKey,
      viewID,
      wrapTitles,
    ],
  );

  const resizeTo = (field: string, width: number | null) => {
    const ledger = root.current?.querySelector<HTMLElement>(".rz-ledger");
    const index = shownFields.indexOf(field);

    if (!ledger || index < 0) return;

    const tracks = [
      "16px",
      ...columns.map((column, at) =>
        at === index + 1 && width !== null ? `${width}px` : (column.width ?? "minmax(0, 1fr)"),
      ),
    ].join(" ");

    ledger.style.setProperty("--columns", tracks);
    ledger.style.setProperty("--columns-narrow", tracks);
  };

  const policyOf = (field: string) => policy.find((item) => item.field === field);
  const prose = shownFields.some((field) => policyOf(field)?.prose);

  const columns = cells.map(({ column, label, className }, index): LedgerColumn => {
    const kind = columnKind(className, index === 0);

    const direction = sort.find((item) => item.field === column.field)?.direction;

    const sortable =
      !isIssueColumn(column.field, issueCounts) &&
      capabilityFor(capabilities, column.field)?.sortable !== false;

    const late = kind === "deadline" && mostlyLate && deadlines.late > 0;
    const { width, prose: flows } = policyOf(column.field) ?? {};

    return {
      name: label,
      label: (
        <ConfiguredColumnHead
          column={column}
          label={label}
          detail={index === 0 && byNote ? ", by the note it is written in" : undefined}
          note={late ? `${deadlines.late} past` : undefined}
          aside={index === 0 ? statusNote : undefined}
          sortable={sortable}
          capabilities={capabilities}
          sort={sort}
          shownFields={cells.map((cell) => cell.column.field)}
          onSort={onSort}
          {...(index > 0 &&
            props.onColumnWidthsChange && {
              width,
              onResizing: (next) => resizeTo(column.field, next),
              onResize: (next) =>
                props.onColumnWidthsChange?.({ ...columnWidths, [column.field]: next }),
            })}
        />
      ),
      sort: direction === "asc" ? "ascending" : direction === "desc" ? "descending" : undefined,
      ...(index > 0
        ? {
            width: flows
              ? `minmax(${width}px, 1fr)`
              : `${late ? Math.max(width ?? 0, (label.length + 9) * 7) : width}px`,
            align: alignsEnd(kind) ? "end" : undefined,
          }
        : prose && { width: `minmax(${TITLE_MIN}px, 1fr)` }),
    };
  });

  const renderRows = (groupId: string) =>
    rowsOf(groupId).map(({ id, row }, index, all) => {
      const key = configuredTableRowKey(row);

      return (
        <ConfiguredViewTableRow
          key={id}
          id={id}
          row={row}
          previousRow={all[index - 1]?.row}
          checked={checks.checked.has(id)}
          dragging={reorder.dragKey === key}
          pending={reorder.pendingKeys.has(key)}
          dropClass={reorder.dropClass(groupId, row)}
          changedFields={
            changedByRow.get(key) ?? changedFields(editSession, stagedTargetForRow(row))
          }
          {...rowProps}
        />
      );
    });

  const renderGroup = (group: ConfiguredTableGroup): ReactNode[] => {
    const open = isOpen(group);
    const leaf = group.children.length === 0;
    const groupRows = rows.slice(group.rowStart, group.rowEnd);

    // Counted only once every row is here; a partial count would say too few.
    const late = groupRows.length < group.count ? 0 : groupRows.filter(deadlines.passed).length;

    return [
      <Band
        key={`band:${group.key}`}
        id={group.key}
        className="configured-view__group-row"
        {...groupHeading(group, capabilities, profile)}
        count={group.count}
        note={late > 0 ? `${late} overdue` : undefined}
        depth={group.depth}
        open={open}
        onToggle={() => toggle(group)}
      />,
      ...(open ? (leaf ? renderRows(group.key) : group.children.flatMap(renderGroup)) : []),
    ];
  };

  const allChecked = ids.length > 0 && ids.every((id) => checks.checked.has(id));
  const { entry } = selection;

  return (
    <div
      ref={root}
      className={`configured-view__list${checks.checked.size > 0 ? " has-checked" : ""}`}
      {...listHandlers({ entries, selection, checks, reorder, onOpenRow, onEdit: setEditing })}
    >
      {reorder.error && (
        <div className="configured-view__status configured-view__status--error" role="alert">
          {reorder.error}
        </div>
      )}
      <CheckedRows value={checks.checked}>
        <Ledger
          label={props.label ?? "Records"}
          columns={columns}
          markHead={
            <input
              type="checkbox"
              aria-label="Select all shown rows"
              checked={allChecked}
              onChange={() => (allChecked ? checks.clear() : checks.setAll(ids))}
            />
          }
          selection={selection}
          onLoadMore={props.onLoadMore}
          leaf={
            entry && (
              <ConfiguredViewLeaf
                row={entry.row}
                columns={props.allColumns ?? props.columns}
                editing={editing === entry.id}
                onEditingChange={(next) => setEditing(next ? entry.id : null)}
                typeColor={typeColor}
                {...{ profile, capabilities, viewID, vaultKey, editSession, onStageOps, onOpenRow }}
                source={source}
                rows={rows}
                complete={!execution.pageInfo.hasMore}
                noteTitle={noteTitle(groups, entry.row)}
                onSelectRow={selection.selectRow}
              />
            )
          }
        >
          {groups.length > 0 ? groups.flatMap(renderGroup) : renderRows(UNGROUPED)}
        </Ledger>
      </CheckedRows>
      <div className="sr-only" aria-live="polite">
        {reorder.announcement}
      </div>
      {checkedRows.length > 0 && (
        <ConfiguredViewBulkBar
          rows={checkedRows}
          profile={profile}
          capabilities={capabilities}
          viewID={viewID}
          editSession={editSession}
          onStageOps={onStageOps}
          textFor={(row) => rowText(row, cells, capabilities, typeLabel)}
          onClear={() => {
            checks.clear();
            // The bar goes away with its focused control; focus returns to the rows.
            focusRowInView(sheetOf(root.current), selection.selected);
          }}
        />
      )}
    </div>
  );
}

/** The title of the row whose value was clicked. Values sit above the row's own target, for their tooltips. */
const titleOfValue = (target: Element | null) =>
  target?.closest(".rz-cell") &&
  !target.closest("a, button, input, select, textarea, label, .field-editor")
    ? target.closest("[data-row]")?.querySelector(".rz-row-title")
    : null;

/**
 * The list's own gestures, on one element for every row: checks, ranges,
 * moves between cells, reordering, and a double-click that opens a record.
 */
function listHandlers({
  entries,
  selection,
  checks,
  reorder,
  onOpenRow,
  onEdit,
}: {
  entries: ReadonlyMap<string, CollectionEntry>;
  selection: CollectionSelection;
  checks: ReturnType<typeof useRowSelection>;
  reorder: ViewReorder;
  onOpenRow: Props["onOpenRow"];
  onEdit: (id: string) => void;
}) {
  const move = reorderHandlers({ entries, reorder, handle: "[draggable='true']" });
  const { moveByKey, ...drag } = move;

  return {
    ...drag,
    onMouseDown: (event: ReactMouseEvent) => {
      // Shift extends a range here, not the text selection.
      if (event.shiftKey && eventTarget(entries, event).entry) event.preventDefault();
    },
    onClick: (event: ReactMouseEvent) => {
      const { target, entry } = eventTarget(entries, event);

      if (!entry) return;
      const title = titleOfValue(target);

      // The title's own click selects, opens beside, or extends a range.
      if (title) {
        title.dispatchEvent(new MouseEvent("click", event.nativeEvent));

        return;
      }

      const check = target?.matches("[data-row-select]");

      if (!check && !(event.shiftKey && target?.closest(".rz-row-title"))) return;

      // A shift-click on a link would open a window.
      if (!check) event.preventDefault();
      checks.toggle(entry.id, event.shiftKey);
    },
    onDoubleClick: (event: ReactMouseEvent<HTMLElement>) => {
      const title = titleOfValue(eventTarget(entries, event).target);

      if (title) {
        title.dispatchEvent(new MouseEvent("dblclick", event.nativeEvent));

        return;
      }

      const entry = doubleClicked(entries, event);

      if (entry && !event.shiftKey) onOpenRow(entry.row);
    },
    onKeyDown: (event: KeyboardEvent<HTMLElement>) => {
      const { target, entry, row } = eventTarget(entries, event);

      if (!row || !entry || event.metaKey || event.ctrlKey) return;

      if (moveByKey(event) || event.altKey) return;
      const onTitle = target?.matches(".rz-row-title") ?? false;

      if (onTitle && event.key.toLowerCase() === "x") {
        event.preventDefault();
        checks.toggle(entry.id, event.shiftKey);
      } else if (onTitle && event.key === "F2") {
        event.preventDefault();
        selection.select(entry.id);
        onEdit(entry.id);
      } else if (onTitle && event.key === "Escape" && checks.checked.size > 0) {
        event.preventDefault();
        checks.clear();
      } else if (!event.shiftKey && target instanceof HTMLElement) {
        const next = moveCellFocus(row, target, event.key);

        if (!next) return;
        event.preventDefault();

        // Up and Down keep the column, and the record beside the list follows.
        if (next !== row && next.dataset.row) selection.select(next.dataset.row);
      }
    },
  };
}

/** "Status recorded on 3 of 59", where the list's status says little because few have one. */
function mostlyBlankNote(
  { profile, stats }: CollectionProps["execution"],
  capabilities: ViewFieldCapability[],
) {
  const field = profile?.lifecycleField;
  const filled = stats?.fields?.find((item) => item.field === field)?.filled;

  if (!field || !stats || filled === undefined || filled * 2 >= stats.total) return undefined;
  const label = columnLabel({ field }, capabilities);

  return filled === 0
    ? `No ${label.toLowerCase()} recorded`
    : `${label} recorded on ${filled} of ${stats.total}`;
}

/** What a list grouped by note calls the note a record is in. */
export const noteTitle = (groups: ConfiguredTableGroup[], row: ViewTableRow) =>
  groups.find(({ field, value }) => field === "notePath" && value === row.ref.notePath)?.label;

/** A band is a status with its mark, a record in the note face, or a plain value. */
export function groupHeading(
  group: Pick<ConfiguredTableGroup, "field" | "value" | "label" | "tone">,
  capabilities: ViewFieldCapability[],
  profile: TypeProfile | undefined,
) {
  const capability = capabilityFor(capabilities, group.field);
  const title = groupValueLabel(capability, group.value, group.label);
  const kind = viewFieldControl(capability).kind;
  const tone = group.tone ?? groupTone(capabilities, group);
  const blank = group.value === "";

  const marked = kind === "enum" && !blank && tone && saysStatus(capability, tone, profile);

  return {
    title,
    record: !blank && (kind === "relation" || group.field === "notePath"),
    mark: marked ? <StatusIcon tone={statusWordTone(title, tone)} /> : undefined,
  };
}

/** The field a row's title reads. */
const columnsTitle = (columns: ViewTableColumn[], capabilities: ViewFieldCapability[]) =>
  columns.at(primaryColumn(columns, capabilities))?.field ?? "title";

/** What one cell says, with a type by its schema label. */
const wordsIn = (
  row: ViewTableRow,
  field: string,
  capabilities: ViewFieldCapability[],
  typeLabel: TypeLabelFn,
) =>
  field === "resolvedType"
    ? [typeLabel(row.resolvedType)]
    : cellWords(row, field, capabilityFor(capabilities, field));

/** How many characters a value takes on screen: the first of several, and how many more. */
function shownLength(words: string[]) {
  return (words[0]?.length ?? 0) + (words.length > 1 ? 4 : 0);
}

/** A row as text, for a chat that quotes it: each column's name and what it says. */
function rowText(
  row: ViewTableRow,
  cells: TableColumnCell[],
  capabilities: ViewFieldCapability[],
  typeLabel: TypeLabelFn,
) {
  return cells
    .flatMap(({ column, label }, index) => {
      const text =
        index === 0
          ? rowTitle(row, column.field, "")
          : wordsIn(row, column.field, capabilities, typeLabel).join(", ");

      return text ? [`${label}: ${text}`] : [];
    })
    .join("\n");
}

/**
 * The columns without the ones the groups already state. Inside a group every
 * row holds the group's value, so its column says nothing. Dates and lists
 * stay: a month group holds different days, and a list row sits under each of
 * its members while holding the others too.
 */
function withoutGroupedColumns(
  columns: ViewTableColumn[],
  groups: ConfiguredTableGroup[],
  capabilities: ViewFieldCapability[],
) {
  const grouped = groupedFields(groups);

  if (grouped.size === 0) return columns;

  const keyOf = (field: string) => capabilityFor(capabilities, field)?.key ?? field;

  const keepsColumn = (field: string) => {
    const capability = capabilityFor(capabilities, field);
    const kind = capability?.valueKind;

    return (
      kind === "date" || kind === "datetime" || kind === "list" || capability?.edit?.list === true
    );
  };

  const groupedKeys = new Set(
    [...grouped].flatMap((field) => (keepsColumn(field) ? [] : [keyOf(field)])),
  );

  const titleIndex = primaryColumn(columns, capabilities);

  return columns.filter(
    (column, index) => index === titleIndex || !groupedKeys.has(keyOf(column.field)),
  );
}

/** Every field the groups nest by, at any depth. */
function groupedFields(groups: ConfiguredTableGroup[], fields = new Set<string>()) {
  for (const group of groups) {
    fields.add(group.field);
    groupedFields(group.children, fields);
  }

  return fields;
}
