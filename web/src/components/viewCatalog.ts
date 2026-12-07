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

function buildGroupItems(views: ViewCatalogEntry[]): StandaloneViewItem[] {
  const entries: Array<{ order: number; name: string; item: StandaloneViewItem }> = [];
  const folders = new Map<string, StandaloneViewFolder>();

  for (const view of views) {
    const order = view.mount?.order ?? 0;
    const folderName = view.mount?.folder?.trim() || "";

    if (!folderName) {
      entries.push({ order, name: view.name, item: { kind: "view", view } });
      continue;
    }

    const existing = folders.get(folderName);

    if (existing) {
      existing.views.push(view);
    } else {
      // Views are already sorted by (order, name), so the first view in a
      // folder determines its minimum order and keeps folder contents sorted.
      const folder: StandaloneViewFolder = { kind: "folder", name: folderName, views: [view] };

      folders.set(folderName, folder);
      entries.push({ order, name: folderName, item: folder });
    }
  }

  return entries
    .sort(
      (a, b) =>
        compareOrderThenName(a.order, a.name, b.order, b.name) ||
        (a.item.kind === b.item.kind ? 0 : a.item.kind === "view" ? -1 : 1),
    )
    .map((entry) => entry.item);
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
