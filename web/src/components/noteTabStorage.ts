import { noteTabID } from "./noteTabIdentity";
import { isNodeRef, isFiniteNumber, isJsonObject, isString } from "../api/parse";
import { boundedViewParams, normalizeNotePath } from "./notesRoute";
import {
  hasValidSearch,
  normalizeSearchFilters,
  normalizeSearchQuery,
  searchTabIdentity,
} from "./searchState";
import type { NodeRef } from "../api/types";
import type { NoteTab, SearchTab, Tab, ViewTab } from "./useNoteTabs";

const STORAGE_VERSION = 3;

const LEGACY_STORAGE_VERSION = 2;

type StoredTabs = {
  v: number;
  tabs: Array<{
    kind?: "note" | "search" | "view";
    id?: string;
    key?: string;
    path?: string;
    title?: string;
    fragment?: string | null;
    nodeRef?: NodeRef;
    presentation?: string | null;
    nodeId?: string | null;
    nodeKind?: string | null;
    structural?: string | null;
    query?: string;
    scope?: string;
    noteType?: string | null;
    folder?: string | null;
    scrollTop?: number;
    viewId?: string;
    viewParams?: string;
  }>;
};

export function storedTabsForVault(vaultName: string): string {
  return `rhizome:notes:tabs:v${STORAGE_VERSION}:${vaultName}`;
}

/** Home's own location, kept while another tab is on screen. */
export function storedHomeForVault(vaultName: string): string {
  return `rhizome:notes:home:v1:${vaultName}`;
}

export function legacyStoredTabsForVault(vaultName: string): string {
  return `rhizome:notes:tabs:v${LEGACY_STORAGE_VERSION}:${vaultName}`;
}

export function serializeTabs(tabs: Tab[]): string {
  const payload: StoredTabs = {
    v: STORAGE_VERSION,
    tabs: tabs.flatMap((tab) => {
      if (tab.kind === "note") {
        const storedTab: StoredTabs["tabs"][number] = {
          path: tab.path,
        };

        if (tab.key) storedTab.key = tab.key;

        if (tab.title !== undefined) storedTab.title = tab.title;

        if (tab.query) storedTab.query = tab.query;

        if (tab.fragment) storedTab.fragment = tab.fragment;
        storedTab.nodeRef = tab.nodeRef;

        if (tab.presentation) storedTab.presentation = tab.presentation;

        if (tab.nodeId) storedTab.nodeId = tab.nodeId;

        if (tab.nodeKind) storedTab.nodeKind = tab.nodeKind;
        storedTab.structural = tab.structural;

        if (tab.viewParams) storedTab.viewParams = tab.viewParams;
        storedTab.kind = "note";

        return [storedTab];
      }

      if (tab.kind === "view") {
        const stored: StoredTabs["tabs"][number] = {
          kind: "view",
          viewId: tab.viewId,
          title: tab.title,
        };

        if (tab.viewParams) stored.viewParams = tab.viewParams;

        return [stored];
      }

      if (tab.kind === "search") {
        return [
          {
            kind: "search",
            id: tab.id,
            query: tab.query,
            scope: tab.filters.scope,
            noteType: tab.filters.noteType,
            folder: tab.filters.folder,
            scrollTop: tab.scrollTop,
            viewParams: tab.viewParams ?? undefined,
          },
        ];
      }

      return [];
    }),
  };

  return JSON.stringify(payload);
}

export function parseStoredTabs(raw: string | null): Array<NoteTab | SearchTab | ViewTab> {
  if (!raw) return [];
  let parsed: unknown;

  try {
    parsed = JSON.parse(raw);
  } catch {
    return [];
  }

  if (
    !isJsonObject(parsed) ||
    (parsed.v !== LEGACY_STORAGE_VERSION && parsed.v !== STORAGE_VERSION) ||
    !Array.isArray(parsed.tabs)
  ) {
    return [];
  }

  const tabs: Array<NoteTab | SearchTab | ViewTab> = [];
  const paths = new Set<string>();
  const searchIdentities = new Set<string>();
  const searchIDs = new Set<string>();
  const viewIDs = new Set<string>();

  for (const value of parsed.tabs) {
    if (!isJsonObject(value)) continue;

    if (value.kind === "view") {
      if (!isString(value.viewId) || !value.viewId || viewIDs.has(value.viewId)) continue;
      viewIDs.add(value.viewId);

      const tab: ViewTab = {
        id: `view:${value.viewId}`,
        kind: "view",
        viewId: value.viewId,
        title: isString(value.title) && value.title ? value.title : value.viewId,
      };

      const viewParams = boundedViewParams(isString(value.viewParams) ? value.viewParams : null);

      if (viewParams) tab.viewParams = viewParams;
      tabs.push(tab);
      continue;
    }

    if (value.kind === "search") {
      if (!isString(value.query)) continue;
      const storedScope = value.scope;

      const scope =
        storedScope === "all" || storedScope === "notes" || storedScope === "code"
          ? storedScope
          : undefined;

      const filters = normalizeSearchFilters({
        scope,
        noteType: isString(value.noteType) ? value.noteType : null,
        folder: isString(value.folder) ? value.folder : null,
      });

      const query = normalizeSearchQuery(value.query);

      if (!hasValidSearch(query, filters)) continue;
      const identity = searchTabIdentity(query, filters);

      if (searchIdentities.has(identity)) continue;
      let id = isString(value.id) && value.id.startsWith("search-tab:") ? value.id : "";

      if (!id || searchIDs.has(id)) {
        let index = searchIDs.size + 1;

        while (searchIDs.has(`search-tab:${index}`)) index += 1;
        id = `search-tab:${index}`;
      }

      tabs.push({
        id,
        kind: "search",
        query,
        filters,
        scrollTop: isFiniteNumber(value.scrollTop) && value.scrollTop >= 0 ? value.scrollTop : 0,
        viewParams: boundedViewParams(isString(value.viewParams) ? value.viewParams : null),
      });
      searchIdentities.add(identity);
      searchIDs.add(id);
      continue;
    }

    if (!isString(value.path) || !value.path) continue;
    const path = normalizeNotePath(value.path);
    const ref = isNodeRef(value.nodeRef) ? value.nodeRef : undefined;
    const id = noteTabID(path, ref);

    if (paths.has(id)) continue;
    const title = isString(value.title) ? value.title : undefined;

    const tab: NoteTab = {
      id,
      kind: "note",
      path,
      dirty: false,
    };

    if (isString(value.key) && value.key) tab.key = value.key;

    if (title !== undefined) tab.title = title;

    if (isString(value.query) && value.query) tab.query = value.query;

    if (isString(value.fragment) && value.fragment) tab.fragment = value.fragment;

    if (isNodeRef(value.nodeRef)) tab.nodeRef = value.nodeRef;

    if (isString(value.presentation)) tab.presentation = value.presentation;

    if (isString(value.nodeId)) tab.nodeId = value.nodeId;

    if (isString(value.nodeKind)) tab.nodeKind = value.nodeKind;

    if (isString(value.structural)) tab.structural = value.structural;

    const viewParams = boundedViewParams(isString(value.viewParams) ? value.viewParams : null);

    if (viewParams) tab.viewParams = viewParams;
    tabs.push(tab);
    paths.add(id);
  }

  return tabs;
}
