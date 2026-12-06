// Full window (SPEC-0145 US11): the Rhizome workspace can give a framed view
// the whole browser window, hiding its sidebar, top bar, and pane chrome. The
// workspace draws its own control for it; `useFullWindow` lets a view put the
// same control in its chrome. Esc returns, unless the view used the key.
import { useCallback, useSyncExternalStore } from "react";

import { isPlainObject } from "../src/api/parse";
import { FULL_WINDOW_MESSAGE, SET_FULL_WINDOW_MESSAGE } from "../src/lib/customViewMessages";
import { isFullWindow } from "../src/views/fullWindow";
import { embedded } from "./editSession";
import { activePageBinding, pageStamp, usePageBinding, type PageBinding } from "./pageBinding";

// A frame starts in the state on the workspace URL, which its same-origin host
// lets it read; the host announces every change after that.
let full = embedded && isFullWindow(window.parent.location.pathname, window.parent.location.search);

const listeners = new Set<() => void>();

const fields = "input, textarea, select, [contenteditable]:not([contenteditable='false'])";

/** Ask the workspace to give `page` the whole window, or to return. Standalone, it does nothing. */
function request(page: PageBinding | null, next: boolean) {
  if (!embedded) return;
  // Never a tail call (see customViewMessages.ts): WebKit would name the host as the sender.
  window.parent.postMessage(
    { type: SET_FULL_WINDOW_MESSAGE, full: next, ...pageStamp(page) },
    window.location.origin,
  );
}

if (embedded) {
  window.addEventListener("message", (event) => {
    if (event.origin !== window.location.origin || event.source !== window.parent) return;
    const data: unknown = event.data;

    if (!isPlainObject(data) || data.type !== FULL_WINDOW_MESSAGE) return;
    const next = data.full === true;

    if (next === full) return;
    full = next;

    for (const listener of listeners) listener();
  });

  // Keys pressed in the frame never reach the workspace, so the frame answers
  // Esc itself, outside text fields, after every listener has had it: a view
  // that used it, such as to close its own menu, calls preventDefault.
  window.addEventListener("keydown", (event) => {
    if (event.key !== "Escape" || !full || event.isComposing) return;

    if (event.target instanceof Element && event.target.closest(fields)) return;
    window.setTimeout(() => {
      if (!event.defaultPrevented) request(activePageBinding(), false);
    });
  });
}

function subscribe(listener: () => void) {
  listeners.add(listener);

  return () => {
    listeners.delete(listener);
  };
}

const snapshot = () => full;

export type FullWindow = {
  /** True while the view has the whole window. */
  full: boolean;
  /** Ask the workspace for the whole window, or to return. Does nothing on a standalone page. */
  setFull: (full: boolean) => void;
  /** False on a standalone `/views/<id>` page, which is already the whole window; hide the control there. */
  available: boolean;
};

/**
 * Whether the workspace gives this view the whole window, and a setter for a
 * control in the view's own chrome. In an experience the request names the
 * page this component renders in, so a hidden page cannot take the window.
 */
export function useFullWindow(): FullWindow {
  const page = usePageBinding();
  const value = useSyncExternalStore(subscribe, snapshot, snapshot);

  const setFull = useCallback(
    (next: boolean) => request(page ?? activePageBinding(), next),
    [page],
  );

  return { full: value, setFull, available: embedded };
}
