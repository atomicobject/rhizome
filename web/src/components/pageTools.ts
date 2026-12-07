import { useSyncExternalStore } from "react";

// What the Notes page tells the top bar about its page tools, which live in the
// top bar (web header or desktop toolbar) so they never float over a view.
export type PageTools = {
  /** The active tab shows a custom view, which can take the whole window. */
  fullWindow: boolean;
  /** Select for chat is off while the page is being edited. */
  pickDisabled: boolean;
};

let tools: PageTools = { fullWindow: false, pickDisabled: false };

const listeners = new Set<() => void>();

export function setPageTools(next: Partial<PageTools>) {
  const merged = { ...tools, ...next };

  if (merged.fullWindow === tools.fullWindow && merged.pickDisabled === tools.pickDisabled) return;
  tools = merged;

  for (const listener of listeners) listener();
}

function subscribe(listener: () => void) {
  listeners.add(listener);

  return () => listeners.delete(listener);
}

export const usePageTools = () => useSyncExternalStore(subscribe, () => tools);
