/**
 * The table's column policy (SPEC-0126 US4): the title column keeps a minimum
 * and takes all remaining width. Every other column is as wide as what it
 * holds, between its own heading and its kind's limit, and never shares the
 * slack. When the list cannot fit every column, relation columns leave first,
 * then IDs, then dates, then the last ones; the open record shows them all.
 */

export type ColumnKind =
  | "title"
  | "id"
  | "enum"
  | "date"
  | "deadline"
  | "age"
  | "number"
  | "flag"
  | "boolean"
  | "relation"
  | "person";

type Limits = { min: number; max: number };

/** What a column may shrink and grow to. Its heading can still make it wider. */
export const COLUMN_LIMITS: Record<Exclude<ColumnKind, "title">, Limits> = {
  id: { min: 64, max: 184 },
  enum: { min: 72, max: 200 },
  date: { min: 84, max: 104 },
  deadline: { min: 84, max: 104 },
  age: { min: 44, max: 64 },
  number: { min: 40, max: 96 },
  flag: { min: 40, max: 72 },
  boolean: { min: 40, max: 72 },
  relation: { min: 120, max: 240 },
  // One person's name, such as an assignee.
  person: { min: 96, max: 176 },
};

export const TITLE_MIN = 280;

/** The gap between two columns, and the mark column with its own gap. */
export const COLUMN_GAP = 12;

const MARK_WIDTH = 16 + COLUMN_GAP;

/** Under this width a row stacks: one column under the title, and the last beside it. */
const STACKED = 620;

/** Inter at 13px, a little generous so a value is never cut by a pixel or two. */
const CHARACTER = 7;

/** The mono face that IDs wear. */
const MONO_CHARACTER = 7.9;

/** Dates have even figures, and one that has passed is set heavier. */
const DATE_CHARACTER = 7.9;

/** A heading's letters are medium weight, and it is never cut. */
const HEADING_CHARACTER = 7.8;

/** Room for the arrow a sorted heading shows, and the gap before it. */
const SORT_ARROW = 20;

/** A status mark and the gap after it. */
const STATUS_MARK = 21;

/** Kinds that leave a narrow table, first to last. */
const OVERFLOW_ORDER: ColumnKind[] = ["relation", "id", "date", "age"];
// People and due dates are what a task list is for, so they leave it last.

/** Kinds whose values read down their right edge. */
export const alignsEnd = (kind: ColumnKind) =>
  kind === "date" || kind === "deadline" || kind === "age" || kind === "number";

/** A column's kind, read from the cell classes `columnClassName` assigns. */
export function columnKind(className: string, isTitle: boolean): ColumnKind {
  if (isTitle) return "title";

  const has = (name: string) => new RegExp(`configured-view__cell--${name}\\b`).test(className);

  if (has("flag")) return "flag";

  if (has("numeric")) return "number";

  if (has("identifier")) return "id";

  if (has("age")) return "age";

  if (has("deadline")) return "deadline";

  if (has("date")) return "date";

  if (has("boolean")) return "boolean";

  if (has("person")) return "person";

  // A source note reads as a link to it, like a relation.
  if (has("relation") || has("source")) return "relation";

  return "enum";
}

/**
 * How wide a column needs to be: its heading always fits, and so do nearly all
 * its values. `lengths` are the values' lengths in characters, blanks left out.
 */
export function contentWidth(
  kind: Exclude<ColumnKind, "title">,
  heading: string,
  lengths: readonly number[],
) {
  const { min, max } = COLUMN_LIMITS[kind];

  return Math.ceil(
    Math.max(
      heading.length * HEADING_CHARACTER + SORT_ARROW,
      Math.min(max, Math.max(min, contentRoom(kind, lengths))),
    ),
  );
}

/** Prose in a column, such as a summary: no fixed width suits it, so it shares the title's slack. */
export const holdsProse = (kind: ColumnKind, lengths: readonly number[]) =>
  kind === "enum" && contentRoom(kind, lengths) > COLUMN_LIMITS.enum.max;

/**
 * The room nearly all the values fit in. In a long list one long value should
 * not widen the column for the rest; a short list shows every value whole.
 */
function contentRoom(kind: ColumnKind, lengths: readonly number[]) {
  const sorted = [...lengths].sort((left, right) => left - right);
  const typical = sorted[Math.ceil((sorted.length - 1) * 0.9)] ?? 0;

  const character =
    kind === "id"
      ? MONO_CHARACTER
      : kind === "date" || kind === "deadline"
        ? DATE_CHARACTER
        : CHARACTER;

  return typical * character + (kind === "enum" ? STATUS_MARK : 0);
}

export type PolicyColumn = {
  field: string;
  kind: ColumnKind;
  /** From `contentWidth`, or the width the reader dragged it to. */
  width: number;
  /** Holds prose, so `width` is only its least. */
  prose?: boolean;
};

export type ColumnAllocation = {
  /** Fields that stay in the table, in table order. */
  shown: string[];
  /** Fields that only the open record shows, in table order. */
  moved: string[];
};

/**
 * Chooses the columns that fit in `available` pixels beside a title at its
 * minimum. An unmeasured list (`Infinity`) keeps every column.
 */
export function allocateColumns(
  columns: readonly PolicyColumn[],
  available: number,
): ColumnAllocation {
  let shown = [...columns];

  const leave = (index: number) => {
    shown = shown.filter((_, other) => other !== index);
  };

  if (available < STACKED) {
    const rest = columns.filter((column) => column.kind !== "title");

    // The date or count that says most about the record: a deadline before when it changed.
    const end =
      rest.find(({ kind }) => kind === "deadline") ??
      rest.filter(({ kind }) => alignsEnd(kind)).at(-1) ??
      rest.at(-1);

    // A second date or count under the title would only push the next record away.
    const others = rest.filter((column) => column !== end && !alignsEnd(column.kind));

    const line =
      others.find(({ kind }) => !OVERFLOW_ORDER.includes(kind)) ??
      others.find(({ kind }) => kind !== "id") ??
      others[0];

    shown = [...columns.filter(({ kind }) => kind === "title"), line, end].filter(
      (column) => column !== undefined,
    );
  } else {
    const total = () =>
      shown.reduce(
        (sum, column) => sum + COLUMN_GAP + (column.kind === "title" ? TITLE_MIN : column.width),
        MARK_WIDTH - COLUMN_GAP,
      );

    for (const kind of OVERFLOW_ORDER) {
      while (total() > available) {
        const index = shown.map((column) => column.kind).lastIndexOf(kind);

        if (index < 0) break;
        leave(index);
      }
    }

    while (total() > available) {
      const index = shown.map((column) => column.kind !== "title").lastIndexOf(true);

      if (index < 0) break;
      leave(index);
    }
  }

  const kept = new Set(shown.map((column) => column.field));

  return {
    shown: shown.map((column) => column.field),
    moved: columns.flatMap((column) => (kept.has(column.field) ? [] : [column.field])),
  };
}
