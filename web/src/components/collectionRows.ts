import type { ViewTableRow } from "../api/types";
import type { ConfiguredTableGroup } from "./ConfiguredViewTableModel";

/** One row as a list shows it. A record grouped by a list field has one under each of its groups. */
export type CollectionEntry = {
  /** The row's name in the DOM, in the selection, and on the URL. */
  id: string;
  row: ViewTableRow;
  groupId: string;
};

/**
 * What the URL calls a record: its note, and its place in the note when it is
 * part of one. A record's own edits never change it, unlike its content hash.
 */
export function recordId(row: ViewTableRow) {
  const { notePath, fragment, nodeId } = row.ref;
  const path = notePath || row.path || "";

  if (fragment) return `${path}#${fragment}`;

  return nodeId && nodeId !== path ? `${path}#${nodeId.replace(`${path}#`, "")}` : path;
}

/** Names every row in order. Later copies of a record take a suffix, so each id is one row. */
export function collectionEntries(
  groups: readonly { id: string; rows: readonly ViewTableRow[] }[],
): CollectionEntry[] {
  const copies = new Map<string, number>();

  return groups.flatMap((group) =>
    group.rows.map((row) => {
      const id = recordId(row);
      const copy = (copies.get(id) ?? 0) + 1;

      copies.set(id, copy);

      return { id: copy === 1 ? id : `${id}~${copy}`, row, groupId: group.id };
    }),
  );
}

/** How many different records a list holds, however many groups repeat them. */
export function recordCount(rows: readonly ViewTableRow[]) {
  return new Set(rows.map(recordId)).size;
}

const BAND_HEIGHT = 32;

const ROW_HEIGHT = 36;

const HEAD_HEIGHT = 34;

/** The groups that hold a record, with the ones above them. */
export function groupsHolding(
  groups: readonly ConfiguredTableGroup[],
  rows: readonly ViewTableRow[],
  record: string,
): ConfiguredTableGroup[] {
  return groups.flatMap((group) =>
    rows.slice(group.rowStart, group.rowEnd).some((row) => recordId(row) === record)
      ? [group, ...groupsHolding(group.children, rows, record)]
      : [],
  );
}

/**
 * The groups that are open until the reader says otherwise: the ones the view
 * opens, then the next closed ones while the open rows leave the window part
 * empty, and the one that holds `record`, which a link or a citation named.
 */
export function openGroups(
  groups: readonly ConfiguredTableGroup[],
  rows: readonly ViewTableRow[],
  height: number,
  { record, rowHeight = ROW_HEIGHT }: { record?: string | null; rowHeight?: number } = {},
): ReadonlySet<string> {
  const open = new Set<string>();
  const wanted = record?.replace(/~\d+$/, "");
  const holding = new Set(wanted === undefined ? [] : groupsHolding(groups, rows, wanted));

  const heightOf = (group: ConfiguredTableGroup): number =>
    group.children.length > 0
      ? group.children.reduce(
          (sum, child) => sum + BAND_HEIGHT + (open.has(child.key) ? heightOf(child) : 0),
          0,
        )
      : (group.rowEnd - group.rowStart) * rowHeight;

  const visit = (items: readonly ConfiguredTableGroup[]) => {
    for (const group of items) {
      visit(group.children);

      if (!group.collapsedByDefault || holding.has(group)) open.add(group.key);
    }
  };

  visit(groups);

  let used =
    HEAD_HEIGHT +
    groups.reduce(
      (sum, group) => sum + BAND_HEIGHT + (open.has(group.key) ? heightOf(group) : 0),
      0,
    );

  for (const group of groups) {
    if (used >= height) break;

    if (open.has(group.key)) continue;
    open.add(group.key);
    used += heightOf(group);
  }

  return open;
}

const escaped = (text: string) => text.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");

/** "US2 - Open a note" is "Open a note" where its id, US2, shows beside it. */
export function titleWithoutId(title: string, id: string) {
  // An id such as SPEC-0118-US2 is written in its note as US2.
  const written = [id, id.split("-").at(-1) ?? ""].map(escaped).join("|");

  if (!id) return title;

  return title.replace(new RegExp(`^(?:${written})\\s*(?:[-–—:·.)]|\\s)\\s*(?=\\S)`, "i"), "");
}
