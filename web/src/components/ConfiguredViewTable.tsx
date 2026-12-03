import { useCollapsedGroupNotes } from "./ConfiguredViewCollapsedGroups";
import { useCallback, useEffect, useMemo, useRef, useState } from "react";

import type {
  OntologyEditOp,
  OntologyEditSessionResponse,
  TypeProfile,
  ValidationScope,
  ViewExecuteRequest,
  ViewExecuteResponse,
  ViewFieldCapability,
  ViewTableColumn,
  ViewTableRow,
} from "../api/types";
import type { ViewPreferenceScope } from "../viewPreferences/types";
import type { OpenMode } from "./useNoteTabs";
import { configuredTableRowKey } from "./ConfiguredTableCell";
import { fieldValue, stagedTargetForRow } from "./ConfiguredTableCellHelpers";
import { ConfiguredViewBulkBar } from "./ConfiguredViewBulkBar";
import { allocateColumns, columnKind } from "./ConfiguredViewColumnPolicy";
import { ConfiguredViewRecord } from "./ConfiguredViewRecord";
import { ConfiguredViewTableHeader } from "./ConfiguredViewTableHeader";
import {
  type ConfiguredTableGroup,
  useElementWidth,
  columnClassName,
  countCollapsedGroups,
  effectiveSort,
  leafReorderGroups,
  normalizeTableGroups,
  primaryColumn,
  renderedGroupRows,
  UNGROUPED,
} from "./ConfiguredViewTableModel";
import {
  ConfiguredViewTableGroup,
  ConfiguredViewTableRow,
  type TableRowProps,
  type TableRowState,
} from "./ConfiguredViewTableRows";
import { capabilityFor, columnLabel } from "./ConfiguredViewModel";
import { changedFields, changedFieldsByKey } from "../staging/stagedState";
import { groupIdentity } from "./ConfiguredViewSave";
import { RecordRailPortal, SELECT_RECORD_FOR_CITATION } from "./recordRail";
import { useRememberedExpansion } from "./useRememberedExpansion";
import { useViewReorder } from "./useViewReorder";
import { useRowSelection } from "./useRowSelection";
import { focusVisibleTableRow, releaseTableToolbarSpace } from "./focusManagement";
import { useLoadOnScroll } from "./useScrollLoading";

type Props = {
  execution: ViewExecuteResponse;
  rows: ViewTableRow[];
  columns: ViewTableColumn[];
  capabilities: ViewFieldCapability[];
  state: ViewExecuteRequest;
  viewID: string;
  loading: boolean;
  /** Renderers show staged values and placements while this is true. */
  showStagedEdits?: boolean;
  editSession?: OntologyEditSessionResponse | null;
  vaultKey?: string | null;
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | undefined;
  onOpenRow: (row: ViewTableRow, mode?: OpenMode) => void;
  issueCounts?: ReadonlyMap<string, number>;
  onOpenIssues?: (scope: ValidationScope) => void;
  /** Shift-activation adds the column as another sort key. */
  onSort: (column: ViewTableColumn, additive?: boolean) => void;
  onCollapsedGroupCountChange: (count: number) => void;
  onCollapsedGroupsChange?: (groups: { key: string; label: string; count: number }[]) => void;
  profile?: TypeProfile;
  density?: "two-line" | "one-line";
  /** Loads the next rows; set only while more remain and nothing is loading. */
  onLoadMore?: () => void;
  columnWidths?: Record<string, number>;
  onColumnWidthsChange?: (widths: Record<string, number>) => void;
  /** Only the active view shows its selected record in the workspace rail. */
  active?: boolean;
  /** The view instance whose expansion choices this layout remembers. */
  preferenceScope?: ViewPreferenceScope | null;
  /** Reports the labels of columns too narrow to show, which the record pane shows instead. */
  onMovedColumnsChange?: (labels: string[]) => void;
  onGroupedColumnsChange?: (labels: string[]) => void;
};

export type { ConfiguredTableGroup };

export function ConfiguredViewTable({
  execution,
  rows,
  columns: allColumns,
  capabilities,
  state,
  viewID,
  loading,
  showStagedEdits,
  editSession,
  vaultKey,
  onStageOps,
  onOpenRow,
  issueCounts,
  onOpenIssues,
  onSort,
  onCollapsedGroupCountChange,
  onCollapsedGroupsChange,
  profile,
  density = "one-line",
  onLoadMore,
  columnWidths,
  onColumnWidthsChange,
  active = true,
  preferenceScope,
  onMovedColumnsChange,
  onGroupedColumnsChange,
}: Props) {
  const scroll = useLoadOnScroll(onLoadMore);
  const available = useElementWidth(scroll.ref);
  const twoLine = density === "two-line" && Boolean(profile?.summaryField);

  const groups = useMemo(
    () => normalizeTableGroups(execution.groups ?? [], rows),
    [execution.groups, rows],
  );

  // Inside a group every row holds the group's value, so its column says nothing.
  // Dates and lists stay: a month group holds different days, and a list row
  // sits under each of its members while holding the others too.
  const tableColumns = useMemo(() => {
    const grouped = groupedFields(groups);

    if (grouped.size === 0) return allColumns;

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

    const titleIndex = primaryColumn(allColumns, capabilities);

    return allColumns.filter(
      (column, index) => index === titleIndex || !groupedKeys.has(keyOf(column.field)),
    );
  }, [allColumns, capabilities, groups]);

  const allocation = useMemo(() => {
    const titleIndex = primaryColumn(tableColumns, capabilities);

    const kinds = tableColumns.map((column, index) => ({
      field: column.field,
      kind: columnKind(columnClassName(column, capabilities), index === titleIndex),
    }));

    return allocateColumns(kinds, available, twoLine, columnWidths ?? {});
  }, [tableColumns, available, capabilities, columnWidths, twoLine]);

  const columns = useMemo(
    () => tableColumns.filter((column) => allocation.shown.includes(column.field)),
    [tableColumns, allocation.shown],
  );

  const movedColumns = useMemo(
    () => tableColumns.filter((column) => allocation.moved.includes(column.field)),
    [tableColumns, allocation.moved],
  );

  const groupedLabels = allColumns
    .filter((column) => !tableColumns.includes(column))
    .map(
      (column) => `${columnLabel(column, capabilities)} column hidden: the table is grouped by it`,
    )
    .join("\n");

  useEffect(() => {
    onGroupedColumnsChange?.(groupedLabels ? groupedLabels.split("\n") : []);
  }, [groupedLabels, onGroupedColumnsChange]);

  const movedLabels = movedColumns.map((column) => columnLabel(column, capabilities)).join("\n");

  useEffect(() => {
    onMovedColumnsChange?.(movedLabels ? movedLabels.split("\n") : []);
  }, [movedLabels, onMovedColumnsChange]);

  const reorderGroups = useMemo(
    () => leafReorderGroups(groups, rows, capabilities),
    [capabilities, groups, rows],
  );

  const reorder = useViewReorder({
    execution,
    rows,
    capabilities,
    onStageOps,
    groups: reorderGroups,
    showStagedEdits,
    titleFor: (row) =>
      fieldValue(row, columns[primaryColumn(columns, capabilities)]?.field ?? "title"),
    axis: "vertical",
  });

  const rowsForGroup = (group: ConfiguredTableGroup) =>
    reorder.groups.find((candidate) => candidate.id === group.key)?.rows ??
    rows.slice(group.rowStart, group.rowEnd);

  const expansion = useRememberedExpansion(
    preferenceScope,
    vaultKey,
    "native.tableGroups",
    groupIdentity(execution.state.group),
  );

  const [selectedRowKey, setSelectedRowKey] = useState<string | null>(null);
  const tableElement = useRef<HTMLTableElement>(null);
  useEffect(() => {
    const table = tableElement.current;

    if (!active || !table) return;

    const select = (event: Event) => {
      if (!(event instanceof CustomEvent)) return;
      const row = rows.find((candidate) => configuredTableRowKey(candidate) === event.detail);

      if (!row) return;
      setSelectedRowKey(configuredTableRowKey(row));
      event.preventDefault();
    };

    table.addEventListener(SELECT_RECORD_FOR_CITATION, select);

    return () => table.removeEventListener(SELECT_RECORD_FOR_CITATION, select);
  }, [active, rows]);
  const primaryColumnIndex = primaryColumn(columns, capabilities);

  // Checks, ranges, and select-all cover the rows on screen in their rendered
  // order, so rows in collapsed groups are never checked. The focused record
  // and checked rows survive re-execution, such as after staging an edit.
  const renderedRows =
    groups.length > 0
      ? renderedGroupRows(groups, rowsForGroup, groupIsExpanded)
      : (reorder.groups[0]?.rows ?? rows);

  const orderedKeys = renderedRows.map(configuredTableRowKey);
  const selection = useRowSelection(orderedKeys);
  const { clear: clearSelection } = selection;

  useEffect(() => {
    setSelectedRowKey(null);
    clearSelection();
  }, [clearSelection, viewID]);

  const checkedRows = renderedRows.filter((row, index) => {
    const key = orderedKeys[index];

    // A row grouped by a list field repeats; count it once.
    return selection.checked.has(key) && orderedKeys.indexOf(key) === index;
  });

  const selectedRow = rows.find((row) => configuredTableRowKey(row) === selectedRowKey);
  const summaryField = twoLine ? profile?.summaryField : undefined;

  const collapsedGroupCount = countCollapsedGroups(groups, expansion.choices);
  useEffect(() => {
    onCollapsedGroupCountChange(collapsedGroupCount);

    return () => onCollapsedGroupCountChange(0);
  }, [collapsedGroupCount, onCollapsedGroupCountChange]);

  useCollapsedGroupNotes(groups, expansion.choices, capabilities, onCollapsedGroupsChange);

  function groupIsExpanded(group: ConfiguredTableGroup) {
    return expansion.isExpanded(group.key, !group.collapsedByDefault);
  }

  function toggleGroup(group: ConfiguredTableGroup) {
    expansion.toggle(group.key, !group.collapsedByDefault);
  }

  // Rows are one Tab stop: the selected row, else the first shown.
  const tabbableRowKey =
    selectedRowKey && orderedKeys.includes(selectedRowKey) ? selectedRowKey : orderedKeys[0];

  // Rows read the latest reorder state when an event fires (see TableRowProps).
  const reorderRef = useRef(reorder);
  reorderRef.current = reorder;

  const checkedCount = useRef(0);
  checkedCount.current = selection.checked.size;

  const clearRowSelection = useCallback(() => {
    if (checkedCount.current > 0) clearSelection();
    else setSelectedRowKey(null);
  }, [clearSelection]);

  const categoryFields = useMemo(
    () =>
      new Set(
        (profile?.categoryFields ?? []).flatMap((field) => [
          field,
          ...capabilities.flatMap((capability) =>
            capability.canonicalField === field ? [capability.key] : [],
          ),
        ]),
      ),
    [capabilities, profile?.categoryFields],
  );

  const columnCells = useMemo(
    () =>
      columns.map((column) => ({
        column,
        capability: capabilityFor(capabilities, column.field),
        className: columnClassName(column, capabilities),
      })),
    [capabilities, columns],
  );

  // Staged fields for every row, once per session revision instead of per cell.
  const changedByRow = useMemo(
    () =>
      changedFieldsByKey(
        editSession,
        rows.map((row) => [configuredTableRowKey(row), stagedTargetForRow(row)] as const),
      ),
    [editSession, rows],
  );

  const dragActive = reorder.dragKey !== null;

  const sortFields = useMemo(
    () => new Set(effectiveSort(state, execution.state).map((sort) => sort.field)),
    [state, execution.state],
  );

  const rowProps = useMemo<TableRowProps>(
    () => ({
      columnCells,
      primaryColumnIndex,
      capabilities,
      viewID,
      editSession,
      vaultKey,
      onStageOps,
      onOpenRow,
      issueCounts,
      onOpenIssues,
      onSelectRow: setSelectedRowKey,
      reorderRef,
      reorderEnabled: reorder.enabled,
      reorderBlockedReason: reorder.blockedReason,
      dragActive,
      onToggleChecked: selection.toggle,
      onClearSelection: clearRowSelection,
      summaryField,
      categoryFields,
      sortFields,
    }),
    [
      capabilities,
      categoryFields,
      clearRowSelection,
      columnCells,
      dragActive,
      editSession,
      issueCounts,
      onOpenIssues,
      onOpenRow,
      onStageOps,
      primaryColumnIndex,
      reorder.blockedReason,
      reorder.enabled,
      selection.toggle,
      summaryField,
      sortFields,
      vaultKey,
      viewID,
    ],
  );

  const rowState = (row: ViewTableRow, groupId: string): TableRowState => {
    const key = configuredTableRowKey(row);

    return {
      selected: selectedRowKey === key,
      tabbable: tabbableRowKey === key,
      checked: selection.checked.has(key),
      dragging: reorder.dragKey === key,
      pending: reorder.pendingKeys.has(key),
      dropClass: reorder.dropClass(groupId, row),
      changedFields: changedByRow.get(key) ?? changedFields(editSession, stagedTargetForRow(row)),
    };
  };

  const columnSpan = columns.length + 1;
  const allChecked = orderedKeys.length > 0 && checkedRows.length === new Set(orderedKeys).size;

  return (
    <div
      ref={scroll.ref}
      className={`configured-view__table-wrap${selection.checked.size > 0 ? " has-checked" : ""}`}
      onScroll={(event) => {
        releaseTableToolbarSpace(event.currentTarget);
        scroll.onScroll();
      }}
    >
      {loading && (
        <div className="configured-view__loading-overlay" aria-live="polite">
          <span>Refreshing view…</span>
        </div>
      )}
      {reorder.error && (
        <div className="configured-view__status configured-view__status--error" role="alert">
          {reorder.error}
        </div>
      )}
      <table
        ref={tableElement}
        className={`configured-view__table${summaryField ? " configured-view__table--two-line" : ""}`}
        // The title takes the slack; this keeps it at its minimum when nothing is left.
        style={{
          minWidth: allocation.minWidth,
        }}
      >
        <ConfiguredViewTableHeader
          columns={columns}
          capabilities={capabilities}
          sort={effectiveSort(state, execution.state)}
          issueCounts={issueCounts}
          onSort={onSort}
          primaryColumnIndex={primaryColumnIndex}
          columnWidths={columnWidths}
          onColumnWidthsChange={onColumnWidthsChange}
          allChecked={allChecked}
          onToggleAll={() => (allChecked ? selection.clear() : selection.setAll(orderedKeys))}
        />
        <tbody>
          {groups.length > 0
            ? groups.map((group) => (
                <ConfiguredViewTableGroup
                  key={group.key}
                  group={group}
                  rowsForGroup={rowsForGroup}
                  columnSpan={columnSpan}
                  rowProps={rowProps}
                  rowState={rowState}
                  isExpanded={groupIsExpanded}
                  onToggle={toggleGroup}
                />
              ))
            : (reorder.groups[0]?.rows ?? rows).map((row, index, groupRows) => (
                <ConfiguredViewTableRow
                  key={configuredTableRowKey(row)}
                  row={row}
                  previousRow={groupRows[index - 1]}
                  groupId={UNGROUPED}
                  {...rowProps}
                  {...rowState(row, UNGROUPED)}
                />
              ))}
        </tbody>
      </table>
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
          onClear={() => {
            selection.clear();

            // The bar goes away with its focused control; focus returns to the rows.
            if (scroll.ref.current)
              focusVisibleTableRow(scroll.ref.current, tabbableRowKey ?? undefined);
          }}
        />
      )}
      {/* The rail keeps the record's place while the table shows, so selecting a
          row never reflows the table under the pointer mid double-click. */}
      <RecordRailPortal show={active} selected={Boolean(selectedRow)}>
        {selectedRow ? (
          <ConfiguredViewRecord
            row={selectedRow}
            profile={profile}
            capabilities={capabilities}
            movedColumns={movedColumns}
            source={execution.view.source}
            viewID={viewID}
            vaultKey={vaultKey}
            editSession={editSession}
            onStageOps={onStageOps}
            onOpenRow={onOpenRow}
          />
        ) : (
          <p className="view-record view-record__empty">Select a row to see its record here.</p>
        )}
      </RecordRailPortal>
    </div>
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
