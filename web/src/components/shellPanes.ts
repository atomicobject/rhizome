import { useCallback, useEffect, useState, useSyncExternalStore } from "react";

import { decodeJson, isBoolean, isFiniteNumber, isJsonObject } from "../api/parse";
import { inDesktop } from "./desktopViewState";
import { overlayBack } from "./overlayBack";

export type PanelRange = { min: number; max: number; initial: number };

export const SIDEBAR_RANGE: PanelRange = { min: 200, max: 400, initial: 264 };

export const PANE_RANGE: PanelRange = { min: 280, max: 720, initial: 380 };

/** Below this width the right pane starts collapsed and opens over the content. */
export const NARROW_QUERY = "(max-width: 1199px)";

/**
 * A phone, or a short touch window such as a phone on its side: one surface at
 * a time, with the sidebar and the right pane as overlays (SPEC-0152).
 */
export const PHONE_QUERY = "(max-width: 760px), (pointer: coarse) and (max-height: 500px)";

/** Rhizome Desktop keeps its layout however narrow its window is. */
export function isPhone(): boolean {
  return !inDesktop() && (globalThis.matchMedia?.(PHONE_QUERY).matches ?? false);
}

export function usePhone(): boolean {
  return useMediaQuery(PHONE_QUERY) && !inDesktop();
}

const phoneListeners = new Set<() => void>();

/** Runs `listener` when the window becomes or stops being a phone. */
export function onPhoneChange(listener: () => void) {
  phoneListeners.add(listener);
}

function syncVisualViewport() {
  const root = document.documentElement;
  const viewport = window.visualViewport;

  if (!isPhone() || !viewport || viewport.scale > 1.05) {
    root.style.removeProperty("--phone-viewport-height");
    root.style.removeProperty("--phone-viewport-top");

    return;
  }

  root.style.setProperty("--phone-viewport-height", `${Math.round(viewport.height)}px`);
  root.style.setProperty("--phone-viewport-top", `${Math.round(viewport.offsetTop)}px`);
}

/**
 * Styles select on the attribute, not the media query, so they follow isPhone.
 * Runs when the query changes; tests call it after changing matchMedia.
 */
export function syncPhone() {
  document.documentElement.toggleAttribute("data-phone", isPhone());
  syncVisualViewport();

  for (const listener of phoneListeners) listener();
}

if (typeof document !== "undefined") {
  document.documentElement.toggleAttribute("data-phone", isPhone());
  syncVisualViewport();
  globalThis.matchMedia?.(PHONE_QUERY).addEventListener("change", syncPhone);
  window.visualViewport?.addEventListener("resize", syncVisualViewport);
  window.visualViewport?.addEventListener("scroll", syncVisualViewport);
}

const STORAGE_KEY = "rhizome:notes:panes:v1";

type PaneLayout = {
  pane: number;
  paneCollapsed: boolean;
  /** PROTOTYPE: the pane shows its Chat tab instead of the section's own. */
  chat: boolean;
  /** The reader opened the pane beside a note's view, which starts it closed. */
  viewPaneOpen: boolean;
};

export function clampWidth(value: number, range: PanelRange): number {
  return Math.round(Math.min(range.max, Math.max(range.min, value)));
}

function isLayout(value: unknown): value is Partial<PaneLayout> {
  return (
    isJsonObject(value) &&
    (value.pane === undefined || isFiniteNumber(value.pane)) &&
    (value.paneCollapsed === undefined || isBoolean(value.paneCollapsed)) &&
    (value.chat === undefined || isBoolean(value.chat)) &&
    (value.viewPaneOpen === undefined || isBoolean(value.viewPaneOpen))
  );
}

// The pane's width, collapsed state, and tab are per browser origin, like the
// other shell layout choices. The sidebar's live in sidebarState.ts.
function readLayout(): PaneLayout {
  let stored: Partial<PaneLayout> = {};

  try {
    stored = decodeJson(window.localStorage.getItem(STORAGE_KEY), isLayout) ?? {};
  } catch {
    // Browser storage is optional; the defaults apply.
  }

  return {
    pane: clampWidth(stored.pane ?? PANE_RANGE.initial, PANE_RANGE),
    paneCollapsed: stored.paneCollapsed ?? false,
    chat: stored.chat ?? false,
    viewPaneOpen: stored.viewPaneOpen ?? false,
  };
}

export function useMediaQuery(query: string): boolean {
  const [matches, setMatches] = useState(() => window.matchMedia?.(query).matches ?? false);

  useEffect(() => {
    const list = window.matchMedia?.(query);

    if (!list) return;
    const update = () => setMatches(list.matches);
    update();
    list.addEventListener("change", update);

    return () => list.removeEventListener("change", update);
  }, [query]);

  return matches;
}

// One pane for the whole app, so every section and the top bar's toggle share
// this state. The narrow overlay's open flag is shared too.
// `own` says whether the shown section has something of its own for the pane,
// a note's context or a selected record. Without it the pane shows only once
// the person chooses Chat, so Home and other sections keep their width.
// `viewPage` says the shown note is a view (a starter's page), which takes the
// full width until the reader opens the pane there (`viewPaneOpen`).
type PaneState = PaneLayout & { overlayOpen: boolean; own: boolean; viewPage: boolean };

let state: PaneState | null = null;

let lastNarrow: boolean | null = null;

const listeners = new Set<() => void>();

function current(): PaneState {
  state ??= { ...readLayout(), overlayOpen: false, own: false, viewPage: false };

  return state;
}

const stored = ({ pane, paneCollapsed, chat, viewPaneOpen }: PaneLayout) =>
  JSON.stringify({ pane, paneCollapsed, chat, viewPaneOpen });

function update(change: (value: PaneState) => Partial<PaneState>) {
  const value = current();
  state = { ...value, ...change(value) };

  // Only the layout persists; what the shown page reports does not.
  try {
    if (stored(state) !== stored(value)) window.localStorage.setItem(STORAGE_KEY, stored(state));
  } catch {
    // Browser storage is optional; the layout lasts until reload.
  }

  syncPaneBack(state.overlayOpen && isPhone());

  for (const listener of listeners) listener();
}

const closeOverlay = () => {
  if (current().overlayOpen) update(() => ({ overlayOpen: false }));
};

/** Closes the narrow/phone right-pane overlay without changing desktop's stored preference. */
export const closePaneOverlay = closeOverlay;

const syncPaneBack = overlayBack(closeOverlay);

// The overlay is a side sheet above the phone width and a full sheet below it.
onPhoneChange(closeOverlay);

function subscribe(listener: () => void) {
  listeners.add(listener);

  return () => listeners.delete(listener);
}

/** Whether the wide pane is chosen open where it is shown now. */
const wideOpen = (value: PaneLayout & { viewPage: boolean }) =>
  value.viewPage ? value.viewPaneOpen : !value.paneCollapsed;

/** Opens or closes the pane: the overlay when narrow, else the choice for this kind of page. */
function choose(value: PaneState, open: boolean, narrow: boolean): Partial<PaneState> {
  if (narrow) return { overlayOpen: open };

  return value.viewPage ? { viewPaneOpen: open } : { paneCollapsed: !open };
}

/** Opens or closes the pane, honoring the narrow overlay. */
export function togglePaneOpen(narrow = window.matchMedia?.(NARROW_QUERY).matches ?? false) {
  update((value) => {
    const open = narrow ? value.overlayOpen : wideOpen(value);

    if ((value.own || value.chat) && open) return choose(value, false, narrow);

    // Opening where the section has nothing of its own opens Chat.
    const change = choose(value, true, narrow);

    if (!value.own) change.chat = true;

    return change;
  });
}

/** Shows the pane on its Chat tab, or closes it when Chat is already showing. */
export function toggleChat(
  showing: boolean,
  narrow = window.matchMedia?.(NARROW_QUERY).matches ?? false,
) {
  update((value) => {
    if (showing) return choose(value, false, narrow);

    return { chat: true, ...choose(value, true, narrow) };
  });
}

/** The shown section says whether it has a note's context or a record for the pane. */
export function setPaneOwnContent(own: boolean) {
  if (current().own !== own) update(() => ({ own }));
}

export function openRecordPane() {
  const narrow = window.matchMedia?.(NARROW_QUERY).matches ?? false;
  update((value) => ({ chat: false, ...choose(value, true, narrow) }));
}

/**
 * The shown note is a view, such as a starter's page for a spec. The pane
 * starts closed there, so the view has the width it was designed for; the
 * reader's opening or closing it there is remembered for every such page.
 */
export function setPaneViewPage(viewPage: boolean) {
  if (current().viewPage !== viewPage) update(() => ({ viewPage }));
}

export function setPaneChat(chat: boolean) {
  update(() => ({ chat }));
}

/**
 * The app's one right pane. Its width, tab, and the user's explicit collapse
 * choice persist, with a separate choice beside a note's view; below 1200px
 * it ignores the stored choice, starts collapsed, and opens as an overlay.
 */
export function useShellPanes() {
  const layout = useSyncExternalStore(subscribe, current, current);
  const narrow = useMediaQuery(NARROW_QUERY);

  // Crossing the breakpoint either way starts the overlay closed. Every
  // consumer runs this, so only a change from the width last seen counts; a
  // pane mounting in another section must not close it.
  useEffect(() => {
    if (narrow === lastNarrow) return;
    lastNarrow = narrow;

    if (current().overlayOpen) update(() => ({ overlayOpen: false }));
  }, [narrow]);

  const setPaneWidth = useCallback(
    (width: number) => update(() => ({ pane: clampWidth(width, PANE_RANGE) })),
    [],
  );

  return {
    paneWidth: layout.pane,
    paneCollapsed:
      !(layout.own || layout.chat) || (narrow ? !layout.overlayOpen : !wideOpen(layout)),
    /**
     * Chat is the chosen tab and the pane is open. The Chat-only pane shows on
     * this alone, so a section's report of its own content, which lags a
     * render behind navigation, never flashes it open.
     */
    chatOpen: layout.chat && (narrow ? layout.overlayOpen : wideOpen(layout)),
    /** The pane, when open, covers the content instead of narrowing it. */
    paneOverlay: narrow,
    /** Whether the user opened the right pane beside a note's custom view. */
    viewPaneOpen: narrow ? layout.overlayOpen : layout.viewPaneOpen,
    chat: layout.chat,
    setPaneWidth,
  };
}

/** Forget the cached state; tests call this after changing storage. */
export function resetPanesForTests() {
  syncPaneBack(false);
  state = null;
  lastNarrow = null;
}
