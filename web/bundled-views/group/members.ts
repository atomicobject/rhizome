// What the Overview says about one type, one folder, and the types that hold no
// notes of their own (SPEC-0117). Pure.
//
// - stageText(stats): the two lifecycle values that say most of a type in a row.
// - lifecycleSegments(stats, values): every value it holds, in lifecycle order.
// - missingFields(stats): profile fields some notes leave empty.
// - linkedNotes(type, figures, summaries): notes linked with another type.
// - folderLines(rows), embeddedTypes(summaries): the table's other rows.
// - pluralLabelOf(name, label), wordsOf(name): plain names for unlabelled types.
import { orderedEnumValues, type EnumValueDoc } from "@rhizome/kit";

import { fieldLabel } from "./model.ts";
import type { FolderRow, MemberStats, TypeFigures, TypeSummary } from "./aggregate.ts";

const fmt = (count: number) => count.toLocaleString("en-US");

/** Lifecycle values some notes hold, most notes first. */
const stageCounts = (stats: MemberStats | null) =>
  (stats?.lifecycle?.values ?? [])
    .filter((value) => value.count > 0)
    .sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));

/** "112 complete, 2 active": how far a type's notes are, and how many values that leaves out. */
export function stageText(stats: MemberStats | null) {
  const counts = stageCounts(stats);

  return {
    text: counts
      .slice(0, 2)
      .map((value) => `${fmt(value.count)} ${fieldLabel(value.name).toLowerCase()}`)
      .join(", "),
    more: Math.max(0, counts.length - 2),
  };
}

/** The lifecycle values some notes hold, in lifecycle order, then any `values` leaves out. */
export function lifecycleSegments(stats: MemberStats, values: readonly EnumValueDoc[]) {
  const counts = stageCounts(stats);
  const known = orderedEnumValues(values);

  return [
    ...known.flatMap((value) => counts.find((entry) => entry.name === value.name) ?? []),
    ...counts.filter((value) => !known.some((entry) => entry.name === value.name)),
  ];
}

/** The profile's fields that some notes leave empty, the most often empty first. */
export const missingFields = (stats: MemberStats) =>
  stats.gaps
    .filter((gap) => gap.empty > 0)
    .sort((a, b) => b.empty - a.empty)
    .map((gap) => ({ label: fieldLabel(gap.field), empty: gap.empty }));

/** Notes of a type that link with a note of another note type, or with one that has no type. */
export function linkedNotes(
  stats: TypeFigures,
  summaries: ReadonlyMap<string, TypeSummary>,
): number {
  const isOther = (type: string) => type !== stats.name && !summaries.get(type)?.embedded;

  return stats.targetSets.reduce(
    (sum, set) => sum + (set.types.some(isOther) ? set.records : 0),
    0,
  );
}

export type NamedCount = { type: string; count: number };

const byMost = (a: NamedCount, b: NamedCount) => b.count - a.count || a.type.localeCompare(b.type);

const listed = (counts: ReadonlyMap<string, number>, keep: (type: string) => boolean) =>
  [...counts]
    .flatMap(([type, count]) => (count > 0 && keep(type) ? [{ type, count }] : []))
    .sort(byMost);

export type FolderLine = {
  /** Empty for the vault's top folder. */
  folder: string;
  untyped: number;
  total: number;
  /** The types the folder's other notes have, most notes first. */
  typed: readonly NamedCount[];
  /** The note types its untyped notes link with, most links first. */
  linksTo: readonly NamedCount[];
};

/** Top-level folders with untyped notes, most untyped first. */
export function folderLines(
  rows: readonly FolderRow[],
  summaries: ReadonlyMap<string, TypeSummary>,
): FolderLine[] {
  const isNote = (type: string) => summaries.get(type)?.embedded !== true;

  return rows
    .flatMap(({ folder, untyped, total, typed, untypedLinksTo }) =>
      untyped > 0
        ? [
            {
              folder,
              untyped,
              total,
              typed: listed(typed, isNote),
              linksTo: listed(untypedLinksTo, (type) => summaries.has(type) && isNote(type)),
            },
          ]
        : [],
    )
    .sort((a, b) => b.untyped - a.untyped || a.folder.localeCompare(b.folder));
}

/** Types whose records are written inside other notes, most records first. */
export const embeddedTypes = (summaries: ReadonlyMap<string, TypeSummary>) =>
  [...summaries.values()]
    .filter((summary) => summary.embedded && summary.count > 0)
    .sort((a, b) => b.count - a.count || a.name.localeCompare(b.name));

/** An identifier in plain words: `UserStory` reads "User story". */
export const wordsOf = fieldLabel;

/**
 * A type's plural label for running text. A type with no authored label comes
 * back labelled with its identifier, so `AcceptanceCriterion` reads
 * "Acceptance criteria".
 * ponytail: a few English plural rules, not a full inflector; an authored @display label wins.
 */
export function pluralLabelOf(name: string, pluralLabel: string | undefined) {
  if (pluralLabel && pluralLabel !== name) return pluralLabel;

  const words = fieldLabel(name);

  if (/(criteri|phenomen)on$/i.test(words)) return words.replace(/on$/i, "a");

  if (/[^aeiou]y$/i.test(words)) return words.replace(/y$/i, "ies");

  if (/(s|x|z|ch|sh)$/i.test(words)) return `${words}es`;

  return `${words}s`;
}
