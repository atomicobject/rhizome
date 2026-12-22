import { ArrowUpRight } from "lucide-react";
import { createContext, memo, type ReactNode, use } from "react";

import { publicWorkspaceRef } from "../api/client";
import type {
  OntologyEditOp,
  OntologyEditSessionResponse,
  TypeProfile,
  ValidationScope,
  ViewFieldCapability,
  ViewTableColumn,
  ViewTableRow,
} from "../api/types";
import { buildNoteWebHref } from "../lib/content";
import { displayTitle } from "../lib/labels";
import { titleWithoutId } from "./collectionRows";
import { ConfiguredTableCellContent } from "./ConfiguredTableCell";
import { fieldValue, recordDisplayTitle } from "./ConfiguredTableCellHelpers";
import { ChangedCell } from "./ConfiguredTableCellReadOnly";
import { isIssueColumn } from "./ConfiguredViewModel";
import { isOverdue } from "./ConfiguredViewTableModel";
import { Flag, Row, RowAction } from "./ledger";
import { rowTarget } from "./nativeCitation";
import { CollectionMark, type TypeColor } from "./CollectionMark";
import { titleAndSummary } from "./recordFields";
import { SourceNoteLink } from "./SourceNoteLink";
import { useTypeLabel } from "./typeLabels";
import type { OpenMode } from "./useNoteTabs";
import type { ViewReorder } from "./useViewReorder";

/** A column with its capability and class resolved once per table, not per cell. */
export type TableColumnCell = {
  column: ViewTableColumn;
  label: string;
  capability: ViewFieldCapability | undefined;
  className: string;
  /** Most rows leave it blank. Titles run on over it, and the open record fills it in. */
  sparse: boolean;
};

/**
 * Props every row shares. The table keeps them stable while only selection,
 * checks, or drag state change, so memoized rows skip those renders.
 */
export type TableRowProps = {
  titleColumn: TableColumnCell | undefined;
  /** The columns after the title. */
  columnCells: TableColumnCell[];
  capabilities: ViewFieldCapability[];
  profile?: TypeProfile;
  viewID: string;
  editSession?: OntologyEditSessionResponse | null;
  vaultKey?: string | null;
  onStageOps?: (ops: OntologyEditOp[]) => Promise<void> | undefined;
  onOpenRow: (row: ViewTableRow, mode?: OpenMode) => void;
  issueCounts?: ReadonlyMap<string, number>;
  onOpenIssues?: (scope: ValidationScope) => void;
  reorderEnabled: boolean;
  reorderBlockedReason: ViewReorder["blockedReason"];
  /** Set when rows show this field as a second line under the title. */
  summaryField?: string;
  /** Titles that are sentences get two lines before they are cut. */
  wrapTitles: boolean;
  /** The field whose value an ID prefix in a title would only repeat. */
  idField?: string;
  /** False when most dates have passed, so the column head says so instead. */
  flagOverdue: boolean;
  sortFields: ReadonlySet<string>;
  typeColor: TypeColor;
};

type Props = TableRowProps & {
  /** The row's id in the list, which `Ledger` also reads. */
  id: string;
  row: ViewTableRow;
  previousRow?: ViewTableRow;
  checked: boolean;
  dragging: boolean;
  pending: boolean;
  dropClass: string;
  changedFields: ReadonlySet<string>;
};

/**
 * The rows that are checked. The Ledger draws its rows a moment after the
 * page, and a box has to answer its own click at once.
 */
export const CheckedRows = createContext<ReadonlySet<string>>(new Set());

function RowCheck({ id, title }: { id: string; title: string }) {
  return (
    <input
      type="checkbox"
      data-row-select
      // A row is one Tab stop; X toggles the row in focus.
      tabIndex={-1}
      aria-label={`Select ${title}`}
      checked={use(CheckedRows).has(id)}
      readOnly
    />
  );
}

/** A record's title as a list shows it, without Markdown or an ID its row already has. */
export function rowTitle(row: ViewTableRow, field: string, id: string) {
  const title = recordDisplayTitle(row, field, displayTitle(fieldValue(row, field) || row.title));

  return titleWithoutId(title, id) || row.path || row.ref.notePath || "Untitled";
}

/** One value of a row, or null for a blank one, so the title can run on over it. */
function cellContent(props: Props, cell: TableColumnCell, index: number): ReactNode {
  const { row, capabilities, issueCounts, onOpenIssues, onOpenRow, onStageOps } = props;
  const { column, capability } = cell;
  const value = fieldValue(row, column.field);

  if (isIssueColumn(column.field, issueCounts)) {
    const path = row.ref.notePath || row.path || "";
    const count = issueCounts?.get(path) ?? 0;

    return count > 0 ? (
      <button
        type="button"
        className="configured-view__issues"
        aria-label={`Open ${count} ${count === 1 ? "problem" : "problems"} for ${path}`}
        onClick={() => onOpenIssues?.({ kind: "note", key: path })}
      >
        {count}
      </button>
    ) : null;
  }

  if (column.field === "updatedAt")
    return row.updatedAt ? <ChangedCell value={row.updatedAt} /> : null;

  // An embedded record's source note reads by its title, not its path.
  if (column.field === "notePath")
    return value ? <SourceNoteLink path={value} onOpen={onOpenRow} /> : null;

  const editable = Boolean(capability?.edit && onStageOps && !row.readOnlyReason);

  // A box to tick stays, since a blank one is the answer to give.
  const ticks = capability?.edit?.kind === "boolean";

  if (!value && (!editable || (cell.sparse && !ticks))) return null;

  const content = (
    <ConfiguredTableCellContent
      viewID={props.viewID}
      vaultKey={props.vaultKey}
      row={row}
      field={column.field}
      columnIndex={index + 1}
      capability={capability}
      editSession={props.editSession}
      changedFields={props.changedFields}
      onStageOps={row.readOnlyReason ? undefined : onStageOps}
      onOpenRelation={onOpenRow}
    />
  );

  return props.flagOverdue &&
    cell.className.includes("configured-view__cell--deadline") &&
    isOverdue(row, value, capabilities) ? (
    <Flag tone="risk" label="Overdue">
      {content}
    </Flag>
  ) : (
    content
  );
}

/** Whether a sorted value only repeats the one above it, so it can step back. */
function repeats({ row, previousRow, sortFields }: Props, field: string) {
  if (!previousRow || !sortFields.has(field)) return false;
  const value = fieldValue(row, field);

  return value !== "" && value === fieldValue(previousRow, field);
}

/**
 * One record of a collection. Memoized: a row renders again only when its own
 * state or the shared props change. The table holds its handlers, so a row
 * that skipped a render never acts on stale state.
 */
export const ConfiguredViewTableRow = memo(function ConfiguredViewTableRow(props: Props) {
  const { id, row, titleColumn, columnCells, capabilities, checked, pending, changedFields } =
    props;

  const typeLabel = useTypeLabel();
  const field = titleColumn?.column.field ?? "title";

  const summaryField = props.profile?.summaryField;

  // A title cut from the summary is shown whole, as the open record shows it.
  const { title, summary } = titleAndSummary(
    rowTitle(row, field, props.idField ? fieldValue(row, props.idField) : ""),
    summaryField ? displayTitle(fieldValue(row, summaryField)) : "",
  );

  const showHandle = props.reorderEnabled || props.reorderBlockedReason !== "unsupported";

  return (
    <Row
      id={id}
      className={`configured-view__row${checked ? " is-checked" : ""}${props.dragging ? " is-dragging" : ""}${props.dropClass}`}
      data-rhizome-cite={JSON.stringify(rowTarget(row, capabilities))}
      busy={pending}
      href={buildNoteWebHref(publicWorkspaceRef(row.ref))}
      onOpen={({ beside }) => props.onOpenRow(row, beside ? "beside" : "activate")}
      shortcuts={`Enter ArrowUp ArrowDown X F2${props.reorderEnabled ? " Alt+ArrowUp Alt+ArrowDown" : ""}`}
      wrap={props.wrapTitles}
      detail={(props.summaryField && summary) || undefined}
      mark={
        <>
          {showHandle && (
            <span
              className={`configured-view__drag-handle${props.reorderEnabled ? "" : " is-disabled"}`}
              aria-hidden="true"
              draggable={props.reorderEnabled && !pending}
              title={
                props.reorderEnabled
                  ? "Drag to reorder, or press Alt+Up or Alt+Down"
                  : (props.reorderBlockedReason ?? "")
              }
            />
          )}
          <CollectionMark
            row={row}
            profile={props.profile}
            capabilities={capabilities}
            typeColor={props.typeColor}
          />
          <RowCheck id={id} title={title} />
        </>
      }
      title={
        <span title={title} data-column={titleColumn?.label}>
          {title}
          {changedFields.size > 0 && (
            <span
              className="configured-view__staged-dot"
              role="img"
              aria-label="Staged changes"
              title="Staged changes"
            />
          )}
        </span>
      }
      actions={
        <RowAction
          icon={<ArrowUpRight size={16} aria-hidden />}
          label={`Open ${title}`}
          onClick={() => props.onOpenRow(row, "activate")}
        />
      }
    >
      {columnCells.map((cell, index) => {
        const { column } = cell;

        // An interface's rows name their implementing type by its schema label.
        const content =
          column.field === "resolvedType"
            ? typeLabel(row.resolvedType) || null
            : cellContent(props, cell, index);

        if (content === null) return null;

        return (
          <span
            key={column.field}
            data-column={cell.label}
            data-field={column.field}
            className={`${cell.className}${repeats(props, column.field) ? " is-repeat" : ""}`}
            title={row.readOnlyReason || fieldValue(row, column.field) || undefined}
          >
            {content}
          </span>
        );
      })}
    </Row>
  );
});
