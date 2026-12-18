// The workbench sidebar's collapsed state and width, shared by every section
// (SPEC-0128). In a browser both persist per origin and follow other tabs. In
// Rhizome Desktop the app owns the collapsed state: it sends it as a page
// command, and once the page has it, the page reports its state through its
// title, so a change made in the page (a shortcut) reaches the app, which
// stores it for every window. The width persists per origin everywhere.
//
// On a phone the sidebar is a drawer over the content (SPEC-0152). It starts
// closed, and opening or closing it lasts only while the page does, so it
// never changes the stored choice a wider window uses.

import { useSyncExternalStore } from "react";

import { decodeJson, isBoolean, isFiniteNumber, isJsonObject } from "../api/parse";
import { inDesktop } from "./desktopHost";
import { overlayBack } from "./overlayBack";
import { clampWidth, isPhone, onPhoneChange, SIDEBAR_RANGE } from "./shellPanes";

export type SidebarState = {
  /** On a phone, whether the drawer is closed. */
  collapsed: boolean;
  width: number;
  /** In Desktop, whether the app has sent its stored choice yet. */
  synced: boolean;
  /** How many times the page itself toggled it; Desktop tells these apart
   * from replies to its own commands. */
  toggles: number;
};

export const SIDEBAR_KEY = "rhizome:workbench:sidebar:v1";

/** Where the Notes shell kept these before the sidebar was shared. */
const LEGACY_KEY = "rhizome:notes:panes:v1";

type Stored = { collapsed?: boolean; width?: number };

function isStored(value: unknown): value is Stored {
  return (
    isJsonObject(value) &&
    (value.collapsed === undefined || isBoolean(value.collapsed)) &&
    (value.width === undefined || isFiniteNumber(value.width))
  );
}

function isLegacy(value: unknown): value is { sidebar?: number; sidebarCollapsed?: boolean } {
  return (
    isJsonObject(value) &&
    (value.sidebar === undefined || isFiniteNumber(value.sidebar)) &&
    (value.sidebarCollapsed === undefined || isBoolean(value.sidebarCollapsed))
  );
}

function readStored(): Stored {
  try {
    const current = decodeJson(localStorage.getItem(SIDEBAR_KEY), isStored);

    if (current) return current;
    const legacy = decodeJson(localStorage.getItem(LEGACY_KEY), isLegacy);

    return legacy ? { collapsed: legacy.sidebarCollapsed, width: legacy.sidebar } : {};
  } catch {
    // Browser storage is optional; the defaults apply.
    return {};
  }
}

function read(): SidebarState {
  const saved = readStored();

  return {
    // Desktop shows the sidebar until the app sends its stored choice.
    collapsed: inDesktop() ? false : (saved.collapsed ?? false),
    width: clampWidth(saved.width ?? SIDEBAR_RANGE.initial, SIDEBAR_RANGE),
    synced: !inDesktop(),
    toggles: 0,
  };
}

let state: SidebarState | null = null;

/** The phone drawer; never stored. */
let drawerOpen = false;

/** What subscribers see: the stored state, or the drawer's on a phone. */
let shown: SidebarState | null = null;

const listeners = new Set<() => void>();

function stored(): SidebarState {
  if (state) return state;
  state = read();

  // Copy carried-over Notes values to the shared key, which the Notes pane
  // store no longer keeps.
  try {
    if (localStorage.getItem(SIDEBAR_KEY) === null) write(state);
  } catch {
    // Browser storage is optional.
  }

  return state;
}

function current(): SidebarState {
  const value = stored();

  if (!isPhone()) return value;

  if (!shown || shown.collapsed === drawerOpen || shown.width !== value.width)
    shown = { ...value, collapsed: !drawerOpen };

  return shown;
}

function emit() {
  for (const listener of listeners) listener();
}

const syncDrawerBack = overlayBack(() => setDrawer(false));

function setDrawer(open: boolean) {
  if (drawerOpen === open) return;
  drawerOpen = open;
  syncDrawerBack(open);
  emit();
}

// A window that becomes a phone, or stops being one, starts from a closed
// drawer and the stored choice.
onPhoneChange(() => {
  drawerOpen = false;
  syncDrawerBack(false);
  emit();
});

function write(next: SidebarState) {
  try {
    localStorage.setItem(
      SIDEBAR_KEY,
      JSON.stringify(
        inDesktop() ? { width: next.width } : { collapsed: next.collapsed, width: next.width },
      ),
    );
  } catch {
    // Browser storage is optional; the choice lasts until reload.
  }
}

function update(next: SidebarState, persist = true) {
  const previous = stored();

  if (
    next.collapsed === previous.collapsed &&
    next.width === previous.width &&
    next.synced === previous.synced &&
    next.toggles === previous.toggles
  )
    return;
  state = next;

  if (persist) write(next);

  emit();
}

// Another tab or window of this origin changed the stored choice. In Desktop
// only the width follows; the app sends the collapsed state.
function onStorage(event: StorageEvent) {
  if (event.key !== SIDEBAR_KEY) return;

  const saved = readStored();
  const width = clampWidth(saved.width ?? SIDEBAR_RANGE.initial, SIDEBAR_RANGE);

  update(
    inDesktop()
      ? { ...stored(), width }
      : { ...stored(), collapsed: saved.collapsed ?? false, width, synced: true },
    false,
  );
}

function subscribe(listener: () => void) {
  if (listeners.size === 0) globalThis.addEventListener?.("storage", onStorage);
  listeners.add(listener);

  return () => {
    listeners.delete(listener);

    if (listeners.size === 0) globalThis.removeEventListener?.("storage", onStorage);
  };
}

/** Show or hide the sidebar, as the user asked. */
export function setSidebarCollapsed(collapsed: boolean) {
  if (isPhone()) {
    setDrawer(!collapsed);

    return;
  }

  const state = stored();

  if (state.collapsed === collapsed) return;
  update({ ...state, collapsed, toggles: state.toggles + 1 });
}

export function toggleSidebar() {
  setSidebarCollapsed(!current().collapsed);
}

export function setSidebarWidth(width: number) {
  update({ ...stored(), width: clampWidth(width, SIDEBAR_RANGE) });
}

/** The app's stored choice, sent as a page command. */
export function applyDesktopSidebar(collapsed: boolean) {
  update({ ...stored(), collapsed, synced: true }, false);
}

export function useWorkbenchSidebar(): SidebarState {
  return useSyncExternalStore(subscribe, current, current);
}

/** Forget the cached state; tests call this after changing storage. */
export function resetSidebarForTests() {
  state = null;
  shown = null;
  drawerOpen = false;
  syncDrawerBack(false);
}
