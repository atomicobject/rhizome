// Home's own place in the Notes URL: which mode it shows (the guide, the vault
// map, or the catch-up list), the map's view, the selected area, and the folder
// sort. These are view params on All notes, so Back and a restored tab return
// to the same spot.
import { buildNotesLocation } from "./notesRoute";

export const HOME_CHOICE = "builtin:home";

export type HomeMode = "guide" | "map" | "recent";

export type MapView = "areas" | "folders" | "list";

export type FolderSort = "name" | "latest";

export type HomeRoute = { mode: HomeMode; map: MapView; selected: string | null; sort: FolderSort };

export const GUIDE: HomeRoute = { mode: "guide", map: "areas", selected: null, sort: "name" };

/** Reads Home's params from a URL query string. */
export function parseHomeRoute(search: string): HomeRoute {
  const params = new URLSearchParams(search);
  const mode = params.get("home");
  const map = params.get("map");

  return {
    mode: mode === "map" || mode === "recent" ? mode : "guide",
    map: map === "folders" || map === "list" ? map : "areas",
    selected: params.get("area") || null,
    sort: params.get("sort") === "latest" ? "latest" : "name",
  };
}

/** The All notes URL that shows Home at a route. */
export function homeHref(route: Partial<HomeRoute>): string {
  const params = new URLSearchParams();

  if (route.mode && route.mode !== "guide") params.set("home", route.mode);

  if (route.mode === "map" && route.map && route.map !== "areas") params.set("map", route.map);

  if (route.mode === "map" && route.selected) params.set("area", route.selected);

  if (route.sort === "latest") params.set("sort", "latest");

  return buildNotesLocation({
    selection: { kind: "all" },
    presentation: HOME_CHOICE,
    viewParams: params.toString() || null,
  });
}
