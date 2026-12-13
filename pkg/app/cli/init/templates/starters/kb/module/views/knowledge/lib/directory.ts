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

/** A topic's name in the directory: its stored headline, else its name. */
export const topicTitle = (c: DirectoryConcept) => c.headline || c.name || c.title;
/** The secondary name under the headline: the concept's own name when the headline differs. */
export const topicAlias = (c: DirectoryConcept) => {
  const own = c.name || c.title;
  return c.headline && own !== c.headline ? own : undefined;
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

/** The topic the inspector shows: `wanted` when the (possibly filtered) list shows it, else the
 * listed topic with the most member assertions, else none. Never a topic the list leaves out. */
export function chosenTopic(
  groups: DirectoryGroup[],
  wanted: string,
  members: (path: string) => number,
): string | undefined {
  const listed = [...new Set(groups.flatMap((g) => g.concepts))];
  if (wanted && listed.includes(wanted)) return wanted;
  return listed.sort((a, b) => members(b) - members(a) || a.localeCompare(b))[0];
}

/** The group and section a topic is first filed under, for the inspector's breadcrumbs. */
export function placeOf(groups: DirectoryGroup[], path: string) {
  for (const g of groups)
    for (const s of g.sections) if (s.concepts.includes(path)) return { group: g, section: s };
  return undefined;
}

/** The rows under "Questions in this topic": the questions recorded in it first (each opening its
 * record), then the replacements among its members (each opening its comparison), at most `limit`
 * in all. Every row's params keep the active product. */
export type TopicQuestion = {
  key: string;
  kind: "question" | "replacement";
  title: string;
  path: string;
  params: Record<string, string>;
};
export function topicQuestions(
  topic: string,
  members: { path: string; kind?: string | null; headline?: string | null; title: string }[],
  pairs: {
    current: { path: string; headline?: string | null; title: string };
    replaced: { path: string };
  }[],
  product = "",
  limit = 3,
): { rows: TopicQuestion[]; questions: number } {
  const scope: Record<string, string> = product ? { product } : {};
  const inTopic = new Set(members.map((m) => m.path));
  const questions: TopicQuestion[] = members
    .filter((m) => m.kind === "question")
    .map((m) => ({
      key: m.path,
      kind: "question",
      title: m.headline || m.title,
      path: m.path,
      params: scope,
    }));
  const changes: TopicQuestion[] = pairs
    .filter((r) => inTopic.has(r.current.path) || inTopic.has(r.replaced.path))
    .map((r) => ({
      key: `${r.current.path}>${r.replaced.path}`,
      kind: "replacement",
      title: r.current.headline || r.current.title,
      path: r.current.path,
      // The topic narrows the list only when it holds both records, or the pair could not lead it.
      params: {
        ...(inTopic.has(r.current.path) && inTopic.has(r.replaced.path) ? { concept: topic } : {}),
        compare: r.replaced.path,
        with: r.current.path,
        mode: "compare",
        ...scope,
      },
    }));
  return { rows: [...questions, ...changes].slice(0, limit), questions: questions.length };
}
