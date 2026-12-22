import type { DragEvent, KeyboardEvent, MouseEvent } from "react";

import type { CollectionEntry } from "./collectionRows";
import { focusRecord } from "./focusManagement";
import { isNarrow } from "./ledger/ledgerKeys";
import { entryAt } from "./useCollectionSelection";
import { reorderDelta, type ViewReorder } from "./useViewReorder";

/** The element an event came from, and the record it belongs to. */
export function eventTarget(
  entries: ReadonlyMap<string, CollectionEntry>,
  event: { target: EventTarget },
) {
  const target = event.target instanceof Element ? event.target : null;

  return {
    target,
    entry: entryAt(entries, target),
    row: target?.closest<HTMLElement>("[data-row]") ?? null,
  };
}

/**
 * The record a double-click opens in full. On a narrow page the first tap has
 * already shown it over the list, so a second one is a tap made after Back.
 */
export function doubleClicked(
  entries: ReadonlyMap<string, CollectionEntry>,
  event: MouseEvent<HTMLElement>,
) {
  const { target, entry } = eventTarget(entries, event);

  return target?.closest(".rz-row-title") && !isNarrow(event.currentTarget) ? entry : undefined;
}

/**
 * Moving a record by hand, handled once on the list instead of on every row:
 * a drag onto another record or a group's heading, and Alt with an arrow.
 */
export function reorderHandlers({
  entries,
  reorder,
  handle,
  flows = false,
}: {
  entries: ReadonlyMap<string, CollectionEntry>;
  reorder: ViewReorder;
  /** What starts a drag, such as a row's grip. Without it the whole card does. */
  handle?: string;
  /** Records run left to right, so Left and Right move them. */
  flows?: boolean;
}) {
  const dropTarget = (event: DragEvent<HTMLElement>) => {
    if (reorder.dragKey === null) return null;
    const { target, entry, row } = eventTarget(entries, event);

    if (entry && row) return { over: row, ...reorder.dropTarget(entry.groupId, entry.row) };
    const band = target?.closest<HTMLElement>("[data-band]");
    const group = reorder.groups.find((candidate) => candidate.id === band?.dataset.band);

    // On a heading, the record goes first in its group.
    return band && group
      ? { over: band, ...reorder.dropTarget(group.id, group.rows[0] ?? null, "before") }
      : null;
  };

  return {
    onDragStart: (event: DragEvent<HTMLElement>) => {
      const { target, entry, row } = eventTarget(entries, event);

      if (!row || !entry || !reorder.enabled) return;

      if (handle ? !target?.closest(handle) : target?.closest("[data-configured-relation-link]"))
        return;
      // Drag the whole record's picture, not the part under the pointer.
      event.dataTransfer.setDragImage?.(row, 12, 14);
      reorder.dragSource(entry.row).onDragStart(event);
    },
    onDragEnd: (event: DragEvent<HTMLElement>) => {
      const { entry } = eventTarget(entries, event);

      if (entry) reorder.dragSource(entry.row).onDragEnd();
    },
    onDragOver: (event: DragEvent<HTMLElement>) => {
      const target = dropTarget(event);
      target?.onDragOver(event, target.over);
    },
    onDragLeave: (event: DragEvent<HTMLElement>) => {
      const target = dropTarget(event);
      target?.onDragLeave(event, target.over);
    },
    onDrop: (event: DragEvent<HTMLElement>) => {
      const target = dropTarget(event);
      target?.onDrop(event, target.over);
    },
    /** Moves the record in focus; false for any other key. */
    moveByKey: (event: KeyboardEvent<HTMLElement>) => {
      const { target, entry } = eventTarget(entries, event);
      const delta = target?.matches(".rz-row-title") ? reorderDelta(event, flows) : null;

      if (!entry || delta === null || !reorder.enabled) return false;
      const list = event.currentTarget;

      event.preventDefault();
      void reorder
        .moveByKeyboard(entry.row, delta, entry.groupId)
        .then(() => focusRecord(list, entry.id));

      return true;
    },
  };
}
