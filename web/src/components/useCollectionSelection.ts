import { type RefObject, useEffect, useLayoutEffect, useRef } from "react";

import type { ViewTableRow } from "../api/types";
import { type CollectionEntry, recordId } from "./collectionRows";
import { configuredTableRowKey } from "./ConfiguredTableCell";
import { type LedgerSelection, useLedgerSelection } from "./ledger";
import { SELECT_RECORD_FOR_CITATION } from "./nativeCitation";

/** Where a collection keeps the record it has open, usually the page's URL. */
export type RecordLocation = {
  record: string | null;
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
  rows,
  reveal,
}: {
  entries: ReadonlyMap<string, CollectionEntry>;
  /** The order J and K follow. */
  ids: readonly string[];
  location?: RecordLocation;
  root: RefObject<HTMLElement | null>;
  active: boolean;
  /** Every row read so far, and how to open the groups that hold one. */
  rows?: readonly ViewTableRow[];
  reveal?: (record: string) => void;
}): CollectionSelection {
  const selection = useLedgerSelection({
    ids,
    ...(location && { value: location.record, onChange: location.onRecordChange }),
  });

  const latest = useRef({ entries, rows, reveal, select: selection.select });

  useLayoutEffect(() => {
    latest.current = { entries, rows, reveal, select: selection.select };
  });

  useEffect(() => {
    const list = root.current;

    if (!active || !list) return;

    const select = (event: Event) => {
      if (!(event instanceof CustomEvent)) return;

      const { entries: shown, rows: read = [], reveal: open, select: choose } = latest.current;
      const cited = (row: ViewTableRow) => configuredTableRowKey(row) === event.detail;
      let id = [...shown.values()].find((entry) => cited(entry.row))?.id;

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
    entry: selection.selected === undefined ? undefined : entries.get(selection.selected),
    selectRow: (row) => {
      const id = recordId(row);

      if (!entries.has(id)) return false;
      selection.select(id);

      return true;
    },
  };
}

/** The entry `element` belongs to, found from its row or card. */
export function entryAt(entries: ReadonlyMap<string, CollectionEntry>, element: Element | null) {
  const id = element?.closest<HTMLElement>("[data-row]")?.dataset.row;

  return id === undefined ? undefined : entries.get(id);
}
