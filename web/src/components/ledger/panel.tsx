// The small panel under the navigation: what is in hand, and what the open
// record connects to. The rail draws the card, its title, and its grip.
import { useId, type ComponentProps, type MouseEvent, type ReactNode } from "react";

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

/** A list that starts closed, for browsing. Its children are a `ul` of rows, or more groups. */
export function PanelGroup({
  title,
  count,
  children,
}: {
  title: ReactNode;
  count?: ReactNode;
  children: ReactNode;
}) {
  return (
    <details className="rz-panel-group">
      <summary>
        <svg viewBox="0 0 16 16" aria-hidden="true">
          <path d="M6 4l4 4-4 4" />
        </svg>
        <span>{title}</span>
        {count !== undefined && count !== null && <span className="rz-panel-note">{count}</span>}
      </summary>
      {children}
    </details>
  );
}

/** A plain line: an empty state, a read under way, or, with `tone="risk"`, one that failed. */
export function PanelMessage({
  tone,
  title,
  onRetry,
  children,
}: {
  tone?: "risk";
  title?: string;
  onRetry?: () => void;
  children: ReactNode;
}) {
  return (
    <p
      className="rz-panel-message"
      data-tone={tone}
      role={tone === "risk" ? "alert" : undefined}
      title={title}
    >
      {children}
      {onRetry && (
        <>
          {" "}
          <button type="button" className="rz-text-button" onClick={onRetry}>
            Retry
          </button>
        </>
      )}
    </p>
  );
}

/** The panel's search field, which stays in sight as the panel scrolls. Enter calls `onSubmit`. */
export function PanelFind({
  label,
  onSubmit,
  ...input
}: Omit<ComponentProps<"input">, "onSubmit"> & { label: string; onSubmit: () => void }) {
  return (
    <form
      className="rz-panel-find"
      role="search"
      aria-label={label}
      onSubmit={(event) => {
        event.preventDefault();
        onSubmit();
      }}
    >
      <input type="search" aria-label={label} placeholder={label} {...input} />
    </form>
  );
}

export type PanelRowProps = {
  /** A mark before the name. Pass null to keep its column in a list where other rows have one. */
  mark?: ReactNode;
  /** A short value at the end, such as a date or a pull request number. */
  note?: ReactNode;
  /** A second line, for the few rows that need one. */
  detail?: ReactNode;
  tone?: "risk" | "warning";
  href?: string;
  onOpen?: (options: { beside: boolean }) => void;
  title?: string;
  /** The row's accessible name, when its words alone do not say enough. */
  label?: string;
  children: ReactNode;
};

/** One record in a panel, on one line. No row is highlighted: the sidebar has one highlight, its own. */
export function PanelRow({
  mark,
  note,
  detail,
  tone,
  href,
  onOpen,
  title,
  label,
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
    "aria-label": label,
    onClick: open,
    children: (
      <>
        {mark !== undefined && <span className="rz-panel-mark">{mark}</span>}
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
