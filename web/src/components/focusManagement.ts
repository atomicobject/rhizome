import { type RefObject, useEffect, useRef } from "react";

/**
 * Returns focus to an inline editor's trigger when the editor closes and its
 * focused element unmounts, so Escape or a commit never drops focus on the
 * page. Leaves focus alone when the user moved it somewhere else.
 */
export function useReturnFocusOnClose<T extends HTMLElement>(editing: boolean) {
  const triggerRef = useRef<T>(null);
  const wasEditing = useRef(editing);

  useEffect(() => {
    const lost = !document.activeElement || document.activeElement === document.body;

    if (wasEditing.current && !editing && lost) triggerRef.current?.focus();
    wasEditing.current = editing;
  }, [editing]);

  return triggerRef;
}

/**
 * Moves focus into a full-screen phone modal surface when it opens and returns
 * focus to the element that triggered it when it closes, unless focus already
 * moved somewhere else intentionally.
 */
export function useModalOverlayFocus(active: boolean, ref: RefObject<HTMLElement | null>) {
  const opener = useRef<HTMLElement | null>(null);
  const wasActive = useRef(false);

  useEffect(() => {
    const surface = ref.current;

    if (active && !wasActive.current && surface) {
      opener.current =
        document.activeElement instanceof HTMLElement ? document.activeElement : null;

      if (!surface.contains(document.activeElement)) surface.focus({ preventScroll: true });
    } else if (!active && wasActive.current) {
      const target = opener.current;

      opener.current = null;
      const lost = !document.activeElement || document.activeElement === document.body;

      if (lost && target?.isConnected) target.focus();
    }

    wasActive.current = active;
  }, [active, ref]);

  useEffect(
    () => () => {
      if (!wasActive.current) return;
      const target = opener.current;

      opener.current = null;
      const lost = !document.activeElement || document.activeElement === document.body;

      if (lost && target?.isConnected) target.focus();
    },
    [],
  );
}

const TABBABLE =
  'a[href], button:not(:disabled), input:not(:disabled), select:not(:disabled), textarea:not(:disabled), summary, [tabindex="0"]';

// ponytail: checkVisibility is missing in jsdom, where everything counts as visible.
const visible = (element: Element) =>
  !element.closest("[hidden], [inert]") && (element.checkVisibility?.() ?? true);

const documentOrder = (a: Element, b: Element) =>
  a === b ? 0 : a.compareDocumentPosition(b) & Node.DOCUMENT_POSITION_FOLLOWING ? -1 : 1;

function tabbableElements(region: Element): HTMLElement[] {
  return [...region.querySelectorAll<HTMLElement>(TABBABLE)]
    .filter((element) => element.tabIndex >= 0 && visible(element))
    .sort(documentOrder);
}

function firstTabbable(region: Element): HTMLElement | null {
  return tabbableElements(region)[0] ?? null;
}

/** Keeps Tab inside `region`, wrapping at its ends, as a modal surface does. */
export function trapTab(
  event: { key: string; shiftKey: boolean; preventDefault(): void },
  region: Element,
) {
  if (event.key !== "Tab") return;

  const stops = tabbableElements(region);

  const edge = event.shiftKey ? stops[0] : stops.at(-1);

  if (
    stops.length > 0 &&
    document.activeElement !== region &&
    document.activeElement !== edge &&
    region.contains(document.activeElement)
  )
    return;
  event.preventDefault();
  (event.shiftKey ? stops.at(-1) : stops[0])?.focus();
}

/**
 * F6 and Shift+F6 move focus between the regions `selectors` name, in order,
 * skipping hidden or inert ones. A region regains the element that last had
 * focus in it, else its first tabbable element.
 */
export function useFocusRegions(
  rootRef: RefObject<HTMLElement | null>,
  selectors: string,
  enabled: boolean,
) {
  useEffect(() => {
    const root = rootRef.current;

    if (!root || !enabled) return;

    const remembered = new WeakMap<Element, HTMLElement>();

    const regions = () => [...root.querySelectorAll(selectors)].filter(visible);

    const onFocusIn = (event: FocusEvent) => {
      const target = event.target;

      if (!(target instanceof HTMLElement)) return;
      const region = regions().find((candidate) => candidate.contains(target));

      if (region) remembered.set(region, target);
    };

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "F6" || event.altKey || event.metaKey || event.ctrlKey) return;
      const list = regions();

      if (list.length === 0) return;
      event.preventDefault();

      const step = event.shiftKey ? -1 : 1;
      const current = list.findIndex((region) => region.contains(document.activeElement));
      // From outside every region, F6 starts at the first and Shift+F6 at the last.
      const start = current >= 0 ? current : step > 0 ? -1 : list.length;

      for (let offset = 1; offset <= list.length; offset += 1) {
        const region = list[(((start + step * offset) % list.length) + list.length) % list.length];
        const last = remembered.get(region);

        const target =
          last && region.contains(last) && visible(last) && last.tabIndex >= 0
            ? last
            : firstTabbable(region);

        if (target) {
          target.focus();

          return;
        }
      }
    };

    root.addEventListener("focusin", onFocusIn);
    window.addEventListener("keydown", onKeyDown);

    return () => {
      root.removeEventListener("focusin", onFocusIn);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, [rootRef, selectors, enabled]);
}

/**
 * Closes an open popover on Escape, a press outside it, or focus leaving it.
 * `containerRef` wraps both the trigger (the element with `aria-expanded`)
 * and the popover; Escape returns focus to that trigger.
 */
export function usePopoverDismiss(
  open: boolean,
  containerRef: RefObject<HTMLElement | null>,
  close: () => void,
) {
  useEffect(() => {
    const container = containerRef.current;

    if (!open || !container) return;

    const inside = (target: EventTarget | null) =>
      target instanceof Node && container.contains(target);

    const onPointerDown = (event: MouseEvent) => {
      if (!inside(event.target)) close();
    };

    const onKeyDown = (event: KeyboardEvent) => {
      if (event.key !== "Escape") return;
      event.preventDefault();
      event.stopPropagation();
      close();
      container.querySelector<HTMLElement>("[aria-expanded]")?.focus();
    };

    const onFocusOut = (event: FocusEvent) => {
      if (event.relatedTarget && !inside(event.relatedTarget)) close();
    };

    document.addEventListener("mousedown", onPointerDown);
    container.addEventListener("keydown", onKeyDown);
    container.addEventListener("focusout", onFocusOut);

    return () => {
      document.removeEventListener("mousedown", onPointerDown);
      container.removeEventListener("keydown", onKeyDown);
      container.removeEventListener("focusout", onFocusOut);
    };
  }, [open, containerRef, close]);
}

// A row's checkbox is reached with X or a click, not the arrow keys.
const CELL_CONTROL =
  "a[href], button:not(:disabled), input:not(:disabled):not([data-row-select]), select, textarea";

/** What the arrow keys stop at in a list's row: its title, then the first control of each cell. */
function rowStops(row: HTMLElement) {
  const fields = [...row.querySelectorAll<HTMLElement>("[data-field]")];

  const controls = fields.flatMap((field) => {
    const control = field.querySelector<HTMLElement>(CELL_CONTROL);

    return control ? [{ field: field.dataset.field, control }] : [];
  });

  const title = row.querySelector<HTMLElement>(".rz-row-title");

  return title ? [{ field: undefined, control: title }, ...controls] : controls;
}

/**
 * Left and Right move between a row's title and the controls in its cells. Up
 * and Down from a cell keep its column, and Escape goes back to the title.
 * Text fields and selects keep their own keys. Returns the row that now has
 * focus, or null for a key the list handles itself.
 */
export function moveCellFocus(
  row: HTMLElement,
  target: HTMLElement,
  key: string,
): HTMLElement | null {
  if (!target.matches("a, button, [type=checkbox]")) return null;
  const stops = rowStops(row);
  const field = target.closest<HTMLElement>("[data-field]")?.dataset.field;
  const at = stops.findIndex((stop) => stop.field === field);

  const focus = (control: HTMLElement | undefined, inRow = row) => {
    control?.focus();

    return control ? inRow : null;
  };

  if (key === "ArrowRight") return focus(stops[at + 1]?.control);

  if (field === undefined) return null;

  if (key === "ArrowLeft") return focus(stops[at - 1]?.control);

  if (key === "Escape") return focus(stops[0]?.control);

  if (key !== "ArrowUp" && key !== "ArrowDown") return null;
  const rows = [...(row.parentElement?.querySelectorAll<HTMLElement>("[data-row]") ?? [])];
  const next = rows[rows.indexOf(row) + (key === "ArrowDown" ? 1 : -1)];

  if (!next) return row;
  const nextStops = rowStops(next);

  return focus((nextStops.find((stop) => stop.field === field) ?? nextStops[0])?.control, next);
}

/** Focuses a record's row or card once a change has settled, such as a move to a new place. */
export function focusRecord(root: HTMLElement | null, id: string) {
  window.requestAnimationFrame(() => {
    const row = root?.querySelector<HTMLElement>(`[data-row="${CSS.escape(id)}"]`);

    row?.querySelector<HTMLElement>(".rz-row-title")?.focus({ preventScroll: true });
    row?.scrollIntoView?.({ block: "nearest" });
  });
}

/** Focuses the open record's row, or the first in view, without moving the list. */
export function focusRowInView(sheet: HTMLElement | null, id: string | undefined) {
  window.requestAnimationFrame(() => {
    if (!sheet) return;
    const view = sheet.getBoundingClientRect();
    const height = (part: string) => sheet.querySelector(part)?.getBoundingClientRect().height ?? 0;
    // The column heads and the group's band stay over the rows that scroll under them.
    const top = view.top + height(".rz-column-head") + height(".rz-band");

    const shown = [...sheet.querySelectorAll<HTMLElement>("[data-row]")].filter((row) => {
      const box = row.getBoundingClientRect();
      const middle = (box.top + box.bottom) / 2;

      return middle >= top && middle <= view.bottom;
    });

    const row = shown.find((each) => each.dataset.row === id) ?? shown[0];
    row?.querySelector<HTMLElement>(".rz-row-title")?.focus({ preventScroll: true });
  });
}

/**
 * ArrowDown and ArrowUp move focus among a menu's items, wrapping at the
 * ends; from outside the items they reach the first or last. Returns whether
 * the key was handled.
 */
export function moveMenuFocus(menu: HTMLElement, key: string) {
  if (key !== "ArrowDown" && key !== "ArrowUp") return false;

  const items = [...menu.querySelectorAll<HTMLElement>("[role^=menuitem]")];
  const index = items.findIndex((item) => item === document.activeElement);
  const step = key === "ArrowDown" ? 1 : -1;
  const next = index < 0 ? (step > 0 ? 0 : items.length - 1) : index + step;
  items[(next + items.length) % items.length]?.focus();

  return true;
}

/**
 * The tab a tablist key moves to: arrows wrap, Home and End jump to the ends.
 * Returns null for any other key, which the tab leaves alone.
 */
export function tabKeyTarget(key: string, index: number, count: number): number | null {
  if (key === "ArrowRight" || key === "ArrowDown") return (index + 1) % count;

  if (key === "ArrowLeft" || key === "ArrowUp") return (index - 1 + count) % count;

  if (key === "Home") return 0;

  if (key === "End") return count - 1;

  return null;
}

/**
 * A ref for the selected tab. On a phone a row of tabs scrolls sideways, so
 * the open one comes into view, once the header has settled its layout.
 */
export function selectedTabRef(tab: HTMLElement | null) {
  if (!tab) return;

  const frame = requestAnimationFrame(() =>
    tab.scrollIntoView?.({ block: "nearest", inline: "nearest" }),
  );

  return () => cancelAnimationFrame(frame);
}
