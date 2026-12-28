import { useCallback, useMemo, useRef, useState } from "react";

import type { CollectionEntry } from "./collectionRows";

const NONE: ReadonlyMap<string, string | undefined> = new Map();

/**
 * Checked rows for bulk edits, separate from the focused row. `orderedKeys`
 * are the rows on screen in display order: a range toggle checks every row
 * from the last toggled one through this one, and a row that leaves the
 * screen or is replaced at the same address is unchecked.
 */
export function useRowSelection(
  orderedKeys: string[],
  entries: ReadonlyMap<string, CollectionEntry>,
) {
  const [selected, setSelected] = useState(NONE);
  const checked = useMemo(() => new Set(selected.keys()), [selected]);
  const anchor = useRef<{ key: string; revision?: string } | null>(null);

  const retained = [...selected].filter(
    ([key, revision]) => entries.has(key) && entries.get(key)?.row.rowRevision === revision,
  );

  if (retained.length !== selected.size) {
    setSelected(new Map(retained));
  }

  function toggle(key: string, range = false) {
    const start = anchor.current;

    const from =
      start && entries.get(start.key)?.row.rowRevision === start.revision
        ? orderedKeys.indexOf(start.key)
        : -1;

    const to = orderedKeys.indexOf(key);
    anchor.current = { key, revision: entries.get(key)?.row.rowRevision };

    setSelected((current) => {
      const next = new Map(current);

      if (range && from >= 0 && to >= 0) {
        for (const item of orderedKeys.slice(Math.min(from, to), Math.max(from, to) + 1)) {
          next.set(item, entries.get(item)?.row.rowRevision);
        }
      } else if (next.has(key)) {
        next.delete(key);
      } else {
        next.set(key, entries.get(key)?.row.rowRevision);
      }

      return next;
    });
  }

  function setAll() {
    setSelected(new Map(orderedKeys.map((key) => [key, entries.get(key)?.row.rowRevision])));
  }

  const clear = useCallback(() => {
    anchor.current = null;
    setSelected(NONE);
  }, []);

  return { checked, toggle, setAll, clear };
}
