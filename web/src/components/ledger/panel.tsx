// The small panel under the navigation: what is in hand, and what the open
// record connects to. The rail draws the card, its title, and its grip.
import { useId, type MouseEvent, type ReactNode } from "react";

/** A panel's body: `PanelSection`s, then one `PanelFooter`. */
export function Panel({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="rz-panel" role="region" aria-label={label}>
      {children}
    </div>
  );
}

/** A titled group of rows. Leave the section out when the open page already shows it. */
export function PanelSection({
  title,
  count,
  children,
}: {
  title: ReactNode;
  count?: ReactNode;
  children: ReactNode;
}) {
  const id = useId();

  return (
    <section className="rz-panel-section" aria-labelledby={id}>
      <h2>
        <span id={id}>{title}</span>
        {count !== undefined && count !== null && <span>{count}</span>}
      </h2>
      <ul>{children}</ul>
    </section>
  );
}

export type PanelRowProps = {
  mark?: ReactNode;
  /** A short value at the end, such as a date or a pull request number. */
  note?: ReactNode;
  /** A second line, for the few rows that need one. */
  detail?: ReactNode;
  tone?: "risk" | "warning";
  /** The row is the record on the page. */
  current?: boolean;
  href?: string;
  onOpen?: (options: { beside: boolean }) => void;
  title?: string;
  children: ReactNode;
};

/** One record in a panel, on one line. */
export function PanelRow({
  mark,
  note,
  detail,
  tone,
  current,
  href,
  onOpen,
  title,
  children,
}: PanelRowProps) {
  const open = (event: MouseEvent) => {
    if (!onOpen || event.shiftKey || event.altKey) return;
    event.preventDefault();
    onOpen({ beside: event.metaKey || event.ctrlKey });
  };

  const shared = {
    className: "rz-panel-row",
    title,
    onClick: open,
    "aria-current": current ? ("true" as const) : undefined,
    children: (
      <>
        <span className="rz-panel-mark">{mark}</span>
        <span className="rz-panel-text">
          <span>{children}</span> {detail && <span className="rz-panel-detail">{detail}</span>}
        </span>{" "}
        {note && (
          <span className="rz-panel-note" data-tone={tone}>
            {note}
          </span>
        )}
      </>
    ),
  };

  return (
    <li>
      {href === undefined ? <button type="button" {...shared} /> : <a href={href} {...shared} />}
    </li>
  );
}

/** One line at the foot of a panel, for upkeep: "149 stories to settle". */
export function PanelFooter({ children }: { children: ReactNode }) {
  return <div className="rz-panel-footer">{children}</div>;
}
