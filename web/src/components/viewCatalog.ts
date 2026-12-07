import type { ViewCatalogEntry } from "../api/types";

export type StandaloneViewFolder = {
  kind: "folder";
  name: string;
  views: ViewCatalogEntry[];
};

export type StandaloneViewItem = { kind: "view"; view: ViewCatalogEntry } | StandaloneViewFolder;

export type StandaloneViewGroup = {
  group: string;
  views: ViewCatalogEntry[];
  items: StandaloneViewItem[];
};

function compareOrderThenName(
  leftOrder: number,
  leftName: string,
  rightOrder: number,
  rightName: string,
): number {
  return leftOrder - rightOrder || leftName.localeCompare(rightName);
}

/** Top-level views keep their (order, name) order; folders follow alphabetically. */
function buildGroupItems(views: ViewCatalogEntry[]): StandaloneViewItem[] {
  const items: StandaloneViewItem[] = [];
  const folders = new Map<string, StandaloneViewFolder>();

  for (const view of views) {
    const folderName = view.mount?.folder?.trim() || "";

    if (!folderName) {
      items.push({ kind: "view", view });
      continue;
    }

    // Views arrive sorted by (order, name), which keeps folder contents sorted.
    const folder = folders.get(folderName);

    if (folder) folder.views.push(view);
    else folders.set(folderName, { kind: "folder", name: folderName, views: [view] });
  }

  return [...items, ...[...folders.values()].sort((a, b) => a.name.localeCompare(b.name))];
}

export function groupStandaloneViews(views: ViewCatalogEntry[]): StandaloneViewGroup[] {
  const sorted = views
    .filter((view) => view.mount?.kind === "standalone" && !view.mount.hidden)
    .sort(
      (a, b) =>
        // An ungrouped view sorts as Views, so it shares a bucket with views grouped under Views.
        (a.mount?.group || "Views").localeCompare(b.mount?.group || "Views") ||
        compareOrderThenName(a.mount?.order ?? 0, a.name, b.mount?.order ?? 0, b.name),
    );

  const buckets: Array<{ group: string; views: ViewCatalogEntry[] }> = [];

  for (const view of sorted) {
    const group = view.mount?.group || "Views";
    const current = buckets[buckets.length - 1];

    if (current?.group === group) current.views.push(view);
    else buckets.push({ group, views: [view] });
  }

  return buckets.map(({ group, views: groupViews }) => ({
    group,
    views: groupViews,
    items: buildGroupItems(groupViews),
  }));
}
