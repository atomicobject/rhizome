import { Fragment, type ReactNode, useId, useState } from "react";
import { useTypeAccentColor } from "../../lib/typeAccent";
import { DisclosureChevron } from "../DisclosureChevron";
import { NoteLinkPreview, useNotePreviewTrigger } from "../notePreview/NoteLinkPreview";

export type InfoRow = {
  target: string;
  label: string;
  title: string;
  /** Its type's name, or "" for an untyped note. */
  type: string;
  /** Its type and the field that links it, or the folder of an untyped note. */
  detail: string;
  current?: boolean;
  openable: boolean;
};

export type OpenFn = (path: string, target?: "current" | "stack" | "beside") => void;

function InfoLink({ row, from, onOpen }: { row: InfoRow; from: string; onOpen: OpenFn }) {
  const previewTrigger = useNotePreviewTrigger<HTMLButtonElement>({
    target: row.target,
    from,
    placement: "left",
    placementBoundary: (trigger) => trigger.closest(".note-info")?.getBoundingClientRect() ?? null,
    open: (path, mode) => onOpen(path, mode),
  });

  return (
    <>
      <button
        {...previewTrigger.triggerProps}
        type="button"
        className="note-info__title"
        title={row.title || row.target}
        aria-current={row.current ? "page" : undefined}
        onClick={(event) => {
          previewTrigger.close();
          onOpen(row.target, event.metaKey || event.ctrlKey ? "beside" : "stack");
        }}
      >
        {row.label}
      </button>
      {previewTrigger.preview}
    </>
  );
}

/** Links in a line, for a few that are a fact about a record. */
export function InfoLinks({
  rows,
  from,
  onOpen,
}: {
  rows: Array<Pick<InfoRow, "target" | "label">>;
  from: string;
  onOpen: OpenFn;
}) {
  return (
    <span className="widget-text">
      {rows.map(({ target, label }, index) => (
        <Fragment key={target}>
          {index > 0 && ", "}
          <NoteLinkPreview target={target} from={from} open={onOpen}>
            {label}
          </NoteLinkPreview>
        </Fragment>
      ))}
    </span>
  );
}

function InfoItem({
  row,
  detail,
  from,
  onOpen,
}: {
  row: InfoRow;
  detail: string;
  from: string;
  onOpen: OpenFn;
}) {
  const color = useTypeAccentColor(row.type);

  return (
    <li className="note-info__row">
      <i aria-hidden="true" data-untyped={!row.type || undefined} style={{ background: color }} />
      <div>
        {row.openable ? (
          <InfoLink row={row} from={from} onOpen={onOpen} />
        ) : (
          <span className="note-info__title" title={row.title}>
            {row.label}
          </span>
        )}
        {detail && <span className="note-info__detail">{detail}</span>}
      </div>
    </li>
  );
}

/** A titled group in the Info pane. With `open` it folds. */
export function InfoBand({
  title,
  count,
  open,
  children,
}: {
  title: string;
  count?: number;
  open?: boolean;
  children: ReactNode;
}) {
  const id = useId();

  const heading = (
    <h3 id={id}>
      {title}
      {count !== undefined && <span className="note-info__count">{count}</span>}
    </h3>
  );

  return open === undefined ? (
    <section className="note-info__band" aria-labelledby={id}>
      {heading}
      {children}
    </section>
  ) : (
    <details className="note-info__band" open={open}>
      <summary>
        {heading}
        <DisclosureChevron />
      </summary>
      {children}
    </details>
  );
}

const ROW_LIMIT = 8;

/** From this many rows in a run that say the same, one line over them says it. */
const RUN = 3;

/** How many rows in a run have the detail of the one at `index`, or 0 when it is not the first. */
function runAt(rows: InfoRow[], index: number): number {
  const { detail } = rows[index];

  if (!detail || rows[index - 1]?.detail === detail) return 0;
  const end = rows.findIndex((row, at) => at > index && row.detail !== detail);

  return (end < 0 ? rows.length : end) - index;
}

export function InfoRows({
  rows,
  from,
  onOpen,
}: {
  rows: InfoRow[];
  from: string;
  onOpen: OpenFn;
}) {
  const [expanded, setExpanded] = useState(false);
  // Show everything when only one row would hide behind the button.
  const limit = rows.length <= ROW_LIMIT + 1 ? rows.length : ROW_LIMIT;
  let hung = "";

  return (
    <>
      <ul>
        {(expanded ? rows : rows.slice(0, limit)).map((row, index) => {
          const run = runAt(rows, index);

          if (run) hung = run >= RUN ? row.detail : "";

          return (
            <Fragment key={`${row.target}:${index}`}>
              {run >= RUN && (
                <li className="note-info__run">
                  {row.detail} {run < rows.length && <span>{run}</span>}
                </li>
              )}
              <InfoItem
                row={row}
                detail={row.detail === hung ? "" : row.detail}
                from={from}
                onOpen={onOpen}
              />
            </Fragment>
          );
        })}
      </ul>
      {rows.length > limit && (
        <button
          type="button"
          className="note-info__more"
          aria-expanded={expanded}
          onClick={() => setExpanded(!expanded)}
        >
          {expanded ? "Show fewer" : `${rows.length - limit} more`}
        </button>
      )}
    </>
  );
}
