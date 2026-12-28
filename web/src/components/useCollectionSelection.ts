import { type RefObject, useEffect, useLayoutEffect, useRef } from "react";

import type { ViewTableRow } from "../api/types";
import { type CollectionEntry, recordId } from "./collectionRows";
import { configuredTableRowKey } from "./ConfiguredTableCell";
import { type LedgerSelection, useLedgerSelection } from "./ledger";
import { SELECT_RECORD_FOR_CITATION } from "./nativeCitation";

/** Where a collection keeps the record it has open, usually the page's URL. */
export type RecordLocation = {
  record: string | null;
  /** The record's own row, once it is found, where the list has not read it. */
  row?: ViewTableRow;
  onRecordChange: (id: string | null, options: { replace: boolean }) => void;
};

export type CollectionSelection = LedgerSelection & {
  /** The open record, and which of its rows it was opened from. */
  entry: CollectionEntry | undefined;
  /** Opens a record the list shows; false when a closed group holds it. */
  selectRow: (row: ViewTableRow) => boolean;
};

/**
 * The open record of a table, a board, or a set of cards. The three share one
 * place on the URL, so changing the layout keeps the record. A link in a chat
 * reaches a record through an event on `root`.
 */
export function useCollectionSelection({
  entries,
  ids,
  location,
  root,
  active,
  settled,
  rows,
  reveal,
}: {
  entries: ReadonlyMap<string, CollectionEntry>;
  /** The order J and K follow. */
  ids: readonly string[];
  location?: RecordLocation;
  root: RefObject<HTMLElement | null>;
  active: boolean;
  /** The rows hold every edit so far, so a record that is gone has left the list. */
  settled: boolean;
  /** Every row read so far, and how to open the groups that hold one. */
  rows: readonly ViewTableRow[];
  reveal?: (record: string) => void;
}): CollectionSelection {
  const record = location?.record ?? null;
  // The row the reader chose. Groups can repeat a record, and the URL names only the record.
  const picked = useRef<string | null>(null);
  const pickedRow = entries.get(picked.current ?? "")?.row;

  const selection = useLedgerSelection({
    ids,
    ...(location && {
      value: pickedRow && recordId(pickedRow) === record ? picked.current : record,
      onChange: (id, options) => {
        const row = entries.get(id ?? "")?.row;

        picked.current = id;
        location.onRecordChange(row ? recordId(row) : id, options);
      },
    }),
  });

  const { select, selected, reading } = selection;
  const missing = record !== null && !entries.has(record);
  const latest = useRef({ entries, rows, reveal, select });

  useLayoutEffect(() => {
    latest.current = { entries, rows, reveal, select };
  });

  // An open record that left the list gives its place on the URL to the one now open.
  const left = missing && reading && settled;

  useEffect(() => {
    if (left && selected !== undefined) latest.current.select(selected);
  }, [left, selected]);

  // One the list has never shown, such as one further down than it has read, opens without a
  // place in it. Until its row is found nothing is open, because the URL names no other record.
  const unlisted = missing && !reading;

  const found = unlisted
    ? (rows.find((row) => recordId(row) === record) ?? location?.row)
    : undefined;

  const linked = unlisted && found ? { id: record, row: found, groupId: "" } : undefined;
  const entry = unlisted ? linked : entries.get(selected ?? "");

  useEffect(() => {
    const list = root.current;

    if (!active || !list) return;

    const select = (event: Event) => {
      if (!(event instanceof CustomEvent)) return;

      const { entries: listed, rows: read, reveal: open, select: choose } = latest.current;
      const cited = (row: ViewTableRow) => configuredTableRowKey(row) === event.detail;
      let id = [...listed.values()].find((entry) => cited(entry.row))?.id;

      if (id === undefined && open) {
        const row = read.find(cited);

        if (!row) return;
        id = recordId(row);
        open(id);
      }

      if (id === undefined) return;
      choose(id, { push: true });
      event.preventDefault();
    };

    list.addEventListener(SELECT_RECORD_FOR_CITATION, select);

    return () => list.removeEventListener(SELECT_RECORD_FOR_CITATION, select);
  }, [active, root]);

  return {
    ...selection,
    selected: entry?.id,
    reading: reading || linked !== undefined,
    entry,
    selectRow: (row) => {
      const id = recordId(row);

      if (!entries.has(id)) return false;
      select(id);

      return true;
    },
  };
}

/** The entry `element` belongs to, found from its row or card. */
export function entryAt(entries: ReadonlyMap<string, CollectionEntry>, element: Element | null) {
  const shown = element?.closest<HTMLElement>("[data-row]")?.dataset;
  const entry = shown?.row === undefined ? undefined : entries.get(shown.row);

  return entry?.row.rowRevision === shown?.rowRevision ? entry : undefined;
}
