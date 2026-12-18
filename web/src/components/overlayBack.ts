// On a phone an open overlay (the navigation drawer, the right pane, the
// finder) holds one history entry at the page's own URL, so the browser's Back
// closes the overlay before it leaves the page (SPEC-0152 US1). Navigating
// from inside an overlay replaces that entry, so Back from the new page
// returns straight to the page the overlay covered.

import { isJsonObject } from "../api/parse";

const MARK = "rhizomeOverlay";

const marked = () => {
  const entry: unknown = window.history.state;

  return isJsonObject(entry) && MARK in entry;
};

let holders = 0;

let patched = false;

let pendingBack = false;

function dropStaleEntry() {
  if (pendingBack) return;
  pendingBack = true;

  // After the caller's own navigation, and after an overlay that opens as
  // this one closes has taken the entry over.
  window.setTimeout(() => {
    pendingBack = false;

    if (holders === 0 && marked()) window.history.back();
  });
}

type HistoryData = Parameters<History["replaceState"]>[0];

function stripMark(data: HistoryData): HistoryData {
  if (!isJsonObject(data) || !(MARK in data)) return data;
  const { [MARK]: _removed, ...rest } = data;

  return rest;
}

function sameDestination(url: string | URL | null | undefined): boolean {
  if (url == null) return true;

  try {
    return new URL(String(url), window.location.href).href === window.location.href;
  } catch {
    return true;
  }
}

function patchHistory() {
  if (patched) return;
  patched = true;

  const push = window.history.pushState.bind(window.history);
  const replace = window.history.replaceState.bind(window.history);

  // Every section pushes its own URLs, so the entry is swapped here, once.
  window.history.pushState = (data, unused, url) => {
    if (marked() && url != null) replace(stripMark(data), unused, url);
    else push(data, unused, url);
  };

  // Replacing the URL while an overlay is open changes the destination underneath
  // it (for example, choosing another chat in AgentWorkspace), so drop the overlay
  // marker rather than letting closing the overlay run history.back() over it.
  window.history.replaceState = (data, unused, url) => {
    if (marked() && !sameDestination(url)) replace(stripMark(data), unused, url);
    else replace(data, unused, url);
  };

  // Forward can revisit a dismissed overlay's marked entry. Step back off it
  // instead of leaving an invisible stop where the next Back does nothing.
  window.addEventListener("popstate", () => {
    if (holders === 0 && marked()) dropStaleEntry();
  });
}

function hold(): () => void {
  patchHistory();
  holders += 1;

  if (!marked()) window.history.pushState({ ...window.history.state, [MARK]: true }, "");

  return () => {
    holders -= 1;
    dropStaleEntry();
  };
}

/**
 * Ties one overlay to the history entry. The returned function takes whether
 * the overlay is open now; `close` runs on Back and on navigation.
 */
export function overlayBack(close: () => void): (open: boolean) => void {
  let release: (() => void) | null = null;

  // The app announces its own URL changes as popstate too. One that leaves
  // the overlay's entry in place changed nothing the overlay covers.
  const onPopState = () => {
    if (!marked()) close();
  };

  return (open) => {
    if (open === (release !== null)) return;

    if (open) {
      release = hold();
      window.addEventListener("popstate", onPopState);
    } else {
      window.removeEventListener("popstate", onPopState);
      release?.();
      release = null;
    }
  };
}
