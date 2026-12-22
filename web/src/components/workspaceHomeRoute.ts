// Home's own place in the Notes URL: which mode it shows (Home itself, every
// note by area, group, or folder, or what changed), the open row, and the
// folder sort. These are view params on All notes, so Back and a restored tab
// return to the same spot.
import { buildNotesLocation } from "./notesRoute";

export const HOME_CHOICE = "builtin:home";

export type HomeMode = "guide" | "map" | "recent";

export type MapView = "areas" | "folders";

export type FolderSort = "name" | "latest";

export type HomeRoute = {
  mode: HomeMode;
  map: MapView;
  /** The open row: a note, some notes saved together, a finding, or a place. */
  selected: string | null;
  sort: FolderSort;
};

export const GUIDE: HomeRoute = { mode: "guide", map: "areas", selected: null, sort: "name" };

/** The map has always named its place `area`; the lists name their row `open`. */
const selectedParam = (mode: HomeMode) => (mode === "map" ? "area" : "open");

/** Reads Home's params from a URL query string. */
export function parseHomeRoute(search: string): HomeRoute {
  const params = new URLSearchParams(search);
  const home = params.get("home");
  const mode = home === "map" || home === "recent" ? home : "guide";

  return {
    mode,
    map: params.get("map") === "folders" ? "folders" : "areas",
    selected: params.get(selectedParam(mode)) || null,
    sort: params.get("sort") === "latest" ? "latest" : "name",
  };
}

/** The All notes URL that shows Home at a route. */
export function homeHref(route: Partial<HomeRoute>): string {
  const params = new URLSearchParams();
  const mode = route.mode ?? "guide";

  if (mode !== "guide") params.set("home", mode);

  if (mode === "map" && route.map === "folders") params.set("map", "folders");

  if (route.selected) params.set(selectedParam(mode), route.selected);

  if (mode === "map" && route.sort === "latest") params.set("sort", "latest");

  return buildNotesLocation({
    selection: { kind: "all" },
    presentation: HOME_CHOICE,
    viewParams: params.toString() || null,
  });
}
