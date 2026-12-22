import { splitNoteTarget } from "../lib/noteTarget";
import type { NoteTarget } from "../lib/noteTarget";
import { isString } from "../api/parse";
import { useEffect, useLayoutEffect, useMemo, useState, useSyncExternalStore } from "react";

import type { NodeRef, ViewCatalogEntry } from "../api/types";
import { inDesktop, notifyDesktopViewState } from "./desktopHost";
import {
  legacyStoredTabsForVault,
  parseStoredTabs,
  serializeTabs,
  storedHomeForVault,
  storedTabsForVault,
} from "./noteTabStorage";
import {
  buildNotesLocation,
  normalizeNotePath,
  parseNotesLocation,
  type NotesLocation,
} from "./notesRoute";
import { notifyLocationChange, useLocationSnapshot } from "./locationStore";
import type { SearchFilters } from "./searchState";
import { HOME_TAB, isNoteTab } from "./noteTabList";
import {
  activeIdOf,
  initialState,
  step,
  urlKey,
  type Command,
  type Event as MachineEvent,
  type HomeLocation,
  type OpenOptions,
  type Route,
  type State,
  type Url,
} from "./noteTabsMachine";

export type HomeTab = { id: "home"; kind: "home" };

export type CollectionKind = "issues" | "modified";

type ProblemsTab = {
  id: "collection:issues";
  kind: "collection";
  collection: "issues";
  issueScope: NotesLocation["issueScope"];
  issueKey: NotesLocation["issueKey"];
};

type ModifiedTab = {
  id: "collection:modified";
  kind: "collection";
  collection: "modified";
  viewParams?: string | null;
};

export type CollectionTab = ProblemsTab | ModifiedTab;

export type NoteTab = {
  id: string;
  /** Names the tab's page on screen, when the tab took another's place and so its page. */
  key?: string;
  kind: "note";
  path: string;
  dirty: boolean;
  title?: string;
  query?: string | null;
  fragment?: string | null;
  nodeRef?: NodeRef;
  presentation?: string | null;
  nodeId?: string | null;
  nodeKind?: string | null;
  structural?: string | null;
  /** The shown view's param values, restored when the tab is shown again (SPEC-0135 R6a). */
  viewParams?: string | null;
};

export type SearchTab = {
  id: string;
  kind: "search";
  query: string;
  filters: SearchFilters;
  scrollTop: number;
  viewParams?: string | null;
};

export type ViewTab = {
  id: string;
  kind: "view";
  viewId: string;
  title: string;
  viewParams?: string | null;
};

export type Tab = HomeTab | CollectionTab | NoteTab | SearchTab | ViewTab;

export type OpenMode = "activate" | "beside";

/** `replace` takes the open note's own tab and history entry, as when moving through its records. */
export type TabOpenMode = OpenMode | "replace";

export function openModeFor(event: { metaKey: boolean; ctrlKey: boolean }): OpenMode {
  return event.metaKey || event.ctrlKey ? "beside" : "activate";
}

export type NoteTabsApi = {
  hydrated: boolean;
  tabs: Tab[];
  activeId: string;
  activeTab: Tab;
  homeLocation: HomeLocation;
  /** A string target splits at its first `#`; pass a `NoteTarget` for a path that holds one. */
  open: (target: string | NoteTarget, opts?: OpenOptions) => void;
  openCollection: (collection: CollectionKind) => void;
  openView: (view: Pick<ViewCatalogEntry, "id"> & Partial<Pick<ViewCatalogEntry, "name">>) => void;
  openSearch: (query: string, filters?: Partial<SearchFilters>) => void;
  /** Changes a search tab's filters, and its query when one is given, in place. */
  refineSearch: (id: string, filters: Partial<SearchFilters>, query?: string) => void;
  setSearchScroll: (id: string, scrollTop: number) => void;
  close: (id: string) => void;
  activate: (id: string) => void;
  markDirty: (path: string, dirty: boolean) => void;
  setTitle: (id: string, title: string) => void;
  setPresentation: (id: string, presentation: string | null) => void;
  setFocusedTarget: (id: string, target: string, requestedTarget: string) => void;
  findByPath: (path: string) => NoteTab | undefined;
};

type Commands = Omit<NoteTabsApi, "hydrated" | "tabs" | "activeId" | "activeTab" | "homeLocation">;

const SEARCH_SCROLL_COMMIT_MS = 200;

const SEARCH_TAB_SEQUENCE_KEY = "rhizome:notes:search-tab-sequence";

// Session storage is optional; this process-local high-water mark still avoids live reuse.
let fallbackSearchTabSequence = 1;

function storedSearchTabSequence(): number | null {
  try {
    const value = Number(window.sessionStorage.getItem(SEARCH_TAB_SEQUENCE_KEY));

    return Number.isSafeInteger(value) && value > 0 ? value : 1;
  } catch {
    return null;
  }
}

function saveSearchSequence(next: number): void {
  fallbackSearchTabSequence = Math.max(fallbackSearchTabSequence, next);

  try {
    const stored = storedSearchTabSequence();

    if (stored !== null && next > stored) {
      window.sessionStorage.setItem(SEARCH_TAB_SEQUENCE_KEY, String(next));
      notifyDesktopViewState(SEARCH_TAB_SEQUENCE_KEY);
    }
  } catch {
    // Session storage is optional; the process-local high-water mark still avoids live reuse.
  }
}

function currentUrl(): Url {
  const { pathname, search, hash } = window.location;

  return { pathname, search, hash };
}

function writeUrl(url: string, replace: boolean): void {
  if (url === urlKey(currentUrl())) return;
  window.history[replace ? "replaceState" : "pushState"]({}, "", url);
  notifyLocationChange();
}

function persist(vault: string, tabs: Tab[], home: HomeLocation): void {
  try {
    const tabsKey = storedTabsForVault(vault);
    window.sessionStorage.setItem(tabsKey, serializeTabs(tabs));
    notifyDesktopViewState(tabsKey);
    const homeKey = storedHomeForVault(vault);
    window.sessionStorage.setItem(homeKey, buildNotesLocation(home));
    notifyDesktopViewState(homeKey);
  } catch {
    // Session storage is optional and can be unavailable in private contexts.
  }
}

/** The vault's stored tabs and Home location, moving tabs saved under the legacy key. */
function readVault(
  vault: string,
): Omit<Extract<MachineEvent, { type: "vaultNamed" }>, "type" | "vault" | keyof Route> {
  let stored: Extract<MachineEvent, { type: "vaultNamed" }>["stored"] = [];

  try {
    const currentKey = storedTabsForVault(vault);
    const currentRaw = window.sessionStorage.getItem(currentKey);
    const legacyKey = legacyStoredTabsForVault(vault);
    const legacyRaw = window.sessionStorage.getItem(legacyKey);
    stored = parseStoredTabs(currentRaw || legacyRaw);

    if (!currentRaw && legacyRaw !== null) {
      window.sessionStorage.setItem(currentKey, serializeTabs([HOME_TAB, ...stored]));
      notifyDesktopViewState(currentKey);
      window.sessionStorage.removeItem(legacyKey);
    }
  } catch {
    // Keep tabs already read if the optional migration write or cleanup fails.
  }

  try {
    const raw = window.sessionStorage.getItem(storedHomeForVault(vault));
    const home = raw ? new URL(raw, window.location.origin) : null;

    return {
      stored,
      storedHome: home ? parseNotesLocation(home.pathname, home.search, home.hash) : null,
    };
  } catch {
    // Session storage is optional and can be unavailable in private contexts.
    return { stored, storedHome: null };
  }
}

/** The address or Changes availability the machine has not seen yet, as one event. */
function routeEvent(state: State, route: Route): MachineEvent | null {
  return urlKey(route.url) === state.url && route.changesAvailable === state.changesAvailable
    ? null
    : { type: "routeChanged", ...route };
}

/** Whether a step changed what renders; a search position waiting to settle does not. */
function rendersDifferently(shown: State, next: State): boolean {
  // SAFETY: the keys of a State object are State's own keys.
  return (Object.keys(next) as (keyof State)[]).some(
    (key) => key !== "scroll" && shown[key] !== next[key],
  );
}

/**
 * Holds the one current state and the scroll debounce timer, turns calls into
 * events, and runs the commands the machine returns.
 */
function createRunner(initial: State) {
  let state = initial;
  // What renders: the state as of its last change outside pending search positions.
  let shown = initial;
  let scrollTimer: ReturnType<typeof setTimeout> | null = null;
  const listeners = new Set<() => void>();

  const cancelScrollTimer = () => {
    if (scrollTimer !== null) clearTimeout(scrollTimer);
    scrollTimer = null;
  };

  const run = (command: Command) => {
    switch (command.type) {
      case "writeUrl":
        writeUrl(command.url, command.replace);
        break;
      case "persist":
        persist(command.vault, command.tabs, command.home);
        break;
      case "startScrollTimer":
        cancelScrollTimer();
        scrollTimer = setTimeout(() => {
          scrollTimer = null;
          dispatch({ type: "scrollSettled" });
        }, SEARCH_SCROLL_COMMIT_MS);
        break;
      case "cancelScrollTimer":
        cancelScrollTimer();
        break;
      case "saveSearchSequence":
        saveSearchSequence(command.next);
        break;
    }
  };

  const dispatch = (event: MachineEvent) => {
    const [next, commands] = step(state, event);
    state = next;

    if (rendersDifferently(shown, next)) {
      shown = next;

      for (const listener of listeners) listener();
    }

    for (const command of commands) run(command);
  };

  const commands: Commands = {
    open: (target, options) =>
      dispatch({
        type: "open",
        target: isString(target) ? splitNoteTarget(target) : target,
        options,
      }),
    openCollection: (collection) => dispatch({ type: "openCollection", collection }),
    openView: (view) => dispatch({ type: "openView", view }),
    openSearch: (query, filters) => dispatch({ type: "openSearch", query, filters }),
    refineSearch: (id, filters, query) => dispatch({ type: "refineSearch", id, filters, query }),
    setSearchScroll: (id, scrollTop) => dispatch({ type: "searchScrolled", id, scrollTop }),
    close: (id) => dispatch({ type: "close", id }),
    activate: (id) => dispatch({ type: "activate", id }),
    markDirty: (target, dirty) => dispatch({ type: "markDirty", target, dirty }),
    setTitle: (id, title) => dispatch({ type: "setTitle", id, title }),
    setPresentation: (id, presentation) =>
      dispatch({ type: "setPresentation", id, presentation, current: currentUrl() }),
    setFocusedTarget: (id, target, requestedTarget) =>
      dispatch({ type: "setFocusedTarget", id, target, requestedTarget, current: currentUrl() }),
    findByPath: (target) => {
      const path = normalizeNotePath(splitNoteTarget(target).path);

      return state.tabs.find((tab): tab is NoteTab => isNoteTab(tab) && tab.path === path);
    },
  };

  return {
    commands,
    dispatch,
    get: () => state,
    snapshot: () => shown,
    subscribe: (listener: () => void) => {
      listeners.add(listener);

      return () => {
        listeners.delete(listener);
      };
    },
    dispose: cancelScrollTimer,
  };
}

export function useNoteTabs(
  vaultName: string | null,
  changesAvailable: boolean | null = false,
): NoteTabsApi {
  const { pathname, search, hash } = useLocationSnapshot();

  const [runner] = useState(() =>
    createRunner(
      initialState(
        { pathname, search, hash },
        changesAvailable,
        inDesktop(),
        Math.max(storedSearchTabSequence() ?? 1, fallbackSearchTabSequence),
      ),
    ),
  );

  const committed = useSyncExternalStore(runner.subscribe, runner.snapshot, runner.snapshot);

  // The tabs follow the address in the same render: fold a new address in
  // here, and let the layout effect below commit it and run its commands.
  const state = useMemo(() => {
    const event = routeEvent(committed, { url: { pathname, search, hash }, changesAvailable });

    return event ? step(committed, event)[0] : committed;
  }, [changesAvailable, committed, hash, pathname, search]);

  useLayoutEffect(() => {
    const { vault } = runner.get();
    const route: Route = { url: { pathname, search, hash }, changesAvailable };

    // A vault change takes this render's address with it, so the tabs
    // hydrate for the address they show.
    if (vaultName === null) {
      if (vault.phase === "loaded") runner.dispatch({ type: "vaultNameLost", ...route });
    } else if (vault.phase !== "loaded" || vault.name !== vaultName) {
      runner.dispatch({ type: "vaultNamed", vault: vaultName, ...readVault(vaultName), ...route });
    }

    const event = routeEvent(runner.get(), route);

    if (event) runner.dispatch(event);
  }, [changesAvailable, hash, pathname, runner, search, vaultName]);

  // A page that unloads before the scroll debounce fires still stores the
  // latest position; React may not commit again before the page goes away.
  useEffect(() => {
    const onPageHide = () => runner.dispatch({ type: "pageHidden" });
    window.addEventListener("pagehide", onPageHide);

    return () => {
      window.removeEventListener("pagehide", onPageHide);
      runner.dispose();
    };
  }, [runner]);

  const activeId = activeIdOf(state);

  const activeTab = useMemo(
    () => state.tabs.find((tab) => tab.id === activeId) || HOME_TAB,
    [activeId, state.tabs],
  );

  const hydrated =
    vaultName !== null && state.vault.phase === "loaded" && state.vault.name === vaultName;

  return useMemo(
    () => ({
      hydrated,
      tabs: state.tabs,
      activeId,
      activeTab,
      homeLocation: state.home,
      ...runner.commands,
    }),
    [activeId, activeTab, hydrated, runner, state.home, state.tabs],
  );
}
