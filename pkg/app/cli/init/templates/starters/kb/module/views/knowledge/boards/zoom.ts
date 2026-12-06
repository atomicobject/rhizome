// Zoom between boards the way the comps do: the card you open grows into the board it holds,
// and stepping out shrinks the board back into its card. One view-transition name moves from
// the old element to the new one and the browser animates between them. Without view
// transitions, or with reduced motion, the board just changes.
import { useLayoutEffect, type RefObject } from "react";
import { setViewParams } from "@rhizome/kit";

const NAME = "kb-board-zoom";

type Direction = "in" | "out";

let pending: { dir: Direction; step: string; settle: () => void } | null = null;

const named = new Set<HTMLElement>();

function mark(el: Element | null | undefined) {
  if (!(el instanceof HTMLElement)) return;
  el.style.viewTransitionName = NAME;
  named.add(el);
}

function unmark() {
  for (const el of named) el.style.viewTransitionName = "";
  named.clear();
}

/**
 * Show the board at `path`. Zooming in, `from` is the opened card; zooming out, it is the
 * current board and `step` names the card on the outer board to shrink into.
 */
export function zoomTo(path: string, dir: Direction, from: Element | null, step: string) {
  const go = () => setViewParams({ board: path || null });

  if (!document.startViewTransition || matchMedia("(prefers-reduced-motion: reduce)").matches) {
    go();

    return;
  }

  unmark();
  mark(from);

  const transition = document.startViewTransition(
    () =>
      new Promise<void>((resolve) => {
        const p = { dir, step, settle: resolve };
        pending = p;
        // An embedded view's params round-trip through the host, and an unchanged path never
        // lands: never hold the page frozen, and never land a stale zoom later.
        setTimeout(() => {
          if (pending === p) pending = null;
          resolve();
        }, 600);
        go();
      }),
  );

  void transition.finished.finally(unmark);
}

/** Once the board shows `path`, hand the name to the element the zoom lands on and focus the board. */
export function useZoomLanding(path: string, root: RefObject<HTMLElement | null>) {
  useLayoutEffect(() => {
    const p = pending;

    if (!p) return;
    pending = null;
    unmark();
    const board = root.current;
    mark(p.dir === "in" ? board : board?.querySelector(`[data-step="${CSS.escape(p.step)}"]`));
    board?.querySelector<HTMLElement>("[data-board-title]")?.focus({ preventScroll: true });
    p.settle();
  }, [path, root]);
}
