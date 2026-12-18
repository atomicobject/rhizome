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

function patchPushState() {
  if (patched) return;
  patched = true;

  const push = window.history.pushState.bind(window.history);

  // Every section pushes its own URLs, so the entry is swapped here, once.
  window.history.pushState = (data, unused, url) => {
    if (marked() && url != null) window.history.replaceState(data, unused, url);
    else push(data, unused, url);
  };
}

function hold(): () => void {
  patchPushState();
  holders += 1;

  if (!marked()) window.history.pushState({ ...window.history.state, [MARK]: true }, "");

  return () => {
    holders -= 1;
    // After the caller's own navigation, and after an overlay that opens as
    // this one closes has taken the entry over.
    window.setTimeout(() => {
      if (holders === 0 && marked()) window.history.back();
    });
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
