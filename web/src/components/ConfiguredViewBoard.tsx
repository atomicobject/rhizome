import {
  type CSSProperties,
  type DragEvent,
  type KeyboardEvent,
  useEffect,
  useMemo,
  useRef,
  useState,
} from "react";

import type { OntologyEditOp, ViewTableRow } from "../api/types";
import { type BoardDensity, defaultBoardDensity } from "./BoardDensityControl";
import { type BoardColumn, type BoardLane, boardLanes, placeStagedCards } from "./boardLayout";
import { moveByPlace } from "./cardPlaces";
import { doubleClicked, eventTarget, reorderHandlers } from "./collectionHandlers";
import type { CollectionProps } from "./collectionProps";
import { collectionEntries, recordId } from "./collectionRows";
import { configuredTableRowKey } from "./ConfiguredTableCell";
import { editOpForCell, fieldValue } from "./ConfiguredTableCellHelpers";
import { BoardColumnHeaders, BoardMoveMenu, LaneMark } from "./ConfiguredViewBoardParts";
import { ConfiguredViewCard } from "./ConfiguredViewCard";
import { coveredFields, useCardContext } from "./ConfiguredViewCards";
import { ConfiguredViewLeaf } from "./ConfiguredViewLeaf";
import { capabilityFor, fieldCapability, groupValueLabel } from "./ConfiguredViewModel";
import { Band, Ledger } from "./ledger";
import { useTypeColor } from "./CollectionMark";
import { useCollectionSelection } from "./useCollectionSelection";
import { useRememberedExpansion } from "./useRememberedExpansion";
import { groupValueOp, useViewReorder } from "./useViewReorder";
import { isStaleRow } from "./viewProfile";

type Props = CollectionProps & { boardDensity?: BoardDensity };

type DraggedCard = { row: ViewTableRow; columnKey: string };

type Cell = { key: string; column: BoardColumn; lane: BoardLane | null };

const NO_COLUMNS = [{}];

const cellKeyOf = (column: BoardColumn, lane: BoardLane | null) =>
  lane ? `${lane.key}\u0000${column.key}` : column.key;

/**
 * A collection as columns of cards, one column for each value of a field. It
 * has the whole width until a card is chosen, whose record then opens beside it.
 */
export function ConfiguredViewBoard(props: Props) {
  const { execution, capabilities, location, active = true } = props;
  const board = execution.board;
  const root = useRef<HTMLDivElement>(null);
  const typeColor = useTypeColor();
  // Server columns and lanes already reflect acknowledged moves; bridge only the gap.
  const stagedSession = props.loading || props.showStagedEdits ? props.editSession : null;
  const laneCapability = fieldCapability(capabilities, board?.laneField);
  const lanes = boardLanes(execution, laneCapability?.edit?.field, stagedSession);

  const laneExpansion = useRememberedExpansion(
    props.preferenceScope,
    props.vaultKey,
    "native.boardLanes",
    board?.laneField ?? "",
  );

  const [dragged, setDragged] = useState<DraggedCard | null>(null);
  const [dropCellKey, setDropCellKey] = useState<string | null>(null);
  const [menuCard, setMenuCard] = useState<{ id: string; row: ViewTableRow } | null>(null);
  const [pendingRowKeys, setPendingRowKeys] = useState<Set<string>>(() => new Set());
  const [announcement, setAnnouncement] = useState("");
  const [moveError, setMoveError] = useState<string | null>(null);
  const [editing, setEditing] = useState<string | null>(null);

  useEffect(() => {
    setDragged(null);
    setDropCellKey(null);
    setMenuCard(null);
    setMoveError(null);
  }, [execution.executionFingerprint, board?.columnField]);

  const columnCapability = capabilityFor(capabilities, board?.columnField ?? "");

  const placement = board
    ? placeStagedCards(
        board,
        execution.rows,
        execution.state.sort ?? [],
        columnCapability?.edit?.field,
        stagedSession,
      )
    : null;

  const titleFor = (row: ViewTableRow) =>
    fieldValue(row, execution.card?.title.field ?? "title") || row.title || "Untitled";

  const labelFor = (column: BoardColumn) =>
    groupValueLabel(columnCapability, column.value, column.label);

  const reorder = useViewReorder({
    execution,
    rows: props.rows,
    capabilities,
    onStageOps: props.onStageOps,
    groups: (board?.columns ?? []).map((column) => ({
      id: column.key,
      label: labelFor(column),
      path: [{ field: board?.columnField ?? "", value: column.value }],
      rows: placement?.rows.get(column.key) ?? [],
    })),
    showStagedEdits: props.loading || props.showStagedEdits,
    titleFor,
    axis: "vertical",
    // Columns change through the Move menu; Alt with an arrow reorders within one.
    keyboardCrossesGroups: false,
  });

  const laneList: Array<BoardLane | null> = lanes ? lanes.lanes : [null];
  const laneOpen = (lane: BoardLane | null) => !lane || laneExpansion.isExpanded(lane.key, true);

  const inLane = (rowKey: string, lane: BoardLane | null) =>
    !lane || Boolean(lanes?.membership.get(rowKey)?.includes(lane.key));

  // Lane by lane, then column by column: the order J and K follow.
  const cells: Cell[] = laneList.flatMap((lane) =>
    laneOpen(lane)
      ? (board?.columns ?? []).map((column) => ({ key: cellKeyOf(column, lane), column, lane }))
      : [],
  );

  const listed = collectionEntries(
    cells.map(({ key, column, lane }) => ({
      id: key,
      rows: (reorder.groups.find((group) => group.id === column.key)?.rows ?? []).filter((row) =>
        inLane(configuredTableRowKey(row), lane),
      ),
    })),
  );

  const order = listed.map((entry) => entry.id).join("\n");
  const entries = new Map(listed.map((entry) => [entry.id, entry]));
  const ids = useMemo(() => (order ? order.split("\n") : []), [order]);

  const selection = useCollectionSelection({
    entries,
    ids,
    location,
    root,
    active,
    settled: !props.showStagedEdits,
    rows: props.rows,
  });

  const { card, style } = useCardContext(props, "board", typeColor);

  if (!board || !placement) {
    return (
      <div className="configured-view__status configured-view__board-warning">
        This view has no field to lay a board out by.
      </div>
    );
  }

  const columnField = board.columnField;
  const canMove = Boolean(board.editable && props.onStageOps && columnCapability?.edit);
  const profile = execution.profile;
  const now = Date.now();
  const compact = (props.boardDensity ?? defaultBoardDensity(board)) === "compact";
  const hiddenFields = [columnField, lanes?.field ?? ""];

  const isStale = (row: ViewTableRow) => isStaleRow(row, profile, capabilities, now);

  const columns = board.columns.map((column) => {
    const rows = reorder.groups.find((group) => group.id === column.key)?.rows ?? [];
    const count = column.count + (placement.countDelta.get(column.key) ?? 0);

    return {
      column,
      rows,
      count,
      // An empty column keeps a narrow track that still takes a drop.
      strip: count === 0,
      stale: rows.filter(isStale).length,
      label: labelFor(column),
    };
  });

  const columnOp = (row: ViewTableRow, target: BoardColumn) =>
    canMove && !row.readOnlyReason && columnCapability?.edit
      ? editOpForCell(
          row,
          columnField,
          columnCapability.edit.field,
          columnCapability.edit.operation,
          target.value,
          false,
        )
      : null;

  /**
   * What a drop in one cell stages: the column change, and the lane value
   * for another lane. A card leaves its own lanes only when the lane field
   * takes a single value the board can set; otherwise the cell refuses it.
   */
  function dropOps(current: DraggedCard, column: BoardColumn, lane: BoardLane | null) {
    const ops: OntologyEditOp[] = [];

    if (current.columnKey !== column.key) {
      const op = columnOp(current.row, column);

      if (!op) return null;
      ops.push(op);
    }

    if (lane && !inLane(configuredTableRowKey(current.row), lane)) {
      const op = groupValueOp(current.row, laneCapability?.key ?? "", laneCapability, lane.value);

      if (!op) return null;
      ops.push(op);
    }

    return ops.length > 0 ? ops : null;
  }

  async function stage(row: ViewTableRow, ops: OntologyEditOp[], where: string) {
    if (!props.onStageOps || row.readOnlyReason) return;
    const rowKey = configuredTableRowKey(row);
    const title = titleFor(row);
    setPendingRowKeys((current) => new Set(current).add(rowKey));
    setMoveError(null);

    try {
      await Promise.resolve(props.onStageOps(ops));
      setAnnouncement(`Moved ${title} to ${where}, staged`);
    } catch (error) {
      // Say why instead of leaving a silent rejection.
      const reason = error instanceof Error && error.message ? `: ${error.message}` : "";
      setMoveError(`Could not move ${title} to ${where}${reason}`);
    } finally {
      setPendingRowKeys((current) => {
        const next = new Set(current);
        next.delete(rowKey);

        return next;
      });
    }
  }

  const cellAt = (target: Element | null) => {
    const key = target?.closest<HTMLElement>("[data-cell]")?.dataset.cell;

    return cells.find((cell) => cell.key === key);
  };

  const { moveByKey } = reorderHandlers({ entries, reorder });

  /** Another card in the dragged one's own lanes, which it can be placed beside. */
  const reorderTarget = (event: DragEvent<HTMLElement>) => {
    const { target, entry, row } = eventTarget(entries, event);
    const cell = cellAt(target);

    return entry && row && cell && reorder.dragKey && inLane(reorder.dragKey, cell.lane)
      ? { over: row, ...reorder.dropTarget(cell.column.key, entry.row) }
      : null;
  };

  const endDrag = () => {
    setDragged(null);
    setDropCellKey(null);
  };

  const dragHandlers = {
    onDragStart: (event: DragEvent<HTMLElement>) => {
      const { target, entry, row } = eventTarget(entries, event);
      const cell = cellAt(target);

      if (!entry || !row || !cell) return;

      // A link inside a card is not a handle for the card.
      if (target?.closest("[data-configured-relation-link]")) {
        event.preventDefault();

        return;
      }

      const source = reorder.dragSource(entry.row);
      const movable = canMove && !entry.row.readOnlyReason;

      if (!movable && !source.draggable) return;
      event.dataTransfer.setDragImage?.(row, 16, 16);

      if (source.draggable) source.onDragStart(event);
      event.dataTransfer.effectAllowed = "move";
      event.dataTransfer.setData("text/plain", configuredTableRowKey(entry.row));

      if (movable) setDragged({ row: entry.row, columnKey: cell.column.key });
    },
    onDragEnd: (event: DragEvent<HTMLElement>) => {
      const { entry } = eventTarget(entries, event);

      if (entry) reorder.dragSource(entry.row).onDragEnd();
      endDrag();
    },
    onDragOver: (event: DragEvent<HTMLElement>) => {
      const beside = reorderTarget(event);
      beside?.onDragOver(event, beside.over);

      if (event.isPropagationStopped()) {
        setDropCellKey(null);

        return;
      }

      const cell = cellAt(event.target instanceof Element ? event.target : null);
      const takes = cell && dragged && dropOps(dragged, cell.column, cell.lane) !== null;
      setDropCellKey(takes ? cell.key : null);

      if (!takes) return;
      event.preventDefault();
      event.dataTransfer.dropEffect = "move";
    },
    onDragLeave: (event: DragEvent<HTMLElement>) => {
      const beside = reorderTarget(event);
      beside?.onDragLeave(event, beside.over);
      const related = event.relatedTarget;

      if (!(related instanceof Node) || !event.currentTarget.contains(related))
        setDropCellKey(null);
    },
    onDrop: (event: DragEvent<HTMLElement>) => {
      const cell = cellAt(event.target instanceof Element ? event.target : null);

      if (!cell) return;
      const { column, lane } = cell;
      const beside = reorderTarget(event);

      // Beside a card in its own column, a drop only orders it.
      if (beside && (!dragged || dragged.columnKey === column.key)) {
        beside.onDrop(event, beside.over);
        endDrag();

        return;
      }

      event.preventDefault();
      const current = dragged;
      endDrag();
      // A drop back in the card's own cell leaves it where it is.
      const ops = current && dropOps(current, column, lane);

      if (!current || !ops) return;
      const rowKey = configuredTableRowKey(current.row);

      // A board in a set order places the card first in its own lane's column.
      const placed =
        reorder.enabled && inLane(rowKey, lane)
          ? reorder.dropAtStart(column.key, current.row)
          : null;

      const where = lane ? `${labelFor(column)}, ${lane.label} lane` : labelFor(column);

      if (!placed) void stage(current.row, ops, where);
    },
  };

  function renderCard({ id, row }: (typeof listed)[number], item: (typeof columns)[number]) {
    const rowKey = configuredTableRowKey(row);
    const busy = pendingRowKeys.has(rowKey) || reorder.pendingKeys.has(rowKey);
    const memberships = lanes?.membership.get(rowKey)?.length ?? 0;

    return (
      <ConfiguredViewCard
        key={id}
        id={id}
        row={row}
        {...card}
        omitFields={coveredFields(row, hiddenFields, capabilities)}
        compact={compact}
        stale={isStale(row)}
        otherLanes={Math.max(0, memberships - 1)}
        busy={busy}
        draggable={(canMove && !row.readOnlyReason) || reorder.dragSource(row).draggable}
        dragging={dragged !== null && configuredTableRowKey(dragged.row) === rowKey}
        dropClass={reorder.dropClass(item.column.key, row)}
        actions={
          canMove && !row.readOnlyReason ? (
            <BoardMoveMenu
              title={titleFor(row)}
              open={menuCard?.id === id && menuCard.row.rowRevision === row.rowRevision}
              busy={busy}
              targets={columns
                .filter((candidate) => candidate.column.key !== item.column.key)
                .map((candidate) => ({ key: candidate.column.key, label: candidate.label }))}
              onOpenChange={(open) => setMenuCard(open ? { id, row } : null)}
              onChoose={(key) => {
                const target = board?.columns.find((candidate) => candidate.key === key);
                const op = target && columnOp(row, target);

                return target && op ? stage(row, [op], labelFor(target)) : Promise.resolve();
              }}
            />
          ) : undefined
        }
      />
    );
  }

  function renderCell(item: (typeof columns)[number], lane: BoardLane | null) {
    const key = cellKeyOf(item.column, lane);
    const isTarget = dropCellKey === key;
    const cards = listed.filter((entry) => entry.groupId === key);
    const label = lane ? `${item.label} column, ${lane.label} lane` : `${item.label} column`;
    const more = lane ? 0 : Math.max(0, item.count - cards.length);

    return (
      <section
        key={key}
        data-cell={key}
        className={`configured-view__board-column${item.strip ? " is-empty" : ""}${isTarget ? " is-drop-target" : ""}`}
        aria-label={label}
      >
        {/* The head's hanging name would cross the lanes' bands, so each lane's strip says it. */}
        {lane && item.strip && (
          <span className="configured-view__board-strip" aria-hidden>
            {item.label}
          </span>
        )}
        {isTarget && <div className="configured-view__board-drop-slot" aria-hidden />}
        {cards.map((entry) => renderCard(entry, item))}
        {more > 0 && <p className="configured-view__board-more">{more} more below</p>}
      </section>
    );
  }

  const tracks: CSSProperties & Record<"--board-columns", string> = {
    "--board-columns": columns
      .map((item) => (item.strip ? "44px" : "minmax(var(--board-column, 232px), 1fr)"))
      .join(" "),
  };

  const chosen = selection.reading ? selection.entry : undefined;

  return (
    <div
      ref={root}
      className="configured-view__list configured-view__board"
      style={style}
      {...dragHandlers}
      onDoubleClick={(event) => {
        const entry = doubleClicked(entries, event);

        if (entry) props.onOpenRow(entry.row);
      }}
      onKeyDown={(event: KeyboardEvent<HTMLElement>) => {
        const { target, entry } = eventTarget(entries, event);

        if (moveByKey(event)) return;
        const plain = !event.metaKey && !event.ctrlKey && !event.altKey;

        if (plain && event.key.toLowerCase() === "m" && target?.matches(".rz-row-title") && entry) {
          event.preventDefault();

          if (canMove && !entry.row.readOnlyReason) setMenuCard(entry);
        } else if (event.key === "Escape" && chosen && !event.defaultPrevented) {
          event.preventDefault();
          selection.close();
        } else moveByPlace(event, selection.select);
      }}
    >
      {(moveError || reorder.error) && (
        <div className="configured-view__status configured-view__status--error" role="alert">
          {moveError || reorder.error}
        </div>
      )}
      <Ledger
        cards
        label={props.label ?? "Board"}
        columns={NO_COLUMNS}
        // Until a card is chosen no leaf is open, so none may look chosen either.
        selection={chosen ? selection : { ...selection, selected: undefined }}
        onLoadMore={props.onLoadMore}
        leaf={
          chosen && (
            <ConfiguredViewLeaf
              {...props}
              key={recordId(chosen.row)}
              row={chosen.row}
              columns={props.allColumns ?? props.columns}
              source={execution.view.source}
              complete={!execution.pageInfo.hasMore}
              onSelectRow={selection.selectRow}
              typeColor={typeColor}
              editing={editing === chosen.id}
              onEditingChange={(next) => setEditing(next ? chosen.id : null)}
              onClose={selection.close}
            />
          )
        }
      >
        <div className="configured-view__board-columns" style={tracks}>
          <BoardColumnHeaders
            items={columns}
            capability={columnCapability}
            profile={profile}
            laned={lanes !== null}
          />
          {laneList.map((lane) => (
            <section
              key={lane?.key ?? "all"}
              className="configured-view__board-lane"
              aria-label={lane ? `${lane.label} lane` : undefined}
            >
              {lane && (
                <Band
                  id={lane.key}
                  title={<LaneMark lane={lane} />}
                  count={lane.count}
                  open={laneOpen(lane)}
                  onToggle={() => laneExpansion.toggle(lane.key, true)}
                />
              )}
              {laneOpen(lane) && (
                <div className="configured-view__board-cells">
                  {columns.map((item) => renderCell(item, lane))}
                </div>
              )}
            </section>
          ))}
        </div>
      </Ledger>
      <div className="sr-only" aria-live="polite">
        {announcement || reorder.announcement}
      </div>
    </div>
  );
}
