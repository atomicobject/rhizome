// The strip's list operations: pure functions from tabs and an address to
// tabs. The note tabs machine (noteTabsMachine.ts) decides when they run.
import { noteTabID, locationNodeRef } from "./noteTabIdentity";
import { joinNoteTarget } from "../lib/noteTarget";
import type { NoteTarget } from "../lib/noteTarget";

import type { NodeRef } from "../api/types";
import {
  buildNotesLocation,
  sameProblemsTarget,
  normalizeNotePath,
  normalizeSearchTabID,
  type NotesLocation,
} from "./notesRoute";
import {
  DEFAULT_SEARCH_FILTERS,
  normalizeSearchFilters,
  normalizeSearchQuery,
  searchTabIdentity,
  type SearchFilters,
} from "./searchState";
import type {
  CollectionKind,
  CollectionTab,
  HomeTab,
  NoteTab,
  TabOpenMode,
  SearchTab,
  Tab,
  ViewTab,
} from "./useNoteTabs";

export type StoredTab = NoteTab | SearchTab | ViewTab;

export const HOME_TAB: HomeTab = { id: "home", kind: "home" };

type OpenIntoResult = {
  tabs: Tab[];
  activeId: string;
};

/** An open that may hand out search-tab numbers, with the lowest number still free. */
type Allocation = OpenIntoResult & { sequence: number };

function makeNoteTab(
  path: string,
  query: string | null = null,
  fragment: string | null = null,
  title?: string,
  ref?: NodeRef,
): NoteTab {
  const tab: NoteTab = {
    id: noteTabID(path, ref),
    kind: "note",
    path,
    dirty: false,
  };

  if (ref) {
    tab.nodeRef = ref;
    tab.nodeId = ref.nodeId;
    tab.nodeKind = ref.kind;
    tab.structural = ref.structuralFingerprint;
  }

  if (title !== undefined) tab.title = title;

  if (query) tab.query = query;

  if (fragment) tab.fragment = fragment;

  return tab;
}

function numericSearchTabSequence(id: string): number | null {
  const match = /^search-tab:([1-9]\d*)$/.exec(id);

  if (!match) return null;
  const value = Number(match[1]);

  return Number.isSafeInteger(value) ? value : null;
}

function reserveSearchTabID(sequence: number, id: string): number {
  const value = numericSearchTabSequence(id);

  return value === null ? sequence : Math.max(sequence, value + 1);
}

function nextSearchTabID(tabs: Tab[], sequence: number): string {
  const openHighWater = tabs.reduce((highest, tab) => {
    const value = numericSearchTabSequence(tab.id);

    return value === null ? highest : Math.max(highest, value + 1);
  }, 1);

  let next = Math.max(sequence, openHighWater);

  while (tabs.some((tab) => tab.id === `search-tab:${next}`)) next += 1;

  return `search-tab:${next}`;
}

type ProblemsState = Pick<NotesLocation, "issueScope" | "issueKey">;

function collectionTab(collection: CollectionKind, problems?: ProblemsState): CollectionTab {
  if (collection === "issues") {
    return {
      id: "collection:issues",
      kind: "collection",
      collection,
      issueScope: problems?.issueScope ?? null,
      issueKey: problems?.issueKey ?? null,
    };
  }

  return { id: "collection:modified", kind: "collection", collection };
}

export function collectionForSelection(
  selection: NotesLocation["selection"],
): CollectionKind | null {
  if (selection.kind === "issues") return "issues";

  if (selection.kind === "modified") return "modified";

  return null;
}

export function collectionAvailable(
  collection: CollectionKind,
  changesAvailable: boolean | null,
): boolean {
  return collection === "issues" || changesAvailable !== false;
}

export function isNoteTab(tab: Tab): tab is NoteTab {
  return tab.kind === "note";
}

export function isSearchTab(tab: Tab): tab is SearchTab {
  return tab.kind === "search";
}

export function isCollectionTab(tab: Tab): tab is CollectionTab {
  return tab.kind === "collection";
}

export function isViewTab(tab: Tab): tab is ViewTab {
  return tab.kind === "view";
}

function viewTabID(viewId: string): string {
  return `view:${viewId}`;
}

function addViewTab(tabs: Tab[], viewId: string, title?: string): OpenIntoResult {
  const id = viewTabID(viewId);
  const existing = tabs.find((tab) => tab.id === id);

  if (existing) {
    if (!title || !isViewTab(existing) || existing.title === title) {
      return { tabs, activeId: id };
    }

    return {
      tabs: tabs.map((tab) => (tab.id === id ? { ...existing, title } : tab)),
      activeId: id,
    };
  }

  const next: ViewTab = { id, kind: "view", viewId, title: title || viewId };

  return { tabs: [...tabs, next], activeId: id };
}

/** A view, Problems, Changes, or a search: what shows under the page header. */
export function isPageTab(tab: Tab): tab is CollectionTab | SearchTab | ViewTab {
  return tab.kind === "collection" || tab.kind === "view" || tab.kind === "search";
}

/**
 * One page at a time. Opening a view, Problems, or a search replaces the page
 * before it instead of adding a tab, and the page sits ahead of the note tabs.
 */
export function withPage(tabs: Tab[], page: Tab | null): Tab[] {
  const next = [HOME_TAB, ...(page && isPageTab(page) ? [page] : []), ...tabs.filter(isNoteTab)];

  return sameTabs(next, tabs) ? tabs : next;
}

/** The page the location shows, or with a note open, the page that note opened from. */
function onePage(tabs: Tab[], location: NotesLocation): Tab[] {
  const pages = tabs.filter(isPageTab);
  const activeId = activeIdForLocation(tabs, location);

  return withPage(
    tabs,
    (location.note ? pages.at(-1) : pages.find((tab) => tab.id === activeId)) ?? null,
  );
}

function asPage<T extends OpenIntoResult>(result: T): T {
  return {
    ...result,
    tabs: withPage(result.tabs, result.tabs.find((tab) => tab.id === result.activeId) ?? null),
  };
}

export function openViewInto(...args: Parameters<typeof addViewTab>): OpenIntoResult {
  return asPage(addViewTab(...args));
}

export function openCollectionInto(...args: Parameters<typeof addCollectionTab>): OpenIntoResult {
  return asPage(addCollectionTab(...args));
}

export function openSearchInto(...args: Parameters<typeof addSearchTab>): Allocation {
  return asPage(addSearchTab(...args));
}

export function viewLocation(tab: ViewTab): string {
  return buildNotesLocation({
    selection: { kind: "all" },
    view: tab.viewId,
    viewParams: tab.viewParams,
  });
}

function noteIndex(tabs: Tab[], path: string, ref?: NodeRef): number {
  const normalizedPath = normalizeNotePath(path);

  return tabs.findIndex((tab) => isNoteTab(tab) && tab.id === noteTabID(normalizedPath, ref));
}

export function activeIdForLocation(tabs: Tab[], location: NotesLocation): string {
  const { note, search, searchFilters, searchTabID } = location;

  if (note) {
    const normalizedPath = normalizeNotePath(note);

    return (
      tabs.find(
        (tab) => isNoteTab(tab) && tab.id === noteTabID(normalizedPath, locationNodeRef(location)),
      )?.id || HOME_TAB.id
    );
  }

  if (search != null) {
    const stableID = normalizeSearchTabID(searchTabID);

    if (stableID && tabs.some((tab) => isSearchTab(tab) && tab.id === stableID)) {
      return stableID;
    }

    const identity = searchTabIdentity(search, searchFilters || DEFAULT_SEARCH_FILTERS);

    return (
      tabs.find((tab) => isSearchTab(tab) && searchTabIdentity(tab.query, tab.filters) === identity)
        ?.id || HOME_TAB.id
    );
  }

  if (location.view) {
    const id = viewTabID(location.view);

    if (tabs.some((tab) => tab.id === id)) return id;
  }

  const collection = collectionForSelection(location.selection);

  if (collection) {
    return (
      tabs.find((tab) => isCollectionTab(tab) && tab.collection === collection)?.id || HOME_TAB.id
    );
  }

  return HOME_TAB.id;
}

function addCollectionTab(
  tabs: Tab[],
  collection: CollectionKind,
  problems?: ProblemsState,
): OpenIntoResult {
  const existing = tabs.find(
    (tab): tab is CollectionTab => isCollectionTab(tab) && tab.collection === collection,
  );

  if (existing) {
    if (existing.collection !== "issues" || problems === undefined) {
      return { tabs, activeId: existing.id };
    }

    const issueScope = problems.issueScope ?? null;
    const issueKey = problems.issueKey ?? null;

    if (sameProblemsTarget(existing.issueScope, issueScope) && existing.issueKey === issueKey) {
      return { tabs, activeId: existing.id };
    }

    return {
      tabs: tabs.map((tab) =>
        tab.id === existing.id ? { ...existing, issueScope, issueKey } : tab,
      ),
      activeId: existing.id,
    };
  }

  const next = collectionTab(collection, problems);

  return { tabs: [...tabs, next], activeId: next.id };
}

export function collectionLocation(tab: CollectionTab): string {
  return buildNotesLocation({
    selection: { kind: tab.collection },
    issueScope: tab.collection === "issues" ? tab.issueScope : null,
    issueKey: tab.collection === "issues" ? tab.issueKey : null,
    viewParams: tab.collection === "modified" ? tab.viewParams : null,
  });
}

export function tabLocation(tab: Tab, selection: NotesLocation["selection"]): string {
  switch (tab.kind) {
    case "home":
      return buildNotesLocation({ selection });
    case "collection":
      return collectionLocation(tab);
    case "view":
      return viewLocation(tab);
    case "note":
      return buildNotesLocation({
        selection,
        note: tab.path,
        query: tab.query,
        fragment: tab.fragment,
        presentation: tab.presentation,
        nodeId: tab.nodeId,
        nodeKind: tab.nodeKind,
        structural: tab.structural,
        viewParams: tab.viewParams,
      });
    case "search":
      return buildNotesLocation({
        selection,
        search: tab.query,
        scope: tab.filters.scope,
        noteType: tab.filters.noteType,
        folder: tab.filters.folder,
        searchTabID: tab.id,
        viewParams: tab.viewParams,
      });
    default: {
      const exhaustive: never = tab;

      return exhaustive;
    }
  }
}

export function tabsForLocation(
  location: NotesLocation,
  changesAvailable: boolean | null,
  stored: StoredTab[],
  sequence: number,
): Allocation {
  const collection = collectionForSelection(location.selection);

  const base =
    collection && collectionAvailable(collection, changesAvailable)
      ? openCollectionInto([HOME_TAB], collection, collection === "issues" ? location : undefined)
          .tabs
      : [HOME_TAB];

  const restored = [...base, ...stored];
  const withView = location.view ? openViewInto(restored, location.view).tabs : restored;

  if (location.note) {
    const opened = openInto(
      withView,
      HOME_TAB.id,
      { path: location.note, query: location.query, fragment: location.fragment },
      "activate",
      locationNodeRef(location),
    );

    return { tabs: onePage(opened.tabs, location), activeId: opened.activeId, sequence };
  }

  if (location.search != null) {
    return openSearchInto(
      withView,
      sequence,
      location.search,
      location.searchFilters,
      location.searchTabID,
    );
  }

  return { tabs: onePage(withView, location), activeId: HOME_TAB.id, sequence };
}

export function sameTabs(left: Tab[], right: Tab[]): boolean {
  if (left.length !== right.length) return false;

  return left.every((tab, index) => {
    const other = right[index];

    if (tab.kind !== other.kind || tab.id !== other.id) return false;

    if (tab.kind === "home" || other.kind === "home") return true;

    if (isCollectionTab(tab) && isCollectionTab(other)) {
      if (tab.collection === "modified" && other.collection === "modified")
        return (tab.viewParams ?? null) === (other.viewParams ?? null);

      if (tab.collection === "modified" || other.collection === "modified") return false;

      return (
        sameProblemsTarget(tab.issueScope, other.issueScope) && tab.issueKey === other.issueKey
      );
    }

    if (isViewTab(tab) && isViewTab(other)) {
      return (
        tab.viewId === other.viewId &&
        tab.title === other.title &&
        (tab.viewParams ?? null) === (other.viewParams ?? null)
      );
    }

    if (isSearchTab(tab) && isSearchTab(other)) {
      return (
        tab.query === other.query &&
        tab.filters.scope === other.filters.scope &&
        tab.filters.noteType === other.filters.noteType &&
        tab.filters.folder === other.filters.folder &&
        tab.scrollTop === other.scrollTop &&
        (tab.viewParams ?? null) === (other.viewParams ?? null)
      );
    }

    if (!isNoteTab(tab) || !isNoteTab(other)) return false;

    return (
      tab.path === other.path &&
      tab.dirty === other.dirty &&
      tab.title === other.title &&
      tab.query === other.query &&
      tab.fragment === other.fragment &&
      tab.presentation === other.presentation &&
      (tab.viewParams ?? null) === (other.viewParams ?? null) &&
      tab.nodeId === other.nodeId &&
      tab.nodeKind === other.nodeKind &&
      tab.structural === other.structural
    );
  });
}

export function nextActiveAfterClose(tabs: Tab[], closedIndex: number): string {
  if (closedIndex < 1 || closedIndex >= tabs.length) return HOME_TAB.id;

  return tabs[closedIndex + 1]?.id || tabs[closedIndex - 1]?.id || HOME_TAB.id;
}

/** Names a tab's page on screen; it stays while a note's records take each other's place. */
export const pageKey = (tab: Tab) => (isNoteTab(tab) && tab.key) || tab.id;

export function openInto(
  tabs: Tab[],
  activeId: string,
  parsed: NoteTarget,
  mode: TabOpenMode,
  ref?: NodeRef,
  title?: string,
): OpenIntoResult {
  const normalizedPath = normalizeNotePath(parsed.path);

  if (!normalizedPath) return { tabs, activeId };
  const existingIndex = noteIndex(tabs, normalizedPath, ref);

  if (existingIndex >= 0) {
    const existing = tabs[existingIndex];

    if (!isNoteTab(existing)) return { tabs, activeId };

    const nextTabs = withTarget(
      tabs,
      normalizedPath,
      parsed.query,
      parsed.fragment,
      parsed.query === null && parsed.fragment !== null,
      existing.id,
    );

    return {
      tabs: sameTabs(nextTabs, tabs) ? tabs : nextTabs,
      activeId: mode === "beside" ? activeId : existing.id,
    };
  }

  const nextTab = makeNoteTab(normalizedPath, parsed.query, parsed.fragment, title, ref);
  const replaced = mode === "replace" ? tabs.find((tab) => tab.id === activeId) : undefined;

  if (replaced && isNoteTab(replaced) && replaced.path === normalizedPath) {
    nextTab.key = pageKey(replaced);

    return {
      tabs: tabs.map((tab) => (tab === replaced ? nextTab : tab)),
      activeId: nextTab.id,
    };
  }

  // A tab that took this one's place may still hold its key.
  while (tabs.some((tab) => pageKey(tab) === pageKey(nextTab)))
    nextTab.key = `${pageKey(nextTab)}+`;

  if (mode === "beside") {
    const activeIndex = tabs.findIndex((tab) => tab.id === activeId);
    const insertAt = activeIndex < 0 ? tabs.length : activeIndex + 1;

    return {
      tabs: [...tabs.slice(0, insertAt), nextTab, ...tabs.slice(insertAt)],
      activeId,
    };
  }

  return { tabs: [...tabs, nextTab], activeId: nextTab.id };
}

function addSearchTab(
  tabs: Tab[],
  sequence: number,
  query: string,
  filters?: Partial<SearchFilters>,
  preferredID?: string | null,
): Allocation {
  const normalizedQuery = normalizeSearchQuery(query);
  const effectiveFilters = normalizeSearchFilters(filters);
  const stableID = normalizeSearchTabID(preferredID);
  const reserved = stableID ? reserveSearchTabID(sequence, stableID) : sequence;

  if (stableID) {
    const preferredIndex = tabs.findIndex((tab) => isSearchTab(tab) && tab.id === stableID);

    if (preferredIndex >= 0) {
      const preferred = tabs[preferredIndex];

      if (isSearchTab(preferred)) {
        const changed =
          preferred.query !== normalizedQuery ||
          preferred.filters.scope !== effectiveFilters.scope ||
          preferred.filters.noteType !== effectiveFilters.noteType ||
          preferred.filters.folder !== effectiveFilters.folder;

        if (!changed) return { tabs, activeId: stableID, sequence: reserved };

        return {
          tabs: tabs.map((tab, index) =>
            index === preferredIndex
              ? { ...preferred, query: normalizedQuery, filters: effectiveFilters, scrollTop: 0 }
              : tab,
          ),
          activeId: stableID,
          sequence: reserved,
        };
      }
    }
  }

  const identity = searchTabIdentity(normalizedQuery, effectiveFilters);

  const existingIndex = tabs.findIndex(
    (tab) => tab.kind === "search" && searchTabIdentity(tab.query, tab.filters) === identity,
  );

  if (existingIndex >= 0) {
    return { tabs, activeId: tabs[existingIndex]?.id || HOME_TAB.id, sequence: reserved };
  }

  const id = stableID || nextSearchTabID(tabs, reserved);

  const nextTab: SearchTab = {
    id,
    kind: "search",
    query: normalizedQuery,
    filters: effectiveFilters,
    scrollTop: 0,
  };

  return {
    tabs: [...tabs, nextTab],
    activeId: id,
    sequence: reserveSearchTabID(reserved, id),
  };
}

export function noteForId(tabs: Tab[], id: string): NoteTab | undefined {
  const tab = tabs.find((candidate) => candidate.id === id);

  return tab && isNoteTab(tab) ? tab : undefined;
}

export function withTarget(
  tabs: Tab[],
  path: string,
  query: string | null,
  fragment: string | null,
  preserveQuery = false,
  tabID = noteTabID(path),
): Tab[] {
  const targetQuery = (tab: NoteTab) =>
    preserveQuery && query === null ? (tab.query ?? null) : query;

  return tabs.map((tab) =>
    tab.kind === "note" &&
    tab.id === tabID &&
    ((tab.query ?? null) !== targetQuery(tab) || (tab.fragment ?? null) !== fragment)
      ? { ...tab, query: targetQuery(tab), fragment }
      : tab,
  );
}

export function withPresentation(
  tabs: Tab[],
  tabID: string,
  value: Pick<
    NoteTab,
    "nodeRef" | "presentation" | "nodeId" | "nodeKind" | "structural" | "viewParams"
  >,
): Tab[] {
  return tabs.map((tab) =>
    tab.kind === "note" && tab.id === tabID
      ? {
          ...tab,
          nodeRef:
            value.nodeRef &&
            value.nodeRef.nodeId === tab.nodeRef?.nodeId &&
            value.nodeRef.kind === tab.nodeRef?.kind
              ? { ...tab.nodeRef, ...value.nodeRef }
              : value.nodeRef,
          presentation:
            value.presentation === undefined ? (tab.presentation ?? null) : value.presentation,
          nodeId: value.nodeId ?? value.nodeRef?.nodeId ?? null,
          nodeKind: value.nodeKind ?? value.nodeRef?.kind ?? null,
          structural: value.structural ?? value.nodeRef?.structuralFingerprint,
          viewParams: value.viewParams === undefined ? tab.viewParams : value.viewParams,
        }
      : tab,
  );
}

export function tabTarget(tab: NoteTab): string {
  return joinNoteTarget({
    path: tab.path,
    query: tab.query ?? null,
    fragment: tab.fragment ?? null,
  });
}
