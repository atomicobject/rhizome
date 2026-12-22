// The Ledger: a list on a faint sheet with the open record on a white leaf
// beside it. Every page that lists records uses it, in the host and in views,
// so rows, bands, and marks line up everywhere (ledger.css).
import { clsx } from "clsx";
import {
  Children,
  cloneElement,
  Fragment,
  isValidElement,
  useCallback,
  useDeferredValue,
  useEffect,
  useLayoutEffect,
  useMemo,
  useRef,
  useState,
  type CSSProperties,
  type ReactNode,
  type RefObject,
} from "react";
import { flushSync } from "react-dom";

import { PanelResizeHandle } from "../PanelResizeHandle";
import { useLoadOnScroll } from "../useScrollLoading";
import { createSelectedStore, LedgerContext, type LedgerColumn } from "./context";
import { LEAF_RANGE, setLeafWidth, useLeafWidth } from "./leafWidth";
import { isNarrow, rowOf, useLedgerKeys } from "./ledgerKeys";
import { PartialNotice } from "./notice";
import { spanOf } from "./rows";
import type { SectionStatus } from "./section";
import type { LedgerSelection } from "./useLedgerSelection";

/** Rows mounted at first, and again each time the reader nears the end. */
const ROWS_STEP = 200;

type Item = { id?: string; children?: ReactNode };

/** Where `selected` sits among the list's bands and rows, and how many there are. */
function measure(children: ReactNode, selected: string | undefined) {
  let total = 0;
  let selectedAt = 0;

  const walk = (nodes: ReactNode) => {
    Children.forEach(nodes, (node) => {
      if (!isValidElement<Item>(node)) return;

      if (node.type === Fragment) {
        walk(node.props.children);

        return;
      }

      total += 1;

      if (selected !== undefined && (node.props.id ?? node.key) === selected) selectedAt = total;
    });
  };

  walk(children);

  return { total, selectedAt };
}

/** The first `limit` bands and rows. Fragments keep their keys, so rows keep their state. */
function head(children: ReactNode, limit: number): ReactNode {
  let left = limit;

  const take = (nodes: ReactNode): ReactNode =>
    Children.map(nodes, (node) => {
      if (left <= 0 || !isValidElement<Item>(node)) return null;

      if (node.type === Fragment) return cloneElement(node, undefined, take(node.props.children));
      left -= 1;

      return node;
    });

  return take(children);
}

const track = (column: LedgerColumn) => column.width ?? "minmax(0, 1fr)";

function ColumnHead({
  columns,
  markHead,
}: {
  columns: readonly LedgerColumn[];
  markHead?: ReactNode;
}) {
  const { free, span } = spanOf(
    columns,
    columns.slice(1).map((column) => column.label),
  );

  // The first label runs on over the unlabelled columns next to it, as a title does.
  const heads = columns.filter((_, index) => index === 0 || index > free);

  return (
    <div role="row" className="rz-column-head rz-grid">
      <div role="cell" className={markHead ? "rz-gutter-mark" : undefined}>
        {markHead}
      </div>
      {heads.map((column, index) => (
        <div
          key={index}
          role="columnheader"
          className={index === 0 ? "rz-row-main" : "rz-cell"}
          style={index === 0 ? span : undefined}
          data-last={(index > 0 && index === heads.length - 1) || undefined}
          data-align={column.align}
          data-narrow={column.narrow}
          aria-label={column.name}
          aria-sort={column.sort}
        >
          {column.onSort ? (
            <button type="button" className="rz-sort" onClick={column.onSort}>
              {column.label}
              {column.sort && (
                <svg viewBox="0 0 10 10" aria-hidden="true" data-sort={column.sort}>
                  <path d="M2 6.5 5 3.5 8 6.5" />
                </svg>
              )}
            </button>
          ) : (
            column.label
          )}
        </div>
      ))}
    </div>
  );
}

export type LedgerProps = {
  /** Names the list for assistive technology. */
  label: string;
  /** The title column, then one per cell. The mark has its own column before them. */
  columns: readonly LedgerColumn[];
  /** The mark column's width in pixels: 16 for marks, 22 for initials, 34 for day tiles. */
  markWidth?: number;
  /** The mark column's own head, such as a box that selects every row. */
  markHead?: ReactNode;
  /** The records are `Card`s and not `Row`s: there is no column head, and `className` lays them out. */
  cards?: boolean;
  /** From `useLedgerSelection`. Without it, a row's click opens its record. */
  selection?: LedgerSelection;
  /** The open record, a `Leaf`. Without it the list takes the whole width. */
  leaf?: ReactNode;
  /** Names the way from the open record to its list on a narrow page. */
  back?: ReactNode;
  /** An `Answer` above the column head. */
  answer?: ReactNode;
  /** The list's reads, from `sectionStatus(...)`. */
  status?: SectionStatus;
  /** Names the rows in state lines: "Loading {what}…". */
  what?: string;
  /** Set when some rows or fields could not be read; says which. */
  partial?: ReactNode;
  onRetry?: () => void;
  /** Reads more rows as the reader nears the end; leave it out once there are none. */
  onLoadMore?: () => void;
  /** One line under the list, level with the leaf's actions: what the page is part of. */
  foot?: ReactNode;
  className?: string;
  /** `Band`s, `Row`s, and `Empty`, in order. Arrays and fragments are fine. */
  children?: ReactNode;
};

/** Keeps the list's own width on it as a length, for the gutters and the leaf in ledger.css. */
function useLedgerWidth(root: RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const ledger = root.current;

    if (!ledger) return;
    const measure = () => ledger.style.setProperty("--ledger-width", `${ledger.clientWidth}px`);

    measure();

    if (typeof ResizeObserver === "undefined") return;
    const observer = new ResizeObserver(measure);

    observer.observe(ledger);

    return () => observer.disconnect();
  }, [root]);
}

/**
 * A list and its open record. Give it a height: it fills its container and
 * scrolls the list and the leaf apart. Only the rows in reach are mounted, so
 * pass every row the view has. Below 900px the leaf becomes a page over the
 * list, with Back.
 */
export function Ledger({
  label,
  markWidth = 16,
  markHead,
  cards = false,
  selection,
  leaf,
  back: backLabel = "Back to list",
  answer,
  what = "records",
  partial,
  onRetry,
  onLoadMore,
  foot,
  className,
  ...list
}: LedgerProps) {
  const root = useRef<HTMLDivElement>(null);
  const width = useLeafWidth();

  useLedgerWidth(root);
  const [grown, setGrown] = useState(ROWS_STEP);
  const selected = selection?.selected;
  // A long list renders behind the leaf, and gives way to the next key press.
  const columns = useDeferredValue(list.columns);
  const status = useDeferredValue(list.status);
  const children = useDeferredValue(list.children);
  const { total, selectedAt } = useMemo(() => measure(children, selected), [children, selected]);
  // A few past the open row, so J always finds the next one.
  const limit = Math.max(grown, selectedAt + 5);
  const rows = useMemo(() => head(children, limit), [children, limit]);
  const ready = !status || status.status === "ready";
  const showLeaf = leaf !== undefined && leaf !== null && leaf !== false && selected !== undefined;

  const grow = useCallback(() => setGrown(limit + ROWS_STEP), [limit]);
  // Rows render a beat behind what the page passes. Until they catch up, the height is the last
  // list's, and says nothing about whether this one has reached its end.
  const settled = ready && children === list.children && status === list.status;

  const { ref: sheet, onScroll } = useLoadOnScroll(
    limit < total ? grow : settled ? onLoadMore : undefined,
  );

  const { select, back } = useLedgerKeys(root, sheet, selection, showLeaf, grow);

  const selects = selection !== undefined;
  // A link can open a record that has no row here yet.
  const listed = selected !== undefined && selection?.ids.includes(selected) ? selected : undefined;
  const [store] = useState(() => createSelectedStore(listed));

  useLayoutEffect(() => store.set(listed), [store, listed]);

  const context = useMemo(
    () => ({ columns, selected: store, select: selects ? select : undefined, cards }),
    [columns, store, selects, select, cards],
  );

  // A record chosen from elsewhere, such as by the URL, may be far down the list. One chosen above
  // the rows, such as on a chart, leaves what the reader is looking at where it is.
  const reading = selection?.reading ?? false;
  const above = useRef(false);

  useLayoutEffect(() => {
    if (!reading || selected === undefined || !sheet.current?.clientHeight) return;

    if (above.current) {
      above.current = false;

      return;
    }

    rowOf(sheet.current, selected)?.scrollIntoView?.({ block: "nearest" });
  }, [reading, selected, sheet, ready]);

  // Paper has no scrolling, so every row is there to print.
  useEffect(() => {
    const all = () => flushSync(() => setGrown(Infinity));

    window.addEventListener("beforeprint", all);

    return () => window.removeEventListener("beforeprint", all);
  }, []);

  // A page that opens over the list takes focus, and so does the next record on it, so its text
  // is read out.
  const page = useRef<HTMLElement>(null);

  useEffect(() => {
    // Not from a field elsewhere, such as chat, when the list moves on by itself.
    if (document.activeElement?.closest("input, textarea, [contenteditable]")) return;

    if (reading && showLeaf && isNarrow(root.current)) page.current?.focus({ preventScroll: true });
  }, [reading, showLeaf, selected]);

  const style: CSSProperties & Record<`--${string}`, string> = {
    "--leaf-width": `${width}px`,
    "--columns": [`${markWidth}px`, ...columns.map(track)].join(" "),
    "--columns-narrow": [
      `${markWidth}px`,
      ...columns.filter((column) => column.narrow !== "hide").map(track),
    ].join(" "),
    "--mark": `${markWidth}px`,
    "--no-marks": markWidth === 0 ? "12px" : "0px",
  };

  return (
    <div
      ref={root}
      className={clsx("rz-ledger", className)}
      data-leaf={showLeaf || undefined}
      data-reading={(showLeaf && reading) || undefined}
      style={style}
      // Whatever a click opens, Back returns to the record that is open now.
      onClickCapture={selection?.flush}
    >
      <div
        className="rz-sheet"
        ref={sheet}
        onScroll={onScroll}
        onClickCapture={({ target }) => {
          above.current = target instanceof Element && !target.closest("[data-row]");
        }}
      >
        {answer}
        {partial && <PartialNotice onRetry={onRetry}>{partial}</PartialNotice>}
        <LedgerContext value={context}>
          {cards ? (
            <div role="group" aria-label={label} className="rz-cards">
              {ready && rows}
            </div>
          ) : (
            <div role="table" aria-label={label} aria-rowcount={ready ? total + 1 : undefined}>
              {columns.some((column) => column.label) && (
                <ColumnHead columns={columns} markHead={markHead} />
              )}
              {ready && rows}
            </div>
          )}
        </LedgerContext>
        {status?.status === "loading" && <LoadingRows what={what} />}
        {status?.status === "error" && (
          <div className="rz-empty rz-grid" role="alert">
            <div className="rz-empty-body">
              <p className="rz-empty-title">Could not load {what}</p>
              <p>
                {status.error.message}{" "}
                <button type="button" className="rz-text-button" onClick={status.retry}>
                  Retry
                </button>
              </p>
            </div>
          </div>
        )}
      </div>
      {foot && <div className="rz-sheet-foot">{foot}</div>}
      {showLeaf && (
        <section
          key={selected}
          ref={page}
          className="rz-leaf-pane"
          aria-label="Open record"
          tabIndex={-1}
        >
          <PanelResizeHandle
            label="Resize the open record"
            range={LEAF_RANGE}
            value={width}
            edge="start"
            cssVar="--leaf-width"
            target={root}
            onResize={setLeafWidth}
            onReset={() => setLeafWidth(LEAF_RANGE.initial)}
          />
          <button type="button" className="rz-leaf-back" onClick={back}>
            <svg viewBox="0 0 16 16" aria-hidden="true">
              <path d="M10 3.5 5.5 8l4.5 4.5" />
            </svg>
            {backLabel}
          </button>
          {leaf}
        </section>
      )}
    </div>
  );
}

/** Quiet bars where rows will be, so the list does not jump when they come. */
function LoadingRows({ what }: { what: string }) {
  return (
    <div className="rz-loading-rows">
      <p role="status" className="sr-only">
        Loading {what}…
      </p>
      {[62, 48, 71, 55, 66, 40, 58].map((width) => (
        <div key={width} aria-hidden="true" className="rz-grid">
          <i />
          <i style={{ inlineSize: `${width}%` }} />
        </div>
      ))}
    </div>
  );
}
