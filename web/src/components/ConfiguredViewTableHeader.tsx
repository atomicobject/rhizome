import type { KeyboardEvent, PointerEvent } from "react";

import type { ViewFieldCapability, ViewTableColumn } from "../api/types";
import { columnLabel } from "./ConfiguredViewModel";
import { type SortSpec, sortDirection } from "./ConfiguredViewTableModel";

const MIN_COLUMN_WIDTH = 40;

const MAX_COLUMN_WIDTH = 960;

/** Pixels each arrow key press on a resize handle adds or removes. */
const KEY_STEP = 16;

const clampWidth = (width: number) =>
  Math.min(MAX_COLUMN_WIDTH, Math.max(MIN_COLUMN_WIDTH, Math.round(width)));

/** A column's name, its sort, and the handle that sizes it. */
export function ConfiguredColumnHead({
  column,
  label,
  detail,
  note,
  aside,
  sortable,
  capabilities,
  sort,
  shownFields,
  onSort,
  width,
  onResizing,
  onResize,
}: {
  column: ViewTableColumn;
  label: string;
  /** What follows the name, such as how the rows are grouped. */
  detail?: string;
  /** How many of its dates have passed, where most have. */
  note?: string;
  /** A few words on the whole list, at the far end of the title's head. */
  aside?: string;
  sortable: boolean;
  capabilities: ViewFieldCapability[];
  /** The effective sort: the reader's, else the one the view ran with. */
  sort: SortSpec[];
  /** The columns on screen; a sort by any other has no rank to show. */
  shownFields: readonly string[];
  /** Shift-activation adds the column as another sort key. */
  onSort: (column: ViewTableColumn, additive?: boolean) => void;
  width?: number;
  /** Shows a width while the pointer is down; null puts the column back. */
  onResizing?: (width: number | null) => void;
  /** Keeps a width. The title takes the slack, so it has no width and no handle. */
  onResize?: (width: number) => void;
}) {
  const direction = sortDirection(sort, column.field);
  const visibleSort = sort.filter((item) => shownFields.includes(item.field));
  const sortIndex = visibleSort.findIndex((item) => item.field === column.field);
  const sorted = direction && sortDescription(direction, sortIndex, visibleSort.length);

  // A drag moves the column with the pointer and commits once, on release, so
  // the table does not render again on every move. The title's slack is to the
  // left of every other column, so the handle is on the left edge.
  const startResize = (event: PointerEvent<HTMLSpanElement>) => {
    if (!onResize || width === undefined) return;
    event.preventDefault();
    event.stopPropagation();
    const startX = event.clientX;
    // A column of prose is wider than its least.
    const startWidth = event.currentTarget.parentElement?.offsetWidth || width;
    let next: number | null = null;

    const move = (moveEvent: globalThis.PointerEvent) => {
      next = clampWidth(startWidth + startX - moveEvent.clientX);
      onResizing?.(next);
    };

    const stop = () => {
      window.removeEventListener("pointermove", move);
      window.removeEventListener("pointerup", commit);
      window.removeEventListener("pointercancel", cancel);
    };

    const commit = () => {
      stop();

      if (next !== null) onResize(next);
    };

    const cancel = () => {
      stop();
      onResizing?.(null);
    };

    window.addEventListener("pointermove", move);
    window.addEventListener("pointerup", commit);
    window.addEventListener("pointercancel", cancel);
  };

  const resizeByKey = (event: KeyboardEvent<HTMLSpanElement>) => {
    const step = event.key === "ArrowRight" ? KEY_STEP : event.key === "ArrowLeft" ? -KEY_STEP : 0;

    if (!step || !onResize || width === undefined) return;
    event.preventDefault();
    onResize(clampWidth(width + step));
  };

  const text = (
    <>
      <span className="configured-view__header-label">
        {label}
        {detail}
      </span>
      {note && <span className="configured-view__header-note">{note}</span>}
    </>
  );

  const head = (
    <>
      {onResize && (
        <span
          className="configured-view__column-resize"
          role="separator"
          aria-orientation="vertical"
          aria-label={`Resize ${label}`}
          aria-valuenow={width}
          aria-valuemin={MIN_COLUMN_WIDTH}
          aria-valuemax={MAX_COLUMN_WIDTH}
          tabIndex={0}
          title="Drag or use the arrow keys to resize"
          onPointerDown={startResize}
          onKeyDown={resizeByKey}
        />
      )}
      {sortable ? (
        <button
          type="button"
          className="rz-sort"
          onClick={(event) => onSort(column, event.shiftKey)}
          title={`${sorted ? `${label}: ${sorted}. ` : `${label}. `}Shift-click to add a sort key`}
          aria-label={`Sort ${label} ${direction === "asc" ? "descending" : "ascending"}${sorted ? `; ${sorted}` : ""}`}
        >
          {text}
          {direction && (
            <span className="configured-view__sort-arrow" aria-hidden="true">
              <svg viewBox="0 0 10 10" data-sort={direction === "asc" ? "ascending" : "descending"}>
                <path d="M2 6.5 5 3.5 8 6.5" />
              </svg>
              {visibleSort.length > 1 && (
                <span
                  className="configured-view__sort-rank"
                  title={`Sorted by ${sort
                    .map((item) => columnLabel({ field: item.field }, capabilities))
                    .join(", then ")}`}
                >
                  {sortIndex + 1}
                </span>
              )}
            </span>
          )}
        </button>
      ) : (
        <span title={label}>{text}</span>
      )}
    </>
  );

  return aside ? (
    <div className="configured-view__title-head">
      {head}
      <span>{aside}</span>
    </div>
  ) : (
    head
  );
}

function ordinal(position: number) {
  const suffix =
    position % 100 >= 11 && position % 100 <= 13
      ? "th"
      : (["th", "st", "nd", "rd"][position % 10] ?? "th");

  return `${position}${suffix}`;
}

/** "sorted 2nd, ascending": where a column sits among the sort keys. */
function sortDescription(direction: string, index: number, keys: number) {
  const order = direction === "asc" ? "ascending" : "descending";

  return keys > 1 && index >= 0 ? `sorted ${ordinal(index + 1)}, ${order}` : `sorted ${order}`;
}
