// The Structure view's circle tree, built from the vault outline: areas, then child areas and
// concepts, then kind groups, sized by distinct member counts, plus an "Unfiled" circle. An area's
// and a concept's circle area is its own member count; an area's members that no circle inside it
// accounts for fill an "Other claims" circle. Pure and kit-free so `node --test` can import it.
import { KIND_GROUPS, NO_KIND, cmp, groupOf, type GroupId } from "../lib/kinds.ts";
import type { AreaVM, ClaimScope, ConceptVM, Counts, VaultOutline } from "../vault/model.ts";
import { pack } from "./pack.ts";

export type NodeKind = "root" | "area" | "concept" | "kind" | "rest" | "unfiled" | "more";

export type StructNode = {
  /** Unique and stable: an area or concept path, `<parent>#<kind>`, `<area>#rest`, `<parent>#more`, or `#unfiled`. */
  id: string;
  kind: NodeKind;
  title: string;
  /** Distinct member claims (areas, concepts, kind groups), at least this many (rest), or items folded (more). */
  count: number;
  /** Leaf weight, and an area's or concept's own; other parents enclose their children. */
  value: number;
  area?: AreaVM;
  concept?: ConceptVM;
  /** A kind group's raw kind ("" when not recorded); its colour group, or a concept's dominant one. */
  rawKind?: string;
  group?: GroupId;
  /** The claims a kind group stands for, paged on demand. */
  scope?: ClaimScope;
  parent: StructNode | null;
  children: StructNode[];
  depth: number;
  x: number;
  y: number;
  r: number;
};

export const UNFILED = "#unfiled";

/** Above this many children a circle folds its smallest into one "N more" circle. */
export const MAX_CHILDREN = 16;

/** Marks drawn at once, the SCALE.md budget. */
export const MAX_MARKS = 100;

export const PACK_SIZE = 1000;

const node = (
  n: Partial<StructNode> & Pick<StructNode, "id" | "kind" | "title" | "count">,
): StructNode => ({
  value: 0,
  parent: null,
  children: [],
  depth: 0,
  x: 0,
  y: 0,
  r: 0,
  ...n,
});

export const kindTitle = (kind: string) => (kind ? kind[0].toUpperCase() + kind.slice(1) : NO_KIND);

function kindLeaves(parentId: string, byKind: Counts, scope: ClaimScope): StructNode[] {
  return Object.entries(byKind)
    .filter(([, n]) => n > 0)
    .sort(([a], [b]) => cmp(a, b))
    .map(([kind, n]) =>
      node({
        id: `${parentId}#${kind}`,
        kind: "kind",
        title: kindTitle(kind),
        count: n,
        value: n,
        rawKind: kind,
        group: groupOf(kind || null),
        scope: { ...scope, kind },
      }),
    );
}

/**
 * Where a concept is drawn: the deepest area that links it, ties to the lowest id. A concept in
 * several areas is drawn once, there, and its panel names the others.
 */
export function displayHome(concept: ConceptVM, areas: Map<string, AreaVM>): AreaVM | null {
  let home: AreaVM | null = null;

  for (const id of concept.areaIds) {
    const a = areas.get(id);

    if (!a) continue;

    if (!home || a.depth > home.depth || (a.depth === home.depth && cmp(a.id, home.id) < 0))
      home = a;
  }

  return home;
}

/** Areas and concepts weigh their own members; other parents enclose their children. */
const sized = (n: StructNode) => n.kind === "area" || n.kind === "concept";

/** Subtree weight, the size a circle ends up drawn at. */
const weight = (n: StructNode): number =>
  n.children.length && !sized(n) ? n.children.reduce((s, c) => s + weight(c), 0) : n.value;

/** The kind group holding most of a concept's claims, ties to the earlier group. */
function dominant(byKind: Counts): GroupId {
  const sums = new Map<GroupId, number>();

  for (const [kind, n] of Object.entries(byKind))
    sums.set(groupOf(kind || null), (sums.get(groupOf(kind || null)) ?? 0) + n);

  return KIND_GROUPS.map((g) => g.id).reduce((best, id) =>
    (sums.get(id) ?? 0) > (sums.get(best) ?? 0) ? id : best,
  );
}

/** Keeps the largest children (ties by id) and folds the rest into one "N more" circle. */
function fold(n: StructNode): void {
  n.children.forEach(fold);

  if (n.children.length <= MAX_CHILDREN) return;
  const ranked = [...n.children].sort((a, b) => weight(b) - weight(a) || cmp(a.id, b.id));
  const keep = new Set(ranked.slice(0, MAX_CHILDREN - 1));
  const rest = n.children.filter((c) => !keep.has(c));

  const more = node({
    id: `${n.id}#more`,
    kind: "more",
    title: `${rest.length} more`,
    count: rest.length,
    children: rest,
  });

  fold(more);
  n.children = [...n.children.filter((c) => keep.has(c)), more];
}

function link(n: StructNode, parent: StructNode | null, depth: number) {
  n.parent = parent;
  n.depth = depth;

  for (const c of n.children) link(c, n, depth + 1);
}

/** The laid-out circle tree for an outline, with every node by id. */
export function buildTree(outline: VaultOutline) {
  const areas = new Map(outline.areas.map((a) => [a.id, a]));
  const homed = new Map<string, ConceptVM[]>();
  const homeless: ConceptVM[] = [];

  for (const c of outline.concepts) {
    const home = displayHome(c, areas);

    if (home) homed.set(home.id, [...(homed.get(home.id) ?? []), c]);
    else homeless.push(c);
  }

  const byId = (a: { id: string }, b: { id: string }) => cmp(a.id, b.id);

  const conceptNode = (c: ConceptVM) => {
    const children = kindLeaves(c.id, c.byKind, { conceptId: c.id });

    return node({
      id: c.id,
      kind: "concept",
      title: c.title,
      count: c.members,
      concept: c,
      group: dominant(c.byKind),
      children,
      value: Math.max(c.members, 1),
    });
  };

  const seen = new Set<string>();

  const areaNode = (a: AreaVM): StructNode => {
    seen.add(a.id);

    const childAreas = a.childIds
      .map((id) => areas.get(id))
      .filter((c): c is AreaVM => !!c && !seen.has(c.id))
      .sort(byId)
      .map(areaNode);

    const concepts = (homed.get(a.id) ?? []).sort(byId).map(conceptNode);
    let children = [...childAreas, ...concepts];

    // Members through domain tags, or through concepts drawn in another area, are under no circle
    // here. Overlapping children make this a lower bound.
    const rest = a.stats.members - children.reduce((s, c) => s + c.count, 0);

    if (children.length && rest > 0)
      children.push(
        node({ id: `${a.id}#rest`, kind: "rest", title: "Other claims", count: rest, value: rest }),
      );

    // An area with nothing inside shows its own kind mix.
    if (!children.length) children = kindLeaves(a.id, a.stats.byKind, { areaId: a.id });

    return node({
      id: a.id,
      kind: "area",
      title: a.title,
      count: a.stats.members,
      area: a,
      children,
      value: Math.max(a.stats.members, 1),
    });
  };

  const top = outline.areas.filter((a) => !a.parentId || !areas.has(a.parentId)).sort(byId);
  const children = top.map(areaNode);

  // A cycle in parent links leaves areas unreached from the top; still draw them.
  for (const a of [...outline.areas].sort(byId)) if (!seen.has(a.id)) children.push(areaNode(a));

  if (outline.unfiled > 0 || homeless.length) {
    children.push(
      node({
        id: UNFILED,
        kind: "unfiled",
        title: "Unfiled",
        count: outline.unfiled,
        value: Math.max(outline.unfiled, 1),
        children: homeless.sort(byId).map(conceptNode),
      }),
    );
  }

  const root = node({ id: "", kind: "root", title: "All areas", count: outline.total, children });
  fold(root);
  link(root, null, 0);
  // Kind groups sit close inside their concept; containers keep the comp's roomier padding, whose
  // rim leaves room for an arc label.
  pack(
    root,
    PACK_SIZE,
    (n, depth) => (n.kind === "concept" ? 3 : ([40, 32, 20][depth] ?? 12)),
    sized,
  );

  const nodes = new Map<string, StructNode>();

  const index = (n: StructNode) => {
    nodes.set(n.id, n);
    n.children.forEach(index);
  };

  index(root);

  return { root, nodes };
}

export const ancestors = (n: StructNode) => {
  const out: StructNode[] = [];

  for (let a: StructNode | null = n; a; a = a.parent) out.unshift(a);

  return out;
};

/**
 * The circles to draw around a focus, at most `limit`: the path from the root, the focus's
 * children, then each deeper level (to three below) and the focus's siblings with their children,
 * each only if the whole level fits, so a level never shows for some circles and not others.
 */
export function marks(focus: StructNode, limit = MAX_MARKS): StructNode[] {
  const out = ancestors(focus);

  const childrenOf = (list: StructNode[]) =>
    list.flatMap((n) => n.children).sort((a, b) => b.r - a.r);

  const fits = (list: StructNode[]) => {
    if (out.length + list.length > limit) return false;
    out.push(...list);

    return true;
  };

  // The focus's own children always draw; folding keeps them to MAX_CHILDREN.
  let level = childrenOf([focus]);
  out.push(...level.slice(0, Math.max(0, limit - out.length)));

  for (let depth = 2; depth <= 3; depth++) {
    level = childrenOf(level);

    if (!level.length || !fits(level)) break;
  }

  const siblings = (focus.parent?.children ?? [])
    .filter((n) => n !== focus)
    .sort((a, b) => b.r - a.r);

  if (fits(siblings)) fits(childrenOf(siblings));

  return out;
}

/** Screen radii where labels start: a rim arc on padded containers and on concepts, centred text. */
const ARC_MIN = 48;
const ARC_CONCEPT = 84;
const PILL_AREA = 18;
const PILL_LABEL = 26;

/** The share of the rim an arc label may fill, centred on the top, and an uppercase character's width in ems. */
const ARC_SPAN = 1.25 * Math.PI;
const ARC_CHAR = 0.68;

/** The radius of an arc label's baseline, inside a circle of screen radius `r`. */
export const arcRadius = (r: number) => Math.max(22, r - 10.5);

export const countLabel = (n: StructNode) =>
  n.kind === "more" ? "" : ` · ${n.count.toLocaleString()}`;

function shorten(title: string, max: number) {
  if (title.length <= max) return title;

  return `${title.slice(0, Math.max(6, max - 1)).replace(/\s+\S*$/, "")}…`;
}

type Label =
  | { arc: true; title: string; count: string; size: number }
  | { arc: false; title: string };

/**
 * The label for a circle off the focus's path, drawn at screen radius `r`. Areas, Unfiled and
 * folds carry title and count on a rim arc once it holds a readable title, and concepts once
 * they are large; smaller circles get a centred title cut to fit, the tiniest none. Two levels
 * below the focus only areas and leaves are labelled, kind groups only inside a concept large
 * enough for an arc, and an area's "Other claims" only once its area is the focus.
 */
export function label(n: StructNode, r: number, focus: StructNode): Label | null {
  const below = n.depth - focus.depth;

  if (below > 2 || (n.kind === "rest" && below > 1)) return null;

  // Kind groups two levels down would collide with their concept's centred title.
  if (n.kind === "kind" && below > 1 && (r * n.parent!.r) / n.r < ARC_CONCEPT) return null;

  if (n.children.length && r >= (n.kind === "concept" ? ARC_CONCEPT : ARC_MIN)) {
    const size = Math.max(11, Math.min(13, r * 0.072));
    const count = countLabel(n);
    const fits = Math.floor((arcRadius(r) * ARC_SPAN) / (size * ARC_CHAR)) - count.length;

    return { arc: true, title: shorten(n.title, fits), count, size };
  }

  if (r < (n.kind === "area" ? PILL_AREA : PILL_LABEL)) return null;

  if (n.children.length && n.kind !== "area" && below > 1) return null;

  return { arc: false, title: shorten(n.title, Math.max(6, Math.floor(r / 3.5))) };
}

/** The view that frames a circle with a little margin. */
export const frame = (n: StructNode): [number, number, number] => [
  n.x,
  n.y,
  n.r * (n.depth === 0 ? 2.08 : 2.12),
];
