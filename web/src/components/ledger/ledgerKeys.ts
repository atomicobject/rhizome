import { useCallback, useEffect, useLayoutEffect, useRef, type RefObject } from "react";
import { flushSync } from "react-dom";

import type { LedgerSelection } from "./useLedgerSelection";

/** Below this width the leaf is a page over the list. Matches ledger.css. */
const NARROW = 900;

/** Whether `root` shows one surface at a time. A ledger without a layout, as in tests, is wide. */
export const isNarrow = (root: HTMLElement | null) =>
  root !== null && root.clientWidth > 0 && root.clientWidth < NARROW;

/** Controls that use letters, arrows, or Enter themselves. */
const OWN_KEYS =
  'input, textarea, select, dialog, [contenteditable]:not([contenteditable="false"]), [role="combobox"], [role="dialog"], [role="listbox"], [role="menu"], [role="tree"]';

const isShown = (element: Element) =>
  element.checkVisibility?.({ visibilityProperty: true }) ?? true;

/** The workspace page around a framed view, or undefined for a page on its own. */
function outerDocument() {
  try {
    return window.parent === window ? undefined : window.parent.document;
  } catch {
    // Another site framed the view.
    return undefined;
  }
}

/** The row for a record, if it is mounted. */
export function rowOf(sheet: HTMLElement | null, id: string | undefined) {
  for (const row of sheet?.querySelectorAll<HTMLElement>("[data-row]") ?? [])
    if (row.dataset.row === id) return row;

  return undefined;
}

function focusRow(sheet: HTMLElement | null, id: string | undefined) {
  const row = rowOf(sheet, id);

  row?.querySelector<HTMLElement>(".rz-row-title")?.focus({ preventScroll: true });
  row?.scrollIntoView?.({ block: "nearest" });
}

/**
 * J and K or the arrows move, Enter opens the full record and Cmd+Enter opens
 * it beside, a letter runs the leaf's action with that key hint, and Escape
 * goes back to the list. On a narrow list, moving only moves focus, and Enter
 * opens the record.
 */
export function useLedgerKeys(
  root: RefObject<HTMLDivElement | null>,
  sheet: RefObject<HTMLDivElement | null>,
  selection: LedgerSelection | undefined,
  showLeaf: boolean,
  mountMore: () => void,
) {
  // The listener and the click handler read the latest selection without resubscribing.
  const latest = useRef({ selection, showLeaf, mountMore });

  useLayoutEffect(() => {
    latest.current = { selection, showLeaf, mountMore };
  });

  const select = useCallback(
    (id: string) => latest.current.selection?.select(id, { push: isNarrow(root.current) }),
    [root],
  );

  const back = useCallback(() => latest.current.selection?.close(), []);

  // Leaving a record's page returns focus to its row, by Back, Escape, or the browser. So does
  // closing a leaf that a wide page shows only for a chosen record.
  const read = selection?.reading ? selection.selected : undefined;
  const lastRead = useRef(read);

  useLayoutEffect(() => {
    const { selection: list, showLeaf: open } = latest.current;
    const left = read === undefined ? lastRead.current : undefined;

    lastRead.current = read;

    if (left !== undefined && list?.ids.includes(left) && (!open || isNarrow(root.current)))
      focusRow(sheet.current, left);
  }, [read, root, sheet]);

  const enabled = selection !== undefined;

  useEffect(() => {
    if (!enabled) return;

    const onKeyDown = (event: KeyboardEvent) => {
      const { selection: list, showLeaf: hasLeaf } = latest.current;
      const target = event.target instanceof Element ? event.target : document.body;
      const command = event.metaKey || event.ctrlKey;

      if (
        !root.current ||
        !list ||
        event.defaultPrevented ||
        event.isComposing ||
        event.altKey ||
        event.shiftKey ||
        (command && event.key !== "Enter") ||
        target.closest(OWN_KEYS) ||
        !isShown(root.current)
      )
        return;

      const listOnly = isNarrow(root.current) && !(hasLeaf && list.reading);
      const focusedRow = target.closest<HTMLElement>("[data-row]")?.dataset.row;
      const loose = target === document.body || target === document.documentElement;
      const key = event.key.toLowerCase();

      const press = (shortcut: string) => {
        const action = [
          ...(root.current?.querySelectorAll<HTMLElement>("[aria-keyshortcuts]") ?? []),
        ].find(
          (each) =>
            each.getAttribute("aria-keyshortcuts")?.toLowerCase() === shortcut && isShown(each),
        );

        if (!action) return;
        event.preventDefault();
        action.dispatchEvent(
          new MouseEvent("click", {
            bubbles: true,
            cancelable: true,
            metaKey: event.metaKey,
            ctrlKey: event.ctrlKey,
          }),
        );
      };

      const move = (by: number) => {
        event.preventDefault();
        const from = (listOnly ? focusedRow : undefined) ?? list.selected ?? focusedRow;
        const next = list.ids.at(Math.max(0, list.ids.indexOf(from ?? "") + by));

        if (next === undefined || next === from) return;

        if (!listOnly) list.select(next);
        // Only a selection mounts its own row, and a held key outruns the scrolling that mounts more.
        else if (!rowOf(sheet.current, next)) flushSync(latest.current.mountMore);

        focusRow(sheet.current, next);
      };

      const fromList = loose || sheet.current?.contains(target) === true;

      if (key === "j" || (key === "arrowdown" && fromList)) move(1);
      else if (key === "k" || (key === "arrowup" && fromList)) move(-1);
      else if (key === "enter") {
        // A button or a link in another cell, or in the leaf, answers Enter itself. The leaf
        // takes focus when it opens as a page, and nothing in it is chosen yet.
        if (!loose && !target.matches(".rz-row-title, .rz-row-title *, .rz-leaf-pane")) return;

        if (!listOnly) press("enter");
        // A row that leads elsewhere is no record of this list, and opens itself.
        else if (focusedRow !== undefined && list.ids.includes(focusedRow)) {
          event.preventDefault();
          select(focusedRow);
        }
      } else if (key === "escape") {
        if (isNarrow(root.current) && !listOnly) {
          event.preventDefault();
          back();
        } else if (root.current.contains(target) && !sheet.current?.contains(target)) {
          event.preventDefault();
          focusRow(sheet.current, list.selected);
        }
      } else if (key.length === 1) press(key);
    };

    // A view just opened from the sidebar has no focus yet. A key that no
    // element in the workspace has is then the list's.
    const outer = outerDocument();

    const onOuterKeyDown = (event: KeyboardEvent) => {
      const frame = window.frameElement;

      if (event.target !== outer?.body || !frame || !isShown(frame)) return;

      if (!frame.closest("[inert], [hidden], [aria-hidden='true']")) onKeyDown(event);
    };

    document.addEventListener("keydown", onKeyDown);
    outer?.addEventListener("keydown", onOuterKeyDown);

    return () => {
      document.removeEventListener("keydown", onKeyDown);
      outer?.removeEventListener("keydown", onOuterKeyDown);
    };
  }, [enabled, root, sheet, select, back]);

  return { select, back };
}
