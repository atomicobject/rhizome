// The Ledger's marks. Shape names the kind of record; fill says whose move it
// is. Generic pages use the schema's status marks instead, because "yours"
// exists only where the data records it.
import { clsx } from "clsx";
import type { ReactNode } from "react";

/**
 * What the record is, which picks the outline: a disc for an outcome, a box
 * for a commitment, a diamond for a decision or a question, a square for a
 * project or another parent, and a dot for a record's type, in its type colour.
 */
export type MarkKind = "outcome" | "commitment" | "decision" | "project" | "type";

/**
 * - `solid`: ready for you
 * - `half`: you and someone else
 * - `ring`: nothing ready for you
 * - `dashed`: held, or gone quiet
 * - `done`: finished
 */
export type MarkFill = "solid" | "half" | "ring" | "dashed" | "done";

const outlines: Record<MarkKind, ReactNode> = {
  outcome: <circle cx="7" cy="7" r="4.75" />,
  commitment: <rect x="1.25" y="1.25" width="11.5" height="11.5" rx="3" />,
  decision: <rect x="3" y="3" width="8" height="8" rx="1.4" transform="rotate(45 7 7)" />,
  project: <rect x="2.25" y="2.25" width="9.5" height="9.5" rx="2.5" />,
  type: <circle cx="7" cy="7" r="3.75" />,
};

/** The drawing alone, 14px, without a name. The host's status marks share it. */
export function MarkGlyph({
  kind = "outcome",
  fill,
  color,
  disc = false,
}: {
  kind?: MarkKind;
  fill: MarkFill;
  color: string;
  /** Cuts the check of a `done` mark out of a filled one. */
  disc?: boolean;
}) {
  const outline = outlines[kind];
  const done = fill === "done";
  // A finished record is a bare check, so a list of them stays quiet. A
  // commitment keeps its box.
  const boxed = done && (disc || kind === "commitment");

  return (
    <svg
      viewBox="0 0 14 14"
      width="14"
      height="14"
      aria-hidden="true"
      fill={fill === "solid" || (done && disc) ? "currentColor" : "none"}
      stroke="currentColor"
      strokeWidth="1.5"
      style={{ color, flexShrink: 0 }}
    >
      {(!done || boxed) && (
        <g strokeDasharray={fill === "dashed" ? "2.2 2" : undefined}>{outline}</g>
      )}
      {fill === "half" && (
        // The nested viewport clips the filled copy to the left half.
        <svg width="7" height="14" viewBox="0 0 7 14" fill="currentColor">
          {outline}
        </svg>
      )}
      {done && (
        <path
          d={boxed ? "M4.6 7.2 6.3 8.9 9.5 5.4" : "M3 7.4l2.7 2.7 5.4-6"}
          fill="none"
          stroke={disc ? "var(--leaf)" : undefined}
          strokeLinecap="round"
          strokeLinejoin="round"
        />
      )}
    </svg>
  );
}

/**
 * One mark, 14px. `label` says what it means: it is the mark's accessible name
 * and tooltip, or the text beside it with `showLabel`. `color` is a token such
 * as `var(--type-3)`; without one, yours is ink and the rest is quiet. A
 * coloured `done` is a filled mark with a check, as for "All clear".
 */
export function Mark({
  kind,
  fill = "solid",
  color,
  label,
  showLabel = false,
  className,
}: {
  kind?: MarkKind;
  fill?: MarkFill;
  color?: string;
  label: string;
  showLabel?: boolean;
  className?: string;
}) {
  const yours = fill === "solid" || fill === "half";

  return (
    <span className={clsx("rz-mark", className)} title={showLabel ? undefined : label}>
      <MarkGlyph
        kind={kind}
        fill={fill}
        color={color ?? (yours ? "var(--text)" : "var(--text-faint)")}
        disc={color !== undefined}
      />
      <span className={showLabel ? "rz-mark-label" : "sr-only"}>{label}</span>
    </span>
  );
}

const isWordStart = /^[\p{L}\p{N}]/u;

/** First and last initials: "Ada Lovelace" is AL, "Ada" is A. */
export function initialsOf(name: string) {
  const words = name.split(/\s+/).filter((word) => isWordStart.test(word));
  const first = words.at(0);

  if (!first) return "?";

  const last = words.length > 1 ? words[words.length - 1] : "";

  // By code point, so a letter outside the basic plane stays whole.
  return [first, last]
    .map((word) => [...word].slice(0, 1).join(""))
    .join("")
    .toUpperCase();
}

/**
 * A person as initials in a disc, or an organization as a rounded chip.
 * `you` fills it with ink. The name is the accessible name, and the text
 * beside it with `showName`.
 */
export function Initials({
  name,
  you = false,
  organization = false,
  showName = false,
  className,
}: {
  name: string;
  you?: boolean;
  organization?: boolean;
  showName?: boolean;
  className?: string;
}) {
  return (
    <span className={clsx("rz-person", className)} title={showName ? undefined : name}>
      <span
        aria-hidden="true"
        className="rz-initials"
        data-you={you || undefined}
        data-organization={organization || undefined}
      >
        {initialsOf(name)}
      </span>
      <span className={showName ? "rz-person-name" : "sr-only"}>{name}</span>
    </span>
  );
}

const dayFormat = new Intl.DateTimeFormat(undefined, {
  day: "numeric",
  month: "short",
  weekday: "long",
  year: "numeric",
  timeZone: "UTC",
});

/** A calendar date as a tile: the day over its month. `date` is an ISO date, `2026-12-21`. */
export function DayTile({ date, className }: { date: string; className?: string }) {
  const time = Date.parse(`${date.slice(0, 10)}T00:00:00Z`);

  if (Number.isNaN(time)) return <span className={className}>{date}</span>;

  const parts = new Map(dayFormat.formatToParts(time).map(({ type, value }) => [type, value]));

  return (
    <time className={clsx("rz-day", className)} dateTime={date} title={dayFormat.format(time)}>
      <b>{parts.get("day")}</b>
      <span>{parts.get("month")}</span>
    </time>
  );
}
