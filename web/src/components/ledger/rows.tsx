import { clsx } from "clsx";
import {
  Children,
  useContext,
  useSyncExternalStore,
  type CSSProperties,
  type MouseEvent,
  type ReactNode,
} from "react";

import { LedgerContext, type LedgerColumn } from "./context";

/**
 * How many empty cells follow the title. It runs on over them: `--span` counts
 * its columns, and `--span-narrow` leaves out the ones a narrow list hides.
 */
export function spanOf(columns: readonly LedgerColumn[], values: readonly ReactNode[]) {
  const rest = columns.slice(1);
  const filled = rest.findIndex((_, index) => values[index] != null && values[index] !== "");
  const free = filled < 0 ? rest.length : filled;
  const freeNarrow = rest.slice(0, free).filter((column) => column.narrow !== "hide").length;

  const span: CSSProperties & Record<`--${string}`, number> = {
    "--span": free + 1,
    "--span-narrow": freeNarrow + 1,
  };

  return { free, span };
}

/** One cell per column after the title, in order, from the first that is not empty. */
function layCells(columns: readonly LedgerColumn[], children: ReactNode) {
  const values: ReactNode[] = [];

  // forEach keeps the place of an empty child; toArray would drop it.
  Children.forEach(children, (child) => values.push(child));

  const { free, span } = spanOf(columns, values);

  const cells = columns.slice(free + 1).map((column, index) => (
    <div
      key={index}
      role="cell"
      className="rz-cell"
      data-align={column.align}
      data-narrow={column.narrow}
      data-last={(column.align === "end" && index === columns.length - free - 2) || undefined}
    >
      {values[free + index]}
    </div>
  ));

  return { span, cells };
}

const chevron = (open: boolean | undefined) => (
  <svg viewBox="0 0 16 16" aria-hidden="true" className="rz-chevron" data-open={open || undefined}>
    <path d="M6 3.5 10.5 8 6 12.5" />
  </svg>
);

/**
 * A heading in the list: a record, such as a spec over its stories, or a
 * stated threshold, such as "Quiet for a month". It sticks under the column
 * head while its rows pass. `children` are its cells after the title, such as
 * a subtotal. With `onToggle` it opens and closes; the caller leaves out the
 * rows of a closed band. A `mark` keeps the mark column, and the band's arrow
 * then follows its count.
 */
export function Band({
  id,
  title,
  count,
  note,
  mark,
  record = false,
  depth = 0,
  open,
  onToggle,
  className,
  children,
}: {
  /** Names the band in the DOM as `data-band`, for a caller that finds it there. */
  id?: string;
  title: ReactNode;
  count?: ReactNode;
  /** A few quiet words after the count. */
  note?: ReactNode;
  mark?: ReactNode;
  /** The band is a note, so its title wears the note face. */
  record?: boolean;
  /** 1 or more for a band inside another band. It is quieter, and scrolls with its rows. */
  depth?: number;
  open?: boolean;
  onToggle?: () => void;
  className?: string;
  children?: ReactNode;
}) {
  const { columns, cards } = useContext(LedgerContext);
  const { span, cells } = layCells(columns, children);

  const name = (
    <>
      <span className="rz-band-title">{title}</span>{" "}
      {count !== undefined && count !== null && <span className="rz-band-count">{count}</span>}
    </>
  );

  return (
    <div
      role={cards ? undefined : "row"}
      className={clsx("rz-band rz-grid", className)}
      data-band={id}
      data-record={record || undefined}
      data-depth={depth || undefined}
    >
      <div role={cards ? undefined : "cell"} className="rz-gutter-mark">
        {mark ?? (onToggle && chevron(open))}
      </div>
      <div role={cards ? undefined : "cell"} className="rz-band-main" style={span}>
        <h2>
          {onToggle ? (
            <button
              type="button"
              className="rz-band-toggle"
              aria-expanded={open}
              onClick={onToggle}
            >
              {name}
              {mark !== undefined && chevron(open)}
            </button>
          ) : (
            name
          )}
        </h2>
        {note && <span className="rz-band-note">{note}</span>}
      </div>
      {cells}
    </div>
  );
}

export type ItemTarget = {
  /** The record's id, the same one the selection uses. */
  id: string;
  /** Lets delegated handlers check which revision the deferred list displays. */
  "data-row-revision"?: string;
  /** Where the full record is, so the title is a real link. */
  href?: string;
  /** Opens the full record. In a list with a leaf, a plain click selects instead. */
  onOpen?: (options: { beside: boolean }) => void;
  /** Keys the caller handles on the title, in `aria-keyshortcuts` form, such as "Alt+ArrowUp". */
  shortcuts?: string;
  /** It leads to another page and is no record of this list, so a click always opens it. */
  away?: boolean;
};

/** What a row and a card share: whether the record is open, and what its title does. */
function useItem({ id, href, onOpen, shortcuts, away = false }: ItemTarget, title: ReactNode) {
  const { selected, ...list } = useContext(LedgerContext);
  const select = away ? undefined : list.select;

  // This row's id when it is open, undefined when no row is, and null when another one is.
  const open = useSyncExternalStore(selected.subscribe, () => {
    const at = selected.get();

    return at === undefined || at === id ? at : null;
  });

  const current = open === id;

  const onClick = (event: MouseEvent) => {
    const beside = event.metaKey || event.ctrlKey;

    // The browser has its own meaning for these on a link.
    if (event.shiftKey || event.altKey || (beside && !onOpen)) return;

    if (select && !beside) select(id);
    else if (onOpen) onOpen({ beside });
    else return;

    event.preventDefault();
  };

  const target = {
    className: "rz-row-title",
    tabIndex: select && open === null ? -1 : 0,
    onClick,
    "aria-current": current && select ? ("true" as const) : undefined,
    "aria-keyshortcuts": shortcuts,
    children: title,
  };

  return {
    open: (current && select !== undefined) || undefined,
    link: href === undefined ? <button type="button" {...target} /> : <a href={href} {...target} />,
  };
}

/**
 * One record as a card, for a `Ledger` with `cards`. Its title is the target,
 * stretched over the card, and a link or a control inside it keeps its own
 * click. `children` is the card's body, with the title where the caller puts it.
 */
export function Card({
  id,
  "data-row-revision": revision,
  href,
  onOpen,
  shortcuts,
  title,
  busy,
  draggable,
  className,
  children,
  "data-rhizome-cite": cite,
}: ItemTarget & {
  title: ReactNode;
  /** A change to the record is on its way. */
  busy?: boolean;
  /** The whole card can be picked up, for a list that handles the drop. */
  draggable?: boolean;
  className?: string;
  "data-rhizome-cite"?: string;
  /** Lays the card out around its title. */
  children: (title: ReactNode) => ReactNode;
}) {
  const { open, link } = useItem({ id, href, onOpen, shortcuts }, title);

  return (
    <article
      className={clsx("rz-card", className)}
      data-row={id}
      data-row-revision={revision}
      data-rhizome-cite={cite}
      data-selected={open}
      draggable={draggable || undefined}
      aria-busy={busy || undefined}
    >
      {children(link)}
    </article>
  );
}

export type RowProps = ItemTarget & {
  mark?: ReactNode;
  title: ReactNode;
  /** One supporting line under the title. Longer prose belongs in the leaf. */
  detail?: ReactNode;
  /** Let the title take two lines, for a sentence that names the record. */
  wrap?: boolean;
  /** A change to the record is on its way. */
  busy?: boolean;
  /** `RowAction`s, shown on hover and focus. The leaf's foot has the same ones with labels. */
  actions?: ReactNode;
  className?: string;
  /** What chat reads when someone attaches this row, from `citeTarget(...)`. */
  "data-rhizome-cite"?: string;
  /** The cells after the title, one child per column. */
  children?: ReactNode;
};

/**
 * One record in the list. Its title is a link or a button stretched over the
 * row, so the whole row is the target. A link or a button in another cell
 * keeps its own click.
 */
export function Row({
  id,
  "data-row-revision": revision,
  mark,
  title,
  detail,
  wrap = false,
  href,
  onOpen,
  shortcuts,
  away,
  busy,
  actions,
  className,
  children,
  "data-rhizome-cite": cite,
}: RowProps) {
  const { columns } = useContext(LedgerContext);
  const { span, cells } = layCells(columns, children);
  const { open, link } = useItem({ id, href, onOpen, shortcuts, away }, title);

  return (
    <div
      role="row"
      className={clsx("rz-row rz-grid", className)}
      data-row={id}
      data-row-revision={revision}
      data-rhizome-cite={cite}
      data-selected={open}
      aria-busy={busy || undefined}
      data-lines={detail || wrap ? "two" : undefined}
    >
      <div role="cell" className="rz-gutter-mark">
        {mark}
      </div>
      <div role="cell" className="rz-row-main" style={span} data-wrap={wrap || undefined}>
        {link}
        {detail && <div className="rz-row-detail">{detail}</div>}
      </div>
      {cells}
      {actions && (
        <div role="cell" className="rz-row-actions" data-before={columns.at(-1)?.align}>
          {actions}
        </div>
      )}
    </div>
  );
}

/** A cell with several names: the first, then how many more. All of them show on hover. */
export function Names({ names }: { names: readonly string[] }) {
  const [first, ...others] = names;

  if (first === undefined) return null;

  return (
    <span className="rz-names" title={names.join(", ")}>
      <span>{first}</span>
      {others.length > 0 && <span>+{others.length}</span>}
    </span>
  );
}

/** An action on a row: an icon with its name as a tooltip. */
export function RowAction({
  icon,
  label,
  onClick,
  disabled,
}: {
  icon: ReactNode;
  label: string;
  onClick: () => void;
  disabled?: boolean;
}) {
  return (
    <button
      type="button"
      className="rz-row-action"
      aria-label={label}
      title={label}
      disabled={disabled}
      onClick={onClick}
    >
      {icon}
    </button>
  );
}

/**
 * A value that needs a look: `risk` for a passed date or a failure, `warning`
 * for something quiet, stale, or unsaved. `label` says why, because colour
 * alone does not.
 */
export function Flag({
  tone,
  label,
  children,
}: {
  tone: "risk" | "warning";
  label: string;
  children: ReactNode;
}) {
  return (
    <span className="rz-flag" data-tone={tone} title={label}>
      {children}
      <span className="sr-only">, {label}</span>
    </span>
  );
}

/**
 * The page's answer in one sentence: the verdict in bold, then the fact that
 * qualifies it. Use it only when recorded data gives the verdict. `after` sits
 * under it, such as a strip of days, and `action` at the end of its line, such
 * as "Check again".
 */
export function Answer({
  verdict,
  mark,
  after,
  action,
  live = false,
  children,
}: {
  verdict: ReactNode;
  mark?: ReactNode;
  after?: ReactNode;
  action?: ReactNode;
  /** Reads the sentence out when it changes, for a verdict that follows work in progress. */
  live?: boolean;
  children?: ReactNode;
}) {
  return (
    <div className="rz-answer rz-grid">
      <div className="rz-gutter-mark">{mark}</div>
      <div className="rz-answer-body">
        <p role={live ? "status" : undefined}>
          <b>{verdict}</b> {children}
        </p>
        {after}
      </div>
      {action && <div className="rz-answer-action">{action}</div>}
    </div>
  );
}

/**
 * What a list says when it has no rows, in the column where titles sit. Say
 * what would appear here, and put recorded content after it, such as what
 * changed last, so the page is never blank.
 */
export function Empty({ title, children }: { title: ReactNode; children?: ReactNode }) {
  const { cards } = useContext(LedgerContext);

  return (
    <div role={cards ? undefined : "row"} className="rz-empty rz-grid">
      <div role={cards ? undefined : "cell"} className="rz-empty-body">
        <p className="rz-empty-title">{title}</p>
        {children && <div>{children}</div>}
      </div>
    </div>
  );
}
