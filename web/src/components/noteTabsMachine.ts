// Pure state machine behind useNoteTabs. The hook runs the commands; this
// module decides them. Checked against the TLA+ model in
// docs/efforts/2026-12-06-09-32-web-controller-state-machines/materials/note-tabs.
import { noteTabID, locationNodeRef } from "./noteTabIdentity";
import { joinNoteTarget, splitNoteTarget } from "../lib/noteTarget";
import type { NoteTarget } from "../lib/noteTarget";

import type { NodeRef, ViewCatalogEntry } from "../api/types";
import {
  buildNotesLocation,
  NOTES_ROOT_PATH,
  normalizeNotePath,
  parseNotesLocation,
  type NotesLocation,
} from "./notesRoute";
import {
  DEFAULT_SEARCH_FILTERS,
  normalizeSearchFilters,
  normalizeSearchQuery,
  listsNotes,
  searchTabIdentity,
  type SearchFilters,
} from "./searchState";
import {
  activeIdForLocation,
  collectionAvailable,
  collectionForSelection,
  collectionLocation,
  HOME_TAB,
  isCollectionTab,
  isNoteTab,
  isPageTab,
  isSearchTab,
  isViewTab,
  nextActiveAfterClose,
  noteForId,
  openCollectionInto,
  openInto,
  openSearchInto,
  openViewInto,
  sameTabs,
  tabLocation,
  tabsForLocation,
  tabTarget,
  viewLocation,
  withPage,
  withPresentation,
  withTarget,
  type StoredTab,
} from "./noteTabList";
import type { CollectionKind, CollectionTab, Tab, TabOpenMode, ViewTab } from "./useNoteTabs";

export type Url = { readonly pathname: string; readonly search: string; readonly hash: string };

export type HomeLocation = Pick<NotesLocation, "selection" | "presentation" | "viewParams">;

export type OpenOptions = {
  nodeRef?: NodeRef;
  mode?: TabOpenMode;
  /** Adds a history entry although `mode` keeps the tab, as when a phone opens a record over its list. */
  push?: boolean;
  presentation?: string | null;
  nodeId?: string | null;
  nodeKind?: string | null;
  structural?: string | null;
  /** The tab's name until the note loads, when the opener knows it. */
  title?: string;
};

type PendingScroll = { readonly scrollTop: number; readonly identity: string };

export type Vault =
  // No vault name yet, or it was lost. Storage is untouched. Every tab that
  // leaves the strip is recorded so its stored copy stays closed. `acted`
  // records whether a user command changed the strip: then the screen's copy
  // of each tab wins over the stored one, else storage's does. What the
  // address does is navigation, never an edit. `afterDrop` records that a
  // name was known and lost: the old hook then rebuilt the strip from storage
  // whatever the user did, so a search's scroll comes back from storage.
  | {
      readonly phase: "waiting";
      readonly closed: ReadonlySet<string>;
      readonly acted: boolean;
      readonly afterDrop: boolean;
    }
  | { readonly phase: "loaded"; readonly name: string };

export type State = {
  readonly tabs: Tab[];
  /** The address the tabs follow; null until the first one is applied. */
  readonly url: string | null;
  readonly location: NotesLocation;
  readonly notesRoute: boolean;
  readonly desktop: boolean;
  readonly changesAvailable: boolean | null;
  readonly home: HomeLocation;
  readonly vault: Vault;
  /** Search positions waiting for scrolling to settle, under the identity they were recorded for. */
  readonly scroll: ReadonlyMap<string, PendingScroll>;
  /** The lowest search-tab number not handed out in this browser session. */
  readonly searchSequence: number;
  /** The search-tab number last saved; the initial strip's reservation is not saved yet. */
  readonly savedSearchSequence: number;
};

/**
 * The address, and whether the Changes collection can show, as one render saw
 * them. One value so a render that changes both syncs the collections once.
 */
export type Route = { readonly url: Url; readonly changesAvailable: boolean | null };

export type Event =
  | ({ readonly type: "routeChanged" } & Route)
  // A vault change carries its render's route, which applies first, so the
  // strip is built for the address that render shows.
  | ({
      readonly type: "vaultNamed";
      readonly vault: string;
      readonly stored: StoredTab[];
      readonly storedHome: NotesLocation | null;
    } & Route)
  | ({ readonly type: "vaultNameLost" } & Route)
  | { readonly type: "open"; readonly target: NoteTarget; readonly options?: OpenOptions }
  | {
      readonly type: "openSearch";
      readonly query: string;
      readonly filters?: Partial<SearchFilters>;
    }
  | { readonly type: "openCollection"; readonly collection: CollectionKind }
  | {
      readonly type: "openView";
      readonly view: Pick<ViewCatalogEntry, "id"> & Partial<Pick<ViewCatalogEntry, "name">>;
    }
  | {
      readonly type: "refineSearch";
      readonly id: string;
      readonly filters: Partial<SearchFilters>;
      readonly query?: string;
    }
  | { readonly type: "close"; readonly id: string }
  | { readonly type: "activate"; readonly id: string }
  | { readonly type: "markDirty"; readonly target: string; readonly dirty: boolean }
  | { readonly type: "setTitle"; readonly id: string; readonly title: string }
  // `current` is the live address, which can be ahead of the one the tabs follow.
  | {
      readonly type: "setPresentation";
      readonly id: string;
      readonly presentation: string | null;
      readonly current: Url;
    }
  | {
      readonly type: "setFocusedTarget";
      readonly id: string;
      readonly target: string;
      readonly requestedTarget: string;
      readonly current: Url;
    }
  | { readonly type: "searchScrolled"; readonly id: string; readonly scrollTop: number }
  | { readonly type: "scrollSettled" }
  | { readonly type: "pageHidden" };

export type Command =
  | { readonly type: "writeUrl"; readonly url: string; readonly replace: boolean }
  | {
      readonly type: "persist";
      readonly vault: string;
      readonly tabs: Tab[];
      readonly home: HomeLocation;
    }
  | { readonly type: "startScrollTimer" }
  | { readonly type: "cancelScrollTimer" }
  | { readonly type: "saveSearchSequence"; readonly next: number };

const NO_SCROLL: ReadonlyMap<string, PendingScroll> = new Map();

const WAITING: Extract<Vault, { phase: "waiting" }> = {
  phase: "waiting",
  closed: new Set(),
  acted: false,
  afterDrop: false,
};

export function urlKey({ pathname, search, hash }: Url): string {
  return `${pathname}${search}${hash}`;
}

function parseUrl({ pathname, search, hash }: Url): NotesLocation {
  return parseNotesLocation(pathname, search, hash);
}

function withPendingScroll(tabs: Tab[], pending: ReadonlyMap<string, PendingScroll>): Tab[] {
  if (pending.size === 0) return tabs;

  return tabs.map((tab) => {
    const entry = isSearchTab(tab) ? pending.get(tab.id) : undefined;

    return entry &&
      isSearchTab(tab) &&
      tab.scrollTop !== entry.scrollTop &&
      entry.identity === searchTabIdentity(tab.query, tab.filters)
      ? { ...tab, scrollTop: entry.scrollTop }
      : tab;
  });
}

function isNotesRoute(pathname: string): boolean {
  return pathname === NOTES_ROOT_PATH || pathname.startsWith(`${NOTES_ROOT_PATH}/`);
}

/** Home's own location follows the address while the address shows Home or a note under it. */
function homeFor(
  home: HomeLocation,
  location: NotesLocation,
  notesRoute: boolean,
  desktop: boolean,
): HomeLocation {
  const desktopHomeShown = notesRoute && !location.note && location.search == null;

  if (
    (desktop && !desktopHomeShown) ||
    collectionForSelection(location.selection) ||
    location.view
  ) {
    return home;
  }

  return {
    selection: location.selection,
    presentation: location.note ? home.presentation : location.presentation,
    viewParams: location.note || location.search != null ? home.viewParams : location.viewParams,
  };
}

function isHomeLocation(location: NotesLocation): boolean {
  return (
    !location.note &&
    location.search == null &&
    !location.view &&
    !collectionForSelection(location.selection)
  );
}

/** Keys that keep a stored copy of a removed tab closed: its id, and for a search its identity. */
function removalKeys(tab: Tab): string[] {
  return isSearchTab(tab) ? [tab.id, searchTabIdentity(tab.query, tab.filters)] : [tab.id];
}

function recordRemovals(closed: ReadonlySet<string>, before: Tab[], after: Tab[]) {
  const kept = new Set(after.map((tab) => tab.id));
  const removed = before.filter((tab) => !kept.has(tab.id)).flatMap(removalKeys);

  return removed.every((key) => closed.has(key)) ? closed : new Set([...closed, ...removed]);
}

/**
 * Replaces the strip: settles pending search positions, and while waiting
 * records what left it and whether a user command (`byUser`) changed it.
 */
function commit(state: State, requested: Tab[], out: Command[], byUser = false): State {
  const tabs = withPendingScroll(requested, state.scroll);

  if (state.scroll.size > 0) out.push({ type: "cancelScrollTimer" });

  const vault: Vault =
    state.vault.phase === "waiting"
      ? {
          ...state.vault,
          closed: recordRemovals(state.vault.closed, state.tabs, tabs),
          acted: state.vault.acted || byUser,
        }
      : state.vault;

  return { ...state, tabs, scroll: NO_SCROLL, vault };
}

function commitIfChanged(state: State, tabs: Tab[], out: Command[], byUser = false): State {
  return sameTabs(tabs, state.tabs) ? state : commit(state, tabs, out, byUser);
}

function flushScroll(state: State, out: Command[]): State {
  if (state.scroll.size === 0) return state;
  out.push({ type: "cancelScrollTimer" });

  return commitIfChanged(
    { ...state, scroll: NO_SCROLL },
    withPendingScroll(state.tabs, state.scroll),
    out,
  );
}

function writeUrl(out: Command[], url: string, replace = false) {
  out.push({ type: "writeUrl", url, replace });
}

function initialHome(location: NotesLocation): HomeLocation {
  if (collectionForSelection(location.selection) || location.view) {
    return { selection: { kind: "all" } };
  }

  return {
    selection: location.selection,
    presentation: location.note ? null : location.presentation,
    viewParams: location.note || location.search != null ? null : location.viewParams,
  };
}

export function initialState(
  url: Url,
  changesAvailable: boolean | null,
  desktop: boolean,
  searchSequence: number,
): State {
  const location = parseUrl(url);
  const { tabs, sequence } = tabsForLocation(location, changesAvailable, [], searchSequence);

  return {
    tabs,
    url: null,
    location,
    notesRoute: isNotesRoute(url.pathname),
    desktop,
    changesAvailable,
    home: initialHome(location),
    vault: WAITING,
    scroll: NO_SCROLL,
    searchSequence: sequence,
    savedSearchSequence: searchSequence,
  };
}

/** The tab the address shows: Home when it names no open tab. */
export function activeIdOf(state: State): string {
  return activeIdForLocation(state.tabs, state.location);
}

// ---- Address effects, in the order the address applies them ----

function syncCollections(state: State, out: Command[]): State {
  const { location, changesAvailable } = state;
  const selected = collectionForSelection(location.selection);
  const requested = location.note || location.search != null ? null : selected;

  let tabs = state.tabs.filter(
    (tab) => !isCollectionTab(tab) || collectionAvailable(tab.collection, changesAvailable),
  );

  if (requested && collectionAvailable(requested, changesAvailable)) {
    const opened = openCollectionInto(
      tabs,
      requested,
      requested === "issues"
        ? { issueScope: location.issueScope, issueKey: location.issueKey }
        : undefined,
    );

    tabs = withPageParams(opened, location);
  }

  const next = commitIfChanged(state, tabs, out);

  if (selected === "modified" && changesAvailable === false) {
    writeUrl(out, buildNotesLocation(next.home), true);
  }

  return next;
}

function syncNote(state: State, prev: NotesLocation | null, out: Command[]): State {
  const { location } = state;

  if (!location.note) return state;
  const path = normalizeNotePath(location.note);
  const ref = locationNodeRef(location);
  const left = prev && noteForId(state.tabs, activeIdForLocation(state.tabs, prev));

  const opened = openInto(
    state.tabs,
    left?.id ?? HOME_TAB.id,
    { path: location.note, query: location.query, fragment: location.fragment },
    // Back to a record whose tab another one took returns it to that tab.
    left?.key ? "replace" : "activate",
    ref,
  );

  const id = noteTabID(path, ref);
  const targeted = withTarget(opened.tabs, path, location.query, location.fragment, false, id);

  const tabs = withPresentation(targeted, id, {
    ...location,
    presentation: location.presentation ?? null,
    viewParams: location.viewParams ?? null,
    nodeRef: location.nodeKind
      ? {
          notePath: location.note,
          kind: location.nodeKind,
          nodeId: location.nodeId ?? undefined,
          fragment: location.fragment ?? undefined,
          structuralFingerprint: location.structural ?? undefined,
        }
      : undefined,
  });

  return commitIfChanged(state, tabs, out);
}

// Going back to Home (All notes, a type, or a group) closes the page it replaces.
function syncHome(state: State, out: Command[]): State {
  if (!isHomeLocation(state.location)) return state;
  const tabs = withPage(state.tabs, null);

  return tabs === state.tabs ? state : commit(state, tabs, out);
}

/** Keeps the address's view params, such as the open record, on the page it shows. */
function withPageParams(
  { tabs, activeId }: { tabs: Tab[]; activeId: string },
  { viewParams = null }: NotesLocation,
): Tab[] {
  return tabs.map((tab) =>
    tab.id === activeId && isPageTab(tab) && !(isCollectionTab(tab) && tab.collection === "issues")
      ? { ...tab, viewParams }
      : tab,
  );
}

function syncView(state: State, out: Command[]): State {
  const { location } = state;

  if (!location.view) return state;
  const result = openViewInto(state.tabs, location.view);

  return commitIfChanged(state, withPageParams(result, location), out);
}

function syncSearch(state: State, out: Command[]): State {
  const { location } = state;

  if (location.search == null) return state;

  const result = openSearchInto(
    state.tabs,
    state.searchSequence,
    location.search,
    location.searchFilters,
    location.searchTabID,
  );

  const next = commitIfChanged(state, withPageParams(result, location), out);

  if (!location.searchTabID) {
    const filters = location.searchFilters ?? DEFAULT_SEARCH_FILTERS;

    writeUrl(
      out,
      buildNotesLocation({
        selection: location.selection,
        search: location.search,
        scope: filters.scope,
        noteType: filters.noteType,
        folder: filters.folder,
        searchTabID: result.activeId,
        viewParams: location.viewParams,
      }),
      true,
    );
  }

  return { ...next, searchSequence: result.sequence };
}

const noteKeys = [
  "note",
  "query",
  "fragment",
  "presentation",
  "nodeId",
  "nodeKind",
  "structural",
  "viewParams",
] as const;

const viewKeys = ["view", "viewParams"] as const;

function changed(
  prev: NotesLocation | null,
  next: NotesLocation,
  keys: readonly (keyof NotesLocation)[],
): boolean {
  return prev === null || keys.some((key) => prev[key] !== next[key]);
}

/** Brings the strip in line with the address; `prev` is the one already applied, or null for none. */
function followAddress(state: State, prev: NotesLocation | null, out: Command[]): State {
  let next = syncCollections(state, out);

  if (changed(prev, next.location, noteKeys)) next = syncNote(next, prev, out);
  next = syncHome(next, out);

  if (changed(prev, next.location, viewKeys)) next = syncView(next, out);

  return syncSearch(next, out);
}

/** Points the state at a route without bringing the strip in line with it. */
function locate(state: State, { url, changesAvailable }: Route): State {
  if (urlKey(url) === state.url) return { ...state, changesAvailable };
  const location = parseUrl(url);
  const notesRoute = isNotesRoute(url.pathname);

  return {
    ...state,
    changesAvailable,
    url: urlKey(url),
    location,
    notesRoute,
    home: homeFor(state.home, location, notesRoute, state.desktop),
  };
}

function applyRoute(state: State, route: Route, out: Command[]): State {
  const next = locate(state, route);

  if (next.url !== state.url) {
    return followAddress(next, state.url === null ? null : state.location, out);
  }

  return next.changesAvailable === state.changesAvailable ? state : syncCollections(next, out);
}

// ---- The vault name ----

function storedHomeFor(stored: NotesLocation | null): HomeLocation | null {
  if (
    !stored ||
    stored.note ||
    stored.search != null ||
    stored.view ||
    collectionForSelection(stored.selection)
  ) {
    return null;
  }

  return {
    selection: stored.selection,
    presentation: stored.presentation,
    viewParams: stored.viewParams,
  };
}

function uniqueById<T extends Tab>(tabs: T[]): T[] {
  const seen = new Set<string>();

  return tabs.filter((tab) => {
    if (seen.has(tab.id)) return false;
    seen.add(tab.id);

    return true;
  });
}

/** A title the screen learned while the vault loaded; a view's own id is only a placeholder. */
function liveTitle(tab: Tab): string | undefined {
  if (isNoteTab(tab)) return tab.title;

  return isViewTab(tab) && tab.title !== tab.viewId ? tab.title : undefined;
}

type Screen = Pick<Extract<Vault, { phase: "waiting" }>, "acted" | "afterDrop"> & {
  readonly tabs: Tab[];
};

const identityOf = (tab: Tab) =>
  isSearchTab(tab) ? searchTabIdentity(tab.query, tab.filters) : null;

/** One tab under two copies: the same id, or for searches the same query and filters. */
function sameTab(left: Tab, right: Tab): boolean {
  return left.id === right.id || (isSearchTab(left) && identityOf(left) === identityOf(right));
}

/**
 * The copy of `tab` to keep when the screen also has it: the screen's when a
 * user command changed the strip while waiting or storage lacks the tab, else
 * storage's. Either way a title the screen learned wins, and storage's fills a
 * placeholder. A search's scroll follows the old hook: the screen's copy
 * keeps its own when a user command made it win before the first load, else
 * the search takes storage's scroll for the same search, and the screen's only
 * when storage lacks it. Scroll events cannot tell the user from a layout clamp.
 */
function restoredCopy(tab: Tab, screen: Screen, stored: StoredTab[]): Tab {
  const live = screen.tabs.find((candidate) => sameTab(candidate, tab));

  if (!live) return tab;
  const copy = screen.acted || !stored.some((saved) => sameTab(saved, tab)) ? live : tab;

  if (isSearchTab(copy) && (screen.afterDrop || !screen.acted)) {
    // Only a copy of this same search under this id counts: older sessions can
    // hold it under another id, and the address can give this id another search.
    // Exact query, not the case-folded identity: the address treats a case
    // change as a new search and starts it at the top.
    const same = (other: Tab) =>
      other.id === tab.id &&
      isSearchTab(other) &&
      other.query === copy.query &&
      identityOf(other) === identityOf(copy);

    const source = stored.find(same) ?? (same(live) ? live : copy);

    return isSearchTab(source) && source.scrollTop !== copy.scrollTop
      ? { ...copy, scrollTop: source.scrollTop }
      : copy;
  }

  if (!isNoteTab(copy) && !isViewTab(copy)) return copy;
  const title = liveTitle(live) ?? (isNoteTab(tab) || isViewTab(tab) ? tab.title : undefined);

  return title === undefined || title === copy.title ? copy : { ...copy, title };
}

/**
 * The strip once the vault name is known. Stored tabs come back in their
 * stored order, minus the ones closed while waiting. When `screen` holds the
 * strip shown while waiting, its tabs stay too: notes the store lacks follow
 * the stored ones, and under a note its page stays as the page the note was
 * opened from. Without it (another vault), only the address and storage count.
 */
function restoredTabs(
  state: State,
  stored: StoredTab[],
  screen: Screen | null,
): Pick<State, "tabs" | "searchSequence"> {
  const { location } = state;
  const base = tabsForLocation(location, state.changesAvailable, stored, state.searchSequence);
  const shown = location.note ? screen?.tabs.find(isPageTab) : undefined;

  const page = shown
    ? (stored.find((tab) => sameTab(tab, shown)) ?? shown)
    : (base.tabs.find(isPageTab) ?? null);

  const notes = uniqueById([
    ...stored.filter(isNoteTab),
    ...(screen?.tabs ?? []).filter(isNoteTab),
    ...base.tabs.filter(isNoteTab),
  ]);

  const tabs = [HOME_TAB, ...(page ? [page] : []), ...notes];

  return {
    tabs: screen ? tabs.map((tab) => restoredCopy(tab, screen, stored)) : tabs,
    searchSequence: base.sequence,
  };
}

function nameVault(
  state: State,
  event: Extract<Event, { type: "vaultNamed" }>,
  out: Command[],
): State {
  if (state.vault.phase === "loaded" && state.vault.name === event.vault) return state;
  // The strip is rebuilt for this render's address, which then applies once.
  const routed = locate(state, event);
  const waiting = routed.vault.phase === "waiting" ? routed.vault : null;

  // A different vault starts from its own stored tabs; a vault that was
  // waiting keeps what is on screen and what left it stays closed.
  const kept = waiting
    ? event.stored.filter((tab) => !removalKeys(tab).some((key) => waiting.closed.has(key)))
    : event.stored;

  const { location, notesRoute } = routed;

  // Home's own location (its subject, view, and params) comes back with the
  // tabs when the address shows another tab or another section.
  const storedHome =
    !notesRoute || !isHomeLocation(location) ? storedHomeFor(event.storedHome) : null;

  const { tabs, searchSequence } = restoredTabs(
    routed,
    kept,
    waiting && { ...waiting, tabs: routed.tabs },
  );

  const loaded: State = {
    ...routed,
    vault: { phase: "loaded", name: event.vault },
    home: homeFor(storedHome ?? routed.home, location, notesRoute, routed.desktop),
    searchSequence,
  };

  // The address wins over storage for the tab it shows.
  return followAddress(commit(loaded, tabs, out), null, out);
}

// ---- Tab commands ----

function open(
  state: State,
  { target, options = {} }: Extract<Event, { type: "open" }>,
  out: Command[],
): State {
  const path = normalizeNotePath(target.path);

  if (!path) return state;
  const mode = options.mode || "activate";

  const ref =
    options.nodeRef ??
    locationNodeRef({
      note: path,
      fragment: target.fragment,
      nodeKind: options.nodeKind,
      nodeId: options.nodeId,
      structural: options.structural,
    });

  const { tabs: openedTabs } = openInto(
    state.tabs,
    activeIdOf(state),
    { path, query: target.query, fragment: target.fragment },
    mode,
    ref,
    options.title,
  );

  const id = noteTabID(path, ref);

  const next = commit(
    state,
    withPresentation(openedTabs, id, { ...options, nodeRef: ref }),
    out,
    true,
  );

  if (mode === "beside") return next;
  const opened = noteForId(next.tabs, id);

  writeUrl(
    out,
    buildNotesLocation({
      selection: state.location.selection,
      note: path,
      query: opened?.query ?? target.query,
      fragment: target.fragment,
      presentation: opened?.presentation,
      nodeId: opened?.nodeId,
      nodeKind: opened?.nodeKind,
      structural: opened?.structural,
    }),
    mode === "replace" && !options.push,
  );

  return next;
}

function openSearch(
  state: State,
  query: string,
  filters: Partial<SearchFilters> | undefined,
  out: Command[],
): State {
  const normalizedQuery = normalizeSearchQuery(query);
  const effectiveFilters = normalizeSearchFilters(filters);

  if (!normalizedQuery && !listsNotes(effectiveFilters)) return state;

  const result = openSearchInto(
    state.tabs,
    state.searchSequence,
    normalizedQuery,
    effectiveFilters,
  );

  const next = commit(state, result.tabs, out, true);

  writeUrl(
    out,
    buildNotesLocation({
      selection: state.location.selection,
      search: normalizedQuery,
      scope: effectiveFilters.scope,
      noteType: effectiveFilters.noteType,
      folder: effectiveFilters.folder,
      searchTabID: result.activeId,
    }),
  );

  return { ...next, searchSequence: result.sequence };
}

function openCollection(state: State, collection: CollectionKind, out: Command[]): State {
  if (collection === "modified" && state.changesAvailable !== true) return state;
  const result = openCollectionInto(state.tabs, collection);
  const next = commit(state, result.tabs, out, true);

  const tab = result.tabs.find(
    (candidate): candidate is CollectionTab =>
      isCollectionTab(candidate) && candidate.collection === collection,
  );

  if (tab) writeUrl(out, collectionLocation(tab));

  return next;
}

function openView(
  state: State,
  view: Extract<Event, { type: "openView" }>["view"],
  out: Command[],
): State {
  const result = openViewInto(state.tabs, view.id, view.name);
  const next = commit(state, result.tabs, out, true);

  const tab = result.tabs.find(
    (candidate): candidate is ViewTab => isViewTab(candidate) && candidate.id === result.activeId,
  );

  if (tab) writeUrl(out, viewLocation(tab));

  return next;
}

function refineSearch(
  state: State,
  { id, filters, query }: Extract<Event, { type: "refineSearch" }>,
  out: Command[],
): State {
  const current = state.tabs.find((tab) => tab.id === id);

  if (!current || !isSearchTab(current)) return state;
  const effectiveFilters = normalizeSearchFilters(filters);
  const nextQuery = query === undefined ? current.query : normalizeSearchQuery(query);

  if (!nextQuery && !listsNotes(effectiveFilters)) return state;
  const identity = searchTabIdentity(nextQuery, effectiveFilters);

  if (identity === searchTabIdentity(current.query, current.filters)) return state;

  const collision = state.tabs.find(
    (tab) =>
      isSearchTab(tab) && tab.id !== id && searchTabIdentity(tab.query, tab.filters) === identity,
  );

  const tabs = collision
    ? state.tabs.filter((tab) => tab.id !== id)
    : state.tabs.map((tab) =>
        tab.id === id && isSearchTab(tab)
          ? { ...tab, query: nextQuery, filters: effectiveFilters, scrollTop: 0 }
          : tab,
      );

  const next = commit(state, tabs, out, true);

  writeUrl(
    out,
    buildNotesLocation({
      selection: state.location.selection,
      search: nextQuery,
      scope: effectiveFilters.scope,
      noteType: effectiveFilters.noteType,
      folder: effectiveFilters.folder,
      searchTabID: collision?.id ?? id,
    }),
  );

  return next;
}

function activate(state: State, id: string, out: Command[]): State {
  const tab = state.tabs.find((candidate) => candidate.id === id);

  if (!tab || activeIdOf(state) === id) return state;

  writeUrl(
    out,
    tab.kind === "home"
      ? buildNotesLocation(state.home)
      : tabLocation(tab, state.location.selection),
  );

  return state;
}

function close(state: State, id: string, out: Command[]): State {
  const closedIndex = state.tabs.findIndex((tab) => tab.id === id);

  if (closedIndex < 1) return state;
  const wasActive = activeIdOf(state) === id;
  const nextActiveId = nextActiveAfterClose(state.tabs, closedIndex);

  const next = commit(
    state,
    state.tabs.filter((_, index) => index !== closedIndex),
    out,
    true,
  );

  if (!wasActive) return next;
  const nextTab = next.tabs.find((candidate) => candidate.id === nextActiveId);
  const closedTab = state.tabs[closedIndex];

  const selection =
    isCollectionTab(closedTab) || isViewTab(closedTab)
      ? state.home.selection
      : state.location.selection;

  writeUrl(
    out,
    !nextTab || nextTab.kind === "home"
      ? buildNotesLocation(state.home)
      : tabLocation(nextTab, selection),
    true,
  );

  return next;
}

function markDirty(state: State, target: string, dirty: boolean, out: Command[]): State {
  const path = normalizeNotePath(splitNoteTarget(target).path);

  if (!path) return state;

  const tabs = state.tabs.map((tab) =>
    isNoteTab(tab) && tab.path === path && tab.dirty !== dirty ? { ...tab, dirty } : tab,
  );

  return commitIfChanged(state, tabs, out, true);
}

function setTitle(state: State, id: string, title: string, out: Command[]): State {
  const index = state.tabs.findIndex((tab) => tab.id === id);
  const tab = state.tabs[index];

  if (index < 0 || !tab || (!isNoteTab(tab) && !isViewTab(tab)) || tab.title === title) {
    return state;
  }

  const tabs = [...state.tabs];
  tabs[index] = { ...tab, title };

  return commit(state, tabs, out);
}

function setPresentation(
  state: State,
  { id, presentation, current }: Extract<Event, { type: "setPresentation" }>,
  out: Command[],
): State {
  const tab = noteForId(state.tabs, id);

  if (!tab) return state;

  const next = commit(
    state,
    state.tabs.map((candidate) => (candidate.id === id ? { ...tab, presentation } : candidate)),
    out,
  );

  const shown = parseUrl(current);

  if (shown.note && noteTabID(normalizeNotePath(shown.note), locationNodeRef(shown)) === tab.id) {
    writeUrl(out, buildNotesLocation({ ...shown, presentation }), true);
  }

  return next;
}

function setFocusedTarget(
  state: State,
  { id, target, requestedTarget, current }: Extract<Event, { type: "setFocusedTarget" }>,
  out: Command[],
): State {
  const tab = noteForId(state.tabs, id);

  if (!tab || tabTarget(tab) !== requestedTarget) return state;
  const parsed = splitNoteTarget(target);

  if (normalizeNotePath(parsed.path) !== tab.path) return state;
  // Focus resolution may only return a canonical fragment. Preserve the
  // active document query when the resolver omits it.
  const query = parsed.query ?? tab.query ?? null;

  const next = commitIfChanged(
    state,
    withTarget(state.tabs, tab.path, query, parsed.fragment, false, id),
    out,
  );

  const shown = parseUrl(current);

  if (
    shown.note &&
    noteTabID(normalizeNotePath(shown.note), locationNodeRef(shown)) === tab.id &&
    joinNoteTarget({ path: tab.path, query: shown.query, fragment: shown.fragment }) ===
      requestedTarget
  ) {
    writeUrl(
      out,
      buildNotesLocation({
        selection: shown.selection,
        note: tab.path,
        query,
        fragment: parsed.fragment,
        presentation: shown.presentation,
        nodeId: shown.nodeId,
        nodeKind: shown.nodeKind,
        structural: shown.structural,
        viewParams: shown.viewParams,
      }),
      true,
    );
  }

  return next;
}

function scrolled(state: State, id: string, scrollTop: number, out: Command[]): State {
  const tab = state.tabs.find((candidate) => candidate.id === id);

  if (!tab || !isSearchTab(tab)) return state;
  out.push({ type: "startScrollTimer" });
  const identity = searchTabIdentity(tab.query, tab.filters);

  return { ...state, scroll: new Map(state.scroll).set(id, { scrollTop, identity }) };
}

function reduce(state: State, event: Event, out: Command[]): State {
  switch (event.type) {
    case "routeChanged":
      return applyRoute(state, event, out);
    case "vaultNamed":
      return nameVault(state, event, out);
    case "vaultNameLost": {
      if (state.vault.phase === "waiting") return state;
      const routed = locate(state, event);

      // The strip shrinks to the address; the next name merges storage back in.
      const reset = tabsForLocation(
        routed.location,
        routed.changesAvailable,
        [],
        routed.searchSequence,
      );

      const lost: State = {
        ...commit(routed, reset.tabs, out),
        vault: { ...WAITING, afterDrop: true },
        searchSequence: reset.sequence,
      };

      return followAddress(lost, null, out);
    }

    case "open":
      return open(state, event, out);
    case "openSearch":
      return openSearch(state, event.query, event.filters, out);
    case "openCollection":
      return openCollection(state, event.collection, out);
    case "openView":
      return openView(state, event.view, out);
    case "refineSearch":
      return refineSearch(state, event, out);
    case "close":
      return close(state, event.id, out);
    case "activate":
      return activate(state, event.id, out);
    case "markDirty":
      return markDirty(state, event.target, event.dirty, out);
    case "setTitle":
      return setTitle(state, event.id, event.title, out);
    case "setPresentation":
      return setPresentation(state, event, out);
    case "setFocusedTarget":
      return setFocusedTarget(state, event, out);
    case "searchScrolled":
      return scrolled(state, event.id, event.scrollTop, out);
    case "scrollSettled":
      return flushScroll(state, out);
    case "pageHidden":
      return state.vault.phase === "loaded" ? flushScroll(state, out) : state;
  }
}

export function step(state: State, event: Event): readonly [State, readonly Command[]] {
  const out: Command[] = [];
  let next = reduce(state, event, out);

  // Leaving a search commits its pending position before it can be reactivated.
  if (activeIdOf(next) !== activeIdOf(state)) next = flushScroll(next, out);

  if (next.searchSequence > next.savedSearchSequence) {
    out.push({ type: "saveSearchSequence", next: next.searchSequence });
    next = { ...next, savedSearchSequence: next.searchSequence };
  }

  if (
    next.vault.phase === "loaded" &&
    (next.vault !== state.vault || next.tabs !== state.tabs || next.home !== state.home)
  ) {
    out.push({ type: "persist", vault: next.vault.name, tabs: next.tabs, home: next.home });
  }

  return [next, out];
}
