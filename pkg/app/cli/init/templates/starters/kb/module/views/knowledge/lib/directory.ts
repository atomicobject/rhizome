// The topic directory: concepts filed under the area tree. Top-level areas are the groups; each
// group lists its own concepts, then each descendant area's, as titled sections. Concepts no area
// lists fall in a last group. Pure, so the directory and its test read the same result.
import { buildTree } from "./areas-core.mjs";

export type DirectoryArea = {
  path: string;
  title: string;
  parent: string | null;
  concepts: string[];
};
export type DirectoryConcept = {
  path: string;
  name?: string | null;
  headline?: string | null;
  title: string;
  aliases?: string[] | null;
};
export type DirectorySection = { area: string; title: string; concepts: string[] };
export type DirectoryGroup = {
  /** The top-level area's path, or "" for concepts no area lists. */
  area: string;
  title: string;
  sections: DirectorySection[];
  /** Distinct concepts across the sections. */
  concepts: string[];
  /** Member assertions across those concepts, each concept counted once. */
  members: number;
};

export function directory(
  areas: DirectoryArea[],
  concepts: DirectoryConcept[],
  members: (path: string) => number,
): DirectoryGroup[] {
  const known = new Set(concepts.map((c) => c.path));
  const tree = buildTree(areas) as {
    byPath: Map<string, DirectoryArea>;
    roots: string[];
    descendants: (p: string) => string[];
  };
  const section = (path: string): DirectorySection => {
    const a = tree.byPath.get(path)!;
    return { area: a.path, title: a.title, concepts: a.concepts.filter((c) => known.has(c)) };
  };
  const filed = new Set<string>();
  const groups = tree.roots.map((root) => {
    const sections = [root, ...tree.descendants(root)]
      .map(section)
      .filter((s) => s.concepts.length);
    const distinct = [...new Set(sections.flatMap((s) => s.concepts))];
    distinct.forEach((c) => filed.add(c));
    return {
      area: root,
      title: tree.byPath.get(root)!.title,
      sections,
      concepts: distinct,
      members: distinct.reduce((n, c) => n + members(c), 0),
    };
  });
  const rest = concepts.map((c) => c.path).filter((c) => !filed.has(c));
  if (rest.length)
    groups.push({
      area: "",
      title: groups.length ? "Other topics" : "Topics",
      sections: [{ area: "", title: groups.length ? "In no area" : "Every topic", concepts: rest }],
      concepts: rest,
      members: rest.reduce((n, c) => n + members(c), 0),
    });
  // Largest groups first; the unfiled group stays last.
  return groups
    .filter((g) => g.concepts.length)
    .sort(
      (a, b) =>
        Number(!a.area) - Number(!b.area) ||
        b.members - a.members ||
        a.title.localeCompare(b.title),
    );
}

/** The directory narrowed to topics whose names, headline or aliases contain `text`. */
export function filterDirectory(
  groups: DirectoryGroup[],
  byPath: Map<string, DirectoryConcept>,
  text: string,
): DirectoryGroup[] {
  const q = text.trim().toLocaleLowerCase();
  if (!q) return groups;
  const hit = (path: string) => {
    const c = byPath.get(path);
    return (
      !!c &&
      [c.name, c.headline, c.title, ...(c.aliases ?? [])].some((v) =>
        v?.toLocaleLowerCase().includes(q),
      )
    );
  };
  return groups.flatMap((g) => {
    const sections = g.sections
      .map((s) => ({ ...s, concepts: s.concepts.filter(hit) }))
      .filter((s) => s.concepts.length);
    if (!sections.length) return [];
    const concepts = [...new Set(sections.flatMap((s) => s.concepts))];
    return [{ ...g, sections, concepts }];
  });
}

/** The replacements among a topic's claims, each opening its comparison with the active product. */
export function topicChanges(
  topic: string,
  members: string[],
  pairs: {
    current: { path: string; headline?: string | null; title: string };
    replaced: { path: string };
  }[],
  product = "",
) {
  const inTopic = new Set(members);
  return pairs
    .filter((r) => inTopic.has(r.current.path) || inTopic.has(r.replaced.path))
    .map((r) => ({
      key: `${r.current.path}>${r.replaced.path}`,
      title: r.current.headline || r.current.title,
      // The topic narrows the list only when it holds both records, or the pair could not lead it.
      params: {
        ...(inTopic.has(r.current.path) && inTopic.has(r.replaced.path) ? { concept: topic } : {}),
        compare: r.replaced.path,
        with: r.current.path,
        mode: "compare",
        ...(product ? { product } : {}),
      },
    }));
}
