import { useMemo } from "react";
import { directory, filterDirectory, type DirectoryGroup } from "../lib/directory.ts";
import type { Site } from "../lib/site.ts";
import { useAreas } from "./data.tsx";

export function useDirectory(site: Site | undefined, find: string) {
  const areas = useAreas();
  const byPath = useMemo(() => new Map(site?.concepts.map((c) => [c.path, c])), [site]);
  const members = (path: string) => site?.members.get(path)?.length ?? 0;
  const groups = useMemo(() => {
    if (!site || !areas.areas) return [];
    const rows = areas.areas.map((a) => ({
      path: a.path,
      title: a.title,
      parent: a.parent?.path ?? null,
      concepts: (a.concepts ?? []).map((c) => c.path),
    }));
    return directory(rows, site.concepts, members);
  }, [areas.areas, site]);
  const shown = useMemo(() => filterDirectory(groups, byPath, find), [groups, byPath, find]);
  const tone = (group: DirectoryGroup) =>
    group.area ? groups.findIndex((g) => g.area === group.area) % 6 : "rest";
  return { areas, byPath, groups, members, shown, tone };
}
