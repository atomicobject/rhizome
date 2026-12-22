// Page primitives for custom views: the pieces the bundled views are built
// from, so a view written with the kit's defaults reads like the rest of
// Rhizome. Styling lives in components.css (rz-* classes), on theme tokens.
import { useId, type ReactNode } from "react";

import { Count } from "../src/components/ledger/section";
import { cn } from "./lib/utils";

export {
  Count,
  Section,
  SectionBody,
  sectionStatus,
  type SectionStatus,
} from "../src/components/ledger/section";

/**
 * The facts strip under a page's title: an optional note on the left and
 * short facts on the right, such as `<Fact value={12}>records</Fact>`.
 */
export function Facts({
  note,
  children,
  className,
}: {
  note?: ReactNode;
  children?: ReactNode;
  className?: string;
}) {
  return (
    <div className={cn("rz-facts", className)}>
      {note && <span className="rz-facts-note">{note}</span>}
      <span className="rz-facts-list">{children}</span>
    </div>
  );
}

/** One fact: a bold value and what it counts. `tone` marks risk or a clean result. */
export function Fact({
  value,
  tone,
  children,
}: {
  value?: ReactNode;
  tone?: "risk" | "ok";
  children?: ReactNode;
}) {
  return (
    <span className="rz-fact" data-tone={tone}>
      {tone === "ok" && <span aria-hidden="true">✓ </span>}
      {value !== undefined && <b>{value}</b>} {children}
    </span>
  );
}

/** An empty value: a dash on screen, "None" to assistive technology. */
export function Dash() {
  return (
    <span className="rz-dash">
      <span aria-hidden="true">—</span>
      <span className="sr-only">None</span>
    </span>
  );
}

/** "Show N more" while the rest is hidden, "Show fewer" once revealed in place; nothing when
 * nothing is hidden. */
export function MoreToggle({
  hidden,
  open,
  onToggle,
}: {
  hidden: number;
  open: boolean;
  onToggle: () => void;
}) {
  if (!open && hidden <= 0) return null;

  return (
    <button
      type="button"
      className="rz-text-button rz-more"
      aria-expanded={open}
      onClick={onToggle}
    >
      {open ? "Show fewer" : `Show ${hidden} more`}
    </button>
  );
}

/**
 * The one disclosure chevron: a 16px right-pointing chevron that turns down
 * when `open`. Put it inside a control with an accessible name; on its own as
 * a button, use `rz-disclosure` for the 24px hit target.
 */
export function DisclosureIcon({ open, className }: { open: boolean; className?: string }) {
  return (
    <svg
      className={cn("rz-disclosure-icon", className)}
      data-open={open || undefined}
      viewBox="0 0 16 16"
      aria-hidden="true"
    >
      <path
        d="M6 3.5 10.5 8 6 12.5"
        fill="none"
        stroke="currentColor"
        strokeWidth="1.5"
        strokeLinecap="round"
        strokeLinejoin="round"
      />
    </svg>
  );
}

export type SegmentedOption<T extends string> = {
  value: T;
  label: ReactNode;
  /** A mono count after the label. */
  count?: ReactNode;
  /** Extra text for assistive technology only, such as "(default)". */
  description?: string;
};

/**
 * One mode switch: a bordered row of segments where the chosen one fills with
 * ink. Native radios underneath, so arrow keys move the choice.
 */
export function Segmented<T extends string>({
  label,
  value,
  options,
  onChange,
  showLabel = false,
  className,
}: {
  /** Names the choice for assistive technology; shown before the control with `showLabel`. */
  label: string;
  value: T;
  options: readonly SegmentedOption<T>[];
  onChange: (value: T) => void;
  showLabel?: boolean;
  className?: string;
}) {
  const id = useId();

  return (
    <span className={cn("rz-segmented-wrap", className)}>
      {showLabel && (
        <span id={`${id}-label`} className="rz-label">
          {label}
        </span>
      )}
      <span
        className="rz-segmented"
        role="radiogroup"
        aria-label={showLabel ? undefined : label}
        aria-labelledby={showLabel ? `${id}-label` : undefined}
      >
        {options.map((option) => (
          <label key={option.value} className="rz-segment">
            <input
              type="radio"
              className="sr-only"
              name={id}
              value={option.value}
              checked={option.value === value}
              onChange={() => onChange(option.value)}
            />
            {option.label}
            {option.count !== undefined && (
              <>
                {" "}
                <Count>{option.count}</Count>
              </>
            )}
            {option.description && (
              <>
                {" "}
                <span className="sr-only">{option.description}</span>
              </>
            )}
          </label>
        ))}
      </span>
    </span>
  );
}

export type BarListItem = {
  /** Stable key; defaults to the item's position. */
  key?: string;
  label: ReactNode;
  value: number;
  /** Shown instead of the value, such as "34.75 h · 21%". */
  display?: ReactNode;
  /** 1–8 picks `--series-N`; "link" picks the connection teal. Defaults to 1. */
  series?: number | "link";
  /** Makes the label a button, such as opening a note. */
  onOpen?: () => void;
};

/**
 * Proportional bars as an HTML list: label, bar, and value per row. Bars
 * scale to the largest value, or to `max` when given. Use instead of a chart
 * when the reader compares a handful of named amounts.
 */
export function BarList({
  items,
  max,
  label,
  className,
}: {
  items: readonly BarListItem[];
  max?: number;
  /** Names the list for assistive technology. */
  label: string;
  className?: string;
}) {
  const top = max ?? Math.max(0, ...items.map((item) => item.value));

  return (
    <ul className={cn("rz-bars", className)} aria-label={label}>
      {items.map((item, index) => {
        const width = top > 0 ? Math.max(0, Math.min(1, item.value / top)) : 0;
        const series = item.series === "link" ? "link" : String(item.series ?? 1);

        return (
          <li key={item.key ?? index}>
            <span className="rz-bars-label">
              {item.onOpen ? (
                <button type="button" className="rz-text-button" onClick={item.onOpen}>
                  {item.label}
                </button>
              ) : (
                item.label
              )}
            </span>
            <span className="rz-bars-track" aria-hidden="true">
              <i data-series={series} style={{ inlineSize: `${(width * 100).toFixed(2)}%` }} />
            </span>
            <Count>{item.display ?? item.value}</Count>
          </li>
        );
      })}
    </ul>
  );
}
