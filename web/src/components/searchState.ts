import { useEffectEvent, useLayoutEffect, useRef } from "react";
import type { SearchTab } from "./useNoteTabs";

export type SearchScope = "all" | "notes" | "code";

export type SearchFilters = {
  scope: SearchScope;
  noteType: string | null;
  folder: string | null;
};

export const DEFAULT_SEARCH_FILTERS: SearchFilters = {
  scope: "all",
  noteType: null,
  folder: null,
};

/** The folder filter for notes at the vault root, which sit in no folder. */
export const ROOT_FOLDER = "/";

/** The note type filter for notes without a note type, or with an ambiguous one. */
export const UNTYPED_NOTES = "__untyped__";

/** Whether a search without a query lists anything: it lists a folder's notes or the untyped notes. */
export const listsNotes = (filters: SearchFilters) =>
  Boolean(filters.folder) || filters.noteType === UNTYPED_NOTES;

/** Whether ranked search can apply these filters: path-prefix search cannot target only the vault root. */
export const acceptsRankedFilters = (filters: SearchFilters) => filters.folder !== ROOT_FOLDER;

/** Whether a query and its filters form a valid ranked search or note listing. */
export const hasValidSearch = (query: string, filters: SearchFilters) =>
  query ? acceptsRankedFilters(filters) : listsNotes(filters);

/** A folder filter without surrounding slashes; slashes alone name the vault root. */
function normalizeFolder(folder: string | null | undefined) {
  const trimmed = folder?.trim();

  return trimmed ? trimmed.replace(/^\/+|\/+$/g, "") || ROOT_FOLDER : null;
}

/** Whether a note path lies in a folder: directly at the root for the root folder, else anywhere under it. */
export const inFolder = (path: string, folder: string) =>
  folder === ROOT_FOLDER ? !path.includes("/") : path.startsWith(`${folder}/`);

/** A folder as the workspace names it, with a trailing slash; the root is `/`. */
export const folderLabel = (folder: string) => (folder === ROOT_FOLDER ? "/" : `${folder}/`);

export function normalizeSearchQuery(query: string): string {
  return query.trim().replace(/\s+/g, " ");
}

export function normalizeSearchFilters(filters?: Partial<SearchFilters>): SearchFilters {
  const noteType = filters?.noteType?.trim() || null;

  const requestedScope =
    filters?.scope === "notes" || filters?.scope === "code" ? filters.scope : "all";

  const scope = noteType && requestedScope !== "code" ? "notes" : requestedScope;

  return {
    scope,
    noteType: scope === "code" ? null : noteType,
    folder: normalizeFolder(filters?.folder),
  };
}

export function searchTabIdentity(query: string, filters?: Partial<SearchFilters>): string {
  const normalizedQuery = normalizeSearchQuery(query).toLocaleLowerCase();
  const effective = normalizeSearchFilters(filters);

  return `search:${encodeURIComponent(JSON.stringify([normalizedQuery, effective]))}`;
}

export function searchTabLabel(query: string, filters?: Partial<SearchFilters>): string {
  if (normalizeSearchQuery(query)) return normalizeSearchQuery(query);

  if (filters?.noteType === UNTYPED_NOTES) return "Untyped notes";

  return filters?.folder ? folderLabel(filters.folder) : "Search";
}

/** The list a search page scrolls, which the Ledger draws inside it. */
export const resultList = (page: HTMLElement | null) =>
  page?.querySelector<HTMLElement>(".rz-sheet") ?? null;

export function useSearchScrollRestoration(tab: SearchTab, active: boolean, ready: boolean) {
  const pageRef = useRef<HTMLElement>(null);
  const savedTop = useEffectEvent(() => tab.scrollTop);

  // Restore on activation or refinement, after content loads. Scroll events only save
  // position: replaying them can rewind native scrolling before React catches up.
  useLayoutEffect(() => {
    const list = resultList(pageRef.current);

    if (!active || !ready || !list) return;
    const top = savedTop();

    const reach = () => {
      list.scrollTop = top;

      return Math.abs(list.scrollTop - top) < 2;
    };

    if (reach()) return;

    // The Ledger draws rows after the data arrives, and a long list as it scrolls, so keep
    // going as it grows until the place is there or the reader moves the list themselves.
    const observer = new ResizeObserver(() => {
      if (reach()) stop();
    });

    const stop = () => {
      observer.disconnect();

      for (const type of READER_MOVES) list.removeEventListener(type, stop);
    };

    for (const type of READER_MOVES) list.addEventListener(type, stop, { passive: true });

    for (const child of list.children) observer.observe(child);

    return stop;
  }, [
    active,
    ready,
    tab.id,
    tab.query,
    tab.filters.folder,
    tab.filters.noteType,
    tab.filters.scope,
  ]);

  return pageRef;
}

const READER_MOVES = ["wheel", "touchmove", "pointerdown", "keydown"] as const;
